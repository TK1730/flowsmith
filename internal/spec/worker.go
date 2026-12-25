package spec

import (
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// RoleReview は、読み取り専用で動かし、指摘を返させる役。
const RoleReview = "REVIEW"

// OFS（v1alpha1）で workerRole に書ける値。
var workerRoles = []string{"CUSTOM", "FOREMAN", "MAIN", "TRIAGE", "SPEC", "IMPLEMENT", RoleReview, "VERIFY"}

// Worker は役の定義。
type Worker struct {
	Role            string
	Model           string
	ReasoningLevel  string // 空なら CLI の既定
	BudgetUSD       float64
	Timeout         time.Duration // 0 なら上限なし
	DisallowedTools []string
	MCPServers      map[string]MCPServer
	Instructions    string // 本文
}

// MCPServer は、エージェントに使わせる MCP サーバー。Command か URL のどちらかが入る。
type MCPServer struct {
	Command string
	Args    []string
	Env     map[string]string
	URL     string
	Headers map[string]string
}

// LoadWorker は、役の定義（worker.md）を読む。
func LoadWorker(root string, config Config, name string) (Worker, []Problem, error) {
	file := Resolve(root, path.Join(config.Workers, name, "worker.md"))
	r := &reporter{file: display(root, file)}
	text, ok, err := readText(file, r)
	if err != nil || !ok {
		return Worker{}, r.problems, err
	}
	return parseWorker(text, r), r.problems, nil
}

func parseWorker(text string, r *reporter) Worker {
	worker := Worker{Role: "CUSTOM", MCPServers: map[string]MCPServer{}}
	front, body, ok := splitFrontMatter(text)
	if !ok {
		r.add(1, "先頭に、--- で囲んだ YAML の設定がありません")
		return worker
	}
	if strings.TrimSpace(body) == "" {
		r.add(1, "本文に、エージェントへの指示文がありません")
	}

	worker.Instructions = strings.TrimSpace(body)

	before := len(r.problems)
	node := parseYAML(front, 2, r)
	if node == nil {
		if len(r.problems) == before {
			r.add(1, "harness がありません。動かす CLI とモデルを書いてください")
		}
		return worker
	}

	hasHarness := false
	readMapping(node, "役の定義", r, map[string]fieldReader{
		"description": func(key string, value *yaml.Node) { readString(key, value, r) },
		"workerRole": func(key string, value *yaml.Node) {
			role, ok := readString(key, value, r)
			if !ok {
				return
			}
			if !slices.Contains(workerRoles, role) {
				r.add(value.Line, "workerRole に書けない値です: %s（書けるのは %s）", role, strings.Join(workerRoles, "、"))
				return
			}
			worker.Role = role
		},
		"harness": func(_ string, value *yaml.Node) {
			hasHarness = true
			readHarness(value, &worker, r)
		},
		"model": func(_ string, value *yaml.Node) {
			r.add(value.Line, "model は単独では書けません。harness の下に書いてください")
		},
		"mcpServers": func(_ string, value *yaml.Node) {
			eachEntry(value, "mcpServers ", r, func(name string, _, server *yaml.Node) {
				worker.MCPServers[name] = readMCPServer(name, server, r)
			})
		},
		"budgetUsd": func(key string, value *yaml.Node) { worker.BudgetUSD = readPositive(key, value, r) },
		"timeoutMinutes": func(key string, value *yaml.Node) {
			worker.Timeout = time.Duration(readPositive(key, value, r) * float64(time.Minute))
		},
		"disallowedTools": func(key string, value *yaml.Node) { worker.DisallowedTools = readStringList(key, value, r) },
	})
	if !hasHarness {
		r.add(1, "harness がありません。動かす CLI とモデルを書いてください")
	}
	return worker
}

func readHarness(node *yaml.Node, worker *Worker, r *reporter) {
	hasType, hasModel := false, false
	readMapping(node, "harness ", r, map[string]fieldReader{
		"type": func(_ string, value *yaml.Node) {
			hasType = true
			if name, ok := readString("harness.type", value, r); ok && name != "claude" {
				r.add(value.Line, "harness.type はまだ claude だけに対応しています: %s", name)
			}
		},
		"model": func(_ string, value *yaml.Node) {
			hasModel = true
			worker.Model, _ = readString("harness.model", value, r)
		},
		"reasoningLevel": func(_ string, value *yaml.Node) {
			worker.ReasoningLevel, _ = readString("harness.reasoningLevel", value, r)
		},
	})
	if node.Kind != yaml.MappingNode {
		return
	}
	if !hasType {
		r.add(node.Line, "harness.type がありません")
	}
	if !hasModel {
		r.add(node.Line, "harness.model がありません")
	}
}

func readMCPServer(name string, node *yaml.Node, r *reporter) MCPServer {
	var server MCPServer
	what := "mcpServers." + name
	var keys []string
	field := func(read func(key string, value *yaml.Node)) fieldReader {
		return func(key string, value *yaml.Node) {
			keys = append(keys, key)
			read(what+"."+key, value)
		}
	}
	readMapping(node, what+" ", r, map[string]fieldReader{
		"command": field(func(key string, value *yaml.Node) { server.Command, _ = readString(key, value, r) }),
		"args":    field(func(key string, value *yaml.Node) { server.Args = readStringList(key, value, r) }),
		"env":     field(func(key string, value *yaml.Node) { server.Env = readStringMap(key, value, r) }),
		"url":     field(func(key string, value *yaml.Node) { server.URL, _ = readString(key, value, r) }),
		"headers": field(func(key string, value *yaml.Node) { server.Headers = readStringMap(key, value, r) }),
	})
	if node.Kind != yaml.MappingNode {
		return server
	}

	has := func(key string) bool { return slices.Contains(keys, key) }
	switch {
	case has("command") == has("url"):
		r.add(node.Line, "%s には command と url のどちらか 1 つを書いてください", what)
	case has("command") && has("headers"):
		r.add(node.Line, "%s の headers は、url と一緒に使うキーです", what)
	case has("url") && (has("args") || has("env")):
		r.add(node.Line, "%s の args と env は、command と一緒に使うキーです", what)
	}
	return server
}

func readPositive(key string, node *yaml.Node, r *reporter) float64 {
	var n float64
	numeric := node.Kind == yaml.ScalarNode && (node.ShortTag() == "!!int" || node.ShortTag() == "!!float")
	if !numeric || node.Decode(&n) != nil || !(n > 0) || math.IsInf(n, 0) {
		r.add(node.Line, "%s には 0 より大きい数を書いてください", key)
		return 0
	}
	return n
}

// splitFrontMatter は、先頭の --- で囲んだ部分と、そのあとの本文に分ける。
func splitFrontMatter(text string) (front, body string, ok bool) {
	lines := strings.Split(text, "\n")
	if strings.TrimRight(lines[0], " \t") != "---" {
		return "", text, false
	}
	for i, line := range lines[1:] {
		if strings.TrimRight(line, " \t") == "---" {
			return strings.Join(lines[1:i+1], "\n"), strings.Join(lines[i+2:], "\n"), true
		}
	}
	return "", text, false
}
