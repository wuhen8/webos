//go:build windows

package service

import (
	"os/exec"
	"strconv"
)

func setProcAttrManaged(cmd *exec.Cmd) {
	// Windows handles process trees via taskkill on stop.
}

func terminateManagedProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	if err := exec.Command("taskkill", "/T", "/PID", pid).Run(); err == nil {
		return nil
	}
	return killManagedProcess(cmd)
}

func killManagedProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	if err := exec.Command("taskkill", "/T", "/F", "/PID", pid).Run(); err == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func readProcessRSSBytes(pid int) int64 {
	return 0
}
