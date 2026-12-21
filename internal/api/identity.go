package api

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Caller is the program on the other end of a connection, found from the operating system (not from
// anything the caller says). Verified: its code signature checks out and names a developer team.
type Caller struct {
	ID, Name, Path, Team string
	Verified             bool
}

var (
	orphanCaller      = Caller{ID: "unknown:orphan", Name: "An unknown program"}
	unsupportedCaller = Caller{ID: "unknown:unsupported", Name: "A program"}
)

// procFn looks one process up: its program file and its parent. Injected so the walk is testable anywhere.
type procFn func(pid int) (path string, ppid int, err error)

// Shells and launchers only pass a command on: the program that matters is whoever started them.
var launcherNames = map[string]bool{"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true, "tcsh": true,
	"csh": true, "ksh": true, "env": true, "login": true}

var windowsLaunchers = map[string]bool{"cmd": true, "powershell": true, "pwsh": true, "bash": true, "sh": true,
	"conhost": true, "wsl": true, "openconsole": true}

// launcherName: is this program file a shell or launcher on the given OS? Windows names have .exe and any case.
func launcherName(path, goos string) bool {
	if goos == "windows" { // filepath.Base only splits on the running OS's separator
		base := strings.ToLower(path[strings.LastIndexAny(path, `\/`)+1:])
		base = strings.TrimSuffix(base, ".exe")
		return windowsLaunchers[base] || launcherNames[base] // Unix shells too: Git Bash and MSYS have zsh and fish
	}
	return launcherNames[filepath.Base(path)]
}

const maxWalk = 16

// resolveProgram walks up from pid past LocalSites itself and shells to the first other program. A
// script run by an allowed app (python, node) is a program of its own, so it is not skipped.
func resolveProgram(pid int, info procFn, isSelf func(path string) bool) (string, bool) {
	first, firstParent := pid, 0
	for i := 0; i < maxWalk; i++ {
		if pid <= 1 {
			return "", false
		}
		path, ppid, err := info(pid)
		if err != nil || path == "" {
			return "", false
		}
		if pid == first {
			firstParent = ppid
		}
		if isSelf(path) || launcherName(path, runtime.GOOS) {
			pid = ppid
			continue
		}
		// a parent that exited mid-walk may have been replaced: if the first process now has another parent, give up
		if _, p, err := info(first); err != nil || p != firstParent {
			return "", false
		}
		return path, true
	}
	return "", false
}

// outermostApp: a helper inside an app (Cursor Helper in Cursor.app) counts as the app.
func outermostApp(path string) string {
	if i := strings.Index(path, ".app/"); i >= 0 {
		return path[:i+4]
	}
	return path
}

var (
	selfOnceID sync.Once
	selfInfo   os.FileInfo
)

// isSelfProgram: the file is this program (the app, or the CLI that is a link to it), or one of the
// other LocalSites program files a package installs (on Linux the app and the CLI are separate files).
func isSelfProgram(path string) bool {
	selfOnceID.Do(func() {
		if exe, err := os.Executable(); err == nil {
			if exe, err = filepath.EvalSymlinks(exe); err == nil {
				selfInfo, _ = os.Stat(exe)
			}
		}
	})
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	if selfInfo != nil && os.SameFile(st, selfInfo) {
		return true
	}
	for _, p := range installedPrograms {
		if o, err := os.Stat(p); err == nil && os.SameFile(st, o) {
			return true
		}
	}
	return false
}

// identify finds the program behind a connection. Where it can't (Windows for now) it says so.
func identify(c net.Conn) Caller {
	if !gateOS {
		return unsupportedCaller
	}
	pid, err := peerPID(c)
	if err != nil {
		return orphanCaller
	}
	path, ok := resolveProgram(pid, procInfo, isSelfProgram)
	if !ok {
		return orphanCaller
	}
	return programCaller(outermostApp(path))
}
