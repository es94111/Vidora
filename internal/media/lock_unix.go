//go:build !windows

package media

import (
	"os"
	"syscall"
)

// tryLock takes an exclusive advisory lock without blocking. It reports
// whether the lock was acquired, so a second encoder can back off instead of
// piling up.
func tryLock(file *os.File) (bool, error) {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if err == syscall.EWOULDBLOCK || err == syscall.EAGAIN {
		return false, nil
	}
	return false, err
}

func unlock(file *os.File) {
	syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}
