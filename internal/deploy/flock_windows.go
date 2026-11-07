//go:build windows

package deploy

import "os"

// tryFlock always succeeds on Windows: deployment runs on the Linux NAS, and
// the single-operator fallback matches the other packages' Windows stubs.
func tryFlock(file *os.File) (bool, error) { return true, nil }

func unflock(file *os.File) {}
