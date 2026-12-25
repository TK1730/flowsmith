package spec

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"

	"go.yaml.in/yaml/v4"
)

const defaultConfigFile = ".flowsmith/config.yaml"

// Config は、設定ファイルで決める置き場所と、テストのファイルのパターンと、費用の上限。
type Config struct {
	Flows     string
	Workers   string
	Plans     string
	Progress  string
	Runs      string
	TestFiles []string // 固定の対象になるテスト。空なら固定しない
	BudgetUSD float64  // 1 回の run 全体で使ってよい金額。0 なら上限なし
}

// LoadConfig は設定ファイルを読む。file が空なら既定の場所を読み、なければ既定の値を返す。
// file を指定したのにそのファイルがなければ error を返す。
func LoadConfig(root, file string) (Config, []Problem, error) {
	config := Config{
		Flows:    ".flowsmith/flows",
		Workers:  ".flowsmith/workers",
		Plans:    ".flowsmith/plans",
		Progress: ".flowsmith/progress",
		Runs:     ".flowsmith/runs",
	}
	explicit := file != ""
	if !explicit {
		file = filepath.Join(root, filepath.FromSlash(defaultConfigFile))
	}
	file, err := filepath.Abs(file)
	if err != nil {
		return config, nil, err
	}

	r := &reporter{file: display(root, file)}
	text, ok, err := readText(file, r)
	if err != nil {
		if !explicit && errors.Is(err, fs.ErrNotExist) {
			return config, nil, nil
		}
		return config, nil, err
	}
	if !ok {
		return config, r.problems, nil
	}
	node := parseYAML(text, 1, r)
	if node == nil {
		return config, r.problems, nil
	}

	pathInto := func(target *string) fieldReader {
		return func(key string, value *yaml.Node) {
			if s, ok := readString("paths."+key, value, r); ok {
				*target = s
			}
		}
	}
	// 計画と進み具合は作業のブランチにコミットするので、リポジトリの中でなければならない。
	pathInRepo := func(target *string) fieldReader {
		return func(key string, value *yaml.Node) {
			s, ok := readString("paths."+key, value, r)
			if !ok {
				return
			}
			if !filepath.IsLocal(filepath.FromSlash(s)) {
				r.add(value.Line, "paths.%s には、リポジトリの中の場所を、ルートからのパスで書いてください: %s", key, s)
				return
			}
			*target = path.Clean(filepath.ToSlash(s))
		}
	}
	readMapping(node, "設定ファイル", r, map[string]fieldReader{
		"paths": func(_ string, value *yaml.Node) {
			readMapping(value, "paths ", r, map[string]fieldReader{
				"flows":    pathInto(&config.Flows),
				"workers":  pathInto(&config.Workers),
				"plans":    pathInRepo(&config.Plans),
				"progress": pathInRepo(&config.Progress),
				"runs":     pathInto(&config.Runs),
			})
		},
		"budgetUsd": func(key string, value *yaml.Node) { config.BudgetUSD = readPositive(key, value, r) },
		"testFiles": func(key string, value *yaml.Node) {
			config.TestFiles = readStringList(key, value, r)
			if value.Kind == yaml.SequenceNode && len(value.Content) == 0 {
				r.add(value.Line, "testFiles が空です。固定しないなら、testFiles ごと省いてください")
			}
			for i, pattern := range config.TestFiles {
				if !validPattern(pattern) {
					r.add(value.Content[i].Line, "testFiles のパターンが読めません: %s", pattern)
				}
			}
		},
	})
	return config, r.problems, nil
}
