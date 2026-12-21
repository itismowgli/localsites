//go:build linux

package api

import (
	"net"
	"os"
	"path/filepath"
	"sync"
)

var (
	installedOnce sync.Once
	installed     bool
)

// canProveApp: an installed LocalSites (from the package, in root-owned places) can tell its own app
// apart by the program file on the other end of the socket. A build run from elsewhere (development,
// tests) can't, and trusts the caller's own name as before.
func canProveApp() bool {
	installedOnce.Do(func() {
		exe, err := os.Executable()
		if err == nil {
			exe, err = filepath.EvalSymlinks(exe)
		}
		if err != nil {
			return
		}
		st, err := os.Stat(exe)
		if err != nil {
			return
		}
		for _, p := range installedPrograms {
			if o, err := os.Stat(p); err == nil && os.SameFile(st, o) {
				installed = true
			}
		}
	})
	return installed
}

// peerIsSelf: the program on the other end of c is one of LocalSites' installed program files. A script
// can't send from those files, so "I'm the app" from anything else isn't trusted.
func peerIsSelf(c net.Conn) bool {
	if !canProveApp() {
		return false
	}
	pid, err := peerPID(c)
	if err != nil {
		return false
	}
	path, _, err := procInfo(pid)
	return err == nil && isSelfProgram(path)
}
