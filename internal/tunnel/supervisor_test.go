package tunnel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSource is a mutable ConfigSource.
type fakeSource struct {
	mu  sync.Mutex
	cfg Config
	err error
}

func (f *fakeSource) Config(context.Context) (Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg, f.err
}

func (f *fakeSource) set(cfg Config, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cfg, f.err = cfg, err
}

// fakeHealth is a HealthChecker with a switchable result.
type fakeHealth struct {
	mu    sync.Mutex
	err   error
	calls int
}

func (f *fakeHealth) check(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.err
}

func (f *fakeHealth) set(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// fakeChild is a childHandle factory product: done closes on stop or on
// a simulated self-exit.
type fakeChild struct {
	done      chan struct{}
	stopCalls int
	once      sync.Once
}

func (c *fakeChild) stop() {
	c.once.Do(func() {
		c.stopCalls++
		close(c.done)
	})
}

// fakeStarter records every start and hands out controllable children.
type fakeStarter struct {
	mu       sync.Mutex
	starts   []string // tokens, in start order
	children []*fakeChild
	err      error
}

func (f *fakeStarter) start(_ string, token string) (*childHandle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	child := &fakeChild{done: make(chan struct{})}
	f.starts = append(f.starts, token)
	f.children = append(f.children, child)
	return &childHandle{done: child.done, stop: child.stop}, nil
}

func (f *fakeStarter) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.starts)
}

func newTestSupervisor(source *fakeSource, health *fakeHealth, starter *fakeStarter) *Supervisor {
	sup := NewSupervisor(source, health.check)
	sup.BinaryPath = "/fake/cloudflared"
	sup.starter = starter.start
	// Most supervisor tests exercise an active-role process; the
	// eligibility gate itself has dedicated tests below.
	sup.SetEligible(true)
	return sup
}

func enabledSource() *fakeSource {
	return &fakeSource{cfg: Config{Enabled: true, Token: "token-a"}}
}

// runToRunning ticks a healthy enabled supervisor until cloudflared is up.
func runToRunning(t *testing.T, sup *Supervisor) {
	t.Helper()
	for range 5 {
		sup.Tick(context.Background())
		if state, _ := sup.State(); state == StateRunning {
			return
		}
	}
	state, lastErr := sup.State()
	t.Fatalf("supervisor never reached running: state=%q err=%q", state, lastErr)
}

func TestDisabledNeverStarts(t *testing.T) {
	source := &fakeSource{cfg: Config{Enabled: false}}
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	sup.Tick(context.Background())
	if state, _ := sup.State(); state != StateDisabled {
		t.Fatalf("state = %q, want disabled", state)
	}
	if starter.startCount() != 0 {
		t.Fatal("disabled tunnel must never start cloudflared")
	}
}

func TestHealthGateDelaysStartUntilRecoverThreshold(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)

	sup.Tick(context.Background()) // first healthy pass: streak 1 < 2
	if starter.startCount() != 0 {
		t.Fatal("one healthy pass must not start cloudflared yet")
	}
	sup.Tick(context.Background()) // second consecutive pass: start
	if starter.startCount() != 1 {
		t.Fatalf("starts = %d, want 1", starter.startCount())
	}
	if state, _ := sup.State(); state != StateRunning {
		t.Fatalf("state = %q, want running", state)
	}
}

func TestUnhealthySuspendsAfterFailThreshold(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	runToRunning(t, sup)
	child := starter.children[0]

	health.set(errors.New("readyz 503"))
	sup.Tick(context.Background())
	sup.Tick(context.Background())
	if state, _ := sup.State(); state != StateRunning {
		t.Fatalf("two failures must keep the tunnel up, state = %q", state)
	}
	sup.Tick(context.Background()) // third consecutive failure: suspend
	if state, _ := sup.State(); state != StateSuspendedUnhealthy {
		t.Fatalf("state = %q, want suspended-unhealthy", state)
	}
	if child.stopCalls != 1 {
		t.Fatalf("child stop calls = %d, want 1", child.stopCalls)
	}
}

func TestRecoveryRestartsAfterRecoverThreshold(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	runToRunning(t, sup)

	health.set(errors.New("readyz 503"))
	for range 3 {
		sup.Tick(context.Background())
	}
	if state, _ := sup.State(); state != StateSuspendedUnhealthy {
		t.Fatalf("state = %q, want suspended-unhealthy", state)
	}
	health.set(nil)
	sup.Tick(context.Background()) // one pass is not enough
	if starter.startCount() != 1 {
		t.Fatal("one healthy pass must not restart cloudflared")
	}
	sup.Tick(context.Background())
	if starter.startCount() != 2 {
		t.Fatalf("starts = %d, want 2 after recovery", starter.startCount())
	}
	if state, _ := sup.State(); state != StateRunning {
		t.Fatalf("state = %q, want running", state)
	}
}

func TestEnabledWithoutTokenIsError(t *testing.T) {
	source := &fakeSource{cfg: Config{Enabled: true}}
	sup := newTestSupervisor(source, &fakeHealth{}, &fakeStarter{})
	sup.Tick(context.Background())
	state, lastErr := sup.State()
	if state != StateError || !strings.Contains(lastErr, "token") {
		t.Fatalf("state = %q err = %q, want token error", state, lastErr)
	}
}

func TestConfigErrorStopsChildAndReportsError(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	runToRunning(t, sup)

	source.set(Config{}, errors.New("database gone"))
	sup.Tick(context.Background())
	if state, _ := sup.State(); state != StateError {
		t.Fatalf("state = %q, want error", state)
	}
	if starter.children[0].stopCalls != 1 {
		t.Fatal("config failure must stop the child (fail closed)")
	}
}

func TestMissingBinaryIsErrorNotCrash(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no cloudflared anywhere
	source := enabledSource()
	sup := NewSupervisor(source, (&fakeHealth{}).check)
	sup.SetEligible(true)
	// BinaryPath left empty on purpose: LookPath must fail cleanly.
	for range 3 {
		sup.Tick(context.Background())
	}
	state, lastErr := sup.State()
	if state != StateError || !strings.Contains(lastErr, "cloudflared") {
		t.Fatalf("state = %q err = %q, want cloudflared-missing error", state, lastErr)
	}
}

func TestTokenRotationRestartsChild(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	runToRunning(t, sup)

	source.set(Config{Enabled: true, Token: "token-b"}, nil)
	sup.Tick(context.Background())
	if starter.startCount() != 2 || starter.starts[1] != "token-b" {
		t.Fatalf("starts = %v, want restart with token-b", starter.starts)
	}
	if starter.children[0].stopCalls != 1 {
		t.Fatal("rotated child must be stopped")
	}
}

func TestChildSelfExitRestarts(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	runToRunning(t, sup)

	close(starter.children[0].done) // cloudflared died on its own
	sup.Tick(context.Background())
	if starter.startCount() != 2 {
		t.Fatalf("starts = %d, want a relaunch after self-exit", starter.startCount())
	}
	if state, _ := sup.State(); state != StateRunning {
		t.Fatalf("state = %q, want running", state)
	}
}

func TestStopTerminatesChild(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	runToRunning(t, sup)
	sup.Stop()
	if starter.children[0].stopCalls != 1 {
		t.Fatal("Stop must terminate the child")
	}
	if state, _ := sup.State(); state != StateStopped {
		t.Fatalf("state = %q, want stopped", state)
	}
	sup.Stop() // idempotent
}

// TestExecStarterWithFakeCloudflared runs the real child-process path
// against a shell-script stand-in: the token must reach the child via
// TUNNEL_TOKEN and must NOT appear in argv, and Stop must kill it.
func TestExecStarterWithFakeCloudflared(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "record.txt")
	script := filepath.Join(dir, "cloudflared")
	content := "#!/bin/sh\n" +
		"printf 'args:%s\\n' \"$*\" >> " + record + "\n" +
		"printf 'env:%s\\n' \"$TUNNEL_TOKEN\" >> " + record + "\n" +
		"trap 'exit 0' TERM\n" +
		"while true; do sleep 1; done\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}

	source := enabledSource()
	source.set(Config{Enabled: true, Token: "secret-token-123"}, nil)
	sup := NewSupervisor(source, (&fakeHealth{}).check)
	sup.SetEligible(true)
	sup.BinaryPath = script
	runToRunning(t, sup)

	// State flips to running the moment the child is spawned, and the
	// script appends its args and env lines in two separate writes:
	// poll until BOTH lines have landed instead of reading the file
	// the moment it exists (reading between the two appends was the
	// macOS CI flake: args present, env line not yet written).
	var got string
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(record)
		if err == nil {
			got = string(raw)
			if strings.Contains(got, "args:") && strings.Contains(got, "env:") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("child record never completed (args+env): content %q, err %v", got, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The full argument sequence, in order: --no-autoupdate is a
	// tunnel-level flag and must precede the run subcommand, or real
	// cloudflared exits immediately.
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 2 || lines[0] != "args:tunnel --no-autoupdate run" {
		t.Fatalf("child argv = %q, want exactly `tunnel --no-autoupdate run`", got)
	}
	if strings.Contains(lines[0], "secret-token-123") {
		t.Fatalf("token leaked into argv: %q", got)
	}
	if lines[1] != "env:secret-token-123" {
		t.Fatalf("token missing from child env: %q", got)
	}

	sup.Stop()
	// The child must be gone: its record file gets no new lines and the
	// supervisor reports stopped. Give the SIGTERM a moment to land.
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if state, _ := sup.State(); state == StateStopped {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("supervisor did not stop")
}

// TestStopDuringStartKillsChild pins the Stop/reconcile race: when Stop
// returns while a reconcile is still inside the starter, the child that
// launch produces must be killed immediately — never published — and
// the supervisor must not end up running, or the tunnel would keep
// accepting traffic throughout shutdown.
func TestStopDuringStartKillsChild(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	child := &fakeChild{done: make(chan struct{})}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	sup := NewSupervisor(source, health.check)
	sup.SetEligible(true)
	sup.BinaryPath = "/fake/cloudflared"
	sup.RecoverThreshold = 1
	sup.starter = func(_, _ string) (*childHandle, error) {
		once.Do(func() { close(entered) })
		<-release
		return &childHandle{done: child.done, stop: child.stop}, nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sup.Tick(context.Background())
	}()
	<-entered  // the reconcile is inside the starter now
	sup.Stop() // must return without waiting for the starter
	close(release)
	<-done
	if child.stopCalls != 1 {
		t.Fatalf("child stopCalls = %d, want 1 (killed right after its blocked start)", child.stopCalls)
	}
	sup.mu.Lock()
	proc := sup.proc
	sup.mu.Unlock()
	if proc != nil {
		t.Fatal("supervisor published a child after Stop")
	}
	if state, _ := sup.State(); state == StateRunning {
		t.Fatalf("state = %q after Stop raced a start, want not running", state)
	}
}

// TestIneligibleByDefaultNeverStarts pins the fail-closed default: a
// supervisor nobody opted into the active role for must never launch
// cloudflared, however healthy and enabled it is.
func TestIneligibleByDefaultNeverStarts(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := NewSupervisor(source, health.check)
	sup.BinaryPath = "/fake/cloudflared"
	sup.starter = starter.start
	// Deliberately no SetEligible(true).
	for range 3 {
		sup.Tick(context.Background())
	}
	if starter.startCount() != 0 {
		t.Fatal("ineligible supervisor must never start cloudflared")
	}
	if state, _ := sup.State(); state != StateIneligible {
		t.Fatalf("state = %q, want %q", state, StateIneligible)
	}
}

// TestEligibilityToggleStopsAndResumes pins the role-transition
// behaviour main.go wires to the deploy signals: losing eligibility
// stops the child at once and blocks restarts; regaining it lets the
// health gate bring the child back.
func TestEligibilityToggleStopsAndResumes(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	runToRunning(t, sup)
	child := starter.children[0]

	sup.SetEligible(false) // SIGUSR1: role drains
	if child.stopCalls != 1 {
		t.Fatal("losing eligibility must stop cloudflared immediately")
	}
	if state, _ := sup.State(); state != StateIneligible {
		t.Fatalf("state = %q, want %q", state, StateIneligible)
	}
	for range 3 {
		sup.Tick(context.Background())
	}
	if starter.startCount() != 1 {
		t.Fatal("ineligible supervisor restarted cloudflared")
	}

	sup.SetEligible(true) // SIGUSR2: role activates again
	runToRunning(t, sup)
	if starter.startCount() != 2 {
		t.Fatalf("starts = %d, want 2 after re-activation", starter.startCount())
	}
}

// blockingSource never answers until its context ends, standing in for
// a settings read wedged behind an unresponsive PostgreSQL.
type blockingSource struct{}

func (blockingSource) Config(ctx context.Context) (Config, error) {
	<-ctx.Done()
	return Config{}, ctx.Err()
}

// TestConfigReadTimeoutStopsChild pins the bounded settings read: when
// the config read overruns its timeout the reconcile fails closed —
// promptly, and with the running child stopped — instead of stalling
// ahead of the health gate forever.
func TestConfigReadTimeoutStopsChild(t *testing.T) {
	source := enabledSource()
	health := &fakeHealth{}
	starter := &fakeStarter{}
	sup := newTestSupervisor(source, health, starter)
	runToRunning(t, sup)
	child := starter.children[0]

	sup.ConfigTimeout = 50 * time.Millisecond
	sup.Source = blockingSource{}
	start := time.Now()
	sup.Tick(context.Background())
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("reconcile took %v with a wedged config source, want it bounded", elapsed)
	}
	select {
	case <-child.done:
	default:
		t.Fatal("child kept running after the config read timed out")
	}
	if state, _ := sup.State(); state != StateError {
		t.Fatalf("state = %q, want %q", state, StateError)
	}
}
