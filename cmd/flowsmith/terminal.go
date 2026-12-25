package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	runner "github.com/TK1730/flowsmith/internal/run"
)

// terminal は、端末で人に承認を聞く。
type terminal struct {
	in  *bufio.Reader
	out io.Writer
}

// Approve は、y なら承認、それ以外の文なら差し戻しとして受け取る。
func (t *terminal) Approve(ctx context.Context, question string) (string, error) {
	fmt.Fprintf(t.out, "\n%s\n", question)
	for {
		fmt.Fprint(t.out, "承認するなら y、差し戻すなら直してほしいことを書いて Enter: ")
		answer, err := t.readLine(ctx)
		if err != nil {
			return "", err
		}
		switch strings.ToLower(answer) {
		case "":
		case "y", "yes", "ｙ", "はい", "承認": // 日本語入力のままでも、差し戻しと取り違えない
			return "", nil
		case "n", "no", "ｎ", "いいえ":
			fmt.Fprintln(t.out, "直してほしいことを文で書いてください。そのまま、計画を書く役に渡します。")
		default:
			return answer, nil
		}
	}
}

func (t *terminal) readLine(ctx context.Context) (string, error) {
	type line struct {
		text string
		err  error
	}
	// 読み取りは途中でやめられないので、中断されたら待たずに抜ける。
	read := make(chan line, 1)
	go func() {
		text, err := t.in.ReadString('\n')
		read <- line{strings.TrimSpace(text), err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case l := <-read:
		if l.err != nil && l.text == "" {
			return "", runner.ErrNoAnswer
		}
		return l.text, nil
	}
}
