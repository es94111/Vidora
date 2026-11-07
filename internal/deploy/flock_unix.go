//go:build !windows

package deploy

import (
	"os"
	"syscall"
)

// tryFlock takes the advisory lock without blocking and reports whether it was
// acquired. The lock dies with the process, so a crashed controller never
// wedges future runs.
func tryFlock(file *os.File) (bool, error) {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if err == syscall.EWOULDBLOCK || err == syscall.EAGAIN {
		return false, nil
	}
	return false, err
}

func unflock(file *os.File) {
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}
