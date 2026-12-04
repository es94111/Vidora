package tunnel

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// exitChild is a fake child the test can kill with a chosen exit
// error, standing in for cloudflared dying on its own (a rejected
// token, a crash) rather than being stopped by the supervisor.
type exitChild struct {
	done chan struct{}
	once sync.Once
}

func (c *exitChild) stop() {
	c.once.Do(func() { close(c.done) })
}

// exitStarter hands out exitChildren and remembers the handles so a
// test can record an exit error before closing done — the same
// happens-before edge the real starter gets from cmd.Wait.
type exitStarter struct {
	mu       sync.Mutex
	handles  []*childHandle
	children []*exitChild
}

func (f *exitStarter) start(_ string, _ string) (*childHandle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	child := &exitChild{done: make(chan struct{})}
	handle := &childHandle{done: child.done, stop: child.stop}
	f.handles = append(f.handles, handle)
	f.children = append(f.children, child)
	return handle, nil
}

func (f *exitStarter) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.handles)
}

// kill makes child i exit on its own with err.
func (f *exitStarter) kill(i int, err error) {
	f.mu.Lock()
	handle, child := f.handles[i], f.children[i]
	f.mu.Unlock()
	handle.err = err
	child.stop()
}

// TestChildExitErrorSurvivesRepeatedRestarts pins the panel-honesty
// contract: when cloudflared keeps dying (e.g. Cloudflare rejects the
// token), each relaunch used to clear the recorded exit error and
// report a clean "running", so the panel showed a healthy tunnel that
// never actually connected. The exit error must now survive every
// relaunch attempt until a child proves stable.
func TestChildExitErrorSurvivesRepeatedRestarts(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &exitStarter{}
	sup := NewSupervisor(source, health.check)
	sup.BinaryPath = "/fake/cloudflared"
	sup.starter = starter.start
	sup.SetEligible(true)
	runToRunning(t, sup)

	exitErr := errors.New("exit status 1: tunnel token rejected")
	for round := range 3 {
		starter.kill(round, exitErr)
		sup.Tick(context.Background()) // notices the exit, relaunches at once
		if got := starter.startCount(); got != round+2 {
			t.Fatalf("round %d: starts = %d, want %d (a relaunch per exit)", round, got, round+2)
		}
		state, lastErr := sup.State()
		if !strings.Contains(lastErr, "token rejected") {
			t.Fatalf("round %d: lastError = %q, want the exit error retained across the relaunch", round, lastErr)
		}
		if state != StateRunning {
			t.Fatalf("round %d: state = %q, want running (replacement is up, error still shown)", round, state)
		}
		// One more healthy tick with the replacement barely alive
		// must not clear the error either.
		sup.Tick(context.Background())
		if _, lastErr := sup.State(); !strings.Contains(lastErr, "token rejected") {
			t.Fatalf("round %d: lastError = %q after another tick, want the exit error retained", round, lastErr)
		}
	}
}

// TestChildExitErrorClearsAfterStableWindow pins the recovery side:
// once a relaunched child stays alive past the stability window, the
// recorded exit error is absolved and the panel goes back to a clean
// running state.
func TestChildExitErrorClearsAfterStableWindow(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &exitStarter{}
	sup := NewSupervisor(source, health.check)
	sup.BinaryPath = "/fake/cloudflared"
	sup.starter = starter.start
	sup.StableWindow = 40 * time.Millisecond
	sup.SetEligible(true)
	runToRunning(t, sup)

	starter.kill(0, errors.New("exit status 1: boom"))
	sup.Tick(context.Background()) // relaunch; error retained
	if _, lastErr := sup.State(); !strings.Contains(lastErr, "boom") {
		t.Fatalf("lastError = %q, want the exit error right after relaunch", lastErr)
	}
	sup.Tick(context.Background()) // replacement alive, but not yet stable
	if _, lastErr := sup.State(); !strings.Contains(lastErr, "boom") {
		t.Fatalf("lastError = %q, want the exit error until the stability window passes", lastErr)
	}

	time.Sleep(80 * time.Millisecond) // replacement outlives the window
	sup.Tick(context.Background())
	state, lastErr := sup.State()
	if state != StateRunning || lastErr != "" {
		t.Fatalf("state = %q lastError = %q, want a clean running state after a stable child", state, lastErr)
	}
}
