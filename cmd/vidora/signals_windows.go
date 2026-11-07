//go:build windows

package main

import "context"

// deploySignalTarget is a no-op on Windows: deployment targets the Linux NAS
// and Windows keeps the single-process behaviour of the other stubs.
type deploySignalTarget struct{}

func newDeploySignalTarget() *deploySignalTarget { return &deploySignalTarget{} }

func (t *deploySignalTarget) set(drain, activate func()) {}

// forwardDeploySignals keeps the shared call shape.
func forwardDeploySignals(ctx context.Context, drain, activate func()) {}
