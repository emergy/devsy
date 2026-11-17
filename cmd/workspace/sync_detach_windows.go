//go:build windows

package workspace

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func detachSyncProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
}
