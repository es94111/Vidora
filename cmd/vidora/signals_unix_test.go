//go:build !windows

package main

import (
	"testing"
	"time"
)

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

// TestDeploySignalSetWaitsForInFlightTransition pins the shutdown barrier: the
// deferred un-wire in run() must not return while a transition is still
// running, so the job pool is never stopped mid-transition and never restarted
// after its Stop.
func TestDeploySignalSetWaitsForInFlightTransition(t *testing.T) {
	target := newDeploySignalTarget()
	running := make(chan struct{})
	release := make(chan struct{})
	target.set(func() {}, func() {
		close(running)
		<-release
	})
	go target.dispatch(1)
	<-running

	rewired := make(chan struct{})
	go func() {
		target.set(func() {}, func() {})
		close(rewired)
	}()
	select {
	case <-rewired:
		t.Fatal("set returned while a transition was still running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-rewired:
	case <-time.After(2 * time.Second):
		t.Fatal("set did not return after the transition finished")
	}
}
