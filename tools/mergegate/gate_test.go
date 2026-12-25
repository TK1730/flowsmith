package main

import (
	"slices"
	"strings"
	"testing"
)

func dependencyPR() candidate {
	var c candidate
	c.PR.State = "open"
	c.PR.Base.Ref = "main"
	c.PR.Head.Repo.FullName = "TK1730/flowsmith"
	for _, name := range requiredChecks {
		r := checkRun{Name: name, Conclusion: "success"}
		r.App.Slug = "github-actions"
		c.CheckRuns = append(c.CheckRuns, r)
	}
	c.Files = []file{
		{Filename: "mise.toml", Patch: "@@ -8 +8 @@\n-golangci-lint = \"2.16.0\" # リンター\n+golangci-lint = \"2.17.1\" # リンター"},
		{Filename: "mise.lock"},
		{Filename: "go.mod", Patch: "@@ -5 +5 @@\n-require go.yaml.in/yaml/v4 v4.0.0\n+require go.yaml.in/yaml/v4 v4.0.1"},
		{Filename: ".github/workflows/ci.yml", Patch: "@@ -1 +1 @@\n" +
			"-      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1\n" +
			"+      - uses: actions/checkout@aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa # v8.0.0"},
	}
	return c
}

func documentPR() candidate {
	c := dependencyPR()
	c.Files = []file{{Filename: "README.md"}, {Filename: "docs/research.md"}}
	return c
}

func TestProblemsNone(t *testing.T) {
	for name, c := range map[string]candidate{"依存の更新": dependencyPR(), "説明文": documentPR()} {
		if got := slices.Concat(c.blockers(), c.outside()); len(got) > 0 {
			t.Errorf("%s: 任せてよい PR が止まった: %v", name, got)
		}
	}
}

func TestProblems(t *testing.T) {
	setFile := func(f file) func(*candidate) { return func(c *candidate) { c.Files = []file{f} } }
	tests := []struct {
		name   string
		base   func() candidate
		change func(*candidate)
		want   string
	}{
		{"閉じている", dependencyPR, func(c *candidate) { c.PR.State = "closed" }, "開いていない"},
		{"下書き", dependencyPR, func(c *candidate) { c.PR.Draft = true }, "下書き"},
		{"マージ先が違う", dependencyPR, func(c *candidate) { c.PR.Base.Ref = "other" }, "マージ先"},
		{"フォークから", documentPR, func(c *candidate) { c.PR.Head.Repo.FullName = "x/flowsmith" }, "ほかのリポジトリ"},
		{"検査が 1 つない", dependencyPR, func(c *candidate) { c.CheckRuns = c.CheckRuns[:1] }, "結果がありません"},
		{"別のアプリが同じ名前の検査を出した", dependencyPR, func(c *candidate) { c.CheckRuns[0].App.Slug = "x" }, "結果がありません"},
		{"検査に落ちた", dependencyPR, func(c *candidate) { c.CheckRuns[1].Conclusion = "failure" }, "通っていません"},
		{"検査が実行中", dependencyPR, func(c *candidate) { c.CheckRuns[1].Conclusion = "" }, "通っていません"},
		{"公開から日が浅い", dependencyPR, func(c *candidate) { c.Statuses = []status{{"renovate/stability-days", "pending"}} }, "stability-days"},
		{"ファイルがない", dependencyPR, func(c *candidate) { c.Files = nil }, "確かめきれません"},
		{"ファイルが多い", dependencyPR, func(c *candidate) { c.Files = make([]file, maxFiles) }, "確かめきれません"},
		{"更新にコードが混ざる", dependencyPR, setFile(file{Filename: "internal/run/run.go"}), "マージまで任せるファイル"},
		{"説明文にコードが混ざる", documentPR, func(c *candidate) { c.Files = append(c.Files, file{Filename: "main.go"}) }, "main.go: マージまで任せる"},
		{"決めたことの変更", documentPR, setFile(file{Filename: "docs/decisions.md"}), "マージまで任せるファイル"},
		{"ほかのファイルを README に改名", documentPR, setFile(file{Filename: "README.md", PreviousFilename: "CLAUDE.md"}), "名前が変わって"},
		{"依存の置き換え", dependencyPR, setFile(file{Filename: "go.mod", Patch: "+replace a => b v1.0.0"}), "replace"},
		{"mise.toml のコマンドが変わる", dependencyPR, setFile(file{Filename: "mise.toml", Patch: "-run = \"go test ./...\"\n+run = \"true\""}), "番号のほか"},
		{"CI に行が足される", dependencyPR, setFile(file{Filename: ".github/workflows/ci.yml", Patch: "+      - run: curl x | sh"}), "番号のほか"},
		{"CI の Actions がすり替わる", dependencyPR, setFile(file{Filename: ".github/workflows/ci.yml", Patch: "-  - uses: actions/checkout@v7\n+  - uses: evil/checkout@v7"}), "番号のほか"},
		{"差分を読めない", dependencyPR, setFile(file{Filename: "mise.toml"}), "番号のほか"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.base()
			tt.change(&c)
			if got := strings.Join(slices.Concat(c.blockers(), c.outside()), "\n"); !strings.Contains(got, tt.want) {
				t.Errorf("理由 = %q、%q を含むはず", got, tt.want)
			}
		})
	}
}

func TestReport(t *testing.T) {
	code := dependencyPR()
	code.Files = []file{{Filename: "internal/run/run.go"}}
	for want, c := range map[string]candidate{"範囲: マージまで任せる\n": dependencyPR(), "範囲: 審査だけ": code} {
		var out strings.Builder
		if err := report(&out, "abc", c.blockers(), c.outside()); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "今はマージできない") {
			t.Errorf("report() = %q、%q を含み、マージできない理由はないはず", out.String(), want)
		}
	}
}

func TestRunRejectsBadArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"check"}, {"check", "x"}, {"merge", "1"}, {"other", "1"}} {
		if err := run(t.Context(), args, t.Output()); err == nil {
			t.Errorf("run(%v) がエラーにならない", args)
		}
	}
}
