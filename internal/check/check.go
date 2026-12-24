// Package check は、手順書と、それが指す役の定義やスキルを突き合わせて、不備を探す。
package check

import (
	"fmt"
	"slices"
	"strings"

	"github.com/TK1730/flowsmith/internal/spec"
)

// Options は検査の対象。
type Options struct {
	Root       string // リポジトリのルート
	ConfigFile string // 空なら既定の設定ファイル
	Flow       string // 空なら、すべての手順書と役の定義
}

// Result は検査の結果。
type Result struct {
	Problems []spec.Problem
	Flows    int // 検査した手順書の数
	Workers  int // 検査した役の定義の数
}

type checker struct {
	root     string
	config   spec.Config
	skills   spec.Skills
	names    []string // ある役の定義の名前
	workers  map[string]spec.Worker
	problems []spec.Problem
}

// Run は検査する。error を返すのは、検査そのものができなかったときだけ。
func Run(opts Options) (Result, error) {
	config, problems, err := spec.LoadConfig(opts.Root, opts.ConfigFile)
	if err != nil {
		return Result{}, fmt.Errorf("設定ファイルを読めません: %w", err)
	}
	if len(problems) > 0 {
		// 置き場所を読み違えたまま進むと、見当違いの不備が並ぶので、ここで返す。
		return Result{Problems: spec.SortProblems(problems)}, nil
	}

	flows, err := spec.FlowNames(opts.Root, config)
	if err != nil {
		return Result{}, err
	}
	switch {
	case opts.Flow != "" && !slices.Contains(flows, opts.Flow):
		return Result{}, fmt.Errorf("手順書がありません: %s/%s.md（あるもの: %s）", config.Flows, opts.Flow, list(flows))
	case opts.Flow != "":
		flows = []string{opts.Flow}
	case len(flows) == 0:
		return Result{}, fmt.Errorf("手順書が 1 つもありません: %s", config.Flows)
	}

	c := &checker{root: opts.Root, config: config, workers: map[string]spec.Worker{}}
	if c.names, err = spec.WorkerNames(opts.Root, config); err != nil {
		return Result{}, err
	}
	if c.skills, err = spec.LoadSkills(opts.Root); err != nil {
		return Result{}, fmt.Errorf("スキルを読めません: %w", err)
	}

	for _, name := range flows {
		if err := c.checkFlow(name); err != nil {
			return Result{}, err
		}
	}
	if opts.Flow == "" {
		for _, name := range c.names {
			if _, err := c.worker(name); err != nil {
				return Result{}, err
			}
		}
	}
	return Result{Problems: spec.SortProblems(c.problems), Flows: len(flows), Workers: len(c.workers)}, nil
}

func (c *checker) checkFlow(name string) error {
	flow, problems, err := spec.LoadFlow(c.root, c.config, name)
	if err != nil {
		return fmt.Errorf("手順書を読めません: %w", err)
	}
	c.problems = append(c.problems, problems...)

	c.checkOrder(flow)
	for _, stage := range flow.Stages {
		for _, agent := range stage.Agents {
			if err := c.checkAgent(flow.File, agent); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkOrder は、onFail と next の指す先と、next が輪になっていないかを確かめる。
func (c *checker) checkOrder(flow spec.Flow) {
	index := map[string]int{}
	for i, stage := range flow.Stages {
		if _, ok := index[stage.Name]; !ok {
			index[stage.Name] = i
		}
	}

	next := make([]int, len(flow.Stages))
	for i, stage := range flow.Stages {
		next[i] = i + 1
		for key, ref := range map[string]*spec.Ref{"onFail": stage.OnFail, "next": stage.Next} {
			if ref == nil {
				continue
			}
			to, ok := index[ref.Name]
			if !ok {
				c.add(flow.File, ref.Line, "%s の指す段階がありません: %s", key, ref.Name)
				continue
			}
			if key == "next" {
				next[i] = to
			}
		}
	}

	for i, stage := range flow.Stages {
		// 段階の数だけ進んでも自分に戻るなら、輪の中にいる。
		at := next[i]
		for range flow.Stages {
			if at == i || at >= len(next) {
				break
			}
			at = next[at]
		}
		if at == i && stage.Next != nil {
			c.add(flow.File, stage.Next.Line, "next が輪になっていて、流れが終わりません: %s → %s", stage.Name, stage.Next.Name)
		}
	}
}

func (c *checker) checkAgent(file string, agent *spec.Agent) error {
	if agent.Worker != nil {
		if !slices.Contains(c.names, agent.Worker.Name) {
			c.add(file, agent.Worker.Line, "役の定義がありません: %s/%s/worker.md", c.config.Workers, agent.Worker.Name)
		} else {
			worker, err := c.worker(agent.Worker.Name)
			if err != nil {
				return err
			}
			if worker.Role == spec.RoleReview && agent.ForEach != nil {
				c.add(file, agent.ForEach.Line, "レビュー役（%s）には forEach を書けません。レビューは全部の振る舞いが終わったあとに 1 回だけ行います", agent.Worker.Name)
			}
		}
	}

	for _, rule := range agent.Rules {
		if !spec.RuleExists(c.root, rule.Name) {
			c.add(file, rule.Line, "rules のファイルがありません: %s", rule.Name)
		}
	}

	var seen []string
	skills := slices.Clone(agent.RequiredSkills)
	for _, skill := range agent.OptionalSkills {
		skills = append(skills, skill.Ref)
	}
	for _, skill := range skills {
		if slices.Contains(seen, skill.Name) {
			c.add(file, skill.Line, "同じスキルが「%s」に 2 回あります: %s", agent.Name, skill.Name)
			continue
		}
		seen = append(seen, skill.Name)
		c.checkSkill(file, skill)
	}
	return nil
}

func (c *checker) checkSkill(file string, skill spec.Ref) {
	if c.skills.Has(skill.Name) {
		return
	}
	if name, ok := c.skills.NameInDir(skill.Name); ok {
		c.add(file, skill.Line, "スキルはディレクトリ名ではなく、SKILL.md の name で書いてください: %s → %s", skill.Name, name)
		return
	}
	c.add(file, skill.Line, "スキルが .agents/skills と .claude/skills にありません: %s", skill.Name)
}

// worker は役の定義を読む。同じものを 2 回は読まない。
func (c *checker) worker(name string) (spec.Worker, error) {
	if worker, ok := c.workers[name]; ok {
		return worker, nil
	}
	worker, problems, err := spec.LoadWorker(c.root, c.config, name)
	if err != nil {
		return worker, fmt.Errorf("役の定義を読めません: %w", err)
	}
	c.workers[name] = worker
	c.problems = append(c.problems, problems...)
	return worker, nil
}

func (c *checker) add(file string, line int, format string, args ...any) {
	c.problems = append(c.problems, spec.Problem{File: file, Line: line, Message: fmt.Sprintf(format, args...)})
}

func list(names []string) string {
	if len(names) == 0 {
		return "なし"
	}
	return strings.Join(names, "、")
}
