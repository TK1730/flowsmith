package spec

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// FindRoot は、dir から上へたどって、Git リポジトリのルートを探す。
// 見つからなければ dir を返す。
func FindRoot(dir string) (string, error) {
	start, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for current := start; ; {
		// worktree では .git がファイルになるので、種類は問わない。
		if _, err := os.Stat(filepath.Join(current, ".git")); err == nil {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return start, nil
		}
		current = parent
	}
}

// resolve は、ルートからのパスを実際のパスにする。絶対パスはそのまま使う。
func resolve(root, name string) string {
	name = filepath.FromSlash(name)
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(root, name)
}

// display は、不備の表示に使うパスを返す。ルートの外にあるものは絶対パスのままにする。
func display(root, name string) string {
	if rel, err := filepath.Rel(root, name); err == nil && filepath.IsLocal(rel) {
		name = rel
	}
	return filepath.ToSlash(name)
}

// readText は、人が書いたファイルを読み、BOM と CRLF をそろえて返す。
// UTF-8 でなければ不備として加え、false を返す。
func readText(name string, r *reporter) (string, bool, error) {
	data, err := os.ReadFile(name) //nolint:gosec // 使う人のリポジトリにあるファイルを読むのが目的
	if err != nil {
		return "", false, err
	}
	if !utf8.Valid(data) {
		r.add(1, "文字コードが UTF-8 ではありません")
		return "", false, nil
	}
	text := string(bytes.TrimPrefix(data, []byte("\ufeff")))
	return strings.ReplaceAll(text, "\r\n", "\n"), true, nil
}

// names は、dir の中で pattern に当たるもののパスを返す。dir がなければ空になる。
// ファイル名は一覧と突き合わせるので、大文字と小文字の違いは OS によらず区別される。
func names(dir, pattern string) ([]string, error) {
	return fs.Glob(os.DirFS(dir), pattern)
}

// FlowNames は、手順書の名前の一覧を返す。
func FlowNames(root string, config Config) ([]string, error) {
	files, err := names(resolve(root, config.Flows), "*.md")
	for i, file := range files {
		files[i] = strings.TrimSuffix(file, ".md")
	}
	return files, err
}

// WorkerNames は、役の定義の名前の一覧を返す。
func WorkerNames(root string, config Config) ([]string, error) {
	files, err := names(resolve(root, config.Workers), "*/worker.md")
	for i, file := range files {
		files[i] = path.Dir(file)
	}
	return files, err
}

// RuleExists は、ルールに書かれたパスがファイルとしてあるかを返す。
func RuleExists(root, name string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(name)))
	return err == nil && !info.IsDir()
}
