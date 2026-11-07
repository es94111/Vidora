package deploy

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func freezeNow(t *testing.T) {
	t.Helper()
	original := now
	current := time.Unix(1_700_000_000, 0)
	now = func() time.Time {
		current = current.Add(time.Second)
		return current
	}
	t.Cleanup(func() { now = original })
}

// TestJournalRoundTrip pins the durable record shape and the atomic write.
func TestJournalRoundTrip(t *testing.T) {
	freezeNow(t)
	stateDir := t.TempDir()
	store := NewJournalStore(stateDir)
	if journal, err := store.Load(); err != nil || journal != nil {
		t.Fatalf("empty load = %+v, %v", journal, err)
	}

	journal := NewTransaction("txn-1", ColourBlue, ColourGreen, "img-a", "img-b")
	journal.CompatOK = true
	journal.CompatNote = "相符"
	if err := store.Save(journal); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := store.Load()
	if err != nil || loaded == nil {
		t.Fatalf("load = %+v, %v", loaded, err)
	}
	if loaded.TxnID != "txn-1" || loaded.Phase != PhasePreparing ||
		loaded.From != ColourBlue || loaded.To != ColourGreen ||
		loaded.FromImage != "img-a" || loaded.ToImage != "img-b" ||
		!loaded.CompatOK || loaded.StartedAt == "" || loaded.UpdatedAt == "" {
		t.Fatalf("roundtrip = %+v", loaded)
	}
	// The atomic write leaves no temp files behind.
	entries, err := os.ReadDir(stateDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("state dir = %v (%v), want only the journal", entries, err)
	}

	if err := store.Clear(); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if journal, err := store.Load(); err != nil || journal != nil {
		t.Fatalf("load after clear = %+v, %v", journal, err)
	}
}

// TestJournalTornFileSurfacesAsError: a half-written record must never be
// guessed at — reconcile treats it as unknown and refuses destructive work.
func TestJournalTornFileSurfacesAsError(t *testing.T) {
	stateDir := t.TempDir()
	path := filepath.Join(stateDir, "deploy-journal.json")
	if err := os.WriteFile(path, []byte("{\"txn_id\": \"torn"), 0o600); err != nil {
		t.Fatalf("write torn: %v", err)
	}
	if journal, err := NewJournalStore(stateDir).Load(); err == nil || journal != nil {
		t.Fatalf("torn journal = %+v, %v; want an error", journal, err)
	}
}

// TestJournalTransitionOrder pins the phase machine: forward steps in order,
// terminal phases final.
func TestJournalTransitionOrder(t *testing.T) {
	journal := NewTransaction("txn", ColourBlue, ColourGreen, "a", "b")
	if err := journal.Transition(PhaseSwitching); err != nil {
		t.Fatalf("preparing→switching: %v", err)
	}
	if err := journal.Transition(PhaseDraining); err == nil {
		t.Fatal("switching→draining must be refused (skips observing)")
	}
	if err := journal.Transition(PhaseUnknown()); err == nil {
		t.Fatal("unknown phase must be refused")
	}
	if err := journal.Transition(PhaseCommitted); err != nil {
		t.Fatalf("terminal: %v", err)
	}
	if err := journal.Transition(PhaseObserving); err == nil {
		t.Fatal("terminal journals must be final")
	}
}

// PhaseUnknown is a deliberately invalid phase for the ordering test.
func PhaseUnknown() string { return "nonsense" }
