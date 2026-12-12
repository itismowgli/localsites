//go:build !windows

package daemon

import (
	"os"
	"syscall"
)

// tryLock takes an exclusive lock on f without waiting; the system drops it when the process exits.
func tryLock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
