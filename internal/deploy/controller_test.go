package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeEngine is the Docker surface reconcile needs.
type fakeEngine struct {
	containers map[string]map[string]any
	images     map[string]map[string]any
	files      map[string][]byte
	pulled     []string
	pullFail   bool
}

func (f *fakeEngine) PullImage(image string) error {
	f.pulled = append(f.pulled, image)
	if f.pullFail {
		return errors.New("injected pull failure")
	}
	return nil
}

func (f *fakeEngine) InspectContainer(name string) (map[string]any, error) {
	if container, ok := f.containers[name]; ok {
		return container, nil
	}
	return nil, ErrNotFound
}

func (f *fakeEngine) InspectImage(reference string) (map[string]any, error) {
	if image, ok := f.images[reference]; ok {
		return image, nil
	}
	return nil, ErrNotFound
}

func (f *fakeEngine) ReadImageFile(image, path string) ([]byte, error) {
	if raw, ok := f.files[image]; ok {
		return raw, nil
	}
	return nil, ErrNotFound
}

// fakeEdge records weight operations and starts from an explicit state.
type fakeEdge struct {
	weights map[string]int
	calls   []string
	health  map[string]bool // nil map = everything healthy
}

func (f *fakeEdge) Weight(server string) (int, error) {
	return f.weights[server], nil
}

func (f *fakeEdge) SetWeight(server string, weight int) error {
	f.calls = append(f.calls, server+"="+itoaInt(weight))
	f.weights[server] = weight
	return nil
}

func (f *fakeEdge) Connections(server string) (int, error) { return 0, nil }

func (f *fakeEdge) Healthy(server string) (bool, error) {
	if f.health == nil {
		return true, nil
	}
	return f.health[server], nil
}

func itoaInt(value int) string {
	if value == 0 {
		return "0"
	}
	sign := ""
	if value < 0 {
		sign = "-"
		value = -value
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return sign + digits
}

func newTestController(t *testing.T, journal *Journal, blueRunning, greenRunning bool, weights map[string]int) *Controller {
	t.Helper()
	settings := DefaultSettings(t.TempDir())
	engine := &fakeEngine{
		containers: map[string]map[string]any{
			settings.BlueContainer:  {"State": map[string]any{"Running": blueRunning}, "Image": "sha256:blue"},
			settings.GreenContainer: {"State": map[string]any{"Running": greenRunning}, "Image": "sha256:green"},
		},
		images: map[string]map[string]any{},
		files:  map[string][]byte{},
	}
	edge := &fakeEdge{weights: map[string]int{
		settings.server(ColourBlue):  weights[ColourBlue],
		settings.server(ColourGreen): weights[ColourGreen],
	}}
	controller := New(settings, engine, edge)
	if journal != nil {
		if err := controller.Journal.Save(journal); err != nil {
			t.Fatalf("seed journal: %v", err)
		}
	}
	return controller
}

// TestRecoverArchivesATornJournal: a record that cannot be parsed is retired
// to an archive (bytes preserved) and recovery rebuilds from live topology —
// and still refuses destructive work when that topology is ambiguous.
func TestRecoverArchivesATornJournal(t *testing.T) {
	torn := []byte("{\"txn_id\": \"torn")
	seed := func(t *testing.T, c *Controller) string {
		t.Helper()
		path := filepath.Join(c.Settings.StateDir, "deploy-journal.json")
		if err := os.WriteFile(path, torn, 0o600); err != nil {
			t.Fatalf("seed torn: %v", err)
		}
		return path
	}

	c := newTestController(t, nil, true, false, map[string]int{ColourBlue: 100, ColourGreen: 0})
	path := seed(t, c)
	report, err := c.Recover(nil)
	if err != nil || !report.Safe {
		t.Fatalf("recover = %+v, %v; want a safe rebuild", report, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("torn journal still in place: %v", err)
	}
	archives, err := filepath.Glob(filepath.Join(c.Settings.StateDir, "deploy-journal.json.corrupt-*"))
	if err != nil || len(archives) != 1 {
		t.Fatalf("archives = %v, %v; want exactly one", archives, err)
	}
	if raw, err := os.ReadFile(archives[0]); err != nil || string(raw) != string(torn) {
		t.Fatalf("archive bytes = %q, %v", raw, err)
	}
	again, err := c.Recover(nil)
	if err != nil || !again.Safe {
		t.Fatalf("second recover = %+v, %v; want an idempotent no-op", again, err)
	}

	// Ambiguous reality is never guessed: the record is archived but the
	// destructive work stays refused.
	ambiguous := newTestController(t, nil, true, true, map[string]int{ColourBlue: 100, ColourGreen: 100})
	path = seed(t, ambiguous)
	report, err = ambiguous.Recover(nil)
	if !errors.Is(err, ErrUnsafe) || report.Safe {
		t.Fatalf("ambiguous recover = %+v, %v; want ErrUnsafe", report, err)
	}
}

// TestRecoverHealsALegacyPrivateJournalWithoutArchiving: a record whose only
// fault is a legacy 0600 mode is republished as the shared mode — never
// archived. Archiving valid content would erase the transaction (including a
// deferred retirement obligation); the heal preserves it exactly.
func TestRecoverHealsALegacyPrivateJournalWithoutArchiving(t *testing.T) {
	journal := NewTransaction("txn-1", ColourBlue, ColourGreen, "img-a", "img-b")
	if err := journal.Transition(PhaseCommitted); err != nil {
		t.Fatalf("transition: %v", err)
	}
	c := newTestController(t, journal, false, true, map[string]int{ColourBlue: 0, ColourGreen: 100})
	path := filepath.Join(c.Settings.StateDir, "deploy-journal.json")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("seed legacy mode: %v", err)
	}

	report, err := c.Recover(nil)
	if err != nil || !report.Safe {
		t.Fatalf("recover = %+v, %v; want a safe heal", report, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("journal mode = %v, %v; want the shared 644 restored", info, err)
	}
	archives, err := filepath.Glob(filepath.Join(c.Settings.StateDir, "deploy-journal.json.corrupt-*"))
	if err != nil || len(archives) != 0 {
		t.Fatalf("archives = %v, %v; a valid record must never be archived", archives, err)
	}
	loaded, err := c.Journal.Load()
	if err != nil || loaded == nil || loaded.TxnID != "txn-1" || loaded.Phase != PhaseCommitted {
		t.Fatalf("journal = %+v, %v; the transaction must survive the heal", loaded, err)
	}
}

// TestRecoverClassifiesEveryPhase pins plan T9: a crash in any phase leaves a
// journal the controller can classify, and Recover restores one consistent
// state (or refuses without touching anything when reality is ambiguous).
func TestRecoverClassifiesEveryPhase(t *testing.T) {
	t.Run("no journal single active is safe", func(t *testing.T) {
		c := newTestController(t, nil, true, false, map[string]int{ColourBlue: 100})
		report, err := c.Reconcile()
		if err != nil || !report.Safe || report.EdgeActive != ColourBlue {
			t.Fatalf("report = %+v, %v", report, err)
		}
	})

	t.Run("no journal both active is ambiguous", func(t *testing.T) {
		c := newTestController(t, nil, true, true, map[string]int{ColourBlue: 1, ColourGreen: 1})
		report, err := c.Reconcile()
		if err != nil || report.Safe {
			t.Fatalf("report = %+v, %v", report, err)
		}
		if _, err := c.Recover(nil); !errors.Is(err, ErrUnsafe) {
			t.Fatalf("recover = %v, want ErrUnsafe", err)
		}
	})

	type crashCase struct {
		phase       string
		edgeActive  string
		wantRepair  bool
		wantWeights map[string]int
		wantPhase   string
		wantSafe    bool
	}
	cases := []crashCase{
		{PhasePreparing, ColourBlue, true,
			map[string]int{ColourBlue: 100, ColourGreen: 0}, PhaseRolledBack, true},
		{PhaseSwitching, "both", true,
			map[string]int{ColourGreen: 100, ColourBlue: 0}, PhaseObserving, false},
		{PhaseSwitching, ColourGreen, true,
			map[string]int{ColourGreen: 100, ColourBlue: 0}, PhaseObserving, false},
		{PhaseSwitching, ColourBlue, true,
			map[string]int{ColourBlue: 100, ColourGreen: 0}, PhaseRolledBack, true},
		{PhaseObserving, ColourGreen, false,
			map[string]int{ColourGreen: 100, ColourBlue: 0}, PhaseObserving, false},
		{PhaseObserving, "both", true,
			map[string]int{ColourGreen: 100, ColourBlue: 0}, PhaseObserving, false},
		{PhaseDraining, ColourGreen, false,
			map[string]int{ColourGreen: 100, ColourBlue: 0}, PhaseDraining, false},
		{PhaseCommitting, ColourGreen, true,
			map[string]int{ColourGreen: 100, ColourBlue: 0}, PhaseCommitted, true},
		{PhaseCommitted, ColourGreen, false,
			map[string]int{ColourGreen: 100, ColourBlue: 0}, PhaseCommitted, true},
		{PhaseCommitted, "both", true,
			map[string]int{ColourGreen: 100, ColourBlue: 0}, PhaseCommitted, true},
		{PhaseRolledBack, ColourBlue, false,
			map[string]int{ColourBlue: 100, ColourGreen: 0}, PhaseRolledBack, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.phase+" edge="+testCase.edgeActive, func(t *testing.T) {
			journal := NewTransaction("txn", ColourBlue, ColourGreen, "img-a", "img-b")
			journal.Phase = testCase.phase
			weights := map[string]int{ColourBlue: 0, ColourGreen: 0}
			switch testCase.edgeActive {
			case ColourBlue:
				weights[ColourBlue] = 100
			case ColourGreen:
				weights[ColourGreen] = 100
			case "both":
				weights[ColourBlue] = 1
				weights[ColourGreen] = 1
			}
			c := newTestController(t, journal, true, true, weights)

			report, err := c.Recover(nil)
			if err != nil {
				t.Fatalf("recover: %v (%+v)", err, report)
			}
			loaded, err := c.Journal.Load()
			if err != nil || loaded.Phase != testCase.wantPhase {
				t.Fatalf("phase after recover = %+v, %v, want %s", loaded, err, testCase.wantPhase)
			}
			for colour, want := range testCase.wantWeights {
				if got := c.Edge.(*fakeEdge).weights[c.Settings.server(colour)]; got != want {
					t.Fatalf("%s weight = %d, want %d", colour, got, want)
				}
			}
			// Recover is idempotent: a second run changes nothing and reports
			// the recovered state (mid-flight phases stay resumable, not safe).
			before := append([]string{}, c.Edge.(*fakeEdge).calls...)
			again, err := c.Recover(nil)
			if err != nil {
				t.Fatalf("second recover: %v", err)
			}
			if len(c.Edge.(*fakeEdge).calls) != len(before) {
				t.Fatalf("second recover touched the edge: %v", c.Edge.(*fakeEdge).calls)
			}
			if TerminalPhase(testCase.wantPhase) && testCase.wantSafe && !again.Safe {
				t.Fatalf("recovered state not safe: %+v", again)
			}
		})
	}

	t.Run("torn journal refuses", func(t *testing.T) {
		c := newTestController(t, nil, true, false, map[string]int{ColourBlue: 100})
		if err := os.WriteFile(c.Journal.path, []byte("torn"), 0o600); err != nil {
			t.Fatalf("seed torn: %v", err)
		}
		report, err := c.Reconcile()
		if err != nil || report.Safe || !strings.Contains(report.Recovery, "人工確認") {
			t.Fatalf("report = %+v, %v", report, err)
		}
	})
}

// TestBeginGuards pin the transaction door: incompatible targets never begin,
// an open transaction blocks the second trigger, and ambiguous reality is
// refused (plan T8/T9, 重複觸發第二筆被拒).
func TestBeginGuards(t *testing.T) {
	t.Run("incompatible refuses before any state", func(t *testing.T) {
		c := newTestController(t, nil, true, false, map[string]int{ColourBlue: 100})
		if _, err := c.Begin(ColourBlue, ColourGreen, "a", "b",
			CheckVerdict{OK: false, Note: "schema 不同"}); !errors.Is(err, ErrIncompatible) {
			t.Fatalf("begin = %v, want ErrIncompatible", err)
		}
		if journal, _ := c.Journal.Load(); journal != nil {
			t.Fatalf("refused begin wrote a journal: %+v", journal)
		}
	})

	t.Run("second trigger is rejected", func(t *testing.T) {
		c := newTestController(t, nil, true, false, map[string]int{ColourBlue: 100})
		journal, err := c.Begin(ColourBlue, ColourGreen, "a", "b", CheckVerdict{OK: true, Note: "相符"})
		if err != nil || journal == nil {
			t.Fatalf("begin = %+v, %v", journal, err)
		}
		if _, err := c.Begin(ColourBlue, ColourGreen, "a", "b",
			CheckVerdict{OK: true}); !errors.Is(err, ErrTransactionOpen) {
			t.Fatalf("second begin = %v, want ErrTransactionOpen", err)
		}
		// Finish frees the door again.
		if err := c.Finish(journal, PhaseRolledBack, ""); err != nil {
			t.Fatalf("finish: %v", err)
		}
		if _, err := c.Begin(ColourBlue, ColourGreen, "a", "b", CheckVerdict{OK: true}); err != nil {
			t.Fatalf("begin after finish: %v", err)
		}
	})

	t.Run("ambiguous reality refuses", func(t *testing.T) {
		c := newTestController(t, nil, true, true, map[string]int{ColourBlue: 1, ColourGreen: 1})
		if _, err := c.Begin(ColourBlue, ColourGreen, "a", "b",
			CheckVerdict{OK: true}); !errors.Is(err, ErrUnsafe) {
			t.Fatalf("begin = %v, want ErrUnsafe", err)
		}
	})
}
