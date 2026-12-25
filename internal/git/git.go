// Package git は、作業のブランチと worktree、差分、コミットを扱う。
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// BehaviorTrailer は、どの振る舞いのためのコミットかを示す行の名前。
const BehaviorTrailer = "Behavior"

// Repo は、Git の作業ツリー 1 つ。
type Repo struct {
	Dir string
}

func (r Repo) run(ctx context.Context, env []string, stdin string, args ...string) (string, error) {
	// 使う人の設定で出力の形が変わらないようにする。
	args = append([]string{"-c", "core.quotePath=false", "-c", "blame.ignoreRevsFile="}, args...)
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // 引数は flowsmith が組み立てる
	cmd.Dir = r.Dir
	cmd.Env = append(append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0"), env...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[4], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// line は、出力の前後の空白を除いて返す。
func (r Repo) line(ctx context.Context, args ...string) (string, error) {
	out, err := r.run(ctx, nil, "", args...)
	return strings.TrimSpace(out), err
}

// Head は、今のコミットを返す。
func (r Repo) Head(ctx context.Context) (string, error) {
	return r.line(ctx, "rev-parse", "--verify", "HEAD^{commit}")
}

// Branch は、今のブランチの名前を返す。ブランチの上にいなければ空になる。
func (r Repo) Branch(ctx context.Context) (string, error) {
	return r.line(ctx, "branch", "--show-current")
}

// CommonDir は、作業ツリーどうしで共有する .git の場所を返す。
func (r Repo) CommonDir(ctx context.Context) (string, error) {
	return r.line(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// LocalConfig は、このリポジトリの設定を、キーごとに返す。同じキーが 2 つ以上あれば、値を改行でつなぐ。
func (r Repo) LocalConfig(ctx context.Context) (map[string]string, error) {
	out, err := r.run(ctx, nil, "", "config", "--local", "--list", "-z")
	values := map[string]string{}
	for _, entry := range fields(out) {
		key, value, _ := strings.Cut(entry, "\n")
		values[key] += value + "\n"
	}
	return values, err
}

// HasBranch は、手元にそのブランチがあるかを返す。
func (r Repo) HasBranch(ctx context.Context, name string) (bool, error) {
	out, err := r.line(ctx, "for-each-ref", "--format=%(refname)", "refs/heads/"+name)
	return out != "", err
}

// Dirty は、コミットしていない変更があるかを返す。
func (r Repo) Dirty(ctx context.Context) (bool, error) {
	out, err := r.line(ctx, "status", "--porcelain")
	return out != "", err
}

// AddWorktree は、dir に作業ツリーを作る。base が空なら今あるブランチを、
// 空でなければ base から新しく作ったブランチを開く。
func (r Repo) AddWorktree(ctx context.Context, dir, branch, base string) (Repo, error) {
	if _, err := r.run(ctx, nil, "", "worktree", "prune"); err != nil {
		return Repo{}, err
	}
	args := []string{"worktree", "add", dir, branch}
	if base != "" {
		args = []string{"worktree", "add", "-b", branch, dir, base}
	}
	_, err := r.run(ctx, nil, "", args...)
	return Repo{Dir: dir}, err
}

// RemoveWorktree は、作業ツリーとブランチを消す。
func (r Repo) RemoveWorktree(ctx context.Context, dir, branch string) error {
	_, err := r.run(ctx, nil, "", "worktree", "remove", "--force", dir)
	_, branchErr := r.run(ctx, nil, "", "branch", "--delete", "--force", branch)
	return errors.Join(err, branchErr)
}

// Snapshot は、コミットしていない変更も含めた今の中身を、tree として記録して返す。
// インデックスは変えない。.gitignore に当たるファイルは入らない。
func (r Repo) Snapshot(ctx context.Context) (string, error) {
	index, err := r.line(ctx, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "flowsmith-index-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	temporary := filepath.Join(dir, "index")
	data, err := os.ReadFile(index) //nolint:gosec // Git が返した場所
	switch {
	case err == nil:
		if err := os.WriteFile(temporary, data, 0o600); err != nil { //nolint:gosec // 自分が作った一時ディレクトリの中
			return "", err
		}
	case !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	env := []string{"GIT_INDEX_FILE=" + temporary}
	if _, err := r.run(ctx, env, "", "add", "--all"); err != nil {
		return "", err
	}
	out, err := r.run(ctx, env, "", "write-tree")
	return strings.TrimSpace(out), err
}

var diffFlags = []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--src-prefix=a/", "--dst-prefix=b/"}

func (r Repo) diff(ctx context.Context, args ...string) (string, error) {
	return r.run(ctx, nil, "", append(slices.Clone(diffFlags), args...)...)
}

// without は、except を除くファイルの指定を返す。
func without(except []string) []string {
	specs := []string{"--", "."}
	for _, file := range except {
		specs = append(specs, ":(top,exclude,literal)"+file)
	}
	return specs
}

// Diff は、from から to までの差分を返す。except のファイルは除く。
func (r Repo) Diff(ctx context.Context, from, to string, except ...string) (string, error) {
	return r.diff(ctx, append([]string{from, to}, without(except)...)...)
}

// Changed は、from から to までに変わったファイルを返す。except のファイルは除く。
func (r Repo) Changed(ctx context.Context, from, to string, except ...string) ([]string, error) {
	out, err := r.diff(ctx, append([]string{"--name-only", "-z", from, to}, without(except)...)...)
	return fields(out), err
}

func fields(out string) []string {
	return slices.DeleteFunc(strings.Split(out, "\x00"), func(s string) bool { return s == "" })
}

// Show は、コミットの中のファイルの中身を返す。なければ ok が false になる。
func (r Repo) Show(ctx context.Context, commit, file string) (text string, ok bool, err error) {
	out, err := r.run(ctx, nil, "", "ls-tree", "-z", "--name-only", commit, "--", ":(top,literal)"+file)
	if err != nil || out == "" {
		return "", false, err
	}
	text, err = r.run(ctx, nil, "", "show", commit+":"+file)
	return text, err == nil, err
}

// Contains は、ancestor が今のコミットか、その祖先かを返す。
func (r Repo) Contains(ctx context.Context, ancestor string) (bool, error) {
	_, err := r.run(ctx, nil, "", "merge-base", "--is-ancestor", ancestor, "HEAD")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// CommitAll は、コミットされていない変更を全部コミットする。変更がなければ何もしない。
//
// 合否は flowsmith が確かめたあとなので、コミットのフックは動かさない。
// behavior が空でなければ、Behavior: の行を付ける。
func (r Repo) CommitAll(ctx context.Context, message, behavior string) error {
	if _, err := r.run(ctx, nil, "", "add", "--all"); err != nil {
		return err
	}
	staged, err := r.diff(ctx, "--cached", "--name-only")
	if err != nil || staged == "" {
		return err
	}
	args := []string{"commit", "--quiet", "--no-verify", "--file=-"}
	if behavior != "" {
		args = append(args, "--trailer", BehaviorTrailer+": "+behavior)
	}
	_, err = r.run(ctx, nil, message, args...)
	return err
}

// CommitFile は、1 つのファイルだけをコミットする。変わっていなければ何もしない。
func (r Repo) CommitFile(ctx context.Context, file, message string) error {
	spec := ":(top,literal)" + file
	if _, err := r.run(ctx, nil, "", "add", "--force", "--", spec); err != nil {
		return err
	}
	changed, err := r.diff(ctx, "--cached", "--name-only", "--", spec)
	if err != nil || changed == "" {
		return err
	}
	_, err = r.run(ctx, nil, message, "commit", "--quiet", "--no-verify", "--file=-", "--only", "--", spec)
	return err
}

// Commits は、from より後のコミットを、古い順に、Behavior: の値と一緒に返す。
func (r Repo) Commits(ctx context.Context, from string) ([]Commit, error) {
	format := "--format=%H%x09%P%x09%(trailers:key=" + BehaviorTrailer + ",valueonly,separator=%x2C)"
	out, err := r.run(ctx, nil, "", "log", "--reverse", "--topo-order", format, from+"..HEAD")
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for line := range strings.Lines(out) {
		parts := strings.SplitN(strings.TrimRight(line, "\r\n"), "\t", 3)
		if len(parts) == 3 {
			commits = append(commits, Commit{Hash: parts[0], parents: strings.Fields(parts[1]), Behavior: parts[2]})
		}
	}
	return commits, nil
}

// Commit は、コミットと、その Behavior: の値。
type Commit struct {
	Hash     string
	Behavior string
	parents  []string
}

// ErrMerge は、枝分かれしたコミットがあって、Behavior: の行を付け直せないことを表す。
var ErrMerge = errors.New("マージのコミットがあります")

// Label は、from より後のコミットすべてに Behavior: の行を付け直す。
// own のファイルだけを変えたコミット（flowsmith が書いた進み具合と計画の承認）は、そのままにする。
func (r Repo) Label(ctx context.Context, from, behavior string, own ...string) error {
	commits, err := r.Commits(ctx, from)
	if err != nil {
		return err
	}
	parent, rewritten := from, false
	for _, c := range commits {
		if len(c.parents) != 1 {
			return fmt.Errorf("%w: %s", ErrMerge, c.Hash)
		}
		changed, err := r.Changed(ctx, c.parents[0], c.Hash, own...)
		if err != nil {
			return err
		}
		label := c.Behavior != behavior && len(changed) > 0
		if !label && !rewritten {
			parent = c.Hash
			continue
		}
		if parent, err = r.rewrite(ctx, c.Hash, parent, behavior, label); err != nil {
			return err
		}
		rewritten = true
	}
	if !rewritten {
		return nil
	}
	// 中身は同じでコミットの説明だけが変わるので、作業ツリーとインデックスには触らない。
	_, err = r.run(ctx, nil, "", "update-ref", "-m", "flowsmith: Behavior の行を付ける", "HEAD", parent)
	return err
}

func (r Repo) rewrite(ctx context.Context, commit, parent, behavior string, label bool) (string, error) {
	message, err := r.run(ctx, nil, "", "log", "-1", "--format=%B", commit)
	if err != nil {
		return "", err
	}
	if label {
		message, err = r.run(ctx, nil, message, "interpret-trailers", "--if-exists=replace", "--trailer", BehaviorTrailer+": "+behavior)
		if err != nil {
			return "", err
		}
	}
	author, err := r.run(ctx, nil, "", "log", "-1", "--format=%an%x00%ae%x00%aI", commit)
	if err != nil {
		return "", err
	}
	who := strings.Split(strings.TrimSpace(author), "\x00")
	env := []string{"GIT_AUTHOR_NAME=" + who[0], "GIT_AUTHOR_EMAIL=" + who[1], "GIT_AUTHOR_DATE=" + who[2]}
	out, err := r.run(ctx, env, message, "commit-tree", commit+"^{tree}", "-p", parent)
	return strings.TrimSpace(out), err
}
