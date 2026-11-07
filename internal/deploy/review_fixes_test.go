package deploy

import (
	"errors"
	"testing"
	"time"
)

// The tests in this file pin the review fixes for PR-07/PR-08: deferred
// routing semantics, the whole-run transaction lock with stale-write
// protection, the resume executor, and the health-gated cutover.

// TestDeferredKeepsTrafficOnTarget pins review issue 3: a deferred transaction
// already routed traffic to the target; recovery must never yank it back to
// the retiring colour, and the next deploy stays blocked while the retiring
// colour is still alive.
func TestDeferredKeepsTrafficOnTarget(t *testing.T) {
	journal := NewTransaction("txn", ColourBlue, ColourGreen, "img-a", "img-b")
	journal.Phase = PhaseDeferred
	c := newTestController(t, journal, true, true, map[string]int{ColourBlue: 0, ColourGreen: 100})

	report, err := c.Reconcile()
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if report.Active != ColourGreen || report.Safe {
		t.Fatalf("deferred report = %+v, want green active but blocked", report)
	}

	// Even with drifted weights, recovery restores To=100 — never From.
	c.Edge.(*fakeEdge).weights = map[string]int{"blue": 1, "green": 1}
	recovered, err := c.Recover(nil)
	if err != nil {
		t.Fatalf("recover: %v (%+v)", err, recovered)
	}
	edge := c.Edge.(*fakeEdge)
	if edge.weights["green"] != 100 || edge.weights["blue"] != 0 {
		t.Fatalf("recovered weights = %v, want green=100", edge.weights)
	}
	if recovered.Safe {
		t.Fatal("deferred with the retiring colour alive must stay blocked")
	}

	// Once the retiring colour is gone, the record unblocks the next deploy.
	c.Engine.(*fakeEngine).containers[c.Settings.GreenContainer] =
		map[string]any{"State": map[string]any{"Running": true}, "Image": "sha256:green"}
	c.Engine.(*fakeEngine).containers[c.Settings.BlueContainer] =
		map[string]any{"State": map[string]any{"Running": false}, "Image": "sha256:blue"}
	final, err := c.Recover(nil)
	if err != nil || !final.Safe {
		t.Fatalf("post-retirement report = %+v, %v", final, err)
	}
}

// TestUpdateRefusesWhileAnotherHoldsTheLock pins review issue 5: the
// transaction lock spans the whole run, so a second trigger cannot touch the
// live transaction's journal or weights.
func TestUpdateRefusesWhileAnotherHoldsTheLock(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	release, err := c.Lock.Acquire()
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if _, err := c.Update("img-target", stager, Hooks{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent update = %v, want ErrBusy", err)
	}
	if _, err := c.Recover(nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent recover = %v, want ErrBusy", err)
	}
	if _, err := c.Resume(stager, Hooks{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent resume = %v, want ErrBusy", err)
	}
	release()
	if len(stager.calls) != 0 {
		t.Fatalf("refused update staged containers: %v", stager.calls)
	}
}

// TestStaleJournalWritesAreRefused pins the compare-and-swap guard: a caller
// whose transaction was replaced can never overwrite the durable record.
func TestStaleJournalWritesAreRefused(t *testing.T) {
	c, _ := newUpdateController(t, map[string]int{"green": 0})
	journal := NewTransaction("old", ColourBlue, ColourGreen, "a", "b")
	if err := c.Journal.Save(journal); err != nil {
		t.Fatalf("seed: %v", err)
	}
	replacement := NewTransaction("new", ColourBlue, ColourGreen, "a", "c")
	if err := c.Journal.Save(replacement); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := c.NoteTransition(journal, PhaseSwitching); err == nil {
		t.Fatal("stale journal write must be refused")
	}
	if err := c.Finish(journal, PhaseRolledBack, ""); err == nil {
		t.Fatal("stale journal finish must be refused")
	}
}

// TestResumeFinishesInterruptedDrain pins review issue 6: a crash during
// drain leaves an executable state — resume drives it to committed.
func TestResumeFinishesInterruptedDrain(t *testing.T) {
	journal := NewTransaction("txn", ColourBlue, ColourGreen, "img-a", "img-b")
	journal.Phase = PhaseDraining
	c := newTestController(t, journal, true, true, map[string]int{ColourBlue: 0, ColourGreen: 100})
	c.Edge = &drainEdge{
		fakeEdge:    fakeEdge{weights: map[string]int{"blue": 0, "green": 100}},
		connections: map[string]int{"blue": 0},
	}
	stager := &fakeStager{fail: map[string]bool{}}

	resumed, err := c.Resume(stager, Hooks{DrainDeadline: time.Second})
	if err != nil {
		t.Fatalf("resume: %v (%+v)", err, resumed)
	}
	if resumed.Phase != PhaseCommitted {
		t.Fatalf("phase = %s, want committed", resumed.Phase)
	}
	if len(stager.calls) != 1 || stager.calls[0] != "stop:vidora-blue" {
		t.Fatalf("calls = %v, want only the drained stop", stager.calls)
	}
}

// TestResumeAbortsUnswitchedPreparing: the crash point precedes any routing,
// so resume closes the transaction without touching anything.
func TestResumeAbortsUnswitchedPreparing(t *testing.T) {
	journal := NewTransaction("txn", ColourBlue, ColourGreen, "img-a", "img-b")
	c := newTestController(t, journal, true, false, map[string]int{ColourBlue: 100})
	stager := &fakeStager{fail: map[string]bool{}}

	resumed, err := c.Resume(stager, Hooks{})
	if err == nil || resumed.Phase != PhaseRolledBack {
		t.Fatalf("resume = %+v, %v", resumed, err)
	}
	if len(stager.calls) != 0 {
		t.Fatalf("prepare-crash resume touched containers: %v", stager.calls)
	}
}

// TestResumeNeedsAnOpenTransaction keeps resume honest about its scope.
func TestResumeNeedsAnOpenTransaction(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	if _, err := c.Resume(stager, Hooks{}); !errors.Is(err, ErrNoTransaction) {
		t.Fatalf("empty resume = %v, want ErrNoTransaction", err)
	}
	journal := NewTransaction("txn", ColourBlue, ColourGreen, "a", "b")
	journal.Phase = PhaseCommitted
	if err := c.Journal.Save(journal); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := c.Resume(stager, Hooks{}); err == nil {
		t.Fatal("terminal resume must be refused")
	}
}

// TestSwitchWaitsForTargetHealth pins review issue 9: the old colour is only
// lowered after the edge's health checks call the target UP — and a target
// that never comes UP rolls back via the crash table without the 503 window.
func TestSwitchWaitsForTargetHealth(t *testing.T) {
	original := switchHealthTimeout
	switchHealthTimeout = 300 * time.Millisecond
	t.Cleanup(func() { switchHealthTimeout = original })

	c, stager := newUpdateController(t, map[string]int{"green": 0})
	edge := &drainEdge{
		fakeEdge: fakeEdge{
			weights: map[string]int{"blue": 100, "green": 0},
			health:  map[string]bool{"blue": true, "green": false},
		},
		connections: map[string]int{"blue": 0},
	}
	c.Edge = edge

	journal, err := c.Update("img-target", stager, Hooks{})
	if err == nil || journal.Phase != PhaseSwitching {
		t.Fatalf("update = %+v, %v; want a switching interruption", journal, err)
	}
	if edge.weights["blue"] != 100 {
		t.Fatalf("old colour was lowered before the target was UP: %v", edge.weights)
	}

	// The crash table sees 'both' with a DOWN target → roll back, not finish.
	recovered, err := c.Recover(nil)
	if err != nil {
		t.Fatalf("recover: %v (%+v)", err, recovered)
	}
	loaded, _ := c.Journal.Load()
	if loaded.Phase != PhaseRolledBack || edge.weights["blue"] != 100 || edge.weights["green"] != 0 {
		t.Fatalf("recovery = %s / %v, want rolled_back with blue=100", loaded.Phase, edge.weights)
	}
}

// TestRecoverEstablishesRoles pins review issue 2's repair side: recover is
// the one verb that re-hands job roles after a reboot or crash.
func TestRecoverEstablishesRoles(t *testing.T) {
	journal := NewTransaction("txn", ColourBlue, ColourGreen, "img-a", "img-b")
	journal.Phase = PhaseCommitted
	c := newTestController(t, journal, true, true, map[string]int{ColourBlue: 0, ColourGreen: 100})
	stager := &fakeStager{fail: map[string]bool{}}

	if _, err := c.Recover(stager); err != nil {
		t.Fatalf("recover: %v", err)
	}
	wanted := "signal:vidora-green:SIGUSR2|signal:vidora-blue:SIGUSR1"
	if got := joinCalls(stager.calls); got != wanted {
		t.Fatalf("role signals = %s, want %s", got, wanted)
	}
}

func joinCalls(calls []string) string {
	out := ""
	for index, call := range calls {
		if index > 0 {
			out += "|"
		}
		out += call
	}
	return out
}

// TestForceCandidateRoleRewritesTheFlatCreateSpec pins the still-open critical
// fix: ReplacementSpecification returns the flat Docker create payload (Env
// at the top level), so the rewrite must target that level — anything else is
// a silent no-op that boots future standbys as second actives.
func TestForceCandidateRoleRewritesTheFlatCreateSpec(t *testing.T) {
	specification := map[string]any{
		"Image": "sha256:x",
		"Env":   []any{"VIDORA_DEPLOY_ROLE=active", "A=b"},
	}
	forceCandidateRole(specification)
	environment := asSlice(specification["Env"])
	if len(environment) != 2 || environment[0] != "A=b" || environment[1] != "VIDORA_DEPLOY_ROLE=candidate" {
		t.Fatalf("env = %v, want one forced candidate role", environment)
	}

	// Running it twice stays idempotent — never two role entries.
	forceCandidateRole(specification)
	for _, entry := range asSlice(specification["Env"]) {
		if text, _ := entry.(string); text == "VIDORA_DEPLOY_ROLE=active" {
			t.Fatalf("active role survived: %v", specification["Env"])
		}
	}
}

// TestResumeRefusesUnknownPhases pins review NEW-2: an unrecognized phase is an
// unknown record — resume must refuse it instead of falling through to "stop
// the old colour and commit".
func TestResumeRefusesUnknownPhases(t *testing.T) {
	journal := NewTransaction("txn", ColourBlue, ColourGreen, "img-a", "img-b")
	journal.Phase = "nonsense"
	c := newTestController(t, journal, true, true, map[string]int{ColourBlue: 0, ColourGreen: 100})
	stager := &fakeStager{fail: map[string]bool{}}

	if _, err := c.Resume(stager, Hooks{}); err == nil {
		t.Fatal("unknown phase must refuse to resume")
	}
	if len(stager.calls) != 0 {
		t.Fatalf("unknown-phase resume touched containers: %v", stager.calls)
	}
}

// TestAdoptBootstrapsTheFirstActive pins the onboarding verb (plan PR-12): it
// records the first active with a committed journal and hands over roles, and
// refuses to run over an open transaction.
func TestAdoptBootstrapsTheFirstActive(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	journal, err := c.Adopt(ColourBlue, stager)
	if err != nil || journal == nil || journal.Phase != PhaseCommitted ||
		journal.From != ColourBlue || journal.To != ColourBlue {
		t.Fatalf("adopt = %+v, %v", journal, err)
	}
	if got := joinCalls(stager.calls); got != "signal:vidora-blue:SIGUSR2|signal:vidora-green:SIGUSR1" {
		t.Fatalf("role signals = %s", got)
	}

	// An open transaction blocks adoption.
	open := NewTransaction("open", ColourBlue, ColourGreen, "a", "b")
	if err := c.Journal.Save(open); err != nil {
		t.Fatalf("seed open: %v", err)
	}
	if _, err := c.Adopt(ColourBlue, stager); !errors.Is(err, ErrTransactionOpen) {
		t.Fatalf("adopt over an open transaction = %v, want ErrTransactionOpen", err)
	}
}

// TestAutoUpdateSwitchRoundTrip pins the unattended-schedule gate (plan
// PR-13): the switch is explicit, atomic and off until enabled.
func TestAutoUpdateSwitchRoundTrip(t *testing.T) {
	stateDir := t.TempDir()
	if AutoUpdateEnabled(stateDir) {
		t.Fatal("automation must never start enabled")
	}
	if err := SetAutoUpdate(stateDir, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if !AutoUpdateEnabled(stateDir) {
		t.Fatal("switch did not enable")
	}
	if err := SetAutoUpdate(stateDir, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if AutoUpdateEnabled(stateDir) {
		t.Fatal("switch did not disable")
	}
}

// TestUpdatePullsBeforeGating pins review issue 1 (critical): create-container
// never pulls, so the compatibility gate and the version pin must judge the
// pulled content — a freshly released tag can actually be deployed.
func TestUpdatePullsBeforeGating(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	engine := c.Engine.(*fakeEngine)
	if _, err := c.Update("img-target", stager, Hooks{
		Verify:  func(string) error { return nil },
		Observe: func(string) error { return nil },
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(engine.pulled) == 0 || engine.pulled[0] != "img-target" {
		t.Fatalf("pull order = %v, want img-target first", engine.pulled)
	}

	// A pull failure refuses the transaction before anything is recorded.
	again := newTestController2(t)
	if _, err := again.Update("img-target", stager, Hooks{}); err == nil {
		t.Fatal("pull failure must refuse the update")
	}
	if journal, _ := again.Journal.Load(); journal != nil {
		t.Fatalf("refused update wrote a journal: %+v", journal)
	}
}

// newTestController2 returns a controller whose pulls fail.
func newTestController2(t *testing.T) *Controller {
	t.Helper()
	c, _ := newUpdateController(t, map[string]int{"green": 0})
	c.Engine.(*fakeEngine).pullFail = true
	return c
}

// TestAdoptRefusesDeferredRetirement pins review issue 5: a deferred record
// carries a live retirement and must never be erased by adoption.
func TestAdoptRefusesDeferredRetirement(t *testing.T) {
	journal := NewTransaction("txn", ColourBlue, ColourGreen, "img-a", "img-b")
	journal.Phase = PhaseDeferred
	c := newTestController(t, journal, true, true, map[string]int{ColourBlue: 0, ColourGreen: 100})
	stager := &fakeStager{fail: map[string]bool{}}
	if _, err := c.Adopt(ColourBlue, stager); !errors.Is(err, ErrTransactionOpen) {
		t.Fatalf("adopt over deferred = %v, want refusal", err)
	}
	loaded, _ := c.Journal.Load()
	if loaded.TxnID != "txn" || loaded.Phase != PhaseDeferred {
		t.Fatalf("deferred record was touched: %+v", loaded)
	}
}
