package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/TK1730/flowsmith/internal/agent"
	"github.com/TK1730/flowsmith/internal/git"
	"github.com/TK1730/flowsmith/internal/proc"
	"github.com/TK1730/flowsmith/internal/spec"
)

type engine struct {
	root         string
	config       spec.Config
	flow         spec.Flow
	workers      map[string]spec.Worker
	skills       spec.Skills
	planFile     string // 作業ツリーのルートからのパス
	progressFile string
	agent        agent.Runner
	approver     Approver
	out          io.Writer
	outMu        sync.Mutex

	work     git.Repo
	plan     spec.Plan // 承認された計画。まだなら空
	progress progress
	saved    []byte // 最後にコミットした進み具合
	record   *record
	retries  map[string]int  // 段階か振る舞いごとの、続けて不合格になった回数
	trusted  map[string]bool // 不安定でも、動かし直しで通れば合格にすると人が決めたコマンド
}

// failure は、段階の不合格。
type failure struct {
	unit   string // どの振る舞いを受け持っていたときか
	issues []issue
	again  bool // 結果を受け取れなかったので、onFail に戻さず同じ段階をやり直す
	human  bool // 人が差し戻した
}

func (e *engine) say(format string, args ...any) {
	e.outMu.Lock()
	defer e.outMu.Unlock()
	_, _ = fmt.Fprintf(e.out, format+"\n", args...)
}

func (e *engine) stop(format string, args ...any) error {
	return &Stopped{Reason: fmt.Sprintf(format, args...), Dir: e.work.Dir}
}

func (e *engine) planPath() string { return filepath.Join(e.work.Dir, filepath.FromSlash(e.planFile)) }

func (e *engine) readPlan() ([]byte, error) {
	return os.ReadFile(e.planPath())
}

func (e *engine) run(ctx context.Context) error {
	e.say("作業ツリー: %s（ブランチ %s）", e.work.Dir, e.progress.Branch)
	e.say("実行の記録: %s", e.record.dir)
	if len(e.config.TestFiles) == 0 {
		e.say("注意: 設定ファイルに testFiles がないので、もとからあるテストは固定しません")
	}
	e.warnUnlockedModels()
	e.warnNoBudget()

	// 前に止まったときに、守る場所の変更がまだ認められていなければ、エージェントを動かす前に聞く。
	found, err := e.touched(ctx, "")
	if err == nil {
		e.record.Resume.Issues = append(e.record.Resume.Issues, found...)
		err = e.loop(ctx)
	}
	if ctx.Err() != nil {
		err = e.stop("中断しました")
	}
	// 中断されたときも、どこまで進んだかは必ず残す。
	if saveErr := e.save(context.WithoutCancel(ctx)); saveErr != nil {
		err = errors.Join(err, saveErr)
	}
	e.say("費用の合計: %.2f ドル", e.record.CostUSD)
	return err
}

func (e *engine) warnNoBudget() {
	if e.config.BudgetUSD > 0 {
		return
	}
	free := slices.Sorted(maps.Keys(e.workers))
	free = slices.DeleteFunc(free, func(name string) bool { return e.workers[name].BudgetUSD > 0 })
	if len(free) > 0 {
		e.say("注意: 費用の上限がありません（役: %s）。設定ファイルの budgetUsd に、1 回の run 全体の上限を書けます", strings.Join(free, "、"))
	}
}

// budgeted は、役の上限を、run 全体の残りの金額までに抑えて返す。残りがなければ止める。
// 同時に動かす役どうしでは、残りを等分する。
func (e *engine) budgeted(s session) (spec.Worker, error) {
	worker := s.worker
	total := e.config.BudgetUSD
	if total <= 0 {
		return worker, nil
	}
	left := total - e.record.spent()
	if left <= 0 {
		return worker, e.stop("費用が、run 全体の上限（%g ドル）に達しました。続きから動かすと、また %g ドルまで使います", total, total)
	}
	left /= float64(max(1, s.together))
	if worker.BudgetUSD <= 0 || worker.BudgetUSD > left {
		worker.BudgetUSD = left
	}
	return worker, nil
}

func (e *engine) warnUnlockedModels() {
	if len(e.config.TestFiles) == 0 {
		return
	}
	for kind, file := range map[string]string{spec.KindModel: ".tla", spec.KindProof: ".lean"} {
		locked := slices.ContainsFunc(e.config.TestFiles, func(pattern string) bool { return strings.Contains(pattern, file) })
		if e.plan.Uses(kind) && !locked {
			e.say("注意: 計画に %s がありますが、testFiles に %s のファイルがないので、固定しません", kind, file)
		}
	}
}

// loop は、段階を順に進め、不合格なら差し戻す。
func (e *engine) loop(ctx context.Context) error {
	for e.record.Resume.Stage != "" {
		stage := e.flow.Stage(e.record.Resume.Stage)
		fail, err := e.runStage(ctx, stage)
		if err != nil {
			return err
		}
		if fail == nil {
			e.passStage(stage)
			if err := e.save(ctx); err != nil {
				return err
			}
			continue
		}

		target := e.sendBack(stage, fail)
		if err := e.save(ctx); err != nil {
			return err
		}
		for _, issue := range fail.issues {
			e.say("  不合格: %s", firstLine(issue.Text))
		}
		if !fail.human {
			key := stage.Name + "/" + fail.unit
			if e.retries[key]++; e.retries[key] > stage.MaxAttempts {
				return e.stop("「%s」のやり直しが、上限の %d 回を超えました", stage.Name, stage.MaxAttempts)
			}
		}
		e.say("「%s」からやり直します", target.Name)
	}
	e.say("すべての段階が合格しました（ブランチ %s）", e.progress.Branch)
	return nil
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}

func (e *engine) passStage(stage *spec.Stage) {
	e.say("合格: %s", stage.Name)
	e.progress.Stages.set(stage.Name, passed)
	delete(e.retries, stage.Name+"/")
	next := ""
	if after := e.flow.After(stage); after != nil {
		next = after.Name
	}
	// 戻り先より後の段階には、まだ直っていない振る舞いの指摘だけを渡す。
	issues := slices.DeleteFunc(e.record.Resume.Issues, func(i issue) bool {
		state, ok := e.progress.Behaviors.get(i.Behavior)
		return !ok || state.Passed
	})
	e.record.Resume = resume{Stage: next, Issues: issues}
}

// sendBack は、戻る先を決め、そこから先の状態を戻す。
func (e *engine) sendBack(stage *spec.Stage, fail *failure) *spec.Stage {
	target := stage
	if stage.OnFail != nil && !fail.again {
		target = e.flow.Stage(stage.OnFail.Name)
	}
	if target != stage {
		e.progress.Attempt++
		var between []string
		for s := target; s != nil; s = e.flow.After(s) {
			if s == stage {
				for _, name := range between {
					e.progress.Stages.set(name, pending)
				}
				break
			}
			between = append(between, s.Name)
		}
	}
	e.progress.Stages.set(stage.Name, failed)
	issues := fail.issues
	if target == stage {
		// 同じ段階のやり直しでは、ほかの振る舞いの、まだ直っていない指摘も残す。
		for _, old := range e.record.Resume.Issues {
			if fail.again || old.Behavior != behaviorOf(fail.unit) {
				issues = append(issues, old)
			}
		}
	}
	for _, issue := range fail.issues {
		if fail.again {
			break // やり直す結果なので、振る舞いの合否はまだ変えない
		}
		e.progress.update(issue.Behavior, func(s *behaviorState) { s.Passed = false })
	}
	e.record.Resume = resume{Stage: target.Name, Issues: issues}
	return target
}

// runStage は、段階 1 つを動かす。合格なら nil を返す。
func (e *engine) runStage(ctx context.Context, stage *spec.Stage) (*failure, error) {
	status, _ := e.progress.Stages.get(stage.Name)
	if status != waiting {
		e.say("\n段階: %s", stage.Name)
		e.progress.Stages.set(stage.Name, running)
		if a := e.progress.Approval; a != nil && a.Stage == stage.Name {
			// 計画を承認する段階をやり直すので、計画を書き直せるようにする。
			e.progress.Approval = nil
			e.plan = spec.Plan{}
		}
		if e.progress.Approval == nil && slices.ContainsFunc(stage.Agents, needsPlan) {
			return nil, e.stop("「%s」には承認された計画が要ります。前の段階に approval を書くか、status が approved の計画（%s）をコミットしてから始めてください", stage.Name, e.planFile)
		}
		if a := e.progress.Approval; a != nil && !a.Checked && slices.ContainsFunc(stage.Agents, needsPlan) {
			comment, err := e.precheck(ctx, stage.Name, e.plan)
			switch {
			case errors.Is(err, ErrNoAnswer):
				return nil, e.stop("実装の前に完了条件を動かした結果を、人が見る必要があります。答えられる所で、もう一度動かしてください")
			case err != nil:
				return nil, err
			case comment != "":
				return nil, e.stop("始めないことになりました: %s", comment)
			}
			a.Checked = true
		}
		if fail, err := e.runAgents(ctx, stage); fail != nil || err != nil {
			return fail, err
		}
	}
	if stage.Approval == "" {
		return nil, nil //nolint:nilnil // 不合格もエラーもない、が合格を表す
	}
	return e.approve(ctx, stage)
}

func (e *engine) runAgents(ctx context.Context, stage *spec.Stage) (*failure, error) {
	isReview := func(a *spec.Agent) bool { return e.workers[a.Worker.Name].Role == spec.RoleReview }
	changed, err := e.changedFiles(ctx)
	if err != nil {
		return nil, err
	}
	var agents []*spec.Agent
	for _, a := range stage.Agents {
		if len(a.WhenChanged) > 0 && !slices.ContainsFunc(changed, func(file string) bool {
			return slices.ContainsFunc(a.WhenChanged, func(p spec.Ref) bool { return spec.MatchAny([]string{p.Name}, file) })
		}) {
			e.say("  %s: 当たる変更がないので動かしません", a.Name)
			continue
		}
		agents = append(agents, a)
	}

	// レビュー役どうしは書き換えないので同時に動かす。
	// 書き換える役は、変更が混ざらないように 1 つずつ動かす。
	for len(agents) > 0 {
		var fail *failure
		if n := slices.IndexFunc(agents, func(a *spec.Agent) bool { return !isReview(a) }); n != 0 {
			if n < 0 {
				n = len(agents)
			}
			fail, err = e.runReviews(ctx, stage, agents[:n])
			agents = agents[n:]
		} else {
			fail, err = e.runWork(ctx, stage, agents[0])
			agents = agents[1:]
		}
		if fail != nil || err != nil {
			return fail, err
		}
	}
	if slices.ContainsFunc(stage.Agents, func(a *spec.Agent) bool { return a.Verify }) {
		return e.verifyPlan(ctx, stage)
	}
	return nil, nil //nolint:nilnil // 不合格もエラーもない、が合格を表す
}

func (e *engine) changedFiles(ctx context.Context) ([]string, error) {
	tree, err := e.work.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return e.work.Changed(ctx, e.progress.Base, tree, e.progressFile)
}

// verifyPlan は、計画の完了条件をすべて確かめる。
func (e *engine) verifyPlan(ctx context.Context, stage *spec.Stage) (*failure, error) {
	dir, err := e.record.stageDir(stage.Name, "verify")
	if err != nil {
		return nil, err
	}
	if err := e.watch(ctx); err != nil {
		return nil, err
	}
	issues, err := e.runChecks(ctx, dir, e.planChecks())
	if err != nil {
		return nil, err
	}
	if err := e.guard(ctx); err != nil {
		return nil, err
	}
	touched, err := e.touched(ctx, "")
	if err != nil {
		return nil, err
	}
	issues = append(issues, touched...)
	now := time.Now().UTC().Truncate(time.Second)
	for _, b := range e.plan.Behaviors {
		ok := !slices.ContainsFunc(issues, func(i issue) bool { return i.Behavior == b.ID })
		e.progress.update(b.ID, func(s *behaviorState) { s.Passed, s.CheckedAt = ok, &now })
	}
	if len(issues) > 0 {
		return &failure{issues: issues}, nil
	}
	return nil, nil //nolint:nilnil // 不合格もエラーもない、が合格を表す
}

// runWork は、レビュー役以外のエージェントを動かす。
func (e *engine) runWork(ctx context.Context, stage *spec.Stage, a *spec.Agent) (*failure, error) {
	issues := e.record.Resume.Issues
	if a.ForEach == nil {
		return e.runSession(ctx, stage, a, "", issues)
	}
	about := func(id string) []issue {
		return slices.DeleteFunc(slices.Clone(issues), func(i issue) bool { return i.Behavior != id })
	}
	for _, b := range e.plan.Behaviors {
		if state, _ := e.progress.Behaviors.get(b.ID); state.Passed {
			continue
		}
		if fail, err := e.runSession(ctx, stage, a, b.ID, about(b.ID)); fail != nil || err != nil {
			return fail, err
		}
		delete(e.retries, stage.Name+"/"+b.ID)
		e.dropIssues(b.ID)
		if err := e.save(ctx); err != nil {
			return nil, err
		}
	}
	if general := about(""); len(general) > 0 {
		fail, err := e.runSession(ctx, stage, a, spec.AllBehaviors, general)
		if fail == nil && err == nil {
			delete(e.retries, stage.Name+"/"+spec.AllBehaviors)
			e.dropIssues("")
		}
		return fail, err
	}
	return nil, nil //nolint:nilnil // 不合格もエラーもない、が合格を表す
}

// dropIssues は、直った振る舞いの指摘を、次に渡すものから外す。
func (e *engine) dropIssues(behavior string) {
	e.record.Resume.Issues = slices.DeleteFunc(slices.Clone(e.record.Resume.Issues), func(i issue) bool { return i.Behavior == behavior })
}

// runSession は、エージェントを 1 回動かし、合格ならコミットする。
func (e *engine) runSession(ctx context.Context, stage *spec.Stage, a *spec.Agent, unit string, issues []issue) (*failure, error) {
	s := session{stage: stage, agent: a, worker: e.workers[a.Worker.Name], unit: unit, issues: issues}
	var err error
	if s.dir, err = e.sessionDir(s, ""); err != nil {
		return nil, err
	}
	if found, err := e.setup(ctx, s); found != nil || err != nil {
		return e.fail(s, 0, found), err
	}
	diff, err := e.diff(ctx, s)
	if err != nil {
		return nil, err
	}
	if err := e.watch(ctx); err != nil {
		return nil, err
	}
	e.progress.update(unit, func(b *behaviorState) { b.Attempts++ })
	result, err := e.launch(ctx, s, diff)
	if err != nil {
		return nil, err
	}
	if err := e.guard(ctx); err != nil {
		return nil, err
	}

	var found []issue
	if result.Limit != "" {
		found = append(found, issue{Behavior: behaviorOf(unit), Text: result.Limit + "ので、途中で終わった。作業ツリーに途中の変更が残っている"})
	}
	found = append(found, e.unreadSkills(s, result)...)
	locked, err := e.lockedChanges(ctx, unit)
	if err != nil {
		return nil, err
	}
	found = append(found, locked...)
	done := launch{Stage: stage.Name, Agent: a.Name, Behavior: unit, Dir: s.dir, CostUSD: result.CostUSD, Denied: result.Denied}
	if len(found) == 0 && unit != "" {
		if found, err = e.runChecks(ctx, s.dir, e.behaviorChecks(unit)); err != nil {
			e.record.add(done) // 不安定な検査で止まったときも、かかった費用は記録する
			return nil, err
		}
		if err := e.guard(ctx); err != nil {
			return nil, err
		}
	}
	// 完了条件も AI が書いたテストを動かすので、そのあとで確かめる。
	touched, err := e.touched(ctx, unit)
	if err != nil {
		e.record.add(done)
		return nil, err
	}
	if found = append(found, touched...); len(found) > 0 {
		done.Issues = found
		e.record.add(done)
		return &failure{unit: unit, issues: found}, nil
	}
	if err := e.accept(ctx, s); err != nil {
		return nil, err
	}
	done.Passed = true
	e.record.add(done)
	return nil, nil //nolint:nilnil // 不合格もエラーもない、が合格を表す
}

func (e *engine) fail(s session, cost float64, issues []issue) *failure {
	if len(issues) == 0 {
		return nil
	}
	e.record.add(launch{Stage: s.stage.Name, Agent: s.agent.Name, Behavior: s.unit, Dir: s.dir, CostUSD: cost, Issues: issues})
	return &failure{unit: s.unit, issues: issues}
}

// sessionDir は、記録を置く場所を作る。group が空でなければ、その下に作る。
func (e *engine) sessionDir(s session, group string) (string, error) {
	if group == "" {
		var err error
		if group, err = e.record.stageDir(s.stage.Name, s.unit); err != nil {
			return "", err
		}
	}
	if !s.stage.Split {
		return group, nil
	}
	dir := filepath.Join(group, fileName(s.agent.Name))
	return dir, os.MkdirAll(dir, 0o750)
}

// setup は、エージェントを起動する前のコマンドを動かす。
func (e *engine) setup(ctx context.Context, s session) ([]issue, error) {
	for _, command := range s.agent.Setup {
		e.say("  準備: %s", command.Name)
		result, err := proc.Shell(ctx, e.work.Dir, command.Name, commandTimeout)
		if err != nil {
			return nil, err
		}
		if !result.OK() {
			return []issue{{Behavior: behaviorOf(s.unit), Text: fmt.Sprintf("「%s」の準備のコマンドが失敗した（%s）\n\n$ %s\n%s",
				s.name(), exitText(result), command.Name, evidence(result.Output))}}, nil
		}
	}
	return nil, nil
}

func (e *engine) diff(ctx context.Context, s session) (string, error) {
	if !s.has(spec.InputDiff) {
		return "", nil
	}
	tree, err := e.work.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	return e.work.Diff(ctx, e.progress.Base, tree, e.progressFile)
}

func (e *engine) launch(ctx context.Context, s session, diff string) (agent.Result, error) {
	worker, err := e.budgeted(s)
	if err != nil {
		return agent.Result{}, err
	}
	prompt, err := e.prompt(s, diff)
	if err != nil {
		return agent.Result{}, err
	}
	if err := os.WriteFile(filepath.Join(s.dir, "prompt.md"), []byte(prompt), 0o600); err != nil {
		return agent.Result{}, err
	}
	e.say("  起動: %s（%s）", s.name(), s.agent.Worker.Name)
	started := time.Now()
	result, err := e.agent.Run(ctx, agent.Request{Worker: worker, Prompt: prompt, Dir: e.work.Dir, RecordDir: s.dir})
	if err != nil {
		return result, fmt.Errorf("「%s」を動かせませんでした: %w", s.name(), err)
	}
	e.say("  終了: %s（%v、%.2f ドル）", s.name(), time.Since(started).Round(time.Second), result.CostUSD)
	if len(result.Denied) > 0 {
		e.say("  注意: 許可がなくて断られた操作が %d 件あります（中身は run.json の denied）", len(result.Denied))
	}
	return result, nil
}

// unreadSkills は、必須スキルを開いていなければ、その指摘を返す。
func (e *engine) unreadSkills(s session, result agent.Result) []issue {
	var issues []issue
	for _, skill := range s.agent.RequiredSkills {
		files := e.skills.Files(skill.Name)
		read := slices.ContainsFunc(files, func(file string) bool {
			if slices.Contains(result.Skills, skill.Name) || slices.Contains(result.Skills, path.Base(path.Dir(file))) {
				return true
			}
			return slices.ContainsFunc(result.ReadFiles, func(opened string) bool {
				opened = path.Clean(filepath.ToSlash(opened))
				return opened == file || strings.HasSuffix(opened, "/"+file)
			})
		})
		if !read {
			issues = append(issues, issue{Behavior: behaviorOf(s.unit), Text: "必須スキル " + skill.Name + "（" + files[0] + "）を開いていない"})
		}
	}
	return issues
}

// guard は、エージェントが触ってはいけないものを確かめる。
func (e *engine) guard(ctx context.Context) error {
	if err := e.writeProgress(e.saved); err != nil {
		return err
	}
	branch, err := e.work.Branch(ctx)
	if err != nil {
		return err
	}
	if branch != e.progress.Branch {
		return e.stop("作業のブランチが変わっています: %q（もとは %s）", branch, e.progress.Branch)
	}
	ok, err := e.work.Contains(ctx, e.progress.Accepted)
	if err != nil {
		return err
	}
	if !ok {
		return e.stop("すでに合格したコミットが作り直されています: %s", e.progress.Accepted)
	}
	if e.progress.Approval == nil {
		return nil
	}
	text, err := e.readPlan()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err != nil || spec.Hash(text) != e.progress.Approval.Hash {
		return e.stop("承認した計画の中身が変わっています: %s", e.planPath())
	}
	return nil
}

// accept は、合格した変更をコミットし、テストの固定の基準を今のコミットに進める。
func (e *engine) accept(ctx context.Context, s session) error {
	message := s.stage.Name + ": " + e.progress.Plan
	if b, ok := e.plan.Behavior(s.unit); ok {
		message = b.Behavior
	} else if s.unit == spec.AllBehaviors {
		message = "全体にかかわる指摘を直す"
	}
	if err := e.work.CommitAll(ctx, message, s.unit); err != nil {
		return err
	}
	if s.unit != "" {
		err := e.work.Label(ctx, e.progress.Accepted, s.unit, e.progressFile, e.planFile)
		if errors.Is(err, git.ErrMerge) {
			return e.stop("どの振る舞いのためのコミットかを付けられません: %v", err)
		}
		if err != nil {
			return err
		}
	}
	head, err := e.work.Head(ctx)
	if err != nil {
		return err
	}
	e.progress.Accepted = head

	commits, err := e.work.Commits(ctx, e.progress.Base)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Truncate(time.Second)
	e.progress.update(s.unit, func(b *behaviorState) {
		b.Passed, b.CheckedAt, b.Commits = true, &now, []string{}
		for _, c := range commits {
			if c.Behavior == s.unit {
				b.Commits = append(b.Commits, c.Hash)
			}
		}
	})
	return nil
}

// runReviews は、レビュー役を同時に動かし、指摘を集める。
func (e *engine) runReviews(ctx context.Context, stage *spec.Stage, agents []*spec.Agent) (*failure, error) {
	group, err := e.record.stageDir(stage.Name, "")
	if err != nil {
		return nil, err
	}
	sessions := make([]session, len(agents))
	for i, a := range agents {
		s := session{stage: stage, agent: a, worker: e.workers[a.Worker.Name], together: len(agents)}
		if s.dir, err = e.sessionDir(s, group); err != nil {
			return nil, err
		}
		if found, err := e.setup(ctx, s); found != nil || err != nil {
			return e.fail(s, 0, found), err
		}
		sessions[i] = s
	}

	before, err := e.fingerprint(ctx)
	if err != nil {
		return nil, err
	}
	results := make([]agent.Result, len(sessions))
	errs := make([]error, len(sessions))
	var wait sync.WaitGroup
	for i, s := range sessions {
		wait.Go(func() {
			var diff string
			if diff, errs[i] = e.diff(ctx, s); errs[i] == nil {
				results[i], errs[i] = e.launch(ctx, s, diff)
			}
		})
	}
	wait.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	after, err := e.fingerprint(ctx)
	if err != nil {
		return nil, err
	}
	if before != after {
		return nil, e.stop("レビュー役が作業ツリーを書き換えました（段階「%s」）", stage.Name)
	}

	var fail failure
	unread := false
	for i, s := range sessions {
		issues, ok := e.judge(s, results[i])
		l := launch{Stage: stage.Name, Agent: s.agent.Name, Dir: s.dir, Passed: len(issues) == 0, CostUSD: results[i].CostUSD, Issues: issues}
		if results[i].Findings != nil {
			l.Findings = *results[i].Findings
		}
		e.record.add(l)
		if !ok {
			unread = true
		}
		fail.issues = append(fail.issues, issues...)
	}
	if len(fail.issues) == 0 {
		return nil, nil //nolint:nilnil // 不合格もエラーもない、が合格を表す
	}
	// 1 人でも結果を受け取れなければ、実装に戻さず、レビューをやり直す。
	fail.again = unread
	return &fail, nil
}

// judge は、レビュー役の結果から指摘を取り出す。結果として使えなければ false を返す。
func (e *engine) judge(s session, result agent.Result) ([]issue, bool) {
	var issues []issue
	switch {
	case result.Limit != "":
		issues = append(issues, issue{Text: "レビュー役（" + s.agent.Name + "）が" + result.Limit})
	case result.Findings == nil:
		issues = append(issues, issue{Text: "レビュー役（" + s.agent.Name + "）の指摘を読み取れなかった"})
	}
	if issues = append(issues, e.unreadSkills(s, result)...); len(issues) > 0 {
		return issues, false
	}
	for _, f := range *result.Findings {
		if f.Severity != agent.Important {
			e.say("  %s: %s", f.Severity, f)
			continue
		}
		i := issue{Text: "レビュー（" + s.agent.Name + "）の指摘: " + f.String()}
		if f.Behavior != nil {
			if _, ok := e.plan.Behavior(*f.Behavior); ok {
				i.Behavior = *f.Behavior
			}
		}
		issues = append(issues, i)
	}
	return issues, true
}

// fingerprint は、コミットと作業ツリーの今の中身を表す。
func (e *engine) fingerprint(ctx context.Context) (string, error) {
	head, err := e.work.Head(ctx)
	if err != nil {
		return "", err
	}
	branch, err := e.work.Branch(ctx)
	if err != nil {
		return "", err
	}
	tree, err := e.work.Snapshot(ctx)
	return branch + " " + head + " " + tree, err
}

// approve は、人に承認を聞く。まだ承認された計画がなければ、計画の承認も兼ねる。
func (e *engine) approve(ctx context.Context, stage *spec.Stage) (*failure, error) {
	question := stage.Approval
	var plan spec.Plan
	var text []byte
	if e.progress.Approval == nil {
		var err error
		text, err = e.readPlan()
		switch {
		case errors.Is(err, os.ErrNotExist):
			if e.planNeeded() {
				return &failure{issues: []issue{{Text: "計画のファイルがない: " + e.planFile}}}, nil
			}
		case err != nil:
			return nil, err
		default:
			if plan, err = spec.ParsePlan(text); err != nil {
				return &failure{issues: []issue{{Text: "計画に不備がある（" + e.planFile + "）\n\n" + err.Error()}}}, nil //nolint:nilerr // 計画の不備は、書いた役に差し戻す
			}
			question = planSummary(plan, e.planPath()) + "\n" + question
		}
	}

	comment, err := e.approver.Approve(ctx, question)
	if err == nil && comment == "" && text != nil && e.planNeeded() {
		comment, err = e.precheck(ctx, stage.Name, plan)
	}
	if errors.Is(err, ErrNoAnswer) {
		e.progress.Stages.set(stage.Name, waiting)
		return nil, e.stop("「%s」の承認を待っています", stage.Name)
	}
	if err != nil {
		// 聞いている途中で止められた。次は、エージェントを動かし直さずに聞く。
		e.progress.Stages.set(stage.Name, waiting)
		return nil, err
	}
	if comment != "" {
		return &failure{human: true, issues: []issue{{Text: "人が差し戻した: " + comment}}}, nil
	}
	if text == nil {
		return nil, nil //nolint:nilnil // 不合格もエラーもない、が合格を表す
	}
	return nil, e.approvePlan(ctx, plan, text, stage.Name)
}

func (e *engine) planNeeded() bool {
	return slices.ContainsFunc(e.flow.Stages, func(s *spec.Stage) bool {
		return slices.ContainsFunc(s.Agents, func(a *spec.Agent) bool { return a.ForEach != nil || a.Verify })
	})
}

// approvePlan は、承認された計画の status を書き換えてコミットし、固定する。
func (e *engine) approvePlan(ctx context.Context, plan spec.Plan, text []byte, stage string) error {
	text = spec.ApprovePlan(text)
	if err := os.WriteFile(e.planPath(), text, 0o600); err != nil {
		return err
	}
	if err := e.pin(plan, text, stage); err != nil {
		return err
	}
	e.progress.Approval.Checked = true
	if e.record != nil {
		e.record.Hashes[e.planFile] = e.progress.Approval.Hash
	}
	e.warnUnlockedModels()
	return e.work.CommitFile(ctx, e.planFile, "計画を承認: "+plan.Title)
}

func (e *engine) pin(plan spec.Plan, text []byte, stage string) error {
	e.plan = plan
	e.progress.Approval = &approval{Stage: stage, Hash: spec.Hash(text)}
	return e.progress.syncBehaviors(plan)
}

// save は、進み具合をコミットし、実行の記録を書く。
func (e *engine) save(ctx context.Context) error {
	return errors.Join(e.commitProgress(ctx), e.record.save())
}

func (e *engine) commitProgress(ctx context.Context) error {
	data, err := e.progress.encode()
	if err != nil {
		return err
	}
	if err := e.writeProgress(data); err != nil {
		return err
	}
	e.saved = data
	return e.work.CommitFile(ctx, e.progressFile, "flowsmith: 進み具合を記録（"+e.progress.Plan+"）")
}

func (e *engine) writeProgress(data []byte) error {
	file := filepath.Join(e.work.Dir, filepath.FromSlash(e.progressFile))
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o600)
}
