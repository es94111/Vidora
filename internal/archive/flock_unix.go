//go:build !windows

package archive

import (
	"os"
	"syscall"
)

// flock takes an advisory lock on stream. It reports false when the lock is
// held elsewhere and nonBlocking is set, so callers can degrade instead of
// waiting behind another process.
func flock(stream *os.File, exclusive, nonBlocking bool) (bool, error) {
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	if nonBlocking {
		mode |= syscall.LOCK_NB
	}
	err := syscall.Flock(int(stream.Fd()), mode)
	if err == nil {
		return true, nil
	}
	if err == syscall.EWOULDBLOCK || err == syscall.EAGAIN {
		return false, nil
	}
	return false, err
}

func unlockFile(stream *os.File) {
	_ = syscall.Flock(int(stream.Fd()), syscall.LOCK_UN)
}
