package daemon

import (
	"os"
	"os/exec"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

func TestHideMemory(t *testing.T) {
	if os.Getenv("HIDE_MEMORY_CHILD") == "1" {
		hideMemory()
		if d, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0); err != nil || d != 0 {
			t.Error("the service's memory can be read:", d, err)
		}
		if _, err := os.Executable(); err != nil {
			t.Error(err)
		}
		// a program started from here opens our memory, as any other program of the person would
		out, err := exec.Command("sh", "-c", "exec 3</proc/"+strconv.Itoa(os.Getpid())+"/mem").CombinedOutput()
		if err == nil {
			t.Error("another program could open the service's memory")
		}
		t.Logf("%s", out)
		return
	}
	if os.Getuid() == 0 {
		t.Skip("root can read every program's memory")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHideMemory$", "-test.v")
	cmd.Env = append(os.Environ(), "HIDE_MEMORY_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
