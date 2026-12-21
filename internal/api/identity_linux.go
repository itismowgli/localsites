//go:build linux

package api

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const gateOS = true

const askInApp = true

const provenCLIOnly = false

// terminalAnswers: a program the app doesn't know can also be let in from a terminal (`localsites connections allow`).
const terminalAnswers = true

// installedPrograms: where the Linux packages put the app and the CLI (both root-owned).
var installedPrograms = []string{"/opt/LocalSites/LocalSites", "/usr/bin/localsites"}

func peerPID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if cerr != nil {
		return 0, cerr
	}
	return int(cred.Pid), nil
}

func procInfo(pid int) (string, int, error) {
	exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return "", 0, err
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", 0, err
	}
	// "pid (comm) S ppid ...": comm may hold spaces and ")", so read after the last ")"
	s := string(b)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return "", 0, errors.New("bad stat")
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 2 {
		return "", 0, errors.New("bad stat")
	}
	ppid, err := strconv.Atoi(f[1])
	return exe, ppid, err
}

// shortcut: Linux has no signatures to check, so a program is known by its file path only.
func programCaller(path string) Caller {
	return Caller{ID: "path:" + path, Name: filepath.Base(path), Path: path}
}
