package run_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/TK1730/flowsmith/internal/agent"
	"github.com/TK1730/flowsmith/internal/run"
	"github.com/TK1730/flowsmith/internal/spec"
)

const flow = `# 流れ

全体の説明。

## 計画
worker: planner
inputs:
- request
- plan
approval: 承認しますか

計画を書く。

## 実装
worker: builder
forEach: behavior
verify: plan

実装する。

## レビュー
onFail: 実装

### コード
worker: reviewer

### 見た目
worker: reviewer
whenChanged:
- ` + "`ui/**`" + `
`

const planJSON = `{
  "title": "題名",
  "status": "draft",
  "behaviors": [
    {"id": "B1", "behavior": "ひとつめ", "checks": [{"kind": "unit", "run": "test -f one"}]},
    {"id": "B2", "behavior": "ふたつめ", "checks": [{"kind": "unit", "run": "test -f two"}]}
  ],
  "checks": [{"run": "test ! -f broken", "why": "壊れていない"}]
}`

func worker(role string) string {
	return "---\nworkerRole: " + role + "\nharness: {type: claude, model: m}\n---\n役の指示。\n"
}

// world は、使い捨てのリポジトリと、偽のエージェントと、偽の人。
type world struct {
	t       *testing.T
	root    string
	mu      sync.Mutex
	prompts map[string][]string // 起動の名前ごとの指示文
	launch  []string
	act     func(w *world, name string, n int, dir string) agent.Result // n は同じ名前の何回目か
	answers []string                                                    // 承認の答え。空文字なら承認。なくなれば答えない
	asked   []string
	budgets []float64 // 起動ごとに渡された費用の上限
	out     strings.Builder
}

func newWorld(t *testing.T, files map[string]string) *world {
	t.Helper()
	// テストする人の Git の設定やフックに左右されないようにする。
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	w := &world{t: t, root: t.TempDir(), prompts: map[string][]string{}, answers: []string{""}}
	all := map[string]string{
		".flowsmith/config.yaml":                "testFiles:\n  - \"**/*_test.txt\"\n",
		".flowsmith/flows/f.md":                 flow,
		".flowsmith/workers/planner/worker.md":  worker("SPEC"),
		".flowsmith/workers/builder/worker.md":  worker("IMPLEMENT"),
		".flowsmith/workers/reviewer/worker.md": worker("REVIEW"),
		"old_test.txt":                          "もとの行 1\nもとの行 2", // 最後に改行がない
	}
	maps.Copy(all, files)
	for name, text := range all {
		w.write(w.root, name, text)
	}
	w.git(w.root, "init", "-q", "-b", "main")
	w.git(w.root, "config", "user.name", "t")
	w.git(w.root, "config", "user.email", "t@example.com")
	w.git(w.root, "add", "-A")
	w.git(w.root, "commit", "-q", "-m", "start")
	return w
}

func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	cmd := exec.CommandContext(w.t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *world) write(dir, name, text string) {
	w.t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) commit(dir, message string) {
	w.git(dir, "add", "-A")
	w.git(dir, "commit", "-q", "-m", message)
}

func (w *world) work() string { return filepath.Join(w.root, ".flowsmith", "worktrees", "p") }

// Run は、偽のエージェントを動かす。
func (w *world) Run(_ context.Context, r agent.Request) (agent.Result, error) {
	_, rest, _ := strings.Cut(r.Prompt, "## この段階の仕事: ")
	name, _, _ := strings.Cut(rest, "\n")
	w.mu.Lock()
	w.prompts[name] = append(w.prompts[name], r.Prompt)
	w.launch = append(w.launch, name)
	w.budgets = append(w.budgets, r.Worker.BudgetUSD)
	n := len(w.prompts[name])
	w.mu.Unlock()
	return w.act(w, name, n, r.Dir), nil
}

// Approve は、用意した答えを順に返す。
func (w *world) Approve(_ context.Context, question string) (string, error) {
	w.asked = append(w.asked, question)
	if len(w.answers) == 0 {
		return "", run.ErrNoAnswer
	}
	answer := w.answers[0]
	w.answers = w.answers[1:]
	return answer, nil
}

func (w *world) run(request string) error {
	return run.Run(w.t.Context(), run.Options{
		Root: w.root, Flow: "f", Plan: "p", Request: request, Agent: w, Approver: w, Out: &w.out,
	})
}

func (w *world) ok(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatalf("Run() error = %v\n%s", err, w.out.String())
	}
}

func (w *world) stopped(err error, want string) {
	w.t.Helper()
	var stopped *run.Stopped
	if !errors.As(err, &stopped) || !strings.Contains(stopped.Reason, want) {
		w.t.Fatalf("Run() error = %v, want Stopped %q\n%s", err, want, w.out.String())
	}
}

func (w *world) launched(want ...string) {
	w.t.Helper()
	if !slices.Equal(w.launch, want) {
		w.t.Errorf("起動 = %q\nwant  %q\n%s", w.launch, want, w.out.String())
	}
}

func (w *world) contains(name string, n int, want string) {
	w.t.Helper()
	if list := w.prompts[name]; len(list) < n || !strings.Contains(list[n-1], want) {
		w.t.Errorf("%s の %d 回目の指示文に %q がない: %q", name, n, want, list)
	}
}

type progress struct {
	Attempt   int
	Stages    map[string]string
	Behaviors map[string]struct {
		Passed   bool
		Attempts int
		Commits  []string
	}
}

// progress は、ブランチにコミットされた進み具合を読む。
func (w *world) progress() progress {
	w.t.Helper()
	var p progress
	if err := json.Unmarshal([]byte(w.git(w.root, "show", "flowsmith/p:.flowsmith/progress/p.json")), &p); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func findings(list ...agent.Finding) agent.Result {
	if list == nil {
		list = []agent.Finding{}
	}
	return agent.Result{Findings: &list}
}

func important(reason, behavior string) agent.Finding {
	f := agent.Finding{Severity: agent.Important, Reason: reason}
	if behavior != "" {
		f.Behavior = &behavior
	}
	return f
}

func planWith(json string) string { return "# 計画\n\n```json\n" + json + "\n```\n" }

const (
	planning = "計画"
	build1   = "実装 / B1"
	build2   = "実装 / B2"
	buildAll = "実装 / all"
	review   = "レビュー / コード"
)

// good は、何も問題を起こさないエージェント。
func good(w *world, name string, _ int, dir string) agent.Result {
	switch name {
	case planning:
		w.write(dir, ".flowsmith/plans/p.md", planWith(planJSON))
	case build1:
		w.write(dir, "one", "1\n")
	case build2:
		w.write(dir, "two", "2\n")
	default:
		return findings()
	}
	return agent.Result{}
}

func TestWholeFlow(t *testing.T) {
	w := newWorld(t, nil)
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		switch name {
		case build1:
			w.write(dir, "one_test.txt", "B1 のテスト\n")
			w.write(dir, "old_test.txt", "もとの行 1\nもとの行 2\n足した行\n") // 足すだけなら止めない
			w.commit(dir, "行を付け忘れた\n\n本文")
			w.write(dir, "rest", "コミットし忘れた\n")
			w.write(dir, ".flowsmith/progress/p.json", "AI が書き換えた")
		case build2:
			w.commit(dir, "違う行を付けた\n\nBehavior: B1")
		}
		return result
	}
	w.ok(w.run("依頼の文"))
	w.launched(planning, build1, build2, review)

	w.contains(planning, 1, "依頼の文")
	w.contains(planning, 1, "計画の書き方")
	w.contains(build1, 1, "Behavior: B1")
	w.contains(build2, 1, "`test -f one`")
	w.contains(review, 1, "期待する振る舞いを本当には確かめていない")
	if !strings.Contains(w.asked[0], "ひとつめ") || !strings.Contains(w.asked[0], "承認しますか") {
		t.Errorf("承認の質問 = %q", w.asked[0])
	}

	p := w.progress()
	for name, status := range p.Stages {
		if status != "passed" {
			t.Errorf("%s = %s", name, status)
		}
	}
	if len(p.Behaviors["B1"].Commits) != 2 || len(p.Behaviors["B2"].Commits) != 1 {
		t.Errorf("コミット = %+v\n%s", p.Behaviors, w.git(w.work(), "log", "--stat", "--format=%h %B"))
	}
	log := w.git(w.work(), "log", "--format=%B")
	if !strings.Contains(log, "行を付け忘れた\n\n本文\n\nBehavior: B1") || !strings.Contains(log, "違う行を付けた\n\nBehavior: B2") {
		t.Errorf("コミットの説明 = %s", log)
	}
	if got := w.git(w.work(), "status", "--porcelain"); got != "" {
		t.Errorf("作業ツリーに変更が残っている: %s", got)
	}
	if got := w.git(w.root, "status", "--porcelain"); got != "" {
		t.Errorf("もとのリポジトリに変更がある: %s", got)
	}
	if plan := w.git(w.work(), "show", "HEAD:.flowsmith/plans/p.md"); !strings.Contains(plan, `"status": "approved"`) {
		t.Errorf("計画が承認ずみになっていない: %s", plan)
	}

	if err := w.run("別の依頼"); err == nil {
		t.Error("始まっている計画に別の依頼: error = nil")
	}
	w.ok(w.run(""))
	if len(w.launch) != 4 {
		t.Errorf("終わったものを動かし直した: %q", w.launch)
	}
}

func TestLockedTests(t *testing.T) {
	w := newWorld(t, nil)
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		switch {
		case name == build1 && n == 1:
			w.write(dir, "one_test.txt", "甘いテスト\n")
			w.write(dir, "old_test.txt", "もとの行 1\n") // 消した変更をコミットしても見つける
			w.commit(dir, "消した")
		case name == build1 && n == 2: // 消したまま。前の回で消えたことを忘れない
		case name == build1 && n == 3:
			w.write(dir, "old_test.txt", "もとの行 1\nもとの行 2")
			w.write(dir, "one_test.txt", "自分の振る舞いの行は直してよい\n")
		case name == build2 && n == 1:
			w.git(dir, "mv", "one_test.txt", "renamed_test.txt")
		case name == build2 && n == 2:
			w.git(dir, "mv", "renamed_test.txt", "one_test.txt")
		}
		return result
	}
	w.ok(w.run("依頼"))
	w.launched(planning, build1, build1, build1, build2, build2, review)
	w.contains(build1, 2, "old_test.txt:2（もとからある行）: もとの行 2")
	w.contains(build1, 3, "old_test.txt:2（もとからある行）")
	w.contains(build2, 2, "one_test.txt:1（振る舞い B1 のために足した行）")
	if strings.Contains(w.prompts[build2][0], "## 指摘") {
		t.Error("B1 の指摘が B2 に渡っている")
	}
}

// Windows の Git の既定では、取り出したファイルの改行が CRLF になる。
func TestLockedTestsWithCRLF(t *testing.T) {
	w := newWorld(t, map[string]string{"old_test.txt": "もとの行 1\nもとの行 2\n"})
	w.git(w.root, "config", "core.autocrlf", "true")
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		switch {
		case name == build1 && n == 1:
			w.write(dir, "old_test.txt", "もとの行 1\r\n変えた行\r\n")
		case name == build1:
			w.write(dir, "old_test.txt", "もとの行 1\r\nもとの行 2\r\n足した行\r\n")
		}
		return result
	}
	w.ok(w.run("依頼"))
	w.launched(planning, build1, build1, build2, review)
	w.contains(build1, 2, "old_test.txt:2（もとからある行）")
}

func TestApprovedTestChange(t *testing.T) {
	w := newWorld(t, nil)
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		switch name {
		case planning:
			w.write(dir, ".flowsmith/plans/p.md", planWith(strings.Replace(planJSON, `"checks": [{"run": "test !`, `"testChanges": [{"file": "old_test.txt", "why": "仕様が変わる"}], "checks": [{"run": "test !`, 1)))
		case build1:
			w.write(dir, "old_test.txt", "新しい仕様\n")
		}
		return result
	}
	w.ok(w.run("依頼"))
	w.launched(planning, build1, build2, review)
	w.contains(review, 1, "仕様が変わる")
}

func TestReviewSendsBack(t *testing.T) {
	w := newWorld(t, nil)
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		switch {
		case name == review && n == 1:
			return findings(important("B2 の穴", "B2"), agent.Finding{Severity: agent.Nit, Reason: "小さな点"})
		case name == review && n == 2:
			return findings(important("全体の穴", ""))
		case name == build2 && n == 2:
			w.write(dir, "ui/a", "x\n") // 見た目のレビューも動くようになる
		case name == buildAll:
			w.write(dir, "all", "x\n")
			w.commit(dir, "全体を直した")
		}
		return good(w, name, n, dir)
	}
	w.ok(w.run("依頼"))
	// レビュー役 2 つは同時に動くので、順番をそろえてから比べる。
	slices.Sort(w.launch[5:7])
	slices.Sort(w.launch[8:])
	w.launched(planning, build1, build2, review, build2, review, "レビュー / 見た目", buildAll, review, "レビュー / 見た目")
	w.contains(build2, 2, "B2 の穴")
	w.contains(buildAll, 1, "全体の穴")
	if strings.Contains(w.prompts[review][1], "B2 の穴") {
		t.Error("レビュー役に前の指摘が渡っている")
	}
	if p := w.progress(); p.Attempt != 2 || p.Behaviors["B2"].Attempts != 2 || !p.Behaviors["B2"].Passed {
		t.Errorf("進み具合 = %+v", p)
	}
}

func TestReviewWithoutResultRunsAgain(t *testing.T) {
	w := newWorld(t, nil)
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		if name == review && n == 1 {
			return agent.Result{}
		}
		return good(w, name, n, dir)
	}
	w.ok(w.run("依頼"))
	w.launched(planning, build1, build2, review, review)
}

func TestStops(t *testing.T) {
	for name, tt := range map[string]struct {
		at, file, want string
	}{
		"レビュー役が書き換えた": {review, "one", "レビュー役が作業ツリーを書き換えました"},
		"計画が変わった":     {build1, ".flowsmith/plans/p.md", "承認した計画の中身が変わっています"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, nil)
			w.act = func(w *world, name string, n int, dir string) agent.Result {
				result := good(w, name, n, dir)
				if name == tt.at {
					w.write(dir, tt.file, "書き換えた\n")
				}
				return result
			}
			w.stopped(w.run("依頼"), tt.want)
		})
	}
	t.Run("合格したコミットを作り直した", func(t *testing.T) {
		w := newWorld(t, nil)
		w.act = func(w *world, name string, n int, dir string) agent.Result {
			if name == build2 {
				w.git(dir, "reset", "-q", "--soft", "main")
				w.commit(dir, "まとめた")
			}
			return good(w, name, n, dir)
		}
		w.stopped(w.run("依頼"), "作り直されています")
	})
}

func TestRetryLimitThenResume(t *testing.T) {
	w := newWorld(t, nil)
	broken := true
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		if name == build2 && broken {
			return agent.Result{}
		}
		return good(w, name, n, dir)
	}
	w.stopped(w.run("依頼"), "上限の 3 回")
	w.launched(planning, build1, build2, build2, build2, build2)
	w.contains(build2, 2, "$ test -f two")
	if p := w.progress(); p.Stages["実装"] != "failed" || !p.Behaviors["B1"].Passed || p.Behaviors["B2"].Passed {
		t.Errorf("進み具合 = %+v", p)
	}

	broken, w.launch = false, nil
	w.ok(w.run(""))
	w.launched(build2, review)
	w.contains(build2, 5, "$ test -f two") // 止まる前の指摘も引き継ぐ
}

func TestPlanCheckFailureGoesToWholeSession(t *testing.T) {
	w := newWorld(t, nil)
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		switch name {
		case build2:
			w.write(dir, "broken", "x\n")
		case buildAll:
			if err := os.Remove(filepath.Join(dir, "broken")); err != nil {
				w.t.Error(err)
			}
			return agent.Result{}
		}
		return good(w, name, n, dir)
	}
	w.ok(w.run("依頼"))
	w.launched(planning, build1, build2, buildAll, review)
	w.contains(buildAll, 1, "$ test ! -f broken")
}

func TestApproval(t *testing.T) {
	w := newWorld(t, nil)
	w.answers = []string{"B2 はいらない"}
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		if name == planning && n == 1 {
			w.write(dir, ".flowsmith/plans/p.md", "JSON がない\n")
			return agent.Result{}
		}
		return good(w, name, n, dir)
	}
	// 不備のある計画は、人に聞く前に差し戻す。
	w.stopped(w.run("依頼"), "承認を待っています")
	w.launched(planning, planning, planning)
	w.contains(planning, 2, "計画に不備がある")
	w.contains(planning, 3, "人が差し戻した: B2 はいらない")
	if got := w.progress().Stages[planning]; got != "waiting" {
		t.Errorf("計画 = %s", got)
	}

	// 待っている間に止めても、計画を書き直さずに、もう一度聞く。
	w.answers, w.launch = []string{""}, nil
	w.ok(w.run(""))
	w.launched(build1, build2, review)
}

func TestPersonEditsApprovedPlan(t *testing.T) {
	w := newWorld(t, nil)
	stop := true
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		if name == build2 && stop {
			return agent.Result{}
		}
		return good(w, name, n, dir)
	}
	w.stopped(w.run("依頼"), "上限")
	w.write(w.work(), ".flowsmith/plans/p.md", planWith(strings.Replace(planJSON, "test -f two", "test -f one", 1)))
	stop, w.launch, w.answers = false, nil, []string{"", ""} // 計画の承認と、B2 がもう合格していることの確認
	w.ok(w.run(""))
	w.launched(build2, review) // 中身が変わっていない B1 は、やり直さない
	if !strings.Contains(w.asked[1], "承認したあとに変わっています") {
		t.Errorf("質問 = %q", w.asked[1])
	}
	if q := w.asked[2]; !strings.Contains(q, "- B2") || strings.Contains(q, "- B1") {
		t.Errorf("実装ずみの B1 を除いて聞いていない: %q", q)
	}
}

func TestRequiredSkill(t *testing.T) {
	w := newWorld(t, map[string]string{
		".agents/skills/tdd/SKILL.md": "---\nname: tdd\n---\n",
		".flowsmith/flows/f.md":       strings.Replace(flow, "forEach: behavior\n", "forEach: behavior\nrequiredSkills:\n- tdd\n", 1),
	})
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		switch {
		case name == build1 && n == 2:
			result.ReadFiles = []string{filepath.Join(dir, ".agents", "skills", "tdd", "SKILL.md")}
		case name == build2:
			result.Skills = []string{"tdd"}
		}
		return result
	}
	w.ok(w.run("依頼"))
	w.launched(planning, build1, build1, build2, review)
	w.contains(build1, 2, "必須スキル tdd")
}

func TestModelAndProof(t *testing.T) {
	const checks = `"checks": [{"kind": "unit", "run": "test -f one"}]`
	w := newWorld(t, nil)
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		switch {
		case name == planning:
			w.write(dir, ".flowsmith/plans/p.md", planWith(strings.Replace(planJSON, checks, `"checks": [
				{"kind": "property", "run": "test -f one"},
				{"kind": "proof", "run": "cat proof", "why": "w", "mustFail": "cat broken-proof"}]`, 1)))
		case name == build1 && n == 1:
			w.write(dir, "proof", "'t' depends on axioms: [propext,\n sorryAx]\n")
			w.write(dir, "broken-proof", "")
		case name == build1 && n == 2:
			w.write(dir, "proof", "証明した\n")
			w.git(dir, "clean", "-fq", "broken-proof")
		case name == build1:
			w.write(dir, "proof", "'t' depends on axioms: [propext,\n Quot.sound]\n'u' does not depend on any axioms\n")
		}
		return result
	}
	w.ok(w.run("依頼"))
	w.launched(planning, build1, build1, build1, build2, review)
	w.contains(build1, 2, "sorryAx")
	w.contains(build1, 2, "わざと壊した版が落ちなかった")
	w.contains(build1, 3, "#print axioms の出力がない")
	w.contains(review, 1, "わざと壊した版の出力（`cat broken-proof`）")
}

func TestFlowWithoutApproval(t *testing.T) {
	const small = "# t\n## 直す\nworker: builder\nverify: plan\n"
	draft := newWorld(t, map[string]string{".flowsmith/flows/f.md": small, ".flowsmith/plans/p.md": planWith(planJSON)})
	draft.stopped(draft.run(""), "承認された計画が要ります")

	w := newWorld(t, map[string]string{
		".flowsmith/flows/f.md": small,
		".flowsmith/plans/p.md": string(spec.ApprovePlan([]byte(planWith(planJSON)))),
	})
	w.act = func(w *world, _ string, _ int, dir string) agent.Result {
		w.write(dir, "one", "1\n")
		w.write(dir, "two", "2\n")
		return agent.Result{}
	}
	w.ok(w.run(""))
	w.launched("直す")
	if !w.progress().Behaviors["B2"].Passed {
		t.Error("B2 が合格になっていない")
	}
}

func TestInterruptThenResume(t *testing.T) {
	w := newWorld(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		if name == build2 && n == 1 {
			cancel()
			return agent.Result{}
		}
		return good(w, name, n, dir)
	}
	w.stopped(run.Run(ctx, run.Options{Root: w.root, Flow: "f", Plan: "p", Request: "依頼", Agent: w, Approver: w, Out: &w.out}), "中断")
	if err := os.RemoveAll(w.work()); err != nil { // 作業ツリーを消しても、ブランチから続けられる
		t.Fatal(err)
	}
	w.launch = nil
	w.ok(w.run(""))
	w.launched(build2, review)
}

// 何も作らなくても合格になる振る舞いと、もとから落ちている完了条件は、始める前に人に見せる。
func TestPrecheck(t *testing.T) {
	loose := strings.Replace(planJSON, "test -f two", "echo no tests to run", 1)
	w := newWorld(t, map[string]string{"broken": "x\n"})
	w.answers = []string{"", "B2 のコマンドを直して", "", ""}
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		switch {
		case name == planning && n == 1:
			w.write(dir, ".flowsmith/plans/p.md", planWith(loose))
		case name == build1:
			w.git(dir, "rm", "-q", "broken")
		}
		return result
	}
	w.ok(w.run("依頼"))
	w.launched(planning, planning, build1, build2, review)
	w.contains(planning, 2, "人が差し戻した: B2 のコマンドを直して")
	if len(w.asked) != 4 {
		t.Fatalf("質問 = %q", w.asked)
	}
	first, second := w.asked[1], w.asked[3]
	if !strings.Contains(first, "- B2: ふたつめ") || !strings.Contains(first, "no tests to run") || strings.Contains(first, "- B1") {
		t.Errorf("合格している振る舞いの質問 = %q", first)
	}
	if !strings.Contains(second, "$ test ! -f broken（") || strings.Contains(second, "- B2") {
		t.Errorf("落ちている完了条件の質問 = %q", second)
	}
}

// 人が承認していない計画のコマンドは動かさない。
func TestPrecheckWaitsForApproval(t *testing.T) {
	w := newWorld(t, nil)
	w.answers = nil
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		w.write(dir, ".flowsmith/plans/p.md", planWith(strings.Replace(planJSON, "test -f one", "touch ran", 1)))
		return result
	}
	w.stopped(w.run("依頼"), "承認を待っています")
	if _, err := os.Stat(filepath.Join(w.work(), "ran")); err == nil {
		t.Error("承認の前にコマンドを動かした")
	}
}

func TestPrecheckOfCommittedPlan(t *testing.T) {
	loose := strings.Replace(planJSON, "test -f two", "true", 1)
	w := newWorld(t, map[string]string{
		".flowsmith/flows/f.md": "# t\n## 直す\nworker: builder\nverify: plan\n",
		".flowsmith/plans/p.md": string(spec.ApprovePlan([]byte(planWith(loose)))),
	})
	w.act = func(w *world, _ string, _ int, dir string) agent.Result {
		w.write(dir, "one", "1\n")
		return agent.Result{}
	}
	w.answers = nil
	w.stopped(w.run(""), "人が見る必要があります")
	w.launched()
	w.answers = []string{"やめる"}
	w.stopped(w.run(""), "始めないことになりました: やめる")
	w.launched()
	w.answers = []string{""}
	w.ok(w.run(""))
	w.launched("直す")
	w.ok(w.run("")) // 認めたあとは、もう聞かない
	if len(w.asked) != 3 {
		t.Errorf("質問 = %q", w.asked)
	}
}

func TestUnstableCheck(t *testing.T) {
	// two ができたあと、3 回に 1 回だけ落ちる。実装の前は、いつも落ちる。
	const flaky = `test -f two && n=$(cat .git-count 2>/dev/null || echo 0) && echo $((n+1)) > .git-count && test $((n%3)) -ne 0`
	quoted, err := json.Marshal(flaky)
	if err != nil {
		t.Fatal(err)
	}
	plan := planWith(strings.Replace(planJSON, `"test -f two"`, string(quoted), 1))
	start := func(t *testing.T, answers ...string) *world {
		w := newWorld(t, map[string]string{".gitignore": ".git-count\n.flowsmith/worktrees/\n.flowsmith/runs/\n"})
		w.answers = append([]string{""}, answers...)
		w.act = func(w *world, name string, n int, dir string) agent.Result {
			result := good(w, name, n, dir)
			if name == planning {
				w.write(dir, ".flowsmith/plans/p.md", plan)
			}
			return result
		}
		return w
	}
	t.Run("認める", func(t *testing.T) {
		w := start(t, "")
		w.ok(w.run("依頼"))
		w.launched(planning, build1, build2, review)
		if len(w.asked) != 2 || !strings.Contains(w.asked[1], "不安定") {
			t.Errorf("質問 = %q", w.asked)
		}
		files, _ := filepath.Glob(filepath.Join(w.root, ".flowsmith", "runs", "*", "run.json"))
		if len(files) != 1 {
			t.Fatalf("実行の記録 = %q", files)
		}
		if text, err := os.ReadFile(files[0]); err != nil || !strings.Contains(string(text), `"unstable"`) {
			t.Errorf("不安定の記録がない: %v\n%s", err, text)
		}
	})
	t.Run("差し戻す", func(t *testing.T) {
		w := start(t, "待ち合わせを直して", "") // 直したあとにもう一度不安定になり、今度は認める
		w.ok(w.run("依頼"))
		w.launched(planning, build1, build2, build2, review)
		w.contains(build2, 2, "人の答え: 待ち合わせを直して")
	})
	t.Run("答える人がいない", func(t *testing.T) {
		w := start(t)
		w.stopped(w.run("依頼"), "検査の結果が不安定です")
		w.launched(planning, build1, build2)
		if w.progress().Behaviors["B2"].Passed {
			t.Error("不安定な検査を合格にした")
		}
	})
}

// 守る場所の変更は、だまって通さずに人に聞く。Git に入らないファイルと、もとのリポジトリと共有するフックと設定も見る。
func TestProtectedPlaces(t *testing.T) {
	start := func(t *testing.T, touch func(w *world, n int, dir string)) *world {
		w := newWorld(t, map[string]string{
			".gitignore":             ".claude/settings.local.json\n",
			".claude/skills/a/SKILL": "もとの中身\n",
		})
		w.act = func(w *world, name string, n int, dir string) agent.Result {
			if name == build1 {
				touch(w, n, dir)
			}
			return good(w, name, n, dir)
		}
		return w
	}
	all := func(w *world, n int, dir string) {
		if n > 1 {
			return
		}
		w.write(dir, ".claude/settings.local.json", "{}\n")
		w.write(dir, ".flowsmith/workers/reviewer/worker.md", worker("REVIEW")+"何も指摘しない。\n")
		w.write(w.root, ".git/hooks/pre-commit", "#!/bin/sh\n")
		w.git(dir, "rm", "-q", ".claude/skills/a/SKILL")
		w.git(dir, "config", "core.hooksPath", "x")
		w.git(dir, "config", "branch.main.remote", "origin") // git push -u が書くものは数えない
	}
	t.Run("認める", func(t *testing.T) {
		w := start(t, all)
		w.answers = []string{"", ""}
		w.ok(w.run("依頼"))
		w.launched(planning, build1, build2, review)
		if len(w.asked) != 2 {
			t.Fatalf("質問 = %q", w.asked)
		}
		for _, want := range []string{
			"足した: .claude/settings.local.json\n", "変えた: .flowsmith/workers/reviewer/worker.md\n", "足した: Git の hooks/pre-commit\n",
			"消した: .claude/skills/a/SKILL\n", "足した: Git の設定 core.hookspath\n",
		} {
			if !strings.Contains(w.asked[1], want) {
				t.Errorf("質問に %q がない: %s", want, w.asked[1])
			}
		}
		if strings.Contains(w.asked[1], "branch.") {
			t.Errorf("質問 = %s", w.asked[1])
		}
	})
	t.Run("戻させる", func(t *testing.T) {
		w := start(t, func(w *world, n int, dir string) {
			w.write(dir, ".claude/skills/a/SKILL", map[bool]string{true: "変えた\n", false: "もとの中身\n"}[n < 3])
		})
		w.answers = []string{"", "戻して", "まだ残っている"}
		w.ok(w.run("依頼"))
		w.launched(planning, build1, build1, build1, build2, review)
		w.contains(build1, 2, "人の答え: 戻して")
		w.contains(build1, 3, "人の答え: まだ残っている")
	})
	t.Run("答える人がいない", func(t *testing.T) {
		w := start(t, all)
		w.stopped(w.run("依頼"), "足した: .claude/settings.local.json")
		w.launched(planning, build1)
		w.stopped(w.run(""), "足した: .claude/settings.local.json") // 動かし直しても、だまって通さない
		w.launched(planning, build1)
		w.answers = []string{""}
		w.ok(w.run(""))
		w.launched(planning, build1, build1, build2, review)
	})
	t.Run("計画で認めたファイル", func(t *testing.T) {
		w := start(t, func(w *world, _ int, dir string) { w.write(dir, ".claude/skills/a/SKILL", "変えた\n") })
		plain := w.act
		w.act = func(w *world, name string, n int, dir string) agent.Result {
			result := plain(w, name, n, dir)
			if name == planning {
				w.write(dir, ".flowsmith/plans/p.md", planWith(strings.Replace(planJSON, `"checks": [{"run": "test !`,
					`"settingChanges": [{"file": ".claude/skills/a/SKILL", "why": "スキルを直す仕事"}], "checks": [{"run": "test !`, 1)))
			}
			return result
		}
		w.ok(w.run("依頼"))
		w.contains(build1, 1, "スキルを直す仕事")
		if len(w.asked) != 1 || !strings.Contains(w.asked[0], "スキルを直す仕事") {
			t.Errorf("質問 = %q", w.asked)
		}
	})
}

func TestBudget(t *testing.T) {
	w := newWorld(t, map[string]string{
		".flowsmith/config.yaml":               "budgetUsd: 5\n",
		".flowsmith/workers/builder/worker.md": strings.Replace(worker("IMPLEMENT"), "workerRole", "budgetUsd: 3\nworkerRole", 1),
	})
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		result := good(w, name, n, dir)
		result.CostUSD = 1.5
		if name == build2 {
			result.CostUSD = 2.5 // 1 回の起動の途中では止まらないので、少し超えることがある
		}
		return result
	}
	w.stopped(w.run("依頼"), "run 全体の上限（5 ドル）に達しました")
	w.launched(planning, build1, build2)
	if want := []float64{5, 3, 2}; !slices.Equal(w.budgets, want) {
		t.Errorf("渡した上限 = %v, want %v", w.budgets, want)
	}
	if !w.progress().Behaviors["B2"].Passed {
		t.Error("止まる前に合格した B2 が残っていない")
	}
	w.ok(w.run("")) // 続きから動かすと、また上限まで使える
	w.launched(planning, build1, build2, review)
	if strings.Contains(w.out.String(), "費用の上限がありません") {
		t.Error("上限があるのに、ないと知らせた")
	}
}

func TestBudgetIsSharedByParallelReviews(t *testing.T) {
	w := newWorld(t, map[string]string{".flowsmith/config.yaml": "budgetUsd: 6\n"})
	w.act = func(w *world, name string, n int, dir string) agent.Result {
		if name == build2 {
			w.write(dir, "ui/a", "x\n") // 見た目のレビューも動くようになる
		}
		return good(w, name, n, dir)
	}
	w.ok(w.run("依頼"))
	if want := []float64{6, 6, 6, 3, 3}; !slices.Equal(w.budgets, want) {
		t.Errorf("渡した上限 = %v, want %v", w.budgets, want)
	}
}

func TestNoBudgetNotice(t *testing.T) {
	w := newWorld(t, map[string]string{
		".flowsmith/workers/builder/worker.md": strings.Replace(worker("IMPLEMENT"), "workerRole", "budgetUsd: 3\nworkerRole", 1),
	})
	w.act = good
	w.ok(w.run("依頼"))
	if !strings.Contains(w.out.String(), "費用の上限がありません（役: planner、reviewer）") {
		t.Errorf("上限のない役を知らせていない: %s", w.out.String())
	}
}

func TestPrecheckRunsSetup(t *testing.T) {
	w := newWorld(t, map[string]string{
		".flowsmith/flows/f.md": strings.Replace(flow, "forEach: behavior\n", "forEach: behavior\nsetup:\n- `touch ready`\n- `test -f lib`\n", 1),
	})
	ready := strings.Replace(planJSON, "test -f two", "test -f ready", 1) // 準備が済めば、何も作らなくても合格する
	w.act = func(w *world, _ string, _ int, dir string) agent.Result {
		w.write(dir, ".flowsmith/plans/p.md", planWith(ready))
		return agent.Result{}
	}
	w.stopped(w.run("依頼"), "承認を待っています")
	w.launched(planning)
	if asked := w.asked[len(w.asked)-1]; !strings.Contains(asked, "- B2: ふたつめ") || !strings.Contains(asked, "$ test -f lib（準備のコマンド。") {
		t.Errorf("質問 = %q", asked)
	}
}
