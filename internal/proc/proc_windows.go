//go:build windows

package proc

import (
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows has no reload signals; the supervisor restarts the process instead.
var (
	SigReloadPHP    = syscall.Signal(-1)
	SigReloadApache = syscall.Signal(-1)
	SigReloadNginx  = syscall.Signal(-1)
)

// group is a Windows job: it holds a program and everything that program starts. Windows ends them all when
// the last handle to the job closes, so none outlives LocalSites, even when LocalSites itself is killed.
type group struct{ job windows.Handle }

var resumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// startGroup starts cmd inside a new job. It is created suspended, so it can't start anything before it is in.
func startGroup(cmd *exec.Cmd) (g group, err error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return g, err
	}
	g = group{job}
	defer func() {
		if err != nil {
			g.release()
		}
	}()
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	var pin runtime.Pinner // passed as a number below, so Go must not move it
	pin.Pin(&info)
	defer pin.Unpin()
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return g, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_SUSPENDED}
	if err = cmd.Start(); err != nil {
		return g, err
	}
	var in error
	err = cmd.Process.WithHandle(func(h uintptr) {
		if in = windows.AssignProcessToJobObject(job, windows.Handle(h)); in != nil {
			return
		}
		if status, _, _ := resumeProcess.Call(h); status != 0 {
			in = fmt.Errorf("couldn't let the program run: %w", windows.NTStatus(status))
		}
	})
	if err == nil {
		err = in
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return g, err
}

// kill ends the program and everything it started.
func (g group) kill(int) { _ = windows.TerminateJobObject(g.job, 1) }

func (g group) release() { _ = windows.CloseHandle(g.job) }

func sendSignal(c *child, sig syscall.Signal) (restart bool, err error) { return true, nil }

// terminate asks the program to stop, as Ctrl+Break does in a terminal. That works between programs that share a
// console, so the service has a hidden one (see detach) and its programs use it. If it can't be asked, it is ended.
func terminate(c *child) {
	if windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(c.cmd.Process.Pid)) != nil {
		c.group.kill(c.cmd.Process.Pid)
	}
}
