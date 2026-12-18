package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var oldServiceTimeout = 75 * time.Second

// stopOldService stops a service of an older version (1.8.1 held no lock) that still runs on this
// data folder. Every version keeps the log file open, so lsof finds it even without a socket.
// It only sends SIGTERM, never SIGKILL: the service may be writing databases.
func stopOldService(logFile string) error {
	out, err := exec.Command("/usr/sbin/lsof", "-t", "--", logFile).Output()
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1 && len(bytes.TrimSpace(out)) == 0) {
		log.Printf("could not look for an older service: %v", err)
	}
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if pid, err := strconv.Atoi(f); err == nil && pid != os.Getpid() {
			pids = append(pids, pid)
		}
	}
	for _, pid := range pids {
		cmd, err := exec.Command("/bin/ps", "-ww", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
		if err != nil || !strings.HasSuffix(strings.TrimSpace(string(cmd)), " daemon") {
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
			continue
		}
		deadline := time.Now().Add(oldServiceTimeout)
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				return fmt.Errorf("an older LocalSites service (pid %d) is still running; restart the Mac or quit it, then open LocalSites again", pid)
			}
			time.Sleep(100 * time.Millisecond)
		}
		log.Printf("stopped an older LocalSites service (pid %d)", pid)
	}
	return nil
}
