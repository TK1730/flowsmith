package check_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TK1730/flowsmith/internal/check"
)

const (
	planner = "---\nworkerRole: SPEC\nharness:\n  type: claude\n  model: m\n---\n計画を書く。\n"
	builder = "---\nworkerRole: IMPLEMENT\nharness:\n  type: claude\n  model: m\n---\n実装する。\n"
	review  = "---\nworkerRole: REVIEW\nharness:\n  type: claude\n  model: m\n---\nレビューする。\n"
)

// base は、不備のないリポジトリ。手順書は docs/format.md の例と同じ形にしている。
func base() map[string]string {
	return map[string]string{
		".flowsmith/flows/feature.md": `# 機能を足す

ふつうの機能追加の流れ。

## 計画
worker: planner
inputs:
- request
- plan
approval: 期待する振る舞いと完了条件を承認しますか

依頼を読んで計画を書く。参考: https://example.com

## 実装
worker: builder
forEach: behavior
rules:
- ` + "`docs/constraints.md`" + `
requiredSkills:
- tdd
optionalSkills:
- ui-craft: 新しい画面を作るとき
verify: plan

` + "```yaml\nunknown: コードブロックの中は読まない\n## これも見出しではない\n```" + `

<!--
worker: コメントの中も読まない
-->

## レビュー
onFail: 実装
maxAttempts: 3

### コード
worker: reviewer
inputs:
- plan
- diff

### 見た目
worker: reviewer
whenChanged:
- ` + "`frontend/**/*.tsx`" + `
setup:
- ` + "`npx playwright test e2e/shots`" + `
inputs:
- ` + "`.flowsmith/shots/*.png`" + `
`,
		".flowsmith/workers/planner/worker.md":  planner,
		".flowsmith/workers/builder/worker.md":  builder,
		".flowsmith/workers/reviewer/worker.md": review,
		"docs/constraints.md":                   "決まり\n",
		".agents/skills/tdd/SKILL.md":           "---\nname: tdd\ndescription: Use when: YAML としては読めない説明\n---\n",
		".claude/skills/ui/SKILL.md":            "---\nname: \"ui-craft\"\n---\n",
	}
}

func write(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func problems(t *testing.T, files map[string]string, flow string) []string {
	t.Helper()
	result, err := check.Run(check.Options{Root: write(t, files), Flow: flow})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var got []string
	for _, p := range result.Problems {
		got = append(got, p.String())
	}
	return got
}

// expect は、不備が want と同じ数で、順に want を含むことを確かめる。
func expect(t *testing.T, got []string, want ...string) {
	t.Helper()
	ok := len(got) == len(want)
	for i := 0; ok && i < len(want); i++ {
		ok = strings.Contains(got[i], want[i])
	}
	if !ok {
		t.Errorf("不備 =\n  %s\nwant =\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestValidRepository(t *testing.T) {
	expect(t, problems(t, base(), ""))
}

func TestWindowsText(t *testing.T) {
	files := base()
	for name, content := range files {
		files[name] = "\ufeff" + strings.ReplaceAll(content, "\n", "\r\n")
	}
	expect(t, problems(t, files, ""))
}

func TestFlowProblems(t *testing.T) {
	tests := []struct {
		name string
		flow string
		want []string
	}{
		{"空", "", []string{":1: 段階", ":1: 題名"}},
		{"worker がない", "# t\n## A\n文\n", []string{":2: 「A」に worker"}},
		{"役の定義がない", "# t\n## A\nworker: nobody\n", []string{":3: 役の定義がありません"}},
		{"大文字と小文字は区別する", "# t\n## A\nworker: Planner\n", []string{":3: 役の定義がありません"}},
		{"知らないキー", "# t\n## A\nworker: planner\nverfy: plan\n", []string{":4: 知らないキーです: verfy"}},
		{"全角のコロン", "# t\n## A\nworker: planner\nverify：plan\n", []string{":4: verify は、行の先頭から"}},
		{"空白のないコロン", "# t\n## A\nworker: planner\nverify:plan\n", []string{":4: verify は、行の先頭から"}},
		{"字下げしたキー", "# t\n## A\nworker: planner\n  verify: plan\n", []string{":4: verify は、行の先頭から"}},
		{"空白のない見出し", "# t\n## A\nworker: planner\n##B\n", []string{":4: 見出しの #"}},
		{"全角の空白の見出し", "# t\n## A\nworker: planner\n##　B\n", []string{":4: 見出しの #"}},
		{"段階の外のキー", "# t\nworker: planner\n## A\nworker: planner\n", []string{":2: worker は、段階"}},
		{"同じキーが 2 回", "# t\n## A\nworker: planner\nworker: builder\n", []string{":4: worker が「A」に 2 回"}},
		{"値がない", "# t\n## A\nworker:\nrules:\n", []string{":3: worker に値が", ":4: rules に値が"}},
		{"並べるキーを 1 行で書いた", "# t\n## A\nworker: planner\ninputs: plan\n", []string{":4: inputs の値は、すぐ下"}},
		{"1 つのキーを並べて書いた", "# t\n## A\nworker:\n- planner\n", []string{":4: worker の値は 1 つだけ"}},
		{"書けない値", "# t\n## A\nworker: planner\nforEach: file\nverify: tests\nmaxAttempts: 0\n", []string{":4: forEach", ":5: verify", ":6: maxAttempts"}},
		{"inputs の名前", "# t\n## A\nworker: planner\ninputs:\n- plans\n", []string{":5: inputs に書けるのは"}},
		{"` で囲んでいない", "# t\n## A\nworker: planner\nsetup:\n- npm test\n", []string{":5: setup の値は `"}},
		{"ルールのファイルがない", "# t\n## A\nworker: planner\nrules:\n- `no.md`\n- `docs`\n", []string{":5: rules のファイル", ":6: rules のファイル"}},
		{"スキルがない", "# t\n## A\nworker: planner\nrequiredSkills:\n- nope\n- ui\n", []string{":5: スキルが .agents", ":6: スキルはディレクトリ名ではなく"}},
		{"任意スキルの形", "# t\n## A\nworker: planner\noptionalSkills:\n- tdd\n", []string{":5: optionalSkills は"}},
		{"必須と任意に同じスキル", "# t\n## A\nworker: planner\nrequiredSkills:\n- tdd\noptionalSkills:\n- tdd: いつも\n", []string{":7: 同じスキル"}},
		{"戻り先がない", "# t\n## A\nworker: planner\nonFail: Z\nnext: Y\n", []string{":4: onFail の指す", ":5: next の指す"}},
		{"next の輪", "# t\n## A\nworker: planner\n## B\nworker: planner\nnext: A\n", []string{":6: next が輪"}},
		{"自分への next", "# t\n## A\nworker: planner\nnext: A\n", []string{":4: next が輪"}},
		{"輪の外から入る", "# t\n## A\nworker: planner\nnext: B\n## B\nworker: planner\nnext: B\n", []string{":7: next が輪"}},
		{"不合格のときだけ通る段階", "# t\n## A\nworker: planner\nonFail: 直す\nnext: 終わり\n## 直す\nworker: planner\n## 終わり\nworker: planner\n", nil},
		{"段階の名前の重なり", "# t\n## A\nworker: planner\n## A\nworker: planner\n", []string{":4: 同じ名前の段階"}},
		{"### の外の worker", "# t\n## A\nworker: planner\n### a\nworker: planner\n", []string{":3: ### がある段階では、worker"}},
		{"### の中の onFail", "# t\n## A\n### a\nworker: planner\nonFail: A\n", []string{":5: onFail は ### ではなく"}},
		{"### の名前の重なり", "# t\n## A\n### a\nworker: planner\n### a\nworker: planner\n", []string{":5: 段階「A」に、同じ名前"}},
		{"段階の前の ###", "# t\n### a\n## A\nworker: planner\n", []string{":2: ### は、段階"}},
		{"レビュー役の forEach", "# t\n## A\nworker: reviewer\nforEach: behavior\n", []string{":4: レビュー役（reviewer）"}},
		{"UTF-8 ではない", "\x83\x65\x83\x58\x83\x67", []string{":1: 文字コード"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := base()
			files[".flowsmith/flows/feature.md"] = tt.flow
			want := make([]string, len(tt.want))
			for i, w := range tt.want {
				want[i] = ".flowsmith/flows/feature.md" + w
			}
			expect(t, problems(t, files, "feature"), want...)
		})
	}
}

func TestWorkerProblems(t *testing.T) {
	const harness = "harness:\n  type: claude\n  model: m\n"
	tests := []struct {
		name  string
		front string
		want  []string
	}{
		{"すべてのキー", harness + "description: d\nbudgetUsd: 0.5\ntimeoutMinutes: 20\ndisallowedTools: [Bash]\nmcpServers:\n  a:\n    command: npx\n    args: [x]\n    env: {K: v}\n  b:\n    url: https://example.com\n    headers: {K: v}\n", nil},
		{"設定が空", "", []string{":1: harness がありません"}},
		{"harness がない", "description: d\n", []string{":1: harness がありません"}},
		{"harness が文字列", "harness: claude\n", []string{":2: harness は「キー: 値」"}},
		{"harness の中が足りない", "harness:\n  reasoningLevel: high\n", []string{":3: harness.type が", ":3: harness.model が"}},
		{"対応していない CLI", "harness:\n  type: codex\n  model: m\n", []string{":3: harness.type はまだ"}},
		{"単独の model", harness + "model: m\n", []string{":5: model は単独では"}},
		{"OFS にしかないキー", harness + "runner: r\n", []string{":5: 役の定義の知らないキーです: runner"}},
		{"小文字の役", harness + "workerRole: review\n", []string{":5: workerRole に書けない"}},
		{"0 以下の上限", harness + "budgetUsd: 0\ntimeoutMinutes: \"20\"\n", []string{":5: budgetUsd", ":6: timeoutMinutes"}},
		{"数の .nan と .inf", harness + "budgetUsd: .nan\ntimeoutMinutes: .inf\n", []string{":5: budgetUsd", ":6: timeoutMinutes"}},
		{"MCP の command と url", harness + "mcpServers:\n  a: {command: x, url: y}\n  b: {args: [x]}\n  c: {url: y, env: {K: v}}\n", []string{":6: mcpServers.a", ":7: mcpServers.b", ":8: mcpServers.c"}},
		{"同じキーが 2 回", harness + "description: a\ndescription: b\n", []string{":6: 役の定義に同じキー"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := base()
			files[".flowsmith/workers/planner/worker.md"] = "---\n" + tt.front + "---\n指示。\n"
			got := problems(t, files, "")
			want := make([]string, len(tt.want))
			for i, w := range tt.want {
				want[i] = ".flowsmith/workers/planner/worker.md" + w
			}
			// 同じ行の不備は文の順に並ぶので、数と中身だけを比べる。
			if len(got) == len(want) {
				for _, w := range want {
					if !strings.Contains(strings.Join(got, "\n"), w) {
						t.Errorf("不備 = %q, want %q", got, w)
					}
				}
				return
			}
			expect(t, got, want...)
		})
	}
}

func TestWorkerWithoutParts(t *testing.T) {
	for name, tt := range map[string]struct{ text, want string }{
		"設定がない":     {"指示だけ\n", "worker.md:1: 先頭に"},
		"囲みが閉じていない": {"---\nharness: {}\n", "worker.md:1: 先頭に"},
		"本文がない":     {"---\nharness: {type: claude, model: m}\n---\n\n", "worker.md:1: 本文に"},
		"YAML の間違い": {"---\nharness: {type: claude\n---\n指示\n", "YAML として読めません"},
	} {
		t.Run(name, func(t *testing.T) {
			files := base()
			files[".flowsmith/workers/planner/worker.md"] = tt.text
			expect(t, problems(t, files, ""), tt.want)
		})
	}
}

func TestNamedFlowReadsOnlyItsWorkers(t *testing.T) {
	files := base()
	files[".flowsmith/workers/unused/worker.md"] = "壊れている"
	expect(t, problems(t, files, "feature"))
	expect(t, problems(t, files, ""), "unused/worker.md:1:")
}

func TestConfig(t *testing.T) {
	files := base()
	files[".flowsmith/config.yaml"] = "paths:\n  flows: my/flows\n  plans: docs/plans\n"
	files["my/flows/fix.md"] = "# t\n## A\nworker: nobody\n"
	expect(t, problems(t, files, ""), "my/flows/fix.md:3:")

	files[".flowsmith/config.yaml"] = "paths:\n  flow: my/flows\nprotected: []\n"
	expect(t, problems(t, files, ""),
		".flowsmith/config.yaml:2: paths の知らないキーです: flow",
		".flowsmith/config.yaml:3: 設定ファイルの知らないキーです: protected")

	files[".flowsmith/config.yaml"] = "paths:\n  plans: ../plans\ntestFiles:\n  - \"**/*_test.go\"\n  - \"a[\"\n"
	expect(t, problems(t, files, ""),
		".flowsmith/config.yaml:2: paths.plans には、リポジトリの中",
		".flowsmith/config.yaml:5: testFiles のパターンが読めません: a[")

	files[".flowsmith/config.yaml"] = "testFiles: []\n"
	expect(t, problems(t, files, ""), ".flowsmith/config.yaml:1: testFiles が空です")

	files[".flowsmith/config.yaml"] = "# 全部省く\n"
	expect(t, problems(t, files, ""))
}

func TestCannotRun(t *testing.T) {
	root := write(t, base())
	for name, opts := range map[string]check.Options{
		"手順書がない":      {Root: root, Flow: "nope"},
		"指定した設定がない":   {Root: root, ConfigFile: filepath.Join(root, "nope.yaml")},
		"手順書が 1 つもない": {Root: t.TempDir()},
	} {
		if _, err := check.Run(opts); err == nil {
			t.Errorf("%s: Run() error = nil", name)
		}
	}
}
