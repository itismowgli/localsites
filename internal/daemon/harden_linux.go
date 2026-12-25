package daemon

import (
	"log"

	"golang.org/x/sys/unix"
)

// hideMemory stops the person's other programs from reading this process's memory, where passwords and keys
// are, and keeps them out of core dumps. Programs started from here are not affected (exec resets it).
func hideMemory() {
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		log.Printf("couldn't close the service's memory to other programs: %v", err)
	}
}
