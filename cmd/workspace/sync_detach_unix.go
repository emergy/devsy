//go:build !windows

package workspace

import (
	"os/exec"
	"syscall"
)

func detachSyncProcess(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
