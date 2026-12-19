//go:build !windows

package platform

import "syscall"

// FreeDisk is the space left for the person on the disk that holds dir. ok is false when it can't be told.
func FreeDisk(dir string) (bytes int64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}
