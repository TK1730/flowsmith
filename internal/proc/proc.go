// Package proc は、外部のコマンドを動かし、止めるときは子や孫のプロセスまで止める。
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// killGrace は、止めたあとに出力の読み終わりを待つ時間。
const killGrace = 5 * time.Second

// Command は、ctx が終わったら子や孫のプロセスごと止まるコマンドを作る。
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // 使う人が書いたコマンドと、決まった CLI を動かすのが目的
	isolate(cmd)
	cmd.Cancel = func() error { return killTree(cmd) }
	cmd.WaitDelay = killGrace
	return cmd
}

// Result は、シェルのコマンドの結果。
type Result struct {
	Output   string // 標準出力と標準エラー出力
	ExitCode int
	TimedOut bool
}

// OK は、時間内に終了コード 0 で終わったかを返す。
func (r Result) OK() bool { return r.ExitCode == 0 && !r.TimedOut }

// Shell は、dir で POSIX シェルのコマンドを動かす。
// error を返すのは、シェルを起動できないか、ctx が終わったときだけ。
func Shell(ctx context.Context, dir, script string, timeout time.Duration) (Result, error) {
	sh, err := findShell()
	if err != nil {
		return Result{}, err
	}
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var output bytes.Buffer
	cmd := Command(limited, sh, "-c", script)
	cmd.Dir = dir
	cmd.Stdout = &output
	cmd.Stderr = &output
	err = cmd.Run()

	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	result := Result{Output: output.String(), TimedOut: limited.Err() != nil}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case result.TimedOut:
		result.ExitCode = -1
	case errors.As(err, &exit):
		result.ExitCode = exit.ExitCode()
	case errors.Is(err, exec.ErrWaitDelay):
		// 本体は 0 で終わったが、裏に残ったプロセスが出力を握っていた。
	default:
		return Result{}, err
	}
	return result, nil
}

// findShell は sh を探す。同じ計画がどの OS でも同じ意味になるように、
// Windows でも cmd ではなく、Git に付いてくる sh を使う。
var findShell = sync.OnceValues(func() (string, error) {
	if git, err := exec.LookPath("git"); err == nil {
		// <Git>/cmd/git.exe か <Git>/bin/git.exe か <Git>/mingw64/bin/git.exe
		for dir := filepath.Dir(git); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if sh, err := exec.LookPath(filepath.Join(dir, "bin", "sh.exe")); err == nil {
				return sh, nil
			}
		}
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		return "", fmt.Errorf("コマンドを動かす sh が見つかりません（Windows では Git for Windows を入れてください）: %w", err)
	}
	return sh, nil
})
