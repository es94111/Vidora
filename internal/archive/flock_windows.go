//go:build windows

package archive

import "os"

// flock always succeeds on Windows: the in-process lock is the only guard,
// matching the single-server deployment model the Python server assumes.
func flock(stream *os.File, exclusive, nonBlocking bool) (bool, error) { return true, nil }

func unlockFile(stream *os.File) {}
