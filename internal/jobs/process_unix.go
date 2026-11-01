//go:build !windows

package jobs

import (
	"errors"
	"syscall"
)

// processAlive probes with signal 0, matching os.kill(pid, 0) on POSIX.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	// Access denied means the process exists but belongs to another user.
	return errors.Is(err, syscall.EPERM)
}
