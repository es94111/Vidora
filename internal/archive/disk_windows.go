//go:build windows

package archive

import "syscall"

// diskFree reports the free bytes on the volume holding path.
func diskFree(path string) (int64, bool) {
	var available, total, free uint64
	pointer, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	if err := syscall.GetDiskFreeSpaceEx(pointer, &available, &total, &free); err != nil {
		return 0, false
	}
	return int64(available), true
}
