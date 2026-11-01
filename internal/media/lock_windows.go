//go:build windows

package media

import "os"

// tryLock always succeeds on Windows: the in-process pending set is the only
// guard, which matches the single-process deployment model.
func tryLock(file *os.File) (bool, error) { return true, nil }

func unlock(file *os.File) {}
