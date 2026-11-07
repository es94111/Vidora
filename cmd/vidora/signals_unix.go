//go:build !windows

package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// forwardDeploySignals routes the deployment controller's role transitions to
// the job pool: SIGUSR1 drains (stop taking new work, finish what is running)
// and SIGUSR2 activates (adopt queued work). Signals are the hook on purpose —
// no HTTP surface, no auth questions, and the controller already reaches the
// container runtime (plan PR-08).
func forwardDeploySignals(ctx context.Context, drain, activate func()) {
	channel := make(chan os.Signal, 4)
	signal.Notify(channel, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		defer signal.Stop(channel)
		for {
			select {
			case <-ctx.Done():
				return
			case received := <-channel:
				switch received {
				case syscall.SIGUSR1:
					drain()
				case syscall.SIGUSR2:
					activate()
				}
			}
		}
	}()
}
