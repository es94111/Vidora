//go:build !windows

package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// deploySignalTarget routes the deployment controller's role transitions to
// the job pool and the runtime duties: SIGUSR1 drains (stop taking new work,
// finish what is running) and SIGUSR2 activates (adopt queued work). Signals
// are the hook on purpose — no HTTP surface, no auth questions, and the
// controller already reaches the container runtime (plan PR-08).
//
// The handler is registered at the very top of run(): until then SIGUSR1/2
// keep their default disposition, which terminates the process — and the
// deploy-recover one-shot legitimately signals colours mid-boot (review
// NEW-1). Transitions that arrive before the target is wired are recorded and
// replayed once it is, so a boot-window activation is never lost.
type deploySignalTarget struct {
	mu       sync.Mutex
	drain    func()
	activate func()
	pending  int // -1 drain, 1 activate, 0 none; replayed on set
}

func newDeploySignalTarget() *deploySignalTarget {
	target := &deploySignalTarget{}
	channel := make(chan os.Signal, 8)
	signal.Notify(channel, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		defer signal.Stop(channel)
		for received := range channel {
			// A panic during a role transition must not end the process
			// (審查 B10); the next signal still dispatches.
			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						log.Printf("部署信號處理發生未預期錯誤：%v", recovered)
					}
				}()
				switch received {
				case syscall.SIGUSR1:
					target.dispatch(-1)
				case syscall.SIGUSR2:
					target.dispatch(1)
				}
			}()
		}
	}()
	return target
}

// dispatch applies one transition now or records it until set wires the real
// handlers.
func (t *deploySignalTarget) dispatch(role int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	drain, activate := t.drain, t.activate
	if drain == nil || activate == nil {
		t.pending = role
		return
	}
	t.run(role)
}

func (t *deploySignalTarget) run(role int) {
	if role < 0 {
		t.drain()
	} else if role > 0 {
		t.activate()
	}
}

// set wires the real handlers and replays one pending transition.
func (t *deploySignalTarget) set(drain, activate func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.drain, t.activate = drain, activate
	if t.pending != 0 {
		role := t.pending
		t.pending = 0
		t.run(role)
	}
}

// forwardDeploySignalsCompat keeps the ctx-based shape used by tests and the
// Windows stub: it wires a fresh target with the handlers immediately.
func forwardDeploySignals(ctx context.Context, drain, activate func()) {
	newDeploySignalTarget().set(drain, activate)
}
