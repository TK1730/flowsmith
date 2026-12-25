// Package run は、手順書のとおりにエージェントを段階ごとに動かし、合否を決める。
package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/TK1730/flowsmith/internal/agent"
	"github.com/TK1730/flowsmith/internal/git"
	"github.com/TK1730/flowsmith/internal/spec"
)

const worktreeDir = ".flowsmith/worktrees"

// Options は、動かすもの。手順書と役の定義は、検査で不備がないことを確かめてから渡す。
type Options struct {
	Root       string
	ConfigFile string
	Flow       string
	Plan       string // 計画の id
	Request    string // 依頼の文。続きから動かすときは空
	Agent      agent.Runner
	Approver   Approver
	Out        io.Writer
}

// Approver は、人に承認を聞くもの。
type Approver interface {
	// Approve は、承認なら空の文を、差し戻しなら直してほしいことを返す。
	// 答えられる人がいなければ ErrNoAnswer を返す。
	Approve(ctx context.Context, question string) (comment string, err error)
}

// ErrNoAnswer は、承認を聞いたが答えがなかったことを表す。
var ErrNoAnswer = errors.New("承認の答えがありませんでした")

// Stopped は、差し戻しでは直せないので人に渡すことを表す。
type Stopped struct {
	Reason string
	Dir    string // 作業ツリー
}

func (s *Stopped) Error() string {
	return fmt.Sprintf("止めました: %s\n作業ツリーはそのまま残してあります: %s\n直したあとに同じコマンドを動かすと、続きから進みます（依頼の文は要りません）", s.Reason, s.Dir)
}

// Run は、新しく始めるか、途中で止まったものを続きから動かす。
func Run(ctx context.Context, opts Options) error {
	if !spec.ValidPlanID(opts.Plan) {
		return fmt.Errorf("計画の id には、半角の英数字と - と _ だけを使ってください: %q", opts.Plan)
	}
	config, problems, err := spec.LoadConfig(opts.Root, opts.ConfigFile)
	if err != nil {
		return err
	}
	flow, more, err := spec.LoadFlow(opts.Root, config, opts.Flow)
	if err != nil {
		return err
	}
	if problems = append(problems, more...); len(problems) > 0 {
		return fmt.Errorf("手順書か設定ファイルに不備があります: %v", problems[0])
	}

	e := &engine{
		root: opts.Root, config: config, flow: flow,
		planFile: config.PlanFile(opts.Plan), progressFile: config.ProgressFile(opts.Plan),
		agent: opts.Agent, approver: opts.Approver, out: opts.Out,
		workers: map[string]spec.Worker{}, retries: map[string]int{}, trusted: map[string]bool{},
	}
	if err := e.loadWorkers(); err != nil {
		return err
	}
	if err := e.open(ctx, opts); err != nil {
		return err
	}
	return e.run(ctx)
}

func (e *engine) loadWorkers() error {
	for _, stage := range e.flow.Stages {
		for _, a := range stage.Agents {
			worker, problems, err := spec.LoadWorker(e.root, e.config, a.Worker.Name)
			if err != nil {
				return err
			}
			if len(problems) > 0 {
				return fmt.Errorf("役の定義に不備があります: %v", problems[0])
			}
			e.workers[a.Worker.Name] = worker
		}
	}
	return nil
}

// open は、作業ツリーと進み具合を用意する。ブランチがあれば続きから、なければ新しく始める。
func (e *engine) open(ctx context.Context, opts Options) (err error) {
	repo := git.Repo{Dir: opts.Root}
	branch := "flowsmith/" + opts.Plan
	dir := filepath.Join(opts.Root, filepath.FromSlash(worktreeDir), opts.Plan)
	exists, err := repo.HasBranch(ctx, branch)
	if err != nil {
		return err
	}
	if err := makeIgnoredDir(filepath.Dir(dir)); err != nil {
		return err
	}
	if exists {
		err = e.reopen(ctx, repo, dir, branch, opts)
	} else {
		err = e.create(ctx, repo, dir, branch, opts)
	}
	if err != nil {
		return err
	}
	return e.startRecord(opts)
}

func (e *engine) create(ctx context.Context, repo git.Repo, dir, branch string, opts Options) error {
	if opts.Request == "" && e.usesRequest() {
		return errors.New("この手順書は依頼の文を使います。最後の引数に、依頼を書いてください")
	}
	base, err := repo.Head(ctx)
	if err != nil {
		return fmt.Errorf("始めるコミットがありません。先に 1 回コミットしてください: %w", err)
	}
	dirty, err := repo.Dirty(ctx)
	if err != nil {
		return err
	}
	if dirty {
		e.say("注意: コミットしていない変更は、作業のブランチには入りません")
	}
	if e.work, err = repo.AddWorktree(ctx, dir, branch, base); err != nil {
		return err
	}
	e.progress = progress{
		Plan: opts.Plan, Flow: opts.Flow, Request: opts.Request,
		Base: base, Branch: branch, Accepted: base, Runs: []string{},
	}
	e.progress.syncStages(e.flow)
	if err := e.begin(ctx); err != nil {
		// 進み具合のないブランチが残ると、次に続きからも最初からも動かせない。
		return errors.Join(err, repo.RemoveWorktree(context.WithoutCancel(ctx), dir, branch))
	}
	return nil
}

// begin は、新しく始めるときだけ行う準備。
func (e *engine) begin(ctx context.Context) error {
	if err := e.loadSkills(); err != nil {
		return err
	}
	// 承認の段階がない手順書では、人が先に承認してコミットした計画を使う。
	if !slices.ContainsFunc(e.flow.Stages, func(s *spec.Stage) bool { return s.Approval != "" }) {
		text, ok, err := e.work.Show(ctx, e.progress.Base, e.planFile)
		if err != nil {
			return err
		}
		if ok {
			plan, err := spec.ParsePlan([]byte(text))
			if err != nil {
				return fmt.Errorf("%s: %w", e.planFile, err)
			}
			if plan.Status == spec.PlanApproved {
				if err := e.pin(plan, []byte(text), ""); err != nil {
					return err
				}
			}
		}
	}
	return e.commitProgress(ctx)
}

func (e *engine) reopen(ctx context.Context, repo git.Repo, dir, branch string, opts Options) error {
	if opts.Request != "" {
		return fmt.Errorf("計画 %s はもう始まっています。続きから動かすなら依頼の文を外し、別の依頼なら --plan の名前を変えてください", opts.Plan)
	}
	e.work = git.Repo{Dir: dir}
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, fs.ErrNotExist) {
		if e.work, err = repo.AddWorktree(ctx, dir, branch, ""); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(e.progressFile))) //nolint:gosec // 設定ファイルで決めた場所
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("ブランチ %s はありますが、進み具合（%s）がありません。--plan の名前を変えてください", branch, e.progressFile)
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &e.progress); err != nil {
		return fmt.Errorf("進み具合を読めません（%s）: %w", e.progressFile, err)
	}
	if e.progress.Flow != opts.Flow {
		return fmt.Errorf("計画 %s は、手順書 %s で始めたものです", opts.Plan, e.progress.Flow)
	}
	e.saved = data
	e.progress.syncStages(e.flow)
	if err := e.loadSkills(); err != nil {
		return err
	}
	if e.progress.Approval == nil {
		return nil
	}
	return e.reloadPlan(ctx)
}

// reloadPlan は、承認ずみの計画を読む。止まっている間に人が直していたら、承認し直してもらう。
func (e *engine) reloadPlan(ctx context.Context) error {
	text, err := e.readPlan()
	if err != nil {
		return err
	}
	plan, err := spec.ParsePlan(text)
	if err != nil {
		return fmt.Errorf("%s: %w", e.planFile, err)
	}
	if spec.Hash(text) == e.progress.Approval.Hash {
		e.plan = plan
		return nil
	}
	comment, err := e.approver.Approve(ctx, planSummary(plan, e.planPath())+"\n計画が、承認したあとに変わっています。今の中身を承認しますか")
	if err == nil && comment == "" {
		comment, err = e.precheck(ctx, "", plan)
	}
	if err != nil {
		return err
	}
	if comment != "" {
		return &Stopped{Reason: "変わった計画が承認されませんでした", Dir: e.work.Dir}
	}
	return e.approvePlan(ctx, plan, text, e.progress.Approval.Stage)
}

func (e *engine) usesRequest() bool {
	for _, stage := range e.flow.Stages {
		for _, a := range stage.Agents {
			if slices.ContainsFunc(a.Inputs, func(i spec.Input) bool { return i.Name == spec.InputRequest }) {
				return true
			}
		}
	}
	return false
}

// loadSkills は、作業ツリーにあるスキルを読む。コミットされていないスキルはエージェントに見えない。
func (e *engine) loadSkills() error {
	var err error
	if e.skills, err = spec.LoadSkills(e.work.Dir); err != nil {
		return err
	}
	for _, name := range e.usedSkills() {
		if !e.skills.Has(name) {
			return fmt.Errorf("スキル %s が作業のブランチにありません。コミットしてから動かしてください", name)
		}
	}
	return nil
}

func (e *engine) usedSkills() []string {
	var used []string
	for _, stage := range e.flow.Stages {
		for _, a := range stage.Agents {
			for _, skill := range a.RequiredSkills {
				used = append(used, skill.Name)
			}
			for _, skill := range a.OptionalSkills {
				used = append(used, skill.Name)
			}
		}
	}
	slices.Sort(used)
	return slices.Compact(used)
}

// startRecord は、実行の記録を作り、前の記録から続きの場所と指摘を引き継ぐ。
func (e *engine) startRecord(opts Options) error {
	runs := spec.Resolve(opts.Root, e.config.Runs)
	next := resume{Stage: e.firstUnfinished()}
	mustFails := map[string]string{}
	var watched map[string]string
	if len(e.progress.Runs) > 0 {
		last, err := readRecord(filepath.Join(runs, e.progress.Runs[len(e.progress.Runs)-1]))
		switch {
		case err == nil:
			if last.Resume.Stage == "" || e.flow.Stage(last.Resume.Stage) != nil {
				next = last.Resume
			}
			maps.Copy(mustFails, last.MustFails)
			watched = last.Watched
		case errors.Is(err, fs.ErrNotExist):
			e.say("注意: 前の実行の記録がないので、指摘は引き継がれません")
		default:
			return fmt.Errorf("前の実行の記録を読めません: %w", err)
		}
	}

	name := time.Now().Format("20060102-150405") + "-" + opts.Flow
	for i := 2; ; i++ {
		if _, err := os.Stat(filepath.Join(runs, name)); errors.Is(err, fs.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("%s-%s-%d", time.Now().Format("20060102-150405"), opts.Flow, i)
	}
	var err error
	if e.record, err = newRecord(filepath.Join(runs, name)); err != nil {
		return err
	}
	e.record.Flow, e.record.Plan, e.record.Base = opts.Flow, opts.Plan, e.progress.Base
	e.record.Resume, e.record.MustFails, e.record.Watched = next, mustFails, watched
	e.progress.Runs = append(e.progress.Runs, name)
	return e.recordHashes()
}

func (e *engine) recordHashes() error {
	add := func(root, file string) error {
		data, err := os.ReadFile(spec.Resolve(root, file))
		if err == nil {
			e.record.Hashes[file] = spec.Hash(data)
		}
		return err
	}
	if err := add(e.root, e.flow.File); err != nil {
		return err
	}
	for name := range e.workers {
		if err := add(e.root, path.Join(e.config.Workers, name, "worker.md")); err != nil {
			return err
		}
	}
	for _, name := range e.usedSkills() {
		for _, file := range e.skills.Files(name) {
			if err := add(e.work.Dir, file); err != nil {
				return err
			}
		}
	}
	if e.progress.Approval != nil {
		e.record.Hashes[e.planFile] = e.progress.Approval.Hash
	}
	return nil
}

// firstUnfinished は、まだ合格していない最初の段階を返す。なければ空。
func (e *engine) firstUnfinished() string {
	for stage := e.flow.Stages[0]; stage != nil; stage = e.flow.After(stage) {
		if status, _ := e.progress.Stages.get(stage.Name); status != passed {
			return stage.Name
		}
	}
	return ""
}

func planSummary(plan spec.Plan, file string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n計画: %s\n  %s\n\n期待する振る舞い:\n", plan.Title, file)
	writeCheck := func(indent string, c spec.Check) {
		kind := ""
		if c.Kind != "" {
			kind = "[" + c.Kind + "] "
		}
		why := ""
		if c.Why != "" {
			why = "（" + c.Why + "）"
		}
		fmt.Fprintf(&b, "%s- %s%s%s\n", indent, kind, c.Run, why)
	}
	for _, behavior := range plan.Behaviors {
		fmt.Fprintf(&b, "  %s: %s\n", behavior.ID, behavior.Behavior)
		for _, c := range behavior.Checks {
			writeCheck("      ", c)
		}
	}
	if len(plan.Checks) > 0 {
		b.WriteString("\nほかに通すもの:\n")
		for _, c := range plan.Checks {
			writeCheck("  ", c)
		}
	}
	writeChanges := func(title string, list []spec.FileChange) {
		if len(list) > 0 {
			b.WriteString("\n" + title + ":\n")
		}
		for _, c := range list {
			fmt.Fprintf(&b, "  - %s: %s\n", c.File, c.Why)
		}
	}
	writeChanges("直してよいことにする、もとからあるテスト", plan.TestChanges)
	writeChanges("変えてよいことにする、エージェントの設定など", plan.SettingChanges)
	return b.String()
}

func sortedKeys(m map[string]string) []string { return slices.Sorted(maps.Keys(m)) }
