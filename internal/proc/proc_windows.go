package proc

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
)

func isolate(cmd *exec.Cmd) {
	// Ctrl-C は flowsmith が受け取り、killTree で止める。
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

func killTree(cmd *exec.Cmd) error {
	pid := strconv.Itoa(cmd.Process.Pid)
	kill := exec.CommandContext(context.Background(), "taskkill", "/T", "/F", "/PID", pid) //nolint:gosec // 自分が起動したプロセスの番号だけを渡す
	if err := kill.Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}
