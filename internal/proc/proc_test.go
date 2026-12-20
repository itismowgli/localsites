//go:build !windows

package proc

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNoOrphansAfterStop(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	s := New()
	// A parent that starts a long-lived child in its own process group, then exits on SIGTERM without it
	// The child ignores SIGTERM (like a busy worker) and so survives a polite stop
	script := "(trap '' TERM; exec sleep 300) & echo $! > " + pidFile + "; trap 'exit 0' TERM; while true; do sleep 1; done"
	if err := s.Start(Spec{Name: "p", Cmd: "/bin/sh", Args: []string{"-c", script}, Log: filepath.Join(dir, "log")}); err != nil {
		t.Fatal(err)
	}
	var pid int
	for i := 0; i < 50 && pid == 0; i++ {
		time.Sleep(50 * time.Millisecond)
		b, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	if pid == 0 {
		t.Fatal("child did not start")
	}
	s.Stop("p", 3*time.Second)
	time.Sleep(200 * time.Millisecond)
	if err := syscall.Kill(pid, 0); err == nil {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatal("child outlived its stopped parent")
	}
}

// A reload sent before the program listens for it would end it, and Apache crashes after about 125 reloads:
// LocalSites waits in the first case, and restarts it in time in the second.
func TestReloadNeverEndsTheProgram(t *testing.T) {
	dir := t.TempDir()
	s := New()
	defer s.StopAll(time.Second)
	script := "sleep 0.3; trap : USR1; while true; do sleep 0.05; done"
	if err := s.Start(Spec{Name: "p", Cmd: "/bin/sh", Args: []string{"-c", script}, Log: filepath.Join(dir, "log")}); err != nil {
		t.Fatal(err)
	}
	if err := s.Signal("p", syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	st := s.Status("p")
	if !st.Running || st.LastErr != "" {
		t.Fatalf("a reload right after the start ended it: %+v", st)
	}
	for range maxReloads - 1 {
		if err := s.Signal("p", syscall.SIGUSR1); err != nil {
			t.Fatal(err)
		}
	}
	if now := s.Status("p"); now.PID != st.PID {
		t.Fatal("restarted before it had to be")
	}
	if err := s.Signal("p", syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	if now := s.Status("p"); !now.Running || now.PID == st.PID || now.LastErr != "" {
		t.Fatalf("should be a fresh process after %d reloads: %+v", maxReloads, now)
	}
}
