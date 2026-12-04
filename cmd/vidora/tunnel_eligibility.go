package main

import (
	"sync"

	"github.com/es94111/vidora/internal/tunnel"
)

// tunnelEligibilityHolder carries the tunnel supervisor's
// deployment-role eligibility independently of the supervisor itself.
//
// The supervisor is built late in run() — it needs the listener's
// address for its readiness probe — while the deploy-signal handlers
// are wired (and replay any boot-window transition) well before that.
// Handlers used to call the supervisor pointer directly, so a
// transition replayed during boot found it still nil and was dropped
// for the tunnel: the supervisor then initialised itself from the
// boot role, and an instance drained mid-boot joined the public
// tunnel with a drained pool (an activated candidate never joined).
// The handlers now record every transition here, and attach applies
// the latest value to the supervisor whenever it is built; transitions
// after that are forwarded as they arrive.
type tunnelEligibilityHolder struct {
	mu         sync.Mutex
	eligible   bool
	supervisor *tunnel.Supervisor
}

// newTunnelEligibilityHolder seeds the holder with the boot role's
// tunnel gate, before any signal handler runs.
func newTunnelEligibilityHolder(eligible bool) *tunnelEligibilityHolder {
	return &tunnelEligibilityHolder{eligible: eligible}
}

// set records one role transition and, once a supervisor is attached,
// applies it immediately. The supervisor call runs under the holder
// lock so a set racing attach cannot be overwritten by attach's
// (older) snapshot: the last writer's value is the one the supervisor
// ends up with. Supervisor.SetEligible never calls back into the
// holder, so the lock order is one-way.
func (h *tunnelEligibilityHolder) set(eligible bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.eligible = eligible
	if h.supervisor != nil {
		h.supervisor.SetEligible(eligible)
	}
}

// attach registers the freshly built supervisor and applies the
// current eligibility — the boot gate as amended by every transition
// recorded since, replayed or live — instead of the boot gate alone.
func (h *tunnelEligibilityHolder) attach(supervisor *tunnel.Supervisor) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.supervisor = supervisor
	supervisor.SetEligible(h.eligible)
}

// current reports the latest recorded eligibility.
func (h *tunnelEligibilityHolder) current() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.eligible
}
