package deploy

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeStager records container-level verbs in order.
type fakeStager struct {
	calls []string
	fail  map[string]bool
}

func (f *fakeStager) PrepareStandby(name, image string) error {
	f.calls = append(f.calls, "prepare:"+name+":"+image)
	return f.failOr("prepare")
}

func (f *fakeStager) Signal(name, signal string) error {
	f.calls = append(f.calls, "signal:"+name+":"+signal)
	return f.failOr("signal:" + name + ":" + signal)
}

func (f *fakeStager) StopColour(name string) error {
	f.calls = append(f.calls, "stop:"+name)
	return f.failOr("stop")
}

func (f *fakeStager) failOr(key string) error {
	if f.fail[key] {
		return errors.New("injected " + key)
	}
	return nil
}

// drainEdge is fakeEdge plus a scripted connection count for drain.
type drainEdge struct {
	fakeEdge
	connections map[string]int
}

func (d *drainEdge) Connections(server string) (int, error) {
	return d.connections[server], nil
}

func newUpdateController(t *testing.T, edgeConnections map[string]int) (*Controller, *fakeStager) {
	t.Helper()
	journal := (*Journal)(nil)
	c := newTestController(t, journal, true, true, map[string]int{ColourBlue: 100, ColourGreen: 0})
	drain := &drainEdge{
		fakeEdge:    fakeEdge{weights: c.Edge.(*fakeEdge).weights},
		connections: edgeConnections,
	}
	c.Edge = drain
	// Manifests for both images so the gate can pass.
	current, err := manifest(49, 49, 1, 1).Marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	c.Engine.(*fakeEngine).files["sha256:blue"] = current
	c.Engine.(*fakeEngine).files["img-target"] = current
	return c, &fakeStager{fail: map[string]bool{}}
}

// TestUpdateHappyPath pins the plan §4.2 sequence: prepare and verify before
// any traffic moves, switch with read-back, role handover, observe, drain to
// zero, graceful stop, commit — every milestone journaled.
func TestUpdateHappyPath(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	journal, err := c.Update("img-target", stager, Hooks{
		Verify:  func(string) error { return nil },
		Observe: func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("update: %v (%+v)", err, journal)
	}
	if journal.Phase != PhaseCommitted || journal.From != ColourBlue || journal.To != ColourGreen {
		t.Fatalf("journal = %+v", journal)
	}
	wants := []string{
		"prepare:vidora-green:img-target",
		"signal:vidora-green:SIGUSR2",
		"signal:vidora-blue:SIGUSR1",
		"stop:vidora-blue",
	}
	if strings.Join(stager.calls, "|") != strings.Join(wants, "|") {
		t.Fatalf("calls = %v, want %v", stager.calls, wants)
	}
	edge := c.Edge.(*drainEdge)
	if edge.weights["blue"] != 0 || edge.weights["green"] != 100 {
		t.Fatalf("weights = %v", edge.weights)
	}
}

// TestUpdateObserveFailureRollsBackWhileOldIsAlive pins plan T11: a failed
// observation restores the old colour, keeps both containers running and
// preserves whatever the new colour already wrote (nothing in the flow touches
// data on rollback).
func TestUpdateObserveFailureRollsBackWhileOldIsAlive(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	journal, err := c.Update("img-target", stager, Hooks{
		Verify: func(string) error { return nil },
		Observe: func(string) error {
			return errors.New("業務探針失敗")
		},
	})
	if err == nil || journal == nil || journal.Phase != PhaseRolledBack {
		t.Fatalf("update = %+v, %v", journal, err)
	}
	for _, call := range stager.calls {
		if strings.HasPrefix(call, "stop:") {
			t.Fatalf("rollback stopped a colour: %v", stager.calls)
		}
	}
	edge := c.Edge.(*drainEdge)
	if edge.weights["blue"] != 100 || edge.weights["green"] != 0 {
		t.Fatalf("rollback weights = %v", edge.weights)
	}
	if !strings.Contains(journal.LastError, "觀察期失敗") {
		t.Fatalf("journal error = %q", journal.LastError)
	}
}

// TestUpdateDrainTimeoutKeepsOldColour pins the "未排空就延後" rule: past the
// deadline the transaction ends deferred and the old colour is never stopped.
func TestUpdateDrainTimeoutKeepsOldColour(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0, "blue": 3})
	journal, err := c.Update("img-target", stager, Hooks{
		Verify:        func(string) error { return nil },
		Observe:       func(string) error { return nil },
		DrainDeadline: 50 * time.Millisecond,
	})
	if !errors.Is(err, ErrDrainTimeout) || journal == nil || journal.Phase != PhaseDeferred {
		t.Fatalf("update = %+v, %v", journal, err)
	}
	for _, call := range stager.calls {
		if strings.HasPrefix(call, "stop:") {
			t.Fatalf("deferred drain stopped a colour: %v", stager.calls)
		}
	}
}

// TestUpdatePartialSwitchIsRecoverable pins the non-atomic switch contract
// (plan §4.2-7): an interruption between the two weight moves leaves the
// journal at switching, and Recover finishes the documented direction.
func TestUpdatePartialSwitchIsRecoverable(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	c.Edge = &failSecondEdge{drainEdge: drainEdge{
		fakeEdge:    fakeEdge{weights: map[string]int{"blue": 100, "green": 0}},
		connections: map[string]int{"green": 0},
	}}
	journal, err := c.Update("img-target", stager, Hooks{})
	if err == nil || journal == nil || journal.Phase != PhaseSwitching {
		t.Fatalf("update = %+v, %v", journal, err)
	}
	report, err := c.Recover(stager)
	if err != nil {
		t.Fatalf("recover: %v (%+v)", err, report)
	}
	loaded, _ := c.Journal.Load()
	if loaded.Phase != PhaseObserving {
		t.Fatalf("phase after recover = %s, want observing", loaded.Phase)
	}
	if edge := c.Edge.(*failSecondEdge); edge.weights["green"] != 100 || edge.weights["blue"] != 0 {
		t.Fatalf("recovered weights = %v", edge.weights)
	}
}

// failSecondEdge fails only the second SetWeight — the switch's second step.
type failSecondEdge struct {
	drainEdge
	setCalls int
}

func (f *failSecondEdge) SetWeight(server string, weight int) error {
	f.setCalls++
	if f.setCalls == 2 {
		return errors.New("injected switch interruption")
	}
	return f.drainEdge.SetWeight(server, weight)
}

// TestUpdateAbortOnPreparationFailure: nothing routed anywhere, the untouched
// active keeps serving and the transaction ends rolled_back.
func TestUpdateAbortOnPreparationFailure(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	stager.fail["prepare"] = true
	journal, err := c.Update("img-target", stager, Hooks{})
	if err == nil || journal == nil || journal.Phase != PhaseRolledBack {
		t.Fatalf("update = %+v, %v", journal, err)
	}
	edge := c.Edge.(*drainEdge)
	if edge.weights["blue"] != 100 || edge.weights["green"] != 0 {
		t.Fatalf("weights after abort = %v", edge.weights)
	}
}

// TestUpdateRefusesIncompatibleTarget keeps T8 at the flow level: the gate runs
// before Begin records anything.
func TestUpdateRefusesIncompatibleTarget(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	other, err := manifest(50, 50, 1, 1).Marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	c.Engine.(*fakeEngine).files["img-target"] = other
	if _, err := c.Update("img-target", stager, Hooks{}); !errors.Is(err, ErrIncompatible) {
		t.Fatalf("update = %v, want ErrIncompatible", err)
	}
	if len(stager.calls) != 0 {
		t.Fatalf("incompatible target staged containers: %v", stager.calls)
	}
}
