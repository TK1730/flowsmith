package run

import (
	"context"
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
	var log strings.Builder
	results := map[string]proc.Result{} // 同じコマンドは 1 回だけ動かす
	run := func(command string) (proc.Result, error) {
		if result, ok := results[command]; ok {
			return result, nil
		}
		e.say("  確かめる: %s", command)
		result, err := proc.Shell(ctx, e.work.Dir, command, commandTimeout)
		if err != nil {
			return result, fmt.Errorf("コマンドを動かせません（%s）: %w", command, err)
		}
		results[command] = result
		fmt.Fprintf(&log, "$ %s\n%s\n[%s]\n\n", command, result.Output, exitText(result))
		return result, nil
	}
	defer func() { _ = os.WriteFile(filepath.Join(dir, "checks.txt"), []byte(log.String()), 0o600) }()

	for _, t := range list {
		what := "計画の完了条件"
		if t.owner != "" {
			what = "振る舞い " + t.owner + " の完了条件"
		}
		add := func(command, reason string, result proc.Result) {
			issues = append(issues, issue{Behavior: t.blame, Text: fmt.Sprintf(
				"%s を満たしていない: %s\n\n$ %s\n%s", what, reason, command, evidence(result.Output))})
		}
		result, err := run(t.Run)
		switch {
		case err != nil:
			return nil, err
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
		result, err = run(t.MustFail)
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
