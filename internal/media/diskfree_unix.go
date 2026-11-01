//go:build !windows

package media

import "syscall"

// diskFree reports the bytes available to unprivileged users on the filesystem
// that holds directory.
func diskFree(directory string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(directory, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}
