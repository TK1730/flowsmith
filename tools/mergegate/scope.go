package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/bmatcuk/doublestar/v4"
	"go.yaml.in/yaml/v4"
)

const scopeFile = ".github/merge-scope.yaml"

// scope は、審査役にマージまで任せる範囲の設定。
type scope struct {
	AutoMerge []string `yaml:"autoMerge"`
}

func parseScope(data []byte) (scope, error) {
	var sc scope
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true) // 書き間違いを黙って無視すると、狭めたつもりの範囲が狭まらない
	if err := decoder.Decode(&sc); err != nil && !errors.Is(err, io.EOF) {
		return scope{}, fmt.Errorf("%s を読めません: %w", scopeFile, err)
	}
	for _, p := range sc.AutoMerge {
		if p == "" || !doublestar.ValidatePattern(p) {
			return scope{}, fmt.Errorf("%s のパターンが正しくありません: %q", scopeFile, p)
		}
	}
	return sc, nil
}
