package daemon

import (
	"os/exec"
	"testing"
)

func TestStoppedFromOutside(t *testing.T) {
	for msg, want := range map[string]bool{
		"signal: terminated": true, "signal: interrupt": true, "signal: hangup": true,
		"signal: segmentation fault": false, "signal: abort trap": false, "signal: killed": false,
		"exit status 1": false, "exited": false,
	} {
		if got := stoppedFromOutside(msg); got != want {
			t.Errorf("%q: %v, want %v", msg, got, want)
		}
	}
	// the text really is what the supervisor records for a terminated process
	cmd := exec.Command("sh", "-c", "kill -TERM $$")
	if err := cmd.Run(); err == nil || !stoppedFromOutside(err.Error()) {
		t.Errorf("a process ended by SIGTERM gives %v", err)
	}
}
