//go:build windows

package daemon

import (
	"os/exec"
	"syscall"
)

// createNoWindow gives the service a console nobody sees. Programs it starts share it, so they open no windows
// and can be asked to stop (see proc.terminate).
const createNoWindow = 0x08000000

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | createNoWindow, HideWindow: true}
}
