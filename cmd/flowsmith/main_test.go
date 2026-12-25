package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunVersion(t *testing.T) {
	var stdout bytes.Buffer
	if err := run(t.Context(), []string{"--version"}, strings.NewReader(""), &stdout, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if got := stdout.String(); !strings.HasPrefix(got, "flowsmith ") {
		t.Errorf("stdout = %q, want prefix %q", got, "flowsmith ")
	}
}

func TestRunUnknownCommand(t *testing.T) {
	err := run(t.Context(), []string{"nope"}, strings.NewReader(""), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("run() error = %v, want an error naming the command", err)
	}
}

func TestRunCheck(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".git", "gitdir: worktree では .git がファイルになる\n")
	write("sub/keep", "")
	write(".flowsmith/workers/planner/worker.md", "---\nharness: {type: claude, model: m}\n---\n指示\n")
	write(".flowsmith/flows/good.md", "# t\n## A\nworker: planner\n")
	write(".flowsmith/flows/bad.md", "# t\n## A\nworker: nobody\n")
	t.Chdir(filepath.Join(root, "sub")) // ルートは上へたどって見つける

	var stdout bytes.Buffer
	if err := run(t.Context(), []string{"check", "good"}, strings.NewReader(""), &stdout, io.Discard); err != nil {
		t.Errorf("check good: error = %v", err)
	}
	if !strings.Contains(stdout.String(), "不備はありません") {
		t.Errorf("check good: stdout = %q", stdout.String())
	}

	stdout.Reset()
	if err := run(t.Context(), []string{"check"}, strings.NewReader(""), &stdout, io.Discard); err == nil {
		t.Error("check: error = nil, want an error")
	}
	if got := stdout.String(); !strings.HasPrefix(got, ".flowsmith/flows/bad.md:3: ") {
		t.Errorf("check: stdout = %q", got)
	}
}
