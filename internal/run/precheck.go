package run

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/TK1730/flowsmith/internal/proc"
	"github.com/TK1730/flowsmith/internal/spec"
)

// suspects は、実装の前に完了条件を動かして見つけた、人に見せたほうがよいもの。
type suspects struct {
	passing []string // 実装の前から合格している振る舞い
	failing []string // 実装の前から落ちているか不安定な、準備のコマンドと計画全体の完了条件
}

func (p suspects) String() string {
	var b strings.Builder
	if len(p.passing) > 0 {
		b.WriteString("\n注意: 次の振る舞いは、実装の前から完了条件に合格しています。何も作らなくても合格になります。\n" +
			"テストがまだないのに、終了コード 0 で終わるコマンドかもしれません。今ある動きを保つための振る舞いなら、問題ありません。\n")
		b.WriteString(strings.Join(p.passing, ""))
	}
	if len(p.failing) > 0 {
		b.WriteString("\n注意: 次のコマンドは、実装の前から落ちているか、不安定です。このまま始めると、実装のせいでなくても差し戻しになります。\n" +
			"依存を入れるなどの準備が、作業ツリーでまだ済んでいないだけのこともあります。\n")
		b.WriteString(strings.Join(p.failing, ""))
	}
	return b.String()
}

// needsPlan は、そのエージェントが承認された計画を使うかを返す。
func needsPlan(a *spec.Agent) bool { return a.ForEach != nil || a.Verify }

// shortEvidence は、質問に出す出力の行数。全体は記録に残る。
const shortEvidence = 5

func checkLine(command, what string, result proc.Result) string {
	lines := strings.Split(evidence(result.Output), "\n")
	if len(lines) > shortEvidence {
		lines = append([]string{"…"}, lines[len(lines)-shortEvidence:]...)
	}
	return fmt.Sprintf("      $ %s（%s）\n        %s\n", command, what, strings.Join(lines, "\n        "))
}

// precheck は、承認された計画の完了条件を実装の前に動かし、気になるものがあれば、このまま始めてよいかを人に聞く。
// 計画のコマンドは AI が書いたものなので、人が計画を承認する前には動かさない。
// 人が始めないと決めたら、その言葉を返す。
func (e *engine) precheck(ctx context.Context, stage string, plan spec.Plan) (comment string, err error) {
	found, err := e.findSuspects(ctx, stage, plan)
	if err != nil {
		return "", err
	}
	text := found.String()
	if text == "" {
		return "", nil
	}
	return e.approver.Approve(ctx, text+"\nこのまま始めますか")
}

// findSuspects は、計画の完了条件を、実装の前のコードで動かす。
// stage が空でなければ、その段階の記録に出力を残す。
func (e *engine) findSuspects(ctx context.Context, stage string, plan spec.Plan) (found suspects, err error) {
	e.say("\n実装の前に、完了条件を今のコードで動かします")
	c := newChecker(e)
	if stage != "" {
		dir, err := e.record.stageDir(stage, "precheck")
		if err != nil {
			return found, err
		}
		defer c.save(dir)
	}
	if found.failing, err = e.prepare(ctx); err != nil {
		return found, err
	}
	for _, b := range plan.Behaviors {
		started, err := e.started(b)
		if err != nil {
			return found, err
		}
		if started {
			continue
		}
		text, err := c.passes(ctx, b)
		if err != nil {
			return found, err
		}
		if text != "" {
			found.passing = append(found.passing, fmt.Sprintf("  - %s: %s\n%s", b.ID, b.Behavior, text))
		}
	}
	for _, check := range plan.Checks {
		result, unstable, err := c.retry(ctx, check.Run)
		switch {
		case err != nil:
			return found, err
		case unstable:
			found.failing = append(found.failing, checkLine(check.Run, "不安定。1 回目は落ち、2 回目は通った", result))
		case !result.OK():
			found.failing = append(found.failing, checkLine(check.Run, exitText(result), result))
		}
	}
	return found, nil
}

// prepare は、計画を使う最初の段階の準備のコマンドを動かし、失敗したものを返す。
// 依存がないせいで落ちた完了条件を、まだ実装がないせいだと取り違えないようにする。
func (e *engine) prepare(ctx context.Context) (failing []string, err error) {
	first := slices.IndexFunc(e.flow.Stages, func(s *spec.Stage) bool { return slices.ContainsFunc(s.Agents, needsPlan) })
	if first < 0 {
		return nil, nil
	}
	var done []string
	for _, a := range e.flow.Stages[first].Agents {
		for _, command := range a.Setup {
			if slices.Contains(done, command.Name) {
				continue
			}
			done = append(done, command.Name)
			e.say("  準備: %s", command.Name)
			result, err := proc.Shell(ctx, e.work.Dir, command.Name, commandTimeout)
			if err != nil {
				return nil, err
			}
			if !result.OK() {
				failing = append(failing, checkLine(command.Name, "準備のコマンド。"+exitText(result), result))
			}
		}
	}
	return failing, nil
}

// passes は、振る舞いの完了条件が全部通れば、その出力を返す。1 つでも落ちれば、残りは動かさずに空を返す。
func (c *checker) passes(ctx context.Context, b spec.Behavior) (string, error) {
	// 遅い e2e は、ほかが全部通ったときだけ動かす。
	isE2E := func(check spec.Check) bool { return check.Kind == spec.KindE2E }
	checks := slices.DeleteFunc(slices.Clone(b.Checks), isE2E)
	checks = append(checks, slices.DeleteFunc(slices.Clone(b.Checks), func(check spec.Check) bool { return !isE2E(check) })...)

	var text strings.Builder
	for _, check := range checks {
		result, err := c.run(ctx, check.Run)
		if err != nil {
			return "", err
		}
		if !result.OK() || check.Kind == spec.KindProof && badProof(result.Output) != "" {
			return "", nil
		}
		text.WriteString(checkLine(check.Run, exitText(result), result))
	}
	return text.String(), nil
}

// started は、その振る舞いの実装がもう始まっているかを返す。
// 計画を承認し直すときは、実装ずみの振る舞いが合格するのは当たり前なので、見せない。
func (e *engine) started(b spec.Behavior) (bool, error) {
	hash, err := behaviorHash(b)
	if err != nil {
		return false, err
	}
	state, ok := e.progress.Behaviors.get(b.ID)
	return ok && state.Hash == hash && (state.Passed || len(state.Commits) > 0), nil
}
