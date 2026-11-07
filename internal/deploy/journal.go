package deploy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Transaction phases. The forward path is preparing → switching → observing →
// draining → committing → committed; rolled_back and deferred are terminal
// outcomes. A crash between phases leaves the journal at its last write, and
// reconcile classifies what is safe to do next (plan T9).
const (
	PhasePreparing  = "preparing"
	PhaseSwitching  = "switching"
	PhaseObserving  = "observing"
	PhaseDraining   = "draining"
	PhaseCommitting = "committing"
	PhaseCommitted  = "committed"
	PhaseRolledBack = "rolled_back"
	PhaseDeferred   = "deferred"
)

// ForwardPhases lists the non-terminal phases in order.
var ForwardPhases = []string{
	PhasePreparing, PhaseSwitching, PhaseObserving, PhaseDraining, PhaseCommitting,
}

// TerminalPhase reports whether a phase ends the transaction.
func TerminalPhase(phase string) bool {
	return phase == PhaseCommitted || phase == PhaseRolledBack || phase == PhaseDeferred
}

// Journal is the durable deployment transaction record (plan §3.6): identity,
// the colours and images involved, the compatibility verdict, the switch
// intent and the last error. It is written atomically before every state
// change, so a crash never loses the intent.
type Journal struct {
	TxnID      string `json:"txn_id"`
	Phase      string `json:"phase"`
	From       string `json:"from"`
	To         string `json:"to"`
	FromImage  string `json:"from_image"`
	ToImage    string `json:"to_image"`
	CompatOK   bool   `json:"compat_ok"`
	CompatNote string `json:"compat_note,omitempty"`
	LastError  string `json:"last_error,omitempty"`
	StartedAt  string `json:"started_at"`
	UpdatedAt  string `json:"updated_at"`
}

// JournalStore reads and writes the journal atomically.
type JournalStore struct {
	path string
}

// NewJournalStore roots the journal in the state directory.
func NewJournalStore(stateDir string) *JournalStore {
	return &JournalStore{path: filepath.Join(stateDir, "deploy-journal.json")}
}

// Load returns nil when no transaction has ever run.
func (s *JournalStore) Load() (*Journal, error) {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		// An empty file records no transaction — exactly like no file.
		return nil, nil
	}
	journal := &Journal{}
	if err := json.Unmarshal(raw, journal); err != nil {
		// A torn journal is exactly the crash case reconcile must survive:
		// surface it as "unknown", never as a guessed transaction.
		return nil, fmt.Errorf("部署交易紀錄無法解析：%w", err)
	}
	return journal, nil
}

// Save writes the journal atomically (temp file, fsync, rename), so an
// interruption at any instant leaves either the previous or the new record.
func (s *JournalStore) Save(journal *Journal) error {
	journal.UpdatedAt = now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(journal, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(s.path), ".deploy-journal-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	// The state volume is shared across uids (the root recovery watch and the
	// app's `vidora` user): a 0600 temp would publish a journal that only its
	// writer can read. The record holds only colours, images and phases.
	if err := temp.Chmod(0o644); err != nil {
		temp.Close()
		os.Remove(tempName)
		return err
	}
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		os.Remove(tempName)
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		os.Remove(tempName)
		return err
	}
	if err := temp.Close(); err != nil {
		os.Remove(tempName)
		return err
	}
	if err := os.Rename(tempName, s.path); err != nil {
		os.Remove(tempName)
		return err
	}
	syncDir(filepath.Dir(s.path))
	return nil
}

// syncDir best-effort fsyncs a directory so a rename survives a crash; some
// filesystems refuse directory syncs, which must not fail the save.
func syncDir(path string) {
	handle, err := os.Open(path)
	if err != nil {
		return
	}
	defer handle.Close()
	_ = handle.Sync()
}

// Archive retires an unreadable record without destroying its bytes: the file
// is renamed beside itself for later human inspection while the live path is
// freed for the deterministic rebuild. It returns the archive path, or ""
// when there is nothing to archive.
func (s *JournalStore) Archive() (string, error) {
	if _, err := os.Lstat(s.path); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	stamp := now().UTC().Format("20060102T150405Z")
	for index := 0; ; index++ {
		suffix := ""
		if index > 0 {
			suffix = fmt.Sprintf("-%d", index+1)
		}
		archived := s.path + ".corrupt-" + stamp + suffix
		if _, err := os.Lstat(archived); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err := os.Rename(s.path, archived); err != nil {
			return "", err
		}
		return archived, nil
	}
}

// Clear removes the journal (used after a terminal record has been reported).
func (s *JournalStore) Clear() error {
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// NewTransaction starts a journal record for one update.
func NewTransaction(txnID, from, to, fromImage, toImage string) *Journal {
	return &Journal{
		TxnID:     txnID,
		Phase:     PhasePreparing,
		From:      from,
		To:        to,
		FromImage: fromImage,
		ToImage:   toImage,
		StartedAt: now().UTC().Format(time.RFC3339),
	}
}

// Transition moves the transaction to a new phase. Terminal phases are final;
// forward phases must arrive in order, so a corrupted sequence is refused
// instead of silently accepted.
func (j *Journal) Transition(phase string) error {
	if TerminalPhase(j.Phase) {
		return fmt.Errorf("部署交易 %s 已結束（%s），不可移轉至 %s", j.TxnID, j.Phase, phase)
	}
	if TerminalPhase(phase) {
		j.Phase = phase
		return nil
	}
	current, target := phaseIndex(j.Phase), phaseIndex(phase)
	if current < 0 || target < 0 {
		return fmt.Errorf("未知的部署階段 %q", phase)
	}
	if target != current+1 {
		return fmt.Errorf("部署階段不可從 %s 跳至 %s", j.Phase, phase)
	}
	j.Phase = phase
	return nil
}

func phaseIndex(phase string) int {
	for index, candidate := range ForwardPhases {
		if candidate == phase {
			return index
		}
	}
	return -1
}
