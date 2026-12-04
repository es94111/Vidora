package tunnel

import (
	"context"
	"fmt"
	"os/exec"
	"sync"
	"time"
)

// Supervisor states, reported verbatim on the admin panel.
const (
	// StateDisabled: the integration is switched off; no cloudflared.
	StateDisabled = "disabled"
	// StateRunning: cloudflared is up and the local health gate passes.
	StateRunning = "running"
	// StateSuspendedUnhealthy: enabled, but the local health gate has
	// failed often enough that cloudflared was stopped on purpose —
	// the whole point of the integration: a sick Vidora must take its
	// tunnel replica down with it, so Cloudflare's edge stops sending
	// this instance traffic and the healthy replica takes over.
	StateSuspendedUnhealthy = "suspended-unhealthy"
	// StateStopped: enabled, but cloudflared is not running (waiting
	// for the health gate, or the supervisor was stopped).
	StateStopped = "stopped"
	// StateIneligible: enabled, but this process's deployment role is
	// not active (candidate or draining), so it must not join the
	// public tunnel — its worker pool is deliberately drained and
	// public requests belong on the active instance. Eligibility is
	// driven by SetEligible from main.go's role wiring.
	StateIneligible = "ineligible"
	// StateError: enabled but unusable (no token, cloudflared binary
	// missing, child failed to start). Vidora itself keeps running.
	StateError = "error"
)

// Health gate defaults: check the local /readyz every 10 seconds, stop
// cloudflared after 3 consecutive failures, restart it after 2
// consecutive passes.
const (
	DefaultHealthInterval   = 10 * time.Second
	DefaultFailThreshold    = 3
	DefaultRecoverThreshold = 2
	// DefaultConfigTimeout bounds one settings read per reconcile. The
	// read goes to the database (and the seal opener); an unbounded read
	// on a wedged PostgreSQL would stall the loop before it ever
	// reaches the health gate, leaving a stale cloudflared up.
	DefaultConfigTimeout = 5 * time.Second
	// DefaultStableWindow is how long a relaunched cloudflared must
	// stay alive before a previous child failure counts as recovered.
	// Merely spawning a replacement proves nothing — a rejected token
	// kills the child again within moments — so the exit error stays
	// on the panel until a child survives this window (three health
	// intervals at the default cadence).
	DefaultStableWindow = 30 * time.Second
	childStopGrace      = 5 * time.Second
)

// HealthChecker reports whether this Vidora instance is fit to serve:
// nil means healthy. Production wires it to the local in-process
// /readyz endpoint (database, schema and data mount checks), never to
// /healthz (which only proves the process is alive) and never to a
// public URL.
type HealthChecker func(ctx context.Context) error

// ConfigSource supplies the supervisor's settings view; *Service is the
// production implementation.
type ConfigSource interface {
	Config(ctx context.Context) (Config, error)
}

// childHandle is one running cloudflared process. done closes when the
// process exits and err then holds its exit result.
type childHandle struct {
	done chan struct{}
	err  error
	stop func()
}

// starterFunc launches cloudflared for one token. It is a field so tests
// can substitute a fake child; production uses execStarter.
type starterFunc func(binaryPath, token string) (*childHandle, error)

// Supervisor owns the cloudflared child process and the health gate
// around it. The zero-value knobs fall back to the Default* constants,
// so tests can shrink the interval and thresholds.
type Supervisor struct {
	Source ConfigSource
	Health HealthChecker

	// BinaryPath pins the cloudflared executable; empty resolves
	// "cloudflared" on PATH at every start attempt.
	BinaryPath string

	Interval         time.Duration
	FailThreshold    int
	RecoverThreshold int

	// ConfigTimeout bounds the settings read at the top of each
	// reconcile; zero falls back to DefaultConfigTimeout.
	ConfigTimeout time.Duration

	// StableWindow is how long a child must stay alive before a
	// previous child failure is cleared as recovered; zero falls back
	// to DefaultStableWindow.
	StableWindow time.Duration

	// Logf receives lifecycle lines (start/stop/health transitions).
	// The token is never passed to it.
	Logf func(format string, args ...any)

	starter starterFunc

	mu              sync.Mutex
	state           string
	lastError       string
	healthyStreak   int
	unhealthyStreak int
	proc            *childHandle
	startedToken    string
	// childStartedAt is when the current child was published; the
	// stability window is measured from it.
	childStartedAt time.Time
	// unprovenErr is the latest child failure (self-exit or start
	// failure) that no stable child has absolved yet. It survives
	// relaunch attempts — spawning a replacement is not evidence the
	// tunnel works — and is cleared only when a child stays alive
	// past StableWindow, or when a deliberate state reset (disabled,
	// ineligible) clears the panel error anyway.
	unprovenErr string
	// eligible is the deployment-role gate: only an active-role
	// process may join the tunnel. It defaults to false (fail closed)
	// and main.go sets it from the role gates before Start, then keeps
	// it in step with the runtime role-transition signals.
	eligible bool

	reconcileMu sync.Mutex
	cancel      context.CancelFunc
	wake        chan struct{}
	stopped     bool
}

// SetEligible applies the deployment-role gate. Losing eligibility
// stops cloudflared immediately — a candidate or draining instance
// must leave the tunnel the moment its role changes, not at the next
// health tick — and no child is (re)started while ineligible.
// Regaining eligibility only pokes the loop: the health gate still
// decides when the child comes back. SetEligible is safe to call
// before Start (the first reconcile honours it) and after Stop (it can
// never resurrect a child: reconcile refuses to start one once
// stopped).
func (s *Supervisor) SetEligible(eligible bool) {
	s.mu.Lock()
	changed := s.eligible != eligible
	s.eligible = eligible
	running := s.cancel != nil && !s.stopped
	s.mu.Unlock()
	if !changed {
		return
	}
	if !eligible {
		s.stopProc()
		s.mu.Lock()
		if s.state == StateRunning {
			s.state = StateIneligible
			s.lastError = ""
			s.unprovenErr = ""
		}
		s.mu.Unlock()
		s.logf("部署角色非 active，cloudflared 已停止且不參與 tunnel")
		return
	}
	s.logf("部署角色為 active，恢復參與 tunnel（仍受本機健康檢查把關）")
	if running {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

func (s *Supervisor) isEligible() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.eligible
}

// NewSupervisor builds a supervisor with the production child starter.
// The supervisor starts out ineligible: the caller must opt in with
// SetEligible(true) (main.go does so only for the active deployment
// role) before any reconcile will launch cloudflared.
func NewSupervisor(source ConfigSource, health HealthChecker) *Supervisor {
	sup := &Supervisor{
		Source: source,
		Health: health,
		state:  StateStopped,
		wake:   make(chan struct{}, 1),
	}
	sup.starter = func(binaryPath, token string) (*childHandle, error) {
		return startCloudflared(binaryPath, token, sup.logf)
	}
	return sup
}

func (s *Supervisor) interval() time.Duration {
	if s.Interval > 0 {
		return s.Interval
	}
	return DefaultHealthInterval
}

func (s *Supervisor) failThreshold() int {
	if s.FailThreshold > 0 {
		return s.FailThreshold
	}
	return DefaultFailThreshold
}

func (s *Supervisor) stableWindow() time.Duration {
	if s.StableWindow > 0 {
		return s.StableWindow
	}
	return DefaultStableWindow
}

func (s *Supervisor) configTimeout() time.Duration {
	if s.ConfigTimeout > 0 {
		return s.ConfigTimeout
	}
	return DefaultConfigTimeout
}

func (s *Supervisor) recoverThreshold() int {
	if s.RecoverThreshold > 0 {
		return s.RecoverThreshold
	}
	return DefaultRecoverThreshold
}

func (s *Supervisor) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// State reports the current state and the last error worth showing an
// administrator ("" when there is nothing to complain about).
func (s *Supervisor) State() (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.lastError
}

func (s *Supervisor) setState(state, lastError string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state
	s.lastError = lastError
}

// Start begins the health-check loop in the background. The first
// reconcile runs immediately; later ones run every Interval and on
// Refresh. Start is idempotent.
func (s *Supervisor) Start(ctx context.Context) {
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return
	}
	loopCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.stopped = false
	s.mu.Unlock()
	go func() {
		ticker := time.NewTicker(s.interval())
		defer ticker.Stop()
		s.reconcile(loopCtx)
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticker.C:
				s.reconcile(loopCtx)
			case <-s.wake:
				s.reconcile(loopCtx)
			}
		}
	}()
}

// Refresh asks for an out-of-cycle reconcile: asynchronously when the
// loop is running, synchronously when it is not (settings edits in
// tests and skeleton deployments still take visible effect).
func (s *Supervisor) Refresh(ctx context.Context) {
	s.mu.Lock()
	running := s.cancel != nil && !s.stopped
	s.mu.Unlock()
	if running {
		select {
		case s.wake <- struct{}{}:
		default:
		}
		return
	}
	s.reconcile(ctx)
}

// Tick runs one health check and reconcile step synchronously. The
// production loop calls it on the ticker; tests call it directly.
func (s *Supervisor) Tick(ctx context.Context) { s.reconcile(ctx) }

// Stop ends the loop and terminates cloudflared. It runs before the
// HTTP server shuts down (main.go), so the replica leaves the tunnel
// before the service stops answering. Stop is idempotent.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.stopped = true
	s.mu.Unlock()
	s.stopProc()
	s.mu.Lock()
	if s.state != StateDisabled {
		s.state = StateStopped
	}
	s.mu.Unlock()
}

// stopProc terminates the current child, if any, and forgets it.
func (s *Supervisor) stopProc() {
	s.mu.Lock()
	proc := s.proc
	s.proc = nil
	s.startedToken = ""
	s.childStartedAt = time.Time{}
	s.mu.Unlock()
	if proc != nil {
		proc.stop()
	}
}

// reconcile is one full decision step: load the config, notice a dead
// child, run the health gate, then start or stop cloudflared to match.
// Serialized through reconcileMu so the ticker, Refresh and Tick can
// never interleave two steps.
func (s *Supervisor) reconcile(ctx context.Context) {
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()

	// The settings read gets its own bounded context: a wedged
	// database must fail this step closed (the error path below stops
	// the child), never stall the loop ahead of the health gate.
	cfgCtx, cancel := context.WithTimeout(ctx, s.configTimeout())
	cfg, err := s.Source.Config(cfgCtx)
	cancel()
	if err != nil {
		// An unreadable config (database down, token undecryptable)
		// must not keep a tunnel up: fail closed, Vidora keeps running.
		s.stopProc()
		s.setState(StateError, err.Error())
		return
	}
	if !cfg.Enabled {
		s.stopProc()
		s.mu.Lock()
		s.healthyStreak, s.unhealthyStreak = 0, 0
		s.unprovenErr = ""
		s.mu.Unlock()
		s.setState(StateDisabled, "")
		return
	}
	if !s.isEligible() {
		// The settings are shared across the deployment, but tunnel
		// participation is not: a candidate or draining process leaves
		// its (deliberately drained) pool out of the public tunnel.
		s.stopProc()
		s.mu.Lock()
		s.healthyStreak, s.unhealthyStreak = 0, 0
		s.unprovenErr = ""
		s.mu.Unlock()
		s.setState(StateIneligible, "")
		return
	}
	if cfg.Token == "" {
		s.stopProc()
		s.setState(StateError, "Cloudflare Tunnel 已啟用但尚未設定 tunnel token。")
		return
	}

	// Notice a child that exited on its own (crash, killed, Cloudflare
	// rejected the token): forget it; the health gate below decides
	// whether and when to relaunch. The exit error is recorded as
	// unproven: a relaunch further down this same step must not wash
	// it away — only a child that survives the stability window
	// proves the tunnel recovered.
	s.mu.Lock()
	if s.proc != nil {
		select {
		case <-s.proc.done:
			exitErr := s.proc.err
			s.proc = nil
			s.startedToken = ""
			s.childStartedAt = time.Time{}
			s.unprovenErr = fmt.Sprintf("cloudflared 已結束：%v", exitErr)
			exitMsg := s.unprovenErr
			s.mu.Unlock()
			s.logf("cloudflared 已結束：%v", exitErr)
			s.setState(StateStopped, exitMsg)
			s.mu.Lock()
		default:
		}
	}
	// A rotated token restarts the child with the new one.
	if s.proc != nil && s.startedToken != cfg.Token {
		s.mu.Unlock()
		s.stopProc()
		s.mu.Lock()
	}
	procRunning := s.proc != nil
	s.mu.Unlock()

	// The health gate. A nil checker means "no gate": always healthy.
	var healthErr error
	if s.Health != nil {
		healthErr = s.Health(ctx)
	}
	if healthErr != nil {
		s.mu.Lock()
		s.healthyStreak = 0
		s.unhealthyStreak++
		streak := s.unhealthyStreak
		s.mu.Unlock()
		if procRunning && streak >= s.failThreshold() {
			s.stopProc()
			s.logf("本機健康檢查連續 %d 次失敗，停止 cloudflared", streak)
			s.setState(StateSuspendedUnhealthy,
				fmt.Sprintf("本機健康檢查連續 %d 次失敗，tunnel 已暫停：%v", streak, healthErr))
		} else if !procRunning {
			s.setState(StateStopped, fmt.Sprintf("本機健康檢查未通過：%v", healthErr))
		}
		return
	}

	s.mu.Lock()
	s.unhealthyStreak = 0
	s.healthyStreak++
	streak := s.healthyStreak
	s.mu.Unlock()

	if procRunning {
		// The same stopped guard as the publish path below: a Stop
		// (or a role drain) that already killed this child owns the
		// state.
		s.mu.Lock()
		if !s.stopped && s.eligible {
			s.state = StateRunning
			// A child that has stayed alive past the stability
			// window is the success evidence that absolves the
			// previous failure; before that the exit error stays
			// visible even though a replacement is up.
			if s.unprovenErr != "" && !s.childStartedAt.IsZero() &&
				time.Since(s.childStartedAt) >= s.stableWindow() {
				s.unprovenErr = ""
			}
			s.lastError = s.unprovenErr
		}
		s.mu.Unlock()
		return
	}
	if streak < s.recoverThreshold() {
		s.mu.Lock()
		unproven := s.unprovenErr
		s.mu.Unlock()
		s.setState(StateStopped, unproven)
		return
	}

	// A stopped supervisor never (re)starts a child: Stop may have run
	// while this step was reading config or probing health. Stop owns
	// the state in that case, so leave it untouched. The same goes
	// for a role drain that landed mid-step: SetEligible owns the
	// ineligible state.
	s.mu.Lock()
	stopped := s.stopped
	eligible := s.eligible
	s.mu.Unlock()
	if stopped || !eligible {
		return
	}

	path := s.BinaryPath
	if path == "" {
		resolved, err := exec.LookPath("cloudflared")
		if err != nil {
			s.setState(StateError,
				"找不到 cloudflared 執行檔：請確認 Vidora 映像已內含 cloudflared，或將它安裝到 PATH。")
			return
		}
		path = resolved
	}
	proc, err := s.starter(path, cfg.Token)
	if err != nil {
		startErr := fmt.Sprintf("cloudflared 啟動失敗：%v", err)
		s.mu.Lock()
		s.unprovenErr = startErr
		s.mu.Unlock()
		s.setState(StateError, startErr)
		return
	}
	// Publish the child and the running state in the same locked
	// section that checks stopped and eligibility, so a concurrent
	// Stop — or a role drain landing mid-start — cannot interleave:
	// either it ran first (kill the just-started child instead of
	// publishing it, or the tunnel would keep accepting traffic the
	// process should no longer take) or it runs after (its stopProc
	// kills the published child and its state write wins).
	s.mu.Lock()
	if s.stopped || !s.eligible {
		s.mu.Unlock()
		proc.stop()
		return
	}
	s.proc = proc
	s.startedToken = cfg.Token
	s.childStartedAt = time.Now()
	s.state = StateRunning
	// The replacement is up, but that alone does not clear a
	// previous failure: lastError keeps the unproven exit error
	// until this child survives the stability window.
	s.lastError = s.unprovenErr
	s.mu.Unlock()
	s.logf("cloudflared 已啟動（%s）", path)
}
