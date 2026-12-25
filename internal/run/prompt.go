package run

import (
	_ "embed" // 計画の書き方を埋め込む
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/TK1730/flowsmith/internal/git"
	"github.com/TK1730/flowsmith/internal/spec"
)

//go:embed plan-guide.md
var planGuide string

const reviewGuide = `読むだけで、ファイルを書き換えない。作業ツリーが変わっていたら、その場で止まる。
見つけた問題を、決められた形の JSON で返す。問題がなければ、空の一覧を返す。合格か不合格かは flowsmith が決めるので、書かない。

- severity: important（直すまで先へ進めない）、nit（小さな直し）、pre-existing（もとからある問題）
- behavior: 関わる振る舞いの id（計画の behaviors の id）。1 つに絞れなければ null
- file と line: 問題のある場所。なければ null
- reason: 何が起きるか。直す人は、この文だけを読んで直す`

// session は、エージェントの起動 1 回ぶんの材料。
type session struct {
	stage  *spec.Stage
	agent  *spec.Agent
	worker spec.Worker
	unit   string // 受け持つ振る舞いの id、全体なら spec.AllBehaviors、区切らない段階なら空
	dir    string // 記録を置く場所
	issues []issue
	// together は、同時に動かすセッションの数。0 なら 1 つだけ。
	together int
}

func (s session) name() string {
	name := s.stage.Name
	if s.stage.Split {
		name += " / " + s.agent.Name
	}
	if s.unit != "" {
		name += " / " + s.unit
	}
	return name
}

func (s session) review() bool { return s.worker.Role == spec.RoleReview }

func (s session) has(input string) bool {
	return slices.ContainsFunc(s.agent.Inputs, func(i spec.Input) bool { return i.Name == input })
}

type promptBuilder struct{ strings.Builder }

func (b *promptBuilder) section(title, text string) {
	if text = strings.TrimSpace(text); text != "" {
		fmt.Fprintf(b, "## %s\n\n%s\n\n", title, text)
	}
}

// prompt は、docs/format.md の「AI に渡す指示文の組み立て」の順に並べる。
// diff は今までの差分で、空ならまだ差分がない。
func (e *engine) prompt(s session, diff string) (string, error) {
	var b promptBuilder
	fmt.Fprintf(&b, "%s\n\n", s.worker.Instructions)
	b.section("流れの全体", e.flow.Description)
	b.section("この段階の仕事: "+s.name(), s.agent.Instructions+"\n\n"+
		"受け持つのはこの段階だけ。途中で人に質問はできないので、最後まで自分で進める。")

	for _, rule := range s.agent.Rules {
		text, err := spec.ReadRule(e.root, rule.Name)
		if err != nil {
			return "", fmt.Errorf("ルールを読めません: %w", err)
		}
		b.section("必ず守るルール: "+rule.Name, text)
	}
	b.section("必須スキル", e.requiredSkills(s.agent))
	b.section("任意スキル", e.optionalSkills(s.agent))

	state, err := e.progress.encode()
	if err != nil {
		return "", err
	}
	b.section("進み具合", "flowsmith が書いた記録。`"+e.progressFile+"` は書き換えない。\n\n```json\n"+string(state)+"```")

	if err := e.inputSections(&b, s, diff); err != nil {
		return "", err
	}
	e.goalSections(&b, s)
	if s.review() {
		b.section("指摘の返し方", reviewGuide)
	}
	b.section("テストの決まり", e.testRules(s))
	if !s.review() {
		b.section("変えてはいけない場所", e.protectedRules())
	}

	if !s.review() && len(s.issues) > 0 {
		var list strings.Builder
		list.WriteString("前の回は不合格だった。次の指摘をすべて直す。\n")
		for i, issue := range s.issues {
			fmt.Fprintf(&list, "\n### 指摘 %d", i+1)
			if issue.Behavior != "" {
				list.WriteString("（振る舞い " + issue.Behavior + "）")
			}
			list.WriteString("\n\n" + issue.Text + "\n")
		}
		b.section("指摘", list.String())
	}
	return b.String(), nil
}

func (e *engine) requiredSkills(agent *spec.Agent) string {
	var list strings.Builder
	for _, skill := range agent.RequiredSkills {
		fmt.Fprintf(&list, "- %s: `%s`\n", skill.Name, e.skills.Files(skill.Name)[0])
	}
	if list.Len() == 0 {
		return ""
	}
	return "始める前に、次のファイルを Read で必ず開いて読み、そのとおりに進める。開いたかどうかは flowsmith が確かめ、開いていなければ不合格にする。\n\n" + list.String()
}

func (e *engine) optionalSkills(agent *spec.Agent) string {
	var list strings.Builder
	for _, skill := range agent.OptionalSkills {
		fmt.Fprintf(&list, "- %s（%s）: `%s`\n", skill.Name, skill.When, e.skills.Files(skill.Name)[0])
	}
	return list.String()
}

func (e *engine) inputSections(b *promptBuilder, s session, diff string) error {
	if s.has(spec.InputRequest) {
		b.section("依頼", e.progress.Request)
	}
	if s.has(spec.InputPlan) {
		text := "計画のファイル: `" + e.planFile + "`"
		switch {
		case e.progress.Approval != nil:
			text += "\n\n人が承認したもの。中身を変えると、その場で止まる。"
		case !s.review():
			text += "\n\nまだ承認されていない。計画を書く段階なら、このファイルに書く。すでにあれば、それを直す。\n\n" + planGuide
		}
		b.section("計画", text)
	}
	if s.has(spec.InputDiff) {
		text := "まだ差分はない。"
		if diff != "" {
			file := filepath.Join(s.dir, "diff.patch")
			if err := os.WriteFile(file, []byte(diff), 0o600); err != nil {
				return err
			}
			text = "始めたコミットから今までの差分を、次のファイルに書いた。Read で最後まで読む。\n\n`" + filepath.ToSlash(file) + "`"
		}
		b.section("差分", text)
	}

	var files strings.Builder
	for _, input := range s.agent.Inputs {
		if input.Pattern == "" {
			continue
		}
		found, err := spec.Glob(e.work.Dir, input.Pattern)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			fmt.Fprintf(&files, "- `%s`（当たるファイルがない）\n", input.Pattern)
		}
		for _, file := range found {
			fmt.Fprintf(&files, "- `%s`\n", file)
		}
	}
	b.section("渡すファイル", files.String())
	return nil
}

// goalSections は、受け持つ振る舞いと完了条件を書く。
func (e *engine) goalSections(b *promptBuilder, s session) {
	if s.review() || e.progress.Approval == nil {
		return
	}
	var checks []todo
	switch s.unit {
	case "":
		if s.agent.Verify {
			checks = e.planChecks()
		}
	case spec.AllBehaviors:
		b.section("受け持つ仕事", "振る舞いはすべて実装ずみ。特定の振る舞いに絞れない指摘が残っているので、下の指摘を直す。\n\n"+
			commitRule(s.unit))
		checks = e.planChecks()
	default:
		behavior, _ := e.plan.Behavior(s.unit)
		b.section("受け持つ振る舞い", "**"+behavior.ID+"**: "+behavior.Behavior+
			"\n\nこの振る舞いだけを、このセッションでやりきる。ほかの振る舞いは、別のセッションが受け持つ。\n\n"+commitRule(s.unit))
		checks = e.behaviorChecks(s.unit)
	}

	var list strings.Builder
	for _, c := range checks {
		owner := ""
		if c.owner != "" {
			owner = c.owner + ": "
		}
		fmt.Fprintf(&list, "- %s`%s`", owner, c.Run)
		if c.Why != "" {
			list.WriteString("（" + c.Why + "）")
		}
		if c.mustFail && c.MustFail != "" {
			fmt.Fprintf(&list, "。わざと壊した版の `%s` は失敗すること", c.MustFail)
		}
		list.WriteString("\n")
	}
	if list.Len() > 0 {
		b.section("完了条件", "終わったあとに flowsmith が次のコマンドを動かし、どれも終了コード 0 なら合格にする。終える前に、自分でも動かして確かめる。\n\n"+list.String())
	}
}

func (e *engine) protectedRules() string {
	text := "`" + strings.Join(protectedDirs, "/`、`") + "/` の中と、Git のフックと設定は変えない。変えると、そこで人に確認が行く。計画と進み具合のファイルは、上に書いた決まりに従う。\n"
	if list := changeList(e.plan.SettingChanges); list != "" {
		text += "\n次のファイルだけは、書いてある理由の範囲で変えてよい。\n\n" + list
	}
	return text
}

func commitRule(unit string) string {
	return "コミットは細かく分け、どのコミットにも、説明の最後の段落に `" + git.BehaviorTrailer + ": " + unit + "` の行を付ける。すでにあるコミットは作り直さない。ブランチも変えない。"
}

func (e *engine) testRules(s session) string {
	if !s.review() {
		if len(e.config.TestFiles) == 0 {
			return ""
		}
		var text strings.Builder
		text.WriteString("次のパターンに当たるテストは固定してある。もとからある行と、ほかの振る舞いのために足された行は、消すことも書き換えることもできない。ファイルの削除と名前の変更も同じ。行を足すのはよい。破ると不合格になる。\n\n")
		for _, pattern := range e.config.TestFiles {
			text.WriteString("- `" + pattern + "`\n")
		}
		if len(e.plan.TestChanges) > 0 {
			text.WriteString("\n次のファイルだけは、書いてある理由の範囲で直してよい。\n\n" + e.testChanges())
		}
		return text.String()
	}
	if !s.has(spec.InputDiff) {
		return ""
	}
	var text strings.Builder
	text.WriteString(`次に当てはまるものは、重さを important にする。

- 足したテストが、期待する振る舞いを本当には確かめていない（何も確かめていない、結果をそのまま写している、など）
- テストを飛ばす書き方や、テストの設定の変更で、確かめる範囲を狭めている
- 実装が、テストの入力だけを特別扱いしている
`)
	if e.plan.Uses(spec.KindModel) || e.plan.Uses(spec.KindProof) {
		text.WriteString("- モデルや証明が、今のコードと合っていない。守るべきことを弱めている。わざと壊した版が、ねらった理由ではないことで落ちている\n")
	}
	if len(e.plan.TestChanges) > 0 {
		text.WriteString("- 次のテストの直し方が、書いてある理由の範囲を超えている\n\n" + e.testChanges())
	}
	for _, command := range sortedKeys(e.record.MustFails) {
		text.WriteString("\nわざと壊した版の出力（`" + command + "`）:\n\n~~~\n" + e.record.MustFails[command] + "\n~~~\n")
	}
	return text.String()
}

func (e *engine) testChanges() string { return changeList(e.plan.TestChanges) }

func changeList(changes []spec.FileChange) string {
	var list strings.Builder
	for _, change := range changes {
		fmt.Fprintf(&list, "- `%s`: %s\n", change.File, change.Why)
	}
	return list.String()
}
