package daemon

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHelperHoldsFile(t *testing.T) {
	if os.Getenv("LS_HELPER_FILE") == "" {
		t.Skip("helper process only")
	}
	if os.Getenv("LS_HELPER_IGNORE") != "" { // before opening the file: that is what the test waits for
		signal.Ignore(syscall.SIGTERM)
	}
	f, err := os.Open(os.Getenv("LS_HELPER_FILE"))
	if err != nil {
		os.Exit(2)
	}
	defer f.Close()
	time.Sleep(time.Minute)
}

// helper starts a process holding file open; last is its final argument. exited closes when it ends.
func helper(t *testing.T, file, last string, ignoreTerm bool) (*exec.Cmd, chan struct{}) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsFile$", last)
	cmd.Env = append(os.Environ(), "LS_HELPER_FILE="+file)
	if ignoreTerm {
		cmd.Env = append(cmd.Env, "LS_HELPER_IGNORE=1")
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-exited })
	// wait until this helper holds the file (another one may hold it already)
	for i := 0; i < 100; i++ {
		out, _ := exec.Command("/usr/sbin/lsof", "-t", "--", file).Output()
		if slices.Contains(strings.Fields(string(out)), strconv.Itoa(cmd.Process.Pid)) {
			return cmd, exited
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("helper did not start")
	return nil, nil
}

func alive(exited chan struct{}) bool {
	select {
	case <-exited:
		return false
	default:
		return true
	}
}

func TestStopOldService(t *testing.T) {
	dir := t.TempDir()
	file := func(n string) string {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	logA, logB := file("a.log"), file("b.log")

	_, other := helper(t, logA, "tail", false)
	_, elsewhere := helper(t, logB, "daemon", false)
	_, old := helper(t, logA, "daemon", false)
	if err := stopOldService(logA); err != nil {
		t.Fatal(err)
	}
	select {
	case <-old:
	case <-time.After(5 * time.Second):
		t.Fatal("old service was not stopped")
	}
	if !alive(other) || !alive(elsewhere) {
		t.Fatal("a process that is not a service on this log was stopped")
	}

	oldServiceTimeout = 500 * time.Millisecond
	t.Cleanup(func() { oldServiceTimeout = 75 * time.Second })
	_, stubborn := helper(t, logA, "daemon", true)
	if err := stopOldService(logA); err == nil {
		t.Fatal("expected an error for a service that ignores SIGTERM")
	}
	if !alive(stubborn) {
		t.Fatal("a service that ignores SIGTERM must not be killed")
	}
}
