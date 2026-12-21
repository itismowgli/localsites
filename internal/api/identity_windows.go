//go:build windows

package api

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const gateOS = true

// askInApp: there is no Windows app yet, so the question is asked in a terminal (`localsites connections allow`).
const askInApp = false

// provenCLIOnly: on Windows only LocalSites' own command-line program counts as the person; a name is no proof.
const provenCLIOnly = true

const terminalAnswers = true

// installedPrograms: there is no Windows installer yet.
var installedPrograms []string

// sioAFUnixGetPeerPID is _WSAIOR(IOC_VENDOR, 256): the process id of the other end of an AF_UNIX socket.
const sioAFUnixGetPeerPID = 0x58000100

func peerPID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid, n uint32
	var ierr error
	if err := raw.Control(func(fd uintptr) {
		ierr = windows.WSAIoctl(windows.Handle(fd), sioAFUnixGetPeerPID, nil, 0,
			(*byte)(unsafe.Pointer(&pid)), 4, &n, nil, 0)
	}); err != nil {
		return 0, err
	}
	if ierr != nil {
		return 0, ierr
	}
	return int(pid), nil
}

func creationTime(h windows.Handle) (windows.Filetime, error) {
	var c, e, k, u windows.Filetime
	err := windows.GetProcessTimes(h, &c, &e, &k, &u)
	return c, err
}

func procInfo(pid int) (string, int, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", 0, err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", 0, err
	}
	path := windows.UTF16ToString(buf[:n])

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", 0, err
	}
	defer windows.CloseHandle(snap)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	ppid := 0
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if int(e.ProcessID) == pid {
			ppid = int(e.ParentProcessID)
			break
		}
	}
	if ppid > 0 {
		// Windows doesn't re-parent and reuses ids: a "parent" created after its child is some other program.
		ppid = verifiedParent(h, ppid)
	}
	return path, ppid, nil
}

func verifiedParent(child windows.Handle, ppid int) int {
	ph, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(ppid))
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(ph)
	ct, err1 := creationTime(child)
	pt, err2 := creationTime(ph)
	if err1 != nil || err2 != nil || pt.Nanoseconds() > ct.Nanoseconds() {
		return 0
	}
	return ppid
}

func programCaller(path string) Caller {
	return Caller{ID: "path:" + path, Name: strings.TrimSuffix(filepath.Base(path), ".exe"), Path: path}
}
