package run

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/TK1730/flowsmith/internal/agent"
)

// record は、1 回の実行の記録。
type record struct {
	dir      string
	mu       sync.Mutex
	launches map[string]int

	Flow      string            `json:"flow"`
	Plan      string            `json:"plan"`
	Base      string            `json:"base"`
	Hashes    map[string]string `json:"hashes"` // 手順書、役の定義、承認した計画、使ったスキル
	Launches  []launch          `json:"launches"`
	CostUSD   float64           `json:"costUsd"`
	Resume    resume            `json:"resume"`
	MustFails map[string]string `json:"mustFails"`          // わざと壊した版を確かめた、最後の出力
	Unstable  []string          `json:"unstable,omitempty"` // 同じコードで落ちたり通ったりした完了条件のコマンド
	// Watched は、守る場所のもとの中身。変更を人が認めるか、もとに戻るまで残す。
	Watched map[string]string `json:"watched,omitempty"`
}

// launch は、エージェントの起動 1 回の結果。
type launch struct {
	Stage    string          `json:"stage"`
	Agent    string          `json:"agent"`
	Behavior string          `json:"behavior,omitempty"`
	Dir      string          `json:"dir"`
	Passed   bool            `json:"passed"`
	CostUSD  float64         `json:"costUsd"`
	Denied   []string        `json:"denied,omitempty"` // 許可がなくて断られた操作
	Issues   []issue         `json:"issues,omitempty"`
	Findings []agent.Finding `json:"findings,omitempty"`
}

// resume は、続きから動かすときに要るもの。
type resume struct {
	Stage  string  `json:"stage"`
	Issues []issue `json:"issues"`
}

// issue は、不合格の理由と証拠。Behavior が空なら、全体にかかわる。
type issue struct {
	Behavior string `json:"behavior,omitempty"`
	Text     string `json:"text"`
}

func newRecord(dir string) (*record, error) {
	if err := makeIgnoredDir(filepath.Dir(dir)); err != nil {
		return nil, err
	}
	r := &record{dir: dir, launches: map[string]int{}, Hashes: map[string]string{}, MustFails: map[string]string{}}
	return r, os.MkdirAll(dir, 0o750)
}

// makeIgnoredDir は、中身が Git に入らないディレクトリを作る。
func makeIgnoredDir(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	file := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.WriteFile(file, []byte("*\n"), 0o600)
}

func readRecord(dir string) (*record, error) {
	data, err := os.ReadFile(filepath.Join(dir, "run.json")) //nolint:gosec // 自分が書いた記録
	if err != nil {
		return nil, err
	}
	var r record
	return &r, json.Unmarshal(data, &r)
}

func (r *record) save() error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.dir, "run.json"), append(data, '\n'), 0o600)
}

// stageDir は、<段階>/<回> のディレクトリを作る。振る舞いごとなら、回の後ろに id を付ける。
func (r *record) stageDir(stage, unit string) (string, error) {
	r.launches[stage]++
	name := strconv.Itoa(r.launches[stage])
	if unit != "" {
		name += "-" + unit
	}
	dir := filepath.Join(r.dir, fileName(stage), name)
	return dir, os.MkdirAll(dir, 0o750)
}

func (r *record) add(l launch) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rel, err := filepath.Rel(r.dir, l.Dir); err == nil {
		l.Dir = filepath.ToSlash(rel)
	}
	r.Launches = append(r.Launches, l)
	r.CostUSD += l.CostUSD
}

func (r *record) spent() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.CostUSD
}

// fileName は、見出しの文字を、どの OS でもファイル名に使える形にする。
func fileName(name string) string {
	name = strings.Map(func(c rune) rune {
		if c < ' ' || strings.ContainsRune(`<>:"/\|?*`, c) {
			return '_'
		}
		return c
	}, name)
	return strings.TrimRight(name, ". ") + strings.Repeat("_", len(name)-len(strings.TrimRight(name, ". ")))
}
