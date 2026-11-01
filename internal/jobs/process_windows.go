//go:build windows

package jobs

import (
	"errors"
	"syscall"
)

const stillActive = 259

// processAlive opens the process, matching the Win32 probe Python uses because
// signal 0 sends a console event on Windows instead of checking existence.
func processAlive(pid int) bool {
	const processQueryLimitedInformation = 0x1000
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		// Access denied: conservatively treat the worker as alive.
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(handle)
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil {
		return true
	}
	return code == stillActive
}
