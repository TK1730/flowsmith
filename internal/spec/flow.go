package spec

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Ref は、手順書に書かれた名前と、その行。
type Ref struct {
	Name string
	Line int
}

// Flow は手順書。
type Flow struct {
	File        string
	Description string // 題名の下の文
	Stages      []*Stage
}

// Stage は、名前の段階を返す。なければ nil。
func (f Flow) Stage(name string) *Stage {
	for _, stage := range f.Stages {
		if stage.Name == name {
			return stage
		}
	}
	return nil
}

// After は、stage の次の段階を返す。最後なら nil。
func (f Flow) After(stage *Stage) *Stage {
	if stage.Next != nil {
		return f.Stage(stage.Next.Name)
	}
	if i := slices.Index(f.Stages, stage) + 1; i < len(f.Stages) {
		return f.Stages[i]
	}
	return nil
}

// Stage は、手順書の 1 つの段階（## の見出し）。
type Stage struct {
	Ref
	Agents      []*Agent
	Split       bool   // ### で分けた段階か
	Approval    string // 人への質問。空なら聞かない
	OnFail      *Ref
	MaxAttempts int // やり直しの上限の回数
	Next        *Ref
}

const defaultMaxAttempts = 3

// Agent は、段階の中で動かすエージェント。
// ### がなければ段階に 1 つ、あれば ### ごとに 1 つになる。
type Agent struct {
	Ref
	Worker         *Ref
	Instructions   string // キー以外の文
	WhenChanged    []Ref
	Setup          []Ref
	Inputs         []Input
	Rules          []Ref
	RequiredSkills []Ref
	OptionalSkills []OptionalSkill
	ForEach        *Ref
	Verify         bool // 計画の完了条件を、段階のあとに確かめるか
}

// Input は、エージェントに渡すもの。Name か Pattern のどちらかが入る。
type Input struct {
	Name    string // request、plan、diff
	Pattern string // ファイルのパスかパターン
}

// OptionalSkill は、読むかどうかをエージェントが決めるスキル。
type OptionalSkill struct {
	Ref
	When string
}

// section は、見出し 1 つと、その下に書かれたキー。
type section struct {
	Ref
	level    int
	settings []*setting
	children []*section
	text     []string // キー以外の行
}

// setting は「キー: 値」の行と、その下に続く「- 」の行。
type setting struct {
	key   string
	line  int
	value string
	items []Ref
}

type keySpec struct {
	stageOnly bool // ## だけに書けるキー
	list      bool // 値を「- 」の行で並べるキー
}

var flowKeys = map[string]keySpec{
	"worker":         {},
	"whenChanged":    {list: true},
	"setup":          {list: true},
	"inputs":         {list: true},
	"rules":          {list: true},
	"requiredSkills": {list: true},
	"optionalSkills": {list: true},
	"forEach":        {},
	"verify":         {},
	"approval":       {stageOnly: true},
	"onFail":         {stageOnly: true},
	"maxAttempts":    {stageOnly: true},
	"next":           {stageOnly: true},
}

// inputs に書ける名前。
const (
	InputRequest = "request"
	InputPlan    = "plan"
	InputDiff    = "diff"
)

var inputNames = []string{InputRequest, InputPlan, InputDiff}

var (
	headingLine    = regexp.MustCompile(`^(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	badHeadingLine = regexp.MustCompile(`^#{2,3}[^#\s]|^#{1,3}　`)
	fenceLine      = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	keyLine        = regexp.MustCompile(`^([ \t]*)([A-Za-z][A-Za-z0-9_-]*)[ \t]*([:：])(.*)$`)
	itemLine       = regexp.MustCompile(`^[ \t]*-(?:[ \t]+(.*))?$`)
	quoted         = regexp.MustCompile("^`([^`]+)`$")
)

// LoadFlow は手順書を読む。
func LoadFlow(root string, config Config, name string) (Flow, []Problem, error) {
	file := Resolve(root, path.Join(config.Flows, name+".md"))
	r := &reporter{file: display(root, file)}
	text, ok, err := readText(file, r)
	if err != nil || !ok {
		return Flow{File: r.file}, r.problems, err
	}
	return parseFlow(text, r), r.problems, nil
}

func parseFlow(text string, r *reporter) Flow {
	stages, description := parseSections(text, r)
	flow := Flow{File: r.file, Description: description}
	for _, s := range stages {
		flow.Stages = append(flow.Stages, buildStage(s, r))
	}
	if len(flow.Stages) == 0 {
		r.add(1, "段階（## の見出し）がありません")
	}
	checkUnique(flow.Stages, r)
	return flow
}

func checkUnique(stages []*Stage, r *reporter) {
	var seen []string
	for _, stage := range stages {
		if slices.Contains(seen, stage.Name) {
			r.add(stage.Line, "同じ名前の段階が 2 つあります: %s", stage.Name)
		}
		seen = append(seen, stage.Name)

		var agents []string
		for _, agent := range stage.Agents {
			if slices.Contains(agents, agent.Name) {
				r.add(agent.Line, "段階「%s」に、同じ名前の ### が 2 つあります: %s", stage.Name, agent.Name)
			}
			agents = append(agents, agent.Name)
		}
	}
}

// flowParser は、手順書を 1 行ずつ読んで見出しとキーに分ける。
type flowParser struct {
	r        *reporter
	stages   []*section
	current  *section // いま読んでいる ## か ###。最初の ## より前は nil
	list     *setting // 「- 」の行を待っているキー
	hasTitle bool
	intro    []string // 最初の ## より前の文
	fence    string   // 閉じていないコードブロックの記号
	comment  bool     // 閉じていない HTML コメントの中
}

// parseSections は、## の一覧と、題名の下の文を返す。コードブロックと HTML コメントの中は読まない。
func parseSections(text string, r *reporter) ([]*section, string) {
	p := &flowParser{r: r}
	for i, line := range strings.Split(text, "\n") {
		p.readLine(i+1, line)
	}
	if !p.hasTitle {
		r.add(1, "題名（# の見出し）がありません")
	}
	return p.stages, joinText(p.intro)
}

func joinText(lines []string) string { return strings.TrimSpace(strings.Join(lines, "\n")) }

// addText は、エージェントに渡す文として 1 行を足す。
func (p *flowParser) addText(line string) {
	if p.current == nil {
		p.intro = append(p.intro, line)
		return
	}
	p.current.text = append(p.current.text, line)
}

func (p *flowParser) readLine(n int, line string) {
	switch p.block(line) {
	case codeBlock:
		p.list = nil
		p.addText(line)
		return
	case commentBlock: // 書いた人のためのメモなので、エージェントには渡さない
		p.list = nil
		return
	case noBlock:
	}
	if m := headingLine.FindStringSubmatch(line); m != nil {
		p.list = nil
		if len(m[1]) > 3 {
			p.addText(line) // #### より深い見出しは、AI への指示の一部
			return
		}
		p.readHeading(n, len(m[1]), m[2])
		return
	}
	if badHeadingLine.MatchString(line) {
		p.r.add(n, "見出しの # のあとには半角の空白を入れてください")
		return
	}
	if p.list != nil {
		if m := itemLine.FindStringSubmatch(line); m != nil {
			p.list.items = append(p.list.items, Ref{Name: strings.TrimSpace(m[1]), Line: n})
			return
		}
		p.list = nil
	}
	p.readKey(n, line)
}

type blockKind int

const (
	noBlock blockKind = iota
	codeBlock
	commentBlock
)

// block は、その行がコードブロックか HTML コメントの中かを返す。
func (p *flowParser) block(line string) blockKind {
	if p.comment {
		p.comment = !strings.Contains(line, "-->")
		return commentBlock
	}
	m := fenceLine.FindStringSubmatch(line)
	if p.fence != "" {
		if m != nil && strings.HasPrefix(m[1], p.fence) && strings.TrimSpace(m[2]) == "" {
			p.fence = ""
		}
		return codeBlock
	}
	if m != nil {
		p.fence = m[1]
		return codeBlock
	}
	if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "<!--"); ok {
		p.comment = !strings.Contains(rest, "-->")
		return commentBlock
	}
	return noBlock
}

func (p *flowParser) readHeading(n, level int, name string) {
	if name == "" {
		p.r.add(n, "見出しに名前がありません")
	}
	s := &section{Name: name, Line: n, level: level}
	switch level {
	case 1:
		if p.hasTitle {
			p.r.add(n, "題名（# の見出し）は 1 つだけにしてください")
		}
		p.hasTitle = true
	case 2:
		p.stages = append(p.stages, s)
		p.current = s
	case 3:
		if len(p.stages) == 0 {
			p.r.add(n, "### は、段階（## の見出し）の中に書いてください")
			return
		}
		parent := p.stages[len(p.stages)-1]
		parent.children = append(parent.children, s)
		p.current = s
	}
}

func (p *flowParser) readKey(n int, line string) {
	m := keyLine.FindStringSubmatch(line)
	if m == nil {
		p.addText(line)
		return
	}
	indent, key, colon, rest := m[1], m[2], m[3], m[4]
	spec, known := flowKeys[key]
	wellFormed := indent == "" && colon == ":" && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
	switch {
	case !known && (!wellFormed || p.current == nil):
		p.addText(line) // ふつうの文（URL など）
		return
	case !known:
		p.r.add(n, "知らないキーです: %s（指示の文なら、行の先頭を「英単語:」以外の形にしてください）", key)
		// 下に続く「- 」の行も、このキーのものとして読み飛ばす。
		p.list = &setting{}
		return
	case !wellFormed:
		p.r.add(n, "%s は、行の先頭から「%s: 値」の形で書いてください（コロンは半角で、あとに半角の空白）", key, key)
		p.list = &setting{}
		return
	case p.current == nil:
		p.r.add(n, "%s は、段階（## の見出し）の中に書いてください", key)
		p.list = &setting{}
		return
	}

	s := &setting{key: key, line: n, value: strings.TrimSpace(rest)}
	p.list = s
	if slices.ContainsFunc(p.current.settings, func(other *setting) bool { return other.key == key }) {
		p.r.add(n, "%s が「%s」に 2 回あります", key, p.current.Name)
		return
	}
	if spec.stageOnly && p.current.level != 2 {
		p.r.add(n, "%s は ### ではなく、## の見出しの下に書いてください", key)
		return
	}
	p.current.settings = append(p.current.settings, s)
}

func buildStage(s *section, r *reporter) *Stage {
	stage := &Stage{Ref: s.Ref, Split: len(s.children) > 0, MaxAttempts: defaultMaxAttempts}
	var agentSettings []*setting
	for _, set := range s.settings {
		if !checkShape(set, r) {
			// 形の崩れは報告ずみ。worker が「ない」という報告を重ねないように残しておく。
			if set.key == "worker" {
				agentSettings = append(agentSettings, set)
			}
			continue
		}
		switch set.key {
		case "approval":
			stage.Approval = set.value
		case "maxAttempts":
			n, err := strconv.Atoi(set.value)
			if err != nil || n < 1 {
				r.add(set.line, "maxAttempts には 1 以上の整数を書いてください: %s", set.value)
				continue
			}
			stage.MaxAttempts = n
		case "onFail":
			stage.OnFail = &Ref{Name: set.value, Line: set.line}
		case "next":
			stage.Next = &Ref{Name: set.value, Line: set.line}
		default:
			agentSettings = append(agentSettings, set)
		}
	}

	if len(s.children) == 0 {
		stage.Agents = []*Agent{buildAgent(s.Ref, joinText(s.text), agentSettings, r)}
		return stage
	}
	for _, set := range agentSettings {
		r.add(set.line, "### がある段階では、%s は各 ### の下に書いてください", set.key)
	}
	for _, child := range s.children {
		var settings []*setting
		for _, set := range child.settings {
			if checkShape(set, r) || set.key == "worker" {
				settings = append(settings, set)
			}
		}
		stage.Agents = append(stage.Agents, buildAgent(child.Ref, joinText(slices.Concat(s.text, []string{""}, child.text)), settings, r))
	}
	return stage
}

// checkShape は、値を 1 つ書くキーか、並べて書くキーかに合っているかを確かめる。
func checkShape(s *setting, r *reporter) bool {
	if !flowKeys[s.key].list {
		switch {
		case len(s.items) > 0:
			r.add(s.items[0].Line, "%s の値は 1 つだけです。「%s: 値」の形で書いてください", s.key, s.key)
			return false
		case s.value == "":
			r.add(s.line, "%s に値がありません", s.key)
			return false
		}
		return true
	}
	switch {
	case s.value != "":
		r.add(s.line, "%s の値は、すぐ下の行から「- 値」の形で並べてください", s.key)
		return false
	case len(s.items) == 0:
		r.add(s.line, "%s に値がありません。すぐ下の行から「- 値」の形で並べてください", s.key)
		return false
	}
	return true
}

func buildAgent(at Ref, text string, settings []*setting, r *reporter) *Agent {
	agent := &Agent{Ref: at, Instructions: text, Inputs: []Input{{Name: InputPlan}, {Name: InputDiff}}}
	hasWorker := false
	for _, s := range settings {
		switch s.key {
		case "worker":
			hasWorker = true
			if s.value != "" && len(s.items) == 0 {
				agent.Worker = &Ref{Name: s.value, Line: s.line}
			}
		case "forEach":
			if s.value != "behavior" {
				r.add(s.line, "forEach に書けるのは behavior だけです: %s", s.value)
				continue
			}
			agent.ForEach = &Ref{Name: s.value, Line: s.line}
		case "verify":
			if s.value != "plan" {
				r.add(s.line, "verify に書けるのは plan だけです: %s", s.value)
				continue
			}
			agent.Verify = true
		case "whenChanged":
			agent.WhenChanged = quotedItems(s, r)
			for _, item := range agent.WhenChanged {
				checkPattern(s.key, item, r)
			}
		case "setup":
			agent.Setup = quotedItems(s, r)
		case "rules":
			agent.Rules = quotedItems(s, r)
		case "inputs":
			agent.Inputs = inputs(s, r)
		case "requiredSkills":
			for _, item := range s.items {
				if item.Name == "" {
					r.add(item.Line, "requiredSkills に空の行があります")
					continue
				}
				agent.RequiredSkills = append(agent.RequiredSkills, item)
			}
		case "optionalSkills":
			agent.OptionalSkills = optionalSkills(s, r)
		}
	}
	if !hasWorker {
		r.add(at.Line, "「%s」に worker がありません", at.Name)
	}
	return agent
}

// quotedItems は、` で囲んだパスやコマンドの中身を返す。
func quotedItems(s *setting, r *reporter) []Ref {
	var refs []Ref
	for _, item := range s.items {
		m := quoted.FindStringSubmatch(item.Name)
		if m == nil || strings.TrimSpace(m[1]) == "" {
			r.add(item.Line, "%s の値は ` で囲んでください: %s", s.key, item.Name)
			continue
		}
		refs = append(refs, Ref{Name: strings.TrimSpace(m[1]), Line: item.Line})
	}
	return refs
}

func checkPattern(key string, item Ref, r *reporter) {
	if !validPattern(item.Name) {
		r.add(item.Line, "%s のパターンが読めません: %s", key, item.Name)
	}
}

func inputs(s *setting, r *reporter) []Input {
	var list []Input
	for _, item := range s.items {
		if slices.Contains(inputNames, item.Name) {
			list = append(list, Input{Name: item.Name})
			continue
		}
		m := quoted.FindStringSubmatch(item.Name)
		if m == nil {
			r.add(item.Line, "inputs に書けるのは %s か、` で囲んだパスです: %s", strings.Join(inputNames, "、"), item.Name)
			continue
		}
		checkPattern(s.key, Ref{Name: m[1], Line: item.Line}, r)
		list = append(list, Input{Pattern: m[1]})
	}
	return list
}

func optionalSkills(s *setting, r *reporter) []OptionalSkill {
	var list []OptionalSkill
	for _, item := range s.items {
		name, when, _ := strings.Cut(item.Name, ": ")
		name, when = strings.TrimSpace(name), strings.TrimSpace(when)
		if name == "" || when == "" {
			r.add(item.Line, "optionalSkills は「- 名前: 読むとき」の形で書いてください: %s", item.Name)
			continue
		}
		list = append(list, OptionalSkill{Name: name, Line: item.Line, When: when})
	}
	return list
}
