package platform

import (
	"syscall"
	"unsafe"
)

// FreeDisk is the space left for the person on the disk that holds dir. ok is false when it can't be told.
func FreeDisk(dir string) (bytes int64, ok bool) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW").Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&bytes)), 0, 0)
	return bytes, r != 0
}
