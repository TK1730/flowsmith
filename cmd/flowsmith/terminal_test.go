package main

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"

	runner "github.com/TK1730/flowsmith/internal/run"
)

func TestApprove(t *testing.T) {
	for input, want := range map[string]string{
		"y\n":              "",
		"\nY\n":            "",
		"ｙ\n":              "",
		"B2 を分けて\n":        "B2 を分けて",
		"n\n理由\n":          "理由",
		"改行なしで終わる":         "改行なしで終わる",
		"yes にするのは早い\n":    "yes にするのは早い",
		"  前後の空白は除く  \r\n": "前後の空白は除く",
	} {
		approver := &terminal{in: bufio.NewReader(strings.NewReader(input)), out: io.Discard}
		got, err := approver.Approve(t.Context(), "よいですか")
		if err != nil || got != want {
			t.Errorf("Approve(%q) = %q, %v, want %q", input, got, err, want)
		}
	}
	approver := &terminal{in: bufio.NewReader(strings.NewReader("")), out: io.Discard}
	if _, err := approver.Approve(t.Context(), "よいですか"); !errors.Is(err, runner.ErrNoAnswer) {
		t.Errorf("Approve(入力なし) error = %v, want ErrNoAnswer", err)
	}
}

func TestRunArguments(t *testing.T) {
	for name, args := range map[string][]string{
		"手順書":    {"run", "--plan", "a"},
		"--plan": {"run", "feature", "依頼"},
		"引数が多すぎ": {"run", "feature", "--plan", "a", "依頼", "余分"},
	} {
		err := run(t.Context(), args, strings.NewReader(""), io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("run(%q) error = %v, want %q", args, err, name)
		}
	}
}
