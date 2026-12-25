package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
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
func (c candidate) outside() []string {
	if n := len(c.Files); n == 0 || n >= maxFiles {
		return []string{fmt.Sprintf("変えたファイルを確かめきれません（%d 個）", n)}
	}
	var out []string
	for _, f := range c.Files {
		if p := f.outside(); p != "" {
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

var workflowFile = regexp.MustCompile(`^\.github/workflows/[^/]+\.ya?ml$`)

// outside は、任せる範囲から外れる理由を返す。範囲を広げるときは、ここに足す。
func (f file) outside() string {
	if f.PreviousFilename != "" {
		return "ファイルの名前が変わっています"
	}
	switch {
	case f.Filename == "README.md" || f.Filename == "docs/research.md":
		return ""
	case f.Filename == "go.sum" || f.Filename == "mise.lock":
		return ""
	case f.Filename == "go.mod":
		if f.Patch == "" || slices.ContainsFunc(changedLines(f.Patch, '+'), func(l string) bool { return strings.Contains(l, "=>") }) {
			return "依存の置き換え（replace）があるか、差分を読めません"
		}
		return ""
	case f.Filename == "mise.toml" || workflowFile.MatchString(f.Filename):
		// 道具の番号と同じファイルに、CI で動かすコマンドも書いてある。
		if !onlyVersionsChanged(f.Patch) {
			return "バージョンの番号のほかも変わっています"
		}
		return ""
	}
	return "マージまで任せるファイルではありません"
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
