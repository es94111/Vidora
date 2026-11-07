//go:build !windows

package main

import "testing"

// TestDeploySignalTargetReplaysPendingTransition pins review NEW-1: a role
// signal arriving before the job pool exists is recorded and applied once the
// handlers are wired — never lost, and never a bare terminate.
func TestDeploySignalTargetReplaysPendingTransition(t *testing.T) {
	target := newDeploySignalTarget()
	drained, activated := 0, 0
	drain := func() { drained++ }
	activate := func() { activated++ }

	// Boot window: the signal arrives before wiring.
	target.dispatch(1)
	if drained != 0 || activated != 0 {
		t.Fatalf("early transition ran unwired handlers: %d/%d", drained, activated)
	}

	// Wiring replays exactly the pending transition once.
	target.set(drain, activate)
	if drained != 0 || activated != 1 {
		t.Fatalf("replay = %d/%d, want 0/1", drained, activated)
	}

	// Later signals run immediately and do not replay again.
	target.dispatch(-1)
	target.set(drain, activate)
	if drained != 1 || activated != 1 {
		t.Fatalf("post-wire = %d/%d, want 1/1", drained, activated)
	}
}
