package spec

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

var yamlErrorLine = regexp.MustCompile(`line (\d+)`)

// parseYAML は、YAML を行番号の付いた形で読む。
// firstLine は text の最初の行が、ファイルの何行目にあたるか。中身が空なら nil を返す。
func parseYAML(text string, firstLine int, r *reporter) *yaml.Node {
	// 前に空行を足して、yaml の行番号をファイルの行番号に合わせる。
	padded := strings.Repeat("\n", firstLine-1) + text
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(padded), &document); err != nil {
		line := firstLine
		if m := yamlErrorLine.FindStringSubmatch(err.Error()); m != nil {
			if n, convErr := strconv.Atoi(m[1]); convErr == nil {
				line = max(line, n)
			}
		}
		r.add(line, "YAML として読めません（%v）", err)
		return nil
	}
	if len(document.Content) == 0 {
		return nil
	}
	return document.Content[0]
}

type fieldReader func(key string, value *yaml.Node)

// readMapping は、キーごとに読み手を呼ぶ。知らないキーと、重なったキーは不備にする。
// what は、不備の説明に使う場所の名前。
func readMapping(node *yaml.Node, what string, r *reporter, fields map[string]fieldReader) {
	eachEntry(node, what, r, func(key string, keyNode, value *yaml.Node) {
		read, ok := fields[key]
		if !ok {
			r.add(keyNode.Line, "%sの知らないキーです: %s", what, key)
			return
		}
		read(key, value)
	})
}

// eachEntry は、マッピングの組を順に渡す。重なったキーは不備にして、渡さない。
func eachEntry(node *yaml.Node, what string, r *reporter, visit func(key string, keyNode, value *yaml.Node)) {
	node = deref(node)
	if node.Kind != yaml.MappingNode {
		r.add(node.Line, "%sは「キー: 値」の形で書いてください", what)
		return
	}
	var seen []string
	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode, value := node.Content[i], deref(node.Content[i+1])
		key := keyNode.Value
		if slices.Contains(seen, key) {
			r.add(keyNode.Line, "%sに同じキーが 2 回あります: %s", what, key)
			continue
		}
		seen = append(seen, key)
		visit(key, keyNode, value)
	}
}

func deref(node *yaml.Node) *yaml.Node {
	for node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	return node
}

// readString は、空でない文字列を読む。
func readString(key string, node *yaml.Node, r *reporter) (string, bool) {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" || strings.TrimSpace(node.Value) == "" {
		r.add(node.Line, "%s には空でない文字列を書いてください", key)
		return "", false
	}
	return node.Value, true
}

// readStringList は文字列の一覧を読む。読めない項目があれば、そこは空の文字列になる。
func readStringList(key string, node *yaml.Node, r *reporter) []string {
	if node.Kind != yaml.SequenceNode {
		r.add(node.Line, "%s には文字列の一覧を書いてください", key)
		return nil
	}
	list := make([]string, len(node.Content))
	for i, item := range node.Content {
		list[i], _ = readString(key, deref(item), r)
	}
	return list
}

func readStringMap(key string, node *yaml.Node, r *reporter) map[string]string {
	entries := map[string]string{}
	eachEntry(node, key+" ", r, func(name string, _, value *yaml.Node) {
		entries[name], _ = readString(key+"."+name, value, r)
	})
	return entries
}
