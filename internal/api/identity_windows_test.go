//go:build windows

package api

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsPeerAndProc(t *testing.T) {
	l, err := net.Listen("unix", filepath.Join(t.TempDir(), "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	cl, err := net.Dial("unix", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	sv, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer sv.Close()
	pid, err := peerPID(sv)
	if err != nil || pid != os.Getpid() {
		t.Fatalf("peerPID = %d, %v; want %d", pid, err, os.Getpid())
	}
	path, ppid, err := procInfo(os.Getpid())
	if err != nil || ppid <= 0 {
		t.Fatalf("procInfo = %q, %d, %v", path, ppid, err)
	}
	a, _ := os.Stat(path)
	exe, _ := os.Executable()
	b, _ := os.Stat(exe)
	if a == nil || b == nil || !os.SameFile(a, b) {
		t.Fatalf("path %q is not the running program %q", path, exe)
	}
	if _, _, err := procInfo(0x7ffffff0); err == nil {
		t.Fatal("a missing process should error")
	}
}
