package proc_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/TK1730/flowsmith/internal/proc"
)

func TestShell(t *testing.T) {
	result, err := proc.Shell(t.Context(), t.TempDir(), `echo "a 'b'"; echo c >&2; exit 3`, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if result.OK() || result.ExitCode != 3 || !strings.Contains(result.Output, "a 'b'") || !strings.Contains(result.Output, "c") {
		t.Errorf("result = %+v", result)
	}
}

func TestShellStopsWholeTree(t *testing.T) {
	started := time.Now()
	result, err := proc.Shell(t.Context(), t.TempDir(), `sleep 60 & sleep 60`, 300*time.Millisecond)
	if err != nil || !result.TimedOut || result.OK() {
		t.Errorf("result = %+v, %v", result, err)
	}
	if spent := time.Since(started); spent > 30*time.Second {
		t.Errorf("止まるまで %v かかった", spent)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := proc.Shell(ctx, t.TempDir(), "sleep 60", time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("中断: error = %v", err)
	}
}
