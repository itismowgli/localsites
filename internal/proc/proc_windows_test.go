package proc

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The test program plays every part itself: the LocalSites service, a program it runs, and that program's own child.
func TestMain(m *testing.M) {
	dir := os.Getenv("LS_PROC_DIR")
	put := func(name, text string) { _ = os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600) }
	switch os.Getenv("LS_PROC_ROLE") {
	case "":
		os.Exit(m.Run())
	case "service":
		s := New()
		spec := Spec{Name: "p", Cmd: os.Args[0], Env: []string{"LS_PROC_ROLE=program"}, Log: filepath.Join(dir, "log")}
		if err := s.Start(spec); err != nil {
			put("error", err.Error())
			os.Exit(1)
		}
		if os.Getenv("LS_PROC_STOP") != "" {
			waitFile(dir, "child")
			at := time.Now()
			s.Stop("p", 3*time.Second)
			put("stopped", strconv.Itoa(int(time.Since(at).Milliseconds())))
		}
	case "program":
		asked := make(chan os.Signal, 1)
		signal.Notify(asked, os.Interrupt)
		w, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
		put("window", strconv.Itoa(int(w)))
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "LS_PROC_ROLE=child")
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP} // doesn't hear its parent being asked
		if err := c.Start(); err != nil {
			put("error", err.Error())
		}
		put("child", strconv.Itoa(c.Process.Pid))
		<-asked
		put("asked", "yes")
		if os.Getenv("LS_PROC_STUBBORN") == "" {
			os.Exit(0)
		}
	}
	time.Sleep(2 * time.Minute)
	os.Exit(0)
}

func waitFile(dir, name string) string {
	for range 200 {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); len(b) > 0 {
			return string(b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return ""
}

// service starts the service as LocalSites does, and returns it with the folder its parts write to.
func service(t *testing.T, env ...string) (*exec.Cmd, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "lsproc") // not t.TempDir: on a failure, programs left running hold files in it
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), append(env, "LS_PROC_ROLE=service", "LS_PROC_DIR="+dir)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = os.RemoveAll(dir) })
	return cmd, dir
}

// mustEnd fails when the process is still there after two seconds.
func mustEnd(t *testing.T, pid string) {
	t.Helper()
	n, err := strconv.Atoi(pid)
	if err != nil {
		t.Fatalf("the program's child never started: %q", pid)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(n))
	if err != nil {
		return // gone
	}
	defer windows.CloseHandle(h)
	if r, _ := windows.WaitForSingleObject(h, 2000); r != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(h, 1)
		t.Error("the program's child was left running")
	}
}

func TestStopAsksFirst(t *testing.T) {
	_, dir := service(t, "LS_PROC_STOP=1")
	ms := waitFile(dir, "stopped")
	if waitFile(dir, "asked") == "" {
		t.Error("the program was ended without being asked")
	}
	if n, err := strconv.Atoi(ms); err != nil || n > 2500 {
		t.Errorf("a program that stops when asked took %q ms", ms)
	}
	mustEnd(t, waitFile(dir, "child"))
}

func TestStopForcesAfterTheLimit(t *testing.T) {
	_, dir := service(t, "LS_PROC_STOP=1", "LS_PROC_STUBBORN=1")
	if n, err := strconv.Atoi(waitFile(dir, "stopped")); err != nil || n < 3000 || n > 8000 {
		t.Errorf("forced after %d ms, want just over 3000 (%v)", n, err)
	}
	mustEnd(t, waitFile(dir, "child"))
}

func TestNothingOutlivesAKilledService(t *testing.T) {
	cmd, dir := service(t)
	child := waitFile(dir, "child")
	if w := strings.TrimSpace(waitFile(dir, "window")); w != "0" {
		t.Errorf("the program got a console window of its own: %s", w)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	mustEnd(t, child)
	if b, _ := os.ReadFile(filepath.Join(dir, "error")); len(b) > 0 {
		t.Error(fmt.Sprint("error: ", string(b)))
	}
}
