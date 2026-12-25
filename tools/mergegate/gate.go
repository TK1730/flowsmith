package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// 1 回で読めるファイルの数。これ以上は一部しか確かめられない。
const maxFiles = 100

// 両方が通っていないとマージしない。名前は .github/workflows/ci.yml の matrix で決まる。
var requiredChecks = []string{"check (ubuntu-latest)", "check (windows-latest)"}

type candidate struct {
	PR        pullRequest
	Files     []file
	CheckRuns []checkRun
	Statuses  []status
}

type pullRequest struct {
	State string
	Draft bool
	Base  struct{ Ref string }
	Head  struct {
		SHA  string
		Repo struct {
			FullName string `json:"full_name"`
		}
	}
}

type file struct {
	Filename         string
	PreviousFilename string `json:"previous_filename"`
	Patch            string
}

type checkRun struct {
	Name       string
	Conclusion string
	App        struct{ Slug string }
}

type status struct{ Context, State string }

// blockers は、どの PR でもマージしてはいけない理由を返す。
func (c candidate) blockers() []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	if c.PR.State != "open" || c.PR.Draft {
		add("開いていないか、下書きです")
	}
	if c.PR.Base.Ref != "main" {
		add("マージ先が main ではありません: %s", c.PR.Base.Ref)
	}
	if !strings.EqualFold(c.PR.Head.Repo.FullName, repo) {
		add("ほかのリポジトリから出ています: %s", c.PR.Head.Repo.FullName)
	}
	return append(out, c.checkProblems()...)
}

// outside は、審査役にマージまで任せる範囲から外れている所を返す。だれが出した PR かでは分けない。
func (c candidate) outside(sc scope) []string {
	if n := len(c.Files); n == 0 || n >= maxFiles {
		return []string{fmt.Sprintf("変えたファイルを確かめきれません（%d 個）", n)}
	}
	var out []string
	for _, f := range c.Files {
		if p := f.outside(sc); p != "" {
			out = append(out, f.Filename+": "+p)
		}
	}
	return out
}

func (c candidate) checkProblems() []string {
	var out []string
	for _, name := range requiredChecks {
		if !slices.ContainsFunc(c.CheckRuns, func(r checkRun) bool { return r.Name == name && r.App.Slug == "github-actions" }) {
			out = append(out, "自動検査の結果がありません: "+name)
		}
	}
	for _, r := range c.CheckRuns {
		if r.Conclusion != "success" {
			out = append(out, "自動検査に通っていません: "+r.Name)
		}
	}
	// Renovate は、公開から日が浅い版をここで知らせる（renovate/stability-days）。
	for _, s := range c.Statuses {
		if s.State != "success" {
			out = append(out, "状態が success ではありません: "+s.Context)
		}
	}
	return out
}

// alwaysHuman は、範囲の設定に何を書いても人が見るファイル。
// ここを任せると、範囲や審査の決まりを、審査される側が書き換えられる。
var alwaysHuman = []string{
	scopeFile,
	"tools/mergegate/**",
	".claude/agents/pr-gatekeeper.md",
	".claude/settings*.json",
	"docs/pull-requests.md",
	"CLAUDE.md",
	".golangci.yml",
	"renovate.json5",
}

// versionFiles は、番号だけの変更なら任せてよいファイル。同じファイルに、検査で動かすコマンドも書いてある。
var versionFiles = []string{"mise.toml", ".github/workflows/**"}

func (f file) outside(sc scope) string {
	names := []string{f.Filename}
	if f.PreviousFilename != "" {
		names = append(names, f.PreviousFilename)
	}
	for _, name := range names {
		switch {
		case matchAny(alwaysHuman, name):
			return "審査の仕組みなので、必ず人が見ます: " + name
		case !matchAny(sc.AutoMerge, name):
			return "マージまで任せる範囲にありません: " + name
		case matchAny(versionFiles, name) && !onlyVersionsChanged(f.Patch):
			return "バージョンの番号のほかも変わっています"
		case name == "go.mod" && replacesModule(f.Patch):
			return "依存の置き換え（replace）があるか、差分を読めません"
		}
	}
	return ""
}

func matchAny(patterns []string, name string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { return doublestar.MatchUnvalidated(p, name) })
}

func replacesModule(patch string) bool {
	return patch == "" || slices.ContainsFunc(changedLines(patch, '+'), func(l string) bool { return strings.Contains(l, "=>") })
}

var versionText = regexp.MustCompile(`\b(?:[0-9a-f]{40}|v?\d+(?:\.\d+)*(?:-[0-9A-Za-z.]+)?)\b`)

// onlyVersionsChanged は、番号とコミットを伏せると、消した行と足した行が同じになるかを返す。
func onlyVersionsChanged(patch string) bool {
	mask := func(sign byte) []string {
		lines := changedLines(patch, sign)
		for i, l := range lines {
			lines[i] = versionText.ReplaceAllString(l, "<version>")
		}
		return lines
	}
	removed, added := mask('-'), mask('+')
	return len(added) > 0 && slices.Equal(removed, added)
}

// changedLines は、GitHub の API が返す差分（ファイル名の見出しは付かない）から、足した行か消した行を取り出す。
func changedLines(patch string, sign byte) []string {
	var out []string
	for l := range strings.SplitSeq(patch, "\n") {
		if l != "" && l[0] == sign {
			out = append(out, l[1:])
		}
	}
	return out
}
