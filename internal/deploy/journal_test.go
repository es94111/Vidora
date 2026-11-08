package deploy

import (
	"errors"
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

// TestJournalEmptyFileIsNoRecord: a zero-byte artifact (crash, external
// touch) records no transaction and must not wedge the readers.
func TestJournalEmptyFileIsNoRecord(t *testing.T) {
	stateDir := t.TempDir()
	path := filepath.Join(stateDir, "deploy-journal.json")
	for _, body := range []string{"", " \n\t"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write empty: %v", err)
		}
		if journal, err := NewJournalStore(stateDir).Load(); err != nil || journal != nil {
			t.Fatalf("empty journal = %+v, %v; want no record", journal, err)
		}
	}
}

// TestJournalSavedReadableAcrossUids: the state volume is shared by the root
// recovery watch and the app's user — a saved journal and schedule switch must
// stay usable regardless of which uid wrote them. The journal is a
// root-written record the app only reads (0644); the switch is written by both
// (0666).
func TestJournalSavedReadableAcrossUids(t *testing.T) {
	stateDir := t.TempDir()
	store := NewJournalStore(stateDir)
	if err := store.Save(NewTransaction("txn-1", ColourBlue, ColourGreen, "a", "b")); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := SetAutoUpdate(stateDir, true); err != nil {
		t.Fatalf("auto switch: %v", err)
	}
	for name, want := range map[string]os.FileMode{
		"deploy-journal.json": 0o644,
		"auto-update.enabled": 0o666,
	} {
		info, err := os.Stat(filepath.Join(stateDir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s mode = %o, want %o", name, info.Mode().Perm(), want)
		}
	}
}

// TestJournalLegacyPrivateModeHealsOnRead: legacy writers published 0600
// state files on the cross-uid volume, leaving records only their writer's uid
// could read. Reading must republish the shared mode without touching the
// record — a valid transaction is never archived away just because its mode
// drifted.
func TestJournalLegacyPrivateModeHealsOnRead(t *testing.T) {
	stateDir := t.TempDir()
	store := NewJournalStore(stateDir)
	if err := store.Save(NewTransaction("txn-1", ColourBlue, ColourGreen, "a", "b")); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := SetAutoUpdate(stateDir, true); err != nil {
		t.Fatalf("auto switch: %v", err)
	}
	for _, name := range []string{"deploy-journal.json", "auto-update.enabled"} {
		if err := os.Chmod(filepath.Join(stateDir, name), 0o600); err != nil {
			t.Fatalf("seed legacy mode on %s: %v", name, err)
		}
	}

	loaded, err := store.Load()
	if err != nil || loaded == nil || loaded.TxnID != "txn-1" {
		t.Fatalf("load = %+v, %v", loaded, err)
	}
	if !AutoUpdateEnabled(stateDir) {
		t.Fatal("auto switch unreadable after mode drift")
	}
	for _, name := range []string{"deploy-journal.json", "auto-update.enabled"} {
		info, err := os.Stat(filepath.Join(stateDir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("%s mode = %o, want the shared 644 restored", name, info.Mode().Perm())
		}
	}
}

// TestJournalArchivePreservesTheBytes: retiring an unreadable record keeps its
// content for inspection and frees the live path for the deterministic rebuild.
func TestJournalArchivePreservesTheBytes(t *testing.T) {
	stateDir := t.TempDir()
	path := filepath.Join(stateDir, "deploy-journal.json")
	torn := []byte("{\"txn_id\": \"torn")
	if err := os.WriteFile(path, torn, 0o600); err != nil {
		t.Fatalf("write torn: %v", err)
	}
	store := NewJournalStore(stateDir)
	archived, err := store.Archive()
	if err != nil || archived == "" {
		t.Fatalf("archive = %q, %v", archived, err)
	}
	raw, err := os.ReadFile(archived)
	if err != nil || string(raw) != string(torn) {
		t.Fatalf("archive bytes = %q, %v; want the torn content preserved", raw, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("live path still present: %v", err)
	}
	if journal, err := store.Load(); err != nil || journal != nil {
		t.Fatalf("load after archive = %+v, %v", journal, err)
	}
	if again, err := store.Archive(); err != nil || again != "" {
		t.Fatalf("second archive = %q, %v; want a no-op", again, err)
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
