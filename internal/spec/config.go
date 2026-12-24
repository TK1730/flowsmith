package spec

import (
	"errors"
	"io/fs"
	"path/filepath"

	"go.yaml.in/yaml/v4"
)

const defaultConfigFile = ".flowsmith/config.yaml"

// Config は、設定ファイルで決める置き場所。
type Config struct {
	Flows   string
	Workers string
}

// LoadConfig は設定ファイルを読む。file が空なら既定の場所を読み、なければ既定の値を返す。
// file を指定したのにそのファイルがなければ error を返す。
func LoadConfig(root, file string) (Config, []Problem, error) {
	config := Config{Flows: ".flowsmith/flows", Workers: ".flowsmith/workers"}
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
	var unused string // 検査では使わない置き場所。書き方だけを確かめる
	readMapping(node, "設定ファイル", r, map[string]fieldReader{
		"paths": func(_ string, value *yaml.Node) {
			readMapping(value, "paths ", r, map[string]fieldReader{
				"flows":    pathInto(&config.Flows),
				"workers":  pathInto(&config.Workers),
				"plans":    pathInto(&unused),
				"progress": pathInto(&unused),
				"runs":     pathInto(&unused),
			})
		},
	})
	return config, r.problems, nil
}
