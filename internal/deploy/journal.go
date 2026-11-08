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

// Load returns nil when no transaction has ever run. A record whose mode
// drifted from the shared publication mode is republished as a side effect
// (see healSharedMode) — the bytes and the transaction they record are never
// touched.
func (s *JournalStore) Load() (*Journal, error) {
	healSharedMode(s.path)
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("部署交易紀錄無法讀取：%w", err)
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
	if err := temp.Chmod(sharedStateMode); err != nil {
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

// sharedStateMode is the publication mode for state files on the cross-uid
// deploy-state volume: readable by every uid that shares it (the root recovery
// watch and the app's `vidora` user). Writes go through temp-file renames, so
// no other uid needs write access.
const sharedStateMode = 0o644

// healSharedMode restores the shared publication mode on one state file.
// Legacy writers published 0600 files: a record written by the root watch or
// a privileged controller run stayed readable only to that uid, so the app
// saw a permanent read error while `recover` — running privileged — parsed it
// fine and found nothing to repair. Readers now republish the mode on touch
// (best-effort, mirroring the lock's self-heal), so any privileged read — the
// watch's minute tick, a CLI run, an update — heals the legacy record. The
// bytes are never touched: a valid transaction, including a deferred
// retirement obligation, is healed and never archived away over a mode drift.
func healSharedMode(path string) {
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() == sharedStateMode {
		return
	}
	_ = os.Chmod(path, sharedStateMode)
}

// sharedStateDirMode is the publication mode of the state directory on the
// cross-uid volume: the docker volume root arrives 0755 root-owned, so both
// the root keeper and the app's `vidora` user need directory write access to
// publish state files (the auto-update switch, a queued update request).
const sharedStateDirMode = 0o777

// healSharedDir makes the state directory writable across the uids that share
// the volume. Best-effort: only a privileged holder can heal a root-owned
// directory, and the keeper's next tick always can.
func healSharedDir(dir string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.Chmod(dir, sharedStateDirMode)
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
