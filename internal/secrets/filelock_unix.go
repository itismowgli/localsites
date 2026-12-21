//go:build unix

package secrets

import (
	"os"
	"path/filepath"
	"syscall"
)

// fileLock returns a function that takes an exclusive lock on <dir>/secrets.lock (between processes).
func fileLock(dir string) func() (func(), error) {
	return func() (func(), error) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(filepath.Join(dir, "secrets.lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
		return func() { f.Close() }, nil // closing releases the lock
	}
}
