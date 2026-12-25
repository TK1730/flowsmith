package agent_test

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TK1730/flowsmith/internal/agent"
	"github.com/TK1730/flowsmith/internal/spec"
)

// TestMain は、環境変数があれば、テストの実行ファイル自身を偽の claude として動かす。
func TestMain(m *testing.M) {
	if output, ok := os.LookupEnv("FAKE_CLAUDE"); ok {
		prompt, _ := io.ReadAll(os.Stdin)
		call, _ := json.Marshal(map[string]any{"args": os.Args[1:], "prompt": string(prompt)})
		_ = os.WriteFile(os.Getenv("FAKE_CLAUDE_CALL"), call, 0o600)
		fmt.Print(output)
		if output == "" {
			time.Sleep(time.Minute)
		}
		if strings.Contains(output, `"is_error":true`) {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type call struct {
	Args   []string
	Prompt string
}

func (c call) flag(name string) string {
	if i := slices.Index(c.Args, name); i >= 0 && i+1 < len(c.Args) {
		return c.Args[i+1]
	}
	return ""
}

func runClaude(t *testing.T, worker spec.Worker, output string) (agent.Result, call, error) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("FAKE_CLAUDE", output)
	t.Setenv("FAKE_CLAUDE_CALL", filepath.Join(dir, "call.json"))
	result, runErr := agent.Claude{Command: self}.Run(t.Context(), agent.Request{Worker: worker, Prompt: "指示\n", Dir: dir, RecordDir: dir})
	var c call
	if data, err := os.ReadFile(filepath.Join(dir, "call.json")); err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return result, c, runErr
}

const reviewOutput = `{"type":"system","subtype":"init"}
{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"tool_use","id":"1","name":"Read","input":{"file_path":"/w/a/SKILL.md"}},{"type":"tool_use","id":"2","name":"Read","input":{"file_path":"/w/none"}},{"type":"tool_use","id":"3","name":"Skill","input":{"skill":"tdd"}}]}}
{"type":"user","parent_tool_use_id":null,"message":{"content":[{"type":"tool_result","tool_use_id":"1"},{"type":"tool_result","tool_use_id":"2","is_error":true},{"type":"tool_result","tool_use_id":"3"}]}}
{"type":"assistant","parent_tool_use_id":"x","message":{"content":[{"type":"tool_use","id":"4","name":"Read","input":{"file_path":"/w/sub"}}]}}
{"type":"user","parent_tool_use_id":"x","message":{"content":[{"type":"tool_result","tool_use_id":"4"}]}}
{"type":"user","message":{"content":"文だけ"}}
{"type":"result","subtype":"success","is_error":false,"result":"done","total_cost_usd":0.5,"permission_denials":[{"tool_name":"Bash","tool_use_id":"9","tool_input":{"command":"curl x"}}],"structured_output":{"findings":[{"severity":"nit","behavior":null,"file":"a.go","line":3,"reason":"r"}]}}
`

func TestReview(t *testing.T) {
	worker := spec.Worker{
		Role: spec.RoleReview, Model: "m", ReasoningLevel: "high", BudgetUSD: 1.5, DisallowedTools: []string{"WebFetch"},
		MCPServers: map[string]spec.MCPServer{"web": {URL: "https://example.com"}},
	}
	result, call, err := runClaude(t, worker, reviewOutput)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.ReadFiles, []string{"/w/a/SKILL.md"}) || !slices.Equal(result.Skills, []string{"tdd"}) {
		t.Errorf("開いたもの = %q、%q", result.ReadFiles, result.Skills)
	}
	if result.CostUSD != 0.5 || result.Findings == nil || len(*result.Findings) != 1 || (*result.Findings)[0].String() != "a.go:3: r" {
		t.Errorf("result = %+v", result)
	}
	if !slices.Equal(result.Denied, []string{`Bash {"command":"curl x"}`}) {
		t.Errorf("断られた操作 = %q", result.Denied)
	}
	if call.Prompt != "指示\n" {
		t.Errorf("prompt = %q", call.Prompt)
	}
	for name, want := range map[string]string{
		"--model": "m", "--effort": "high", "--max-budget-usd": "1.5", "--permission-mode": "dontAsk",
		"--allowedTools": "Read,Skill,mcp__web", "--disallowedTools": "WebFetch,Edit,Write,NotebookEdit",
	} {
		if got := call.flag(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if !json.Valid([]byte(call.flag("--json-schema"))) {
		t.Errorf("--json-schema = %q", call.flag("--json-schema"))
	}
	if filepath.Base(call.flag("--mcp-config")) != "mcp.json" {
		t.Errorf("--mcp-config = %q", call.flag("--mcp-config"))
	}
}

func TestEndings(t *testing.T) {
	worker := spec.Worker{Role: "IMPLEMENT", Model: "m", BudgetUSD: 2}
	result, call, err := runClaude(t, worker, `{"type":"result","subtype":"success","result":"ok"}`)
	if err != nil || result.Text != "ok" || call.flag("--permission-mode") != "auto" || slices.Contains(call.Args, "--json-schema") {
		t.Errorf("成功: %+v, %q, %v", result, call.Args, err)
	}
	if result, _, err := runClaude(t, worker, `{"type":"result","subtype":"error_max_budget_usd","is_error":true}`); err != nil || !strings.Contains(result.Limit, "予算") {
		t.Errorf("予算: %+v, %v", result, err)
	}
	if _, _, err := runClaude(t, worker, `{"type":"result","subtype":"success","is_error":true,"result":"サインインしていない"}`); err == nil || !strings.Contains(err.Error(), "サインイン") {
		t.Errorf("失敗: %v", err)
	}
	if _, _, err := runClaude(t, worker, "途中で切れた"); err == nil {
		t.Error("結果がない: error = nil")
	}
	worker.Role = spec.RoleReview
	if result, _, err := runClaude(t, worker, `{"type":"result","subtype":"success"}`); err != nil || result.Findings != nil {
		t.Errorf("指摘がない: %+v, %v", result, err)
	}
	worker.Timeout = 300 * time.Millisecond
	if result, _, err := runClaude(t, worker, ""); err != nil || !strings.Contains(result.Limit, "時間") {
		t.Errorf("時間: %+v, %v", result, err)
	}
	if _, err := (agent.Claude{Command: "no-such-claude"}).Run(t.Context(), agent.Request{RecordDir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "見つかりません") {
		t.Errorf("claude がない: %v", err)
	}
}
