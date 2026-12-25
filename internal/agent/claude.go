package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/TK1730/flowsmith/internal/proc"
	"github.com/TK1730/flowsmith/internal/spec"
)

// Claude は、Claude Code の CLI を -p で動かす。
type Claude struct {
	Command string // 空なら claude
}

// Run は claude を 1 回起動する。
func (c Claude) Run(ctx context.Context, request Request) (Result, error) {
	args, err := claudeArgs(request)
	if err != nil {
		return Result{}, err
	}
	command := c.Command
	if command == "" {
		command = "claude"
	}

	limited, cancel := ctx, context.CancelFunc(func() {})
	if request.Worker.Timeout > 0 {
		limited, cancel = context.WithTimeout(ctx, request.Worker.Timeout)
	}
	defer cancel()

	transcript, err := os.Create(filepath.Join(request.RecordDir, "transcript.jsonl"))
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = transcript.Close() }()
	var stderr bytes.Buffer
	cmd := proc.Command(limited, command, args...)
	cmd.Dir = request.Dir
	cmd.Stdin = strings.NewReader(request.Prompt)
	cmd.Stdout = transcript
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if errors.Is(runErr, exec.ErrNotFound) {
		return Result{}, fmt.Errorf("claude が見つかりません。Claude Code を入れて、サインインしてください: %w", runErr)
	}
	if _, err := transcript.Seek(0, io.SeekStart); err != nil {
		return Result{}, err
	}
	result, end, err := readTranscript(transcript)
	if err != nil {
		return result, fmt.Errorf("claude の記録を読めません: %w", err)
	}
	switch {
	case limited.Err() != nil:
		result.Limit = fmt.Sprintf("時間の上限（%v）に達した", request.Worker.Timeout)
		return result, nil
	case end == nil:
		return result, fmt.Errorf("claude が結果を返さずに終わりました（%w）: %s", orElse(runErr, errNoResult), tail(stderr.String()))
	case end.Subtype == "error_max_budget_usd":
		result.Limit = fmt.Sprintf("予算の上限（%g ドル）に達した", request.Worker.BudgetUSD)
		return result, nil
	case end.Subtype == "error_max_structured_output_retries":
		return result, nil // 指摘が読み取れなかった。Findings は nil のまま
	case end.IsError || end.Subtype != "success":
		// サインインしていないときなども、subtype は success のままになる。
		return result, fmt.Errorf("claude が失敗しました: %s", tail(strings.Join(append(end.Errors, end.Result, end.Subtype), "\n")))
	}
	if request.Worker.Role == spec.RoleReview && len(end.Output) > 0 {
		var output struct {
			Findings *[]Finding `json:"findings"`
		}
		if json.Unmarshal(end.Output, &output) == nil {
			result.Findings = output.Findings
		}
	}
	return result, nil
}

var errNoResult = errors.New("終了コードは 0")

func orElse(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}

func tail(text string) string {
	text = strings.TrimSpace(text)
	if runes := []rune(text); len(runes) > 1000 {
		text = "…" + string(runes[len(runes)-1000:])
	}
	return text
}

func claudeArgs(request Request) ([]string, error) {
	worker := request.Worker
	args := []string{
		"--print", "--output-format", "stream-json", "--verbose",
		"--model", worker.Model,
		"--permission-prompts", "none", // 聞ける人がいないので、聞かずに断らせる
		"--add-dir", request.RecordDir,
		"--strict-mcp-config", // 役の定義に書いた MCP サーバーだけを使わせる
	}
	if worker.ReasoningLevel != "" {
		args = append(args, "--effort", worker.ReasoningLevel)
	}
	if worker.BudgetUSD > 0 {
		args = append(args, "--max-budget-usd", strconv.FormatFloat(worker.BudgetUSD, 'f', -1, 64))
	}
	servers := slices.Sorted(maps.Keys(worker.MCPServers))
	if len(servers) > 0 {
		file := filepath.Join(request.RecordDir, "mcp.json")
		if err := writeMCPConfig(file, worker.MCPServers); err != nil {
			return nil, err
		}
		args = append(args, "--mcp-config", file)
	}

	disallowed := slices.Clone(worker.DisallowedTools)
	if worker.Role == spec.RoleReview {
		// 許した道具と、読むだけの操作のほかは、すべて断る。
		allowed := []string{"Read", "Skill"}
		for _, name := range servers {
			allowed = append(allowed, "mcp__"+name)
		}
		disallowed = append(disallowed, "Edit", "Write", "NotebookEdit")
		args = append(args,
			"--permission-mode", "dontAsk",
			"--allowedTools", strings.Join(allowed, ","),
			"--json-schema", findingsSchema)
	} else {
		// 危ない操作かどうかは、Claude Code の分類器に判断させる。
		args = append(args, "--permission-mode", "auto")
	}
	if len(disallowed) > 0 {
		args = append(args, "--disallowedTools", strings.Join(disallowed, ","))
	}
	return args, nil
}

func writeMCPConfig(file string, servers map[string]spec.MCPServer) error {
	type server struct {
		Type    string            `json:"type"`
		Command string            `json:"command,omitempty"`
		Args    []string          `json:"args,omitempty"`
		Env     map[string]string `json:"env,omitempty"`
		URL     string            `json:"url,omitempty"`
		Headers map[string]string `json:"headers,omitempty"`
	}
	entries := map[string]server{}
	for name, s := range servers {
		kind := "stdio"
		if s.URL != "" {
			kind = "http"
		}
		entries[name] = server{Type: kind, Command: s.Command, Args: s.Args, Env: s.Env, URL: s.URL, Headers: s.Headers}
	}
	data, err := json.Marshal(map[string]any{"mcpServers": entries})
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o600)
}

// event は、stream-json の 1 行のうち、flowsmith が使う所。
type event struct {
	Type   string          `json:"type"`
	Parent *string         `json:"parent_tool_use_id"`
	Msg    json.RawMessage `json:"message"`
	ending
}

type ending struct {
	Subtype string          `json:"subtype"`
	IsError bool            `json:"is_error"`
	Result  string          `json:"result"`
	Errors  []string        `json:"errors"`
	Cost    float64         `json:"total_cost_usd"`
	Output  json.RawMessage `json:"structured_output"`
	Denials []struct {
		Tool  string          `json:"tool_name"`
		Input json.RawMessage `json:"tool_input"`
	} `json:"permission_denials"`
}

type block struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	ToolUseID string `json:"tool_use_id"`
	IsError   bool   `json:"is_error"`
	Input     struct {
		FilePath string `json:"file_path"`
		Skill    string `json:"skill"`
	} `json:"input"`
}

// readTranscript は、記録から、使えた道具と最後の結果を読む。
func readTranscript(r io.Reader) (Result, *ending, error) {
	var result Result
	var end *ending
	calls := map[string]block{}
	reader := bufio.NewReader(r)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return result, end, err
		}
		var e event
		// 途中で止められると、最後の行が欠けることがある。読めない行は飛ばす。
		if json.Unmarshal(line, &e) == nil {
			switch {
			case e.Type == "result":
				last := e.ending
				end = &last
				result.CostUSD, result.Text, result.Denied = last.Cost, last.Result, nil
				for _, d := range last.Denials {
					result.Denied = append(result.Denied, tail(d.Tool+" "+string(d.Input)))
				}
			case e.Parent == nil && (e.Type == "assistant" || e.Type == "user"):
				// サブエージェントが読んだものは、本人の文脈に入らないので数えない。
				result.readBlocks(e.Msg, calls)
			}
		}
		if err != nil {
			return result, end, nil //nolint:nilerr // EOF まで読めた
		}
	}
}

func (r *Result) readBlocks(raw json.RawMessage, calls map[string]block) {
	var message struct {
		Content []block `json:"content"`
	}
	// content が文字列だけのメッセージや、引数の型が違う道具もある。読めた所だけを使う。
	_ = json.Unmarshal(raw, &message)
	for _, b := range message.Content {
		switch b.Type {
		case "tool_use":
			calls[b.ID] = b
		case "tool_result":
			call, ok := calls[b.ToolUseID]
			if !ok || b.IsError {
				continue
			}
			switch call.Name {
			case "Read":
				r.ReadFiles = append(r.ReadFiles, call.Input.FilePath)
			case "Skill":
				r.Skills = append(r.Skills, call.Input.Skill)
			}
		}
	}
}
