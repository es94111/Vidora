//go:build windows

package main

import "context"

// forwardDeploySignals is a no-op on Windows: deployment targets the Linux NAS
// and Windows keeps the single-process behaviour of the other stubs.
func forwardDeploySignals(ctx context.Context, drain, activate func()) {}
