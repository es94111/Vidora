//go:build !windows

package archive

import "syscall"

// diskFree reports the free bytes on the filesystem holding path. ok is false
// when the platform cannot answer, in which case the pre-flight size check is
// skipped and the producer reports any real shortfall.
func diskFree(path string) (int64, bool) {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(path, &stats); err != nil {
		return 0, false
	}
	return int64(stats.Bavail) * int64(stats.Bsize), true
}
