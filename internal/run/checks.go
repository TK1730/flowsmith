package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/TK1730/flowsmith/internal/proc"
	"github.com/TK1730/flowsmith/internal/spec"
)

// commandTimeout は、setup と完了条件のコマンド 1 つの時間の上限。
// 終わらないテストで、いつまでも止まったままになるのを防ぐ。
const commandTimeout = time.Hour

// evidenceLimit は、差し戻すときに指示文へ入れる出力の長さ。全体は記録に残る。
const evidenceLimit = 4000

// todo は、これから確かめる完了条件 1 つ。
type todo struct {
	spec.Check
	owner    string // どの振る舞いの完了条件か。計画全体のものなら空
	blame    string // 落ちたときに、どの振る舞いの指摘にするか
	mustFail bool   // わざと壊した版も確かめるか
}

// behaviorChecks は、振る舞い 1 つが終わったときに確かめるもの。
// unit が受け持った振る舞い。それまでに合格した振る舞いも、e2e を除いて確かめ直す。
func (e *engine) behaviorChecks(unit string) []todo {
	var list []todo
	for _, b := range e.plan.Behaviors {
		state, _ := e.progress.Behaviors.get(b.ID)
		own := b.ID == unit
		for _, c := range b.Checks {
			if own || (state.Passed && c.Kind != spec.KindE2E) {
				list = append(list, todo{Check: c, owner: b.ID, blame: behaviorOf(unit), mustFail: own})
			}
		}
	}
	return list
}

// planChecks は、verify: plan で確かめるもの。計画の完了条件すべて。
func (e *engine) planChecks() []todo {
	var list []todo
	for _, b := range e.plan.Behaviors {
		for _, c := range b.Checks {
			list = append(list, todo{Check: c, owner: b.ID, blame: b.ID, mustFail: true})
		}
	}
	for _, c := range e.plan.Checks {
		list = append(list, todo{Check: c, mustFail: true})
	}
	return list
}

// runChecks は、完了条件を順に全部動かし、落ちたものを返す。出力は dir に残す。
func (e *engine) runChecks(ctx context.Context, dir string, list []todo) ([]issue, error) {
	var issues []issue
	c := newChecker(e)
	defer c.save(dir)

	for _, t := range list {
		what := "計画の完了条件"
		if t.owner != "" {
			what = "振る舞い " + t.owner + " の完了条件"
		}
		add := func(command, reason string, result proc.Result) {
			issues = append(issues, issue{Behavior: t.blame, Text: fmt.Sprintf(
				"%s を満たしていない: %s\n\n$ %s\n%s", what, reason, command, evidence(result.Output))})
		}
		result, refused, err := c.settle(ctx, t.Run)
		switch {
		case err != nil:
			return nil, err
		case refused != "":
			add(t.Run, "結果が不安定（同じコードで落ちたり通ったりする）。人の答え: "+refused, result)
		case !result.OK():
			add(t.Run, "コマンドが失敗した（"+exitText(result)+"）", result)
		case t.Kind == spec.KindProof:
			if reason := badProof(result.Output); reason != "" {
				add(t.Run, reason, result)
			}
		}
		if !t.mustFail || t.MustFail == "" {
			continue
		}
		result, err = c.run(ctx, t.MustFail)
		if err != nil {
			return nil, err
		}
		if result.OK() || result.TimedOut {
			add(t.MustFail, "わざと壊した版が落ちなかった（"+exitText(result)+"）。この検査は何も確かめていないかもしれない", result)
		}
		e.record.MustFails[t.MustFail] = evidence(result.Output)
	}
	return issues, nil
}

// checker は、完了条件のコマンドを動かし、出力をためる。同じコマンドは 1 回だけ動かす。
type checker struct {
	e       *engine
	log     strings.Builder
	results map[string]proc.Result
	refused map[string]string // 不安定なので人が差し戻したコマンドと、その言葉
}

func newChecker(e *engine) *checker {
	return &checker{e: e, results: map[string]proc.Result{}, refused: map[string]string{}}
}

func (c *checker) save(dir string) {
	_ = os.WriteFile(filepath.Join(dir, "checks.txt"), []byte(c.log.String()), 0o600)
}

func (c *checker) run(ctx context.Context, command string) (proc.Result, error) {
	if result, ok := c.results[command]; ok {
		return result, nil
	}
	c.e.say("  確かめる: %s", command)
	return c.again(ctx, command)
}

func (c *checker) again(ctx context.Context, command string) (proc.Result, error) {
	result, err := proc.Shell(ctx, c.e.work.Dir, command, commandTimeout)
	if err != nil {
		return result, fmt.Errorf("コマンドを動かせません（%s）: %w", command, err)
	}
	c.results[command] = result
	fmt.Fprintf(&c.log, "$ %s\n%s\n[%s]\n\n", command, result.Output, exitText(result))
	return result, nil
}

// retry は、落ちたコマンドを同じコードで 1 回だけ動かし直す。
// 結果が変わったら不安定と記録し、unstable を true にして、落ちたときの結果を first に返す。
func (c *checker) retry(ctx context.Context, command string) (first proc.Result, unstable bool, err error) {
	_, known := c.results[command]
	if first, err = c.run(ctx, command); err != nil || known || first.OK() || first.TimedOut {
		return first, false, err
	}
	c.e.say("  落ちたので、同じコードでもう一度確かめる: %s", command)
	second, err := c.again(ctx, command)
	if err != nil || !second.OK() {
		return second, false, err
	}
	if r := c.e.record; r != nil && !slices.Contains(r.Unstable, command) {
		r.Unstable = append(r.Unstable, command)
	}
	return first, true, nil
}

// settle は、コマンドの結果を決める。不安定なら、合格にも不合格にも決めずに人に聞く。
// 人が差し戻したら、その言葉を refused に返す。
func (c *checker) settle(ctx context.Context, command string) (result proc.Result, refused string, err error) {
	if words, ok := c.refused[command]; ok {
		return c.results[command], words, nil
	}
	first, unstable, err := c.retry(ctx, command)
	if err != nil || !unstable {
		return first, "", err
	}
	if c.e.trusted[command] {
		c.e.say("  不安定だが、人が認めたものなので合格にする: %s", command)
		return c.results[command], "", nil
	}
	words, err := c.e.approver.Approve(ctx, fmt.Sprintf("検査の結果が不安定です。同じコードで、1 回目は落ち、2 回目は通りました。\n\n$ %s\n%s\n\n"+
		"合格として進めますか。進めると、この実行の間は、この検査が動かし直しで通れば合格にします", command, evidence(first.Output)))
	if errors.Is(err, ErrNoAnswer) {
		return first, "", c.e.stop("検査の結果が不安定です（同じコードで落ちたり通ったりする）: %s", command)
	}
	if err != nil {
		return first, "", err
	}
	if words != "" {
		c.results[command], c.refused[command] = first, words
		return first, words, nil
	}
	c.e.trusted[command] = true
	return c.results[command], "", nil
}

func exitText(result proc.Result) string {
	if result.TimedOut {
		return fmt.Sprintf("%v で終わらないので止めた", commandTimeout)
	}
	return fmt.Sprintf("終了コード %d", result.ExitCode)
}

func evidence(output string) string {
	runes := []rune(strings.ToValidUTF8(strings.TrimSpace(output), "?"))
	if len(runes) > evidenceLimit {
		return "（長いので終わりの部分だけ）\n" + string(runes[len(runes)-evidenceLimit:])
	}
	return string(runes)
}

var (
	axiomList   = regexp.MustCompile(`depends on axioms:\s*\[([^\]]*)\]`)
	noAxioms    = regexp.MustCompile(`does not depend on any axioms`)
	axiomIntro  = regexp.MustCompile(`depends on axioms:`)
	knownAxioms = []string{"propext", "Classical.choice", "Quot.sound"}
)

// badProof は、Lean の #print axioms の出力を読み、証明として認められない理由を返す。
// Lean は、証明の抜け（sorry）や勝手に足した前提があっても、終了コード 0 で終わる。
func badProof(output string) string {
	lists := axiomList.FindAllStringSubmatch(output, -1)
	if len(lists) != len(axiomIntro.FindAllString(output, -1)) {
		return "#print axioms の出力を読み取れない"
	}
	if len(lists) == 0 && !noAxioms.MatchString(output) {
		return "#print axioms の出力がない。証明した定理ごとに出力する"
	}
	for _, m := range lists {
		for axiom := range strings.SplitSeq(m[1], ",") {
			if axiom = strings.TrimSpace(axiom); axiom != "" && !slices.Contains(knownAxioms, axiom) {
				return "証明が、認めていない前提に頼っている: " + axiom
			}
		}
	}
	return ""
}

// lockedChanges は、固定したテストの行を消すか書き換えていれば、その指摘を返す。
func (e *engine) lockedChanges(ctx context.Context, unit string) ([]issue, error) {
	if len(e.config.TestFiles) == 0 {
		return nil, nil
	}
	tree, err := e.work.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	lines, err := e.work.RemovedLines(ctx, e.progress.Base, e.progress.Accepted, tree, func(file string) bool {
		return spec.MatchAny(e.config.TestFiles, file) && !e.plan.AllowsTestChange(file)
	})
	if err != nil {
		return nil, err
	}

	var list strings.Builder
	count := 0
	for _, line := range lines {
		why := "もとからある行"
		if line.Added {
			// 全体の指摘を直す回だけは、この実行で足した行を直してよい。
			if line.Owner == unit || unit == spec.AllBehaviors {
				continue
			}
			why = "ほかの作業で足した行"
			if line.Owner != "" {
				why = "振る舞い " + line.Owner + " のために足した行"
			}
		}
		if count++; count <= 30 {
			fmt.Fprintf(&list, "\n- %s:%d（%s）: %s", line.File, line.Line, why, line.Text)
		}
	}
	if count == 0 {
		return nil, nil
	}
	if count > 30 {
		fmt.Fprintf(&list, "\n- ほか %d 行", count-30)
	}
	return []issue{{Behavior: behaviorOf(unit), Text: "固定したテストの行を、消したか書き換えた。" +
		"もとに戻し、テストではなく実装を直す。テストは、行を足すだけなら変えてよい。\n" + list.String()}}, nil
}

// behaviorOf は、作業の単位が振る舞い 1 つならその id を、そうでなければ空を返す。
func behaviorOf(unit string) string {
	if unit == spec.AllBehaviors {
		return ""
	}
	return unit
}
