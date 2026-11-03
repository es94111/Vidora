package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// RestoreWarning is the notice a successful restore returns. It is the last
// chance to tell an operator that an archive never contains external secrets.
const RestoreWarning = "Supply the original VIDORA_DATABASE_KEY and separate API-key/environment/session secrets; " +
	"losing the database key prevents database and backup recovery. S3 objects require separate recovery."

// Refusal marks a restore the service declined before it replaced any file.
// The HTTP layer answers 400 with the message, matching a Python ValueError,
// while genuine I/O failures stay 500.
type Refusal struct{ Message string }

func (r *Refusal) Error() string { return r.Message }

func refuse(message string) error { return &Refusal{Message: message} }

// RestoreIntentBusy is the operator-facing text an online restore returns while
// a previous one is still pending manual rollback.
const RestoreIntentBusy = "上一次線上還原未完成，請先執行 vidora-archive recover 復原後再試。"

// RestoreJobsBusy is returned when a processing job still owns the pipeline.
const RestoreJobsBusy = "背景處理工作執行中，請等待工作完成或取消後再執行還原。"

// RestoreJournalState is the on-disk .restore-pending payload.
type RestoreJournalState struct {
	Rollback string `json:"rollback"`
	Database string `json:"database"`
}

// RestoreResult is returned to the caller of a successful restore.
type RestoreResult struct {
	Restored          bool   `json:"restored"`
	RollbackDirectory string `json:"rollback_directory"`
	Warning           string `json:"warning"`
}

// RecoveryResult is returned when an interrupted swap was rolled back.
type RecoveryResult struct {
	Recovered         bool     `json:"recovered"`
	Restored          []string `json:"restored"`
	RollbackDirectory string   `json:"rollback_directory"`
}

// RestoreOptions mirrors restore_archive's keyword arguments.
type RestoreOptions struct {
	// Confirmed is the explicit RESTORE confirmation the CLI/API requires.
	Confirmed bool
	// AcknowledgeSeparateSecrets records that the operator keeps the external
	// keys the archive never contains.
	AcknowledgeSeparateSecrets bool
	// Online restores under the snapshot barrier instead of requiring a stopped
	// server, and re-opens the database afterwards.
	Online bool
	// Actor overrides the audit actor; empty picks "online-web"/"offline-cli".
	Actor string
}

// journalPath is the .restore-pending marker inside the data directory.
func (s *Service) journalPath() string {
	return filepath.Join(s.Config.DataDir, RestoreJournal)
}

// PendingJournal returns the parsed journal. present is false when no restore
// was interrupted; an unreadable or malformed journal still reports present
// with the default payload, because the file itself blocks a new restore.
func (s *Service) PendingJournal() (RestoreJournalState, bool) {
	path := s.journalPath()
	if _, err := os.Lstat(path); err != nil {
		return RestoreJournalState{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return RestoreJournalState{}, true
	}
	var state RestoreJournalState
	if err := json.Unmarshal(raw, &state); err != nil || state == (RestoreJournalState{}) {
		return RestoreJournalState{Database: filepath.Base(s.Config.DatabasePath())}, true
	}
	return state, true
}

// journalFile writes and fsyncs the pending marker before any target moves.
func (s *Service) journalFile(state RestoreJournalState) error {
	path := s.journalPath()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	payload := fmt.Sprintf(`{"rollback": %s, "database": %s}`, jsonQuote(state.Rollback), jsonQuote(state.Database))
	if _, err := io.WriteString(file, payload); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// safeJournalName accepts only a bare entry name inside the data directory.
func safeJournalName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, `/\`)
}

// RecoverPending rolls back an interrupted swap. It is only safe while no
// restore is in flight, which the caller guarantees by holding the operations
// lock.
func (s *Service) RecoverPending(ctx context.Context, actor string) (*RecoveryResult, error) {
	journal, present := s.PendingJournal()
	if !present {
		return &RecoveryResult{Restored: []string{}}, nil
	}
	if actor == "" {
		actor = "restore-recovery"
	}
	root := s.Config.DataDir
	restored := []string{}
	if safeJournalName(journal.Rollback) {
		rollback := filepath.Join(root, journal.Rollback)
		if info, err := os.Lstat(rollback); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			entries, err := os.ReadDir(rollback)
			if err != nil {
				return nil, err
			}
			names := make([]string, 0, len(entries))
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			sort.Strings(names)
			for _, name := range names {
				if !safeJournalName(name) {
					return nil, errors.New("Unsafe rollback entry")
				}
				saved := filepath.Join(rollback, name)
				if info, err := os.Lstat(saved); err != nil {
					return nil, err
				} else if info.Mode()&os.ModeSymlink != 0 {
					return nil, errors.New("Unsafe rollback entry")
				}
				target := filepath.Join(root, name)
				if info, err := os.Lstat(target); err == nil {
					if info.Mode()&os.ModeSymlink != 0 {
						return nil, errors.New("Unsafe restore target")
					}
					if info.IsDir() {
						if err := os.RemoveAll(target); err != nil {
							return nil, err
						}
					} else if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
						return nil, err
					}
				}
				if err := os.Rename(saved, target); err != nil {
					return nil, err
				}
				restored = append(restored, name)
			}
			_ = os.RemoveAll(rollback)
		}
	}
	if err := os.Remove(s.journalPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	detail := "Rolled back interrupted restore: " + strings.Join(restored, ",")
	_ = s.auditFresh(ctx, actor, "backup.restore.recovered", journal.Rollback, detail)
	return &RecoveryResult{Recovered: true, Restored: restored, RollbackDirectory: journal.Rollback}, nil
}

// guards holds the locks a restore needs for its whole duration.
func (s *Service) restoreGuards(ctx context.Context, online bool) (func(), error) {
	if !online {
		server, err := s.Locks.ServerGuard()
		if err != nil {
			return nil, err
		}
		operations, err := s.Locks.Acquire("operations")
		if err != nil {
			server()
			return nil, err
		}
		activity, err := s.Activity.Exclusive(ctx, 0)
		if err != nil {
			operations()
			server()
			return nil, err
		}
		return func() {
			activity()
			operations()
			server()
		}, nil
	}
	operations, err := s.Locks.Acquire("operations")
	if err != nil {
		return nil, err
	}
	release := func() { operations() }
	if s.Downloading() {
		release()
		return nil, admin.New(409, "Download in progress")
	}
	if _, present := s.PendingJournal(); present {
		release()
		return nil, admin.New(409, RestoreIntentBusy)
	}
	if err := s.noActiveJobs(ctx); err != nil {
		release()
		return nil, err
	}
	// Announce the intent first: run_job refuses to claim work while it exists,
	// so the barrier request below cannot be overtaken by a fresh job.
	if err := s.SetRestoreIntent(); err != nil {
		release()
		return nil, err
	}
	activity, err := s.Activity.Exclusive(ctx, time.Duration(RestoreBarrierTimeout*float64(time.Second)))
	if err != nil {
		s.ClearRestoreIntent()
		release()
		return nil, err
	}
	if err := s.noActiveJobs(ctx); err != nil {
		activity()
		s.ClearRestoreIntent()
		release()
		return nil, err
	}
	return func() {
		activity()
		s.ClearRestoreIntent()
		release()
	}, nil
}

func (s *Service) noActiveJobs(ctx context.Context) error {
	if s.Store == nil {
		return nil
	}
	jobs, err := s.Store.ListJobs(ctx, true, nil)
	if err != nil {
		return err
	}
	if len(jobs) > 0 {
		return admin.New(409, RestoreJobsBusy)
	}
	return nil
}

// Restore installs a verified archive's database and local media, keeping the
// previous files in a rollback directory until every check has passed.
func (s *Service) Restore(ctx context.Context, archivePath string, options RestoreOptions) (*RestoreResult, error) {
	if !options.Confirmed || !options.AcknowledgeSeparateSecrets {
		return nil, refuse("Explicit RESTORE confirmation and separate-secret acknowledgement are required")
	}
	info, err := os.Lstat(archivePath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, refuse("Archive must be a regular local file")
	}
	release, err := s.restoreGuards(ctx, options.Online)
	if err != nil {
		return nil, err
	}
	defer release()

	root := s.Config.DataDir
	pending := s.journalPath()
	if _, err := os.Lstat(pending); err == nil {
		return nil, refuse("Unfinished restore requires manual rollback before proceeding")
	}
	databasePath := s.Config.DatabasePath()
	if !sameDirectory(filepath.Dir(databasePath), root) {
		return nil, refuse("Database must be inside data directory")
	}
	media := filepath.Join(root, "media")
	for _, target := range []string{databasePath, media} {
		if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, refuse("Restore targets must not be symlinks")
		}
	}

	stage, err := os.MkdirTemp(root, ".restore-stage-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	if err := os.Chmod(stage, 0o700); err != nil {
		return nil, err
	}
	verified, err := VerifyArchive(archivePath, stage, VerifyOptions{
		Key:   s.Key,
		Limit: HardBytes,
		CheckDatabase: func(path string, schema int) ([]string, error) {
			_, references, err := CheckDB(ctx, path, s.Key, &schema)
			return references, err
		},
	})
	if err != nil {
		return nil, refuse(err.Error())
	}
	mode := verified.Manifest.StorageMode
	if mode != s.Mode() {
		return nil, refuse("Archive storage mode differs from configured storage; configure matching backend first")
	}
	if err := os.MkdirAll(filepath.Join(stage, "media"), 0o700); err != nil {
		return nil, err
	}
	rollbackPath := filepath.Join(root, "restore-rollback-"+store.NewUUID())
	if err := os.Mkdir(rollbackPath, 0o700); err != nil {
		return nil, err
	}

	moved := make([][2]string, 0, 4)
	installed := make([]string, 0, 2)
	committed := false
	reopened := false
	hadHandle := s.Handle != nil
	defer func() {
		if committed {
			return
		}
		if reopened && s.Handle != nil {
			// Drop the handle on the freshly installed database before the
			// rollback renames it away, so its WAL can never be paired with the
			// file that is about to come back.
			_ = s.Handle.Close()
			s.Handle = nil
			for _, suffix := range []string{"-wal", "-shm", "-journal"} {
				_ = os.Remove(databasePath + suffix)
			}
		}
		for index := len(installed) - 1; index >= 0; index-- {
			target := installed[index]
			if info, err := os.Lstat(target); err == nil {
				if info.IsDir() {
					_ = os.RemoveAll(target)
				} else {
					_ = os.Remove(target)
				}
			}
		}
		for index := len(moved) - 1; index >= 0; index-- {
			_ = os.Rename(moved[index][0], moved[index][1])
		}
		_ = os.Remove(pending)
		if s.Handle == nil && hadHandle {
			_ = s.reload(ctx)
		}
	}()

	if err := s.journalFile(RestoreJournalState{
		Rollback: filepath.Base(rollbackPath),
		Database: filepath.Base(databasePath),
	}); err != nil {
		return nil, err
	}
	// Keep WAL/SHM with the old DB. Never pair an old WAL with a new database.
	targets := []string{databasePath, databasePath + "-wal", databasePath + "-shm"}
	if mode == ModeLocal {
		targets = append(targets, media)
	}
	for _, target := range targets {
		info, err := os.Lstat(target)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("Unsafe restore target")
		}
		saved := filepath.Join(rollbackPath, filepath.Base(target))
		if err := os.Rename(target, saved); err != nil {
			return nil, err
		}
		moved = append(moved, [2]string{saved, target})
	}
	sources := []string{filepath.Join(stage, "database.sqlite3")}
	if mode == ModeLocal {
		sources = append(sources, filepath.Join(stage, "media"))
	}
	destinations := []string{databasePath}
	if mode == ModeLocal {
		destinations = append(destinations, media)
	}
	for index, source := range sources {
		if err := os.Rename(source, destinations[index]); err != nil {
			return nil, err
		}
		installed = append(installed, destinations[index])
	}
	schema := verified.Manifest.SchemaVersion
	if _, _, err := CheckDB(ctx, databasePath, s.Key, &schema); err != nil {
		return nil, err
	}
	if options.Online {
		if err := s.reload(ctx); err != nil {
			return nil, err
		}
		reopened = true
		if s.SyncUsers != nil {
			if err := s.SyncUsers(ctx); err != nil {
				return nil, err
			}
		}
	}
	actor := options.Actor
	if actor == "" {
		if options.Online {
			actor = "online-web"
		} else {
			actor = "offline-cli"
		}
	}
	detail := "Verified offline restore; external secrets required"
	if options.Online {
		detail = "Verified online restore; external secrets required"
	}
	if err := s.auditFresh(ctx, actor, "backup.restore", filepath.Base(archivePath), detail); err != nil {
		return nil, err
	}
	if err := os.Remove(pending); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	committed = true
	return &RestoreResult{
		Restored:          true,
		RollbackDirectory: filepath.Base(rollbackPath),
		Warning:           RestoreWarning,
	}, nil
}

// auditFresh records a restore event through its own connection. The pool may
// still reference the inode a restore just moved aside, and an offline restore
// runs with no pool at all, so the audit never borrows the service handle.
// When the database file is absent the audit is skipped instead of opening a
// new one: db.Open creates the file, and an empty database would then be
// refused at the next startup. Python wraps the same audit in try/except.
func (s *Service) auditFresh(ctx context.Context, actor, action, target, detail string) error {
	path := s.Config.DatabasePath()
	if _, err := os.Stat(path); err != nil {
		return err
	}
	handle, err := db.Open(ctx, path, s.Key, db.Options{})
	if err != nil {
		return err
	}
	defer handle.Close()
	return admin.Audit(ctx, handle, actor, action, target, detail)
}

// sameDirectory compares two directories after resolving symlinks, matching
// Path.resolve() in restore.py.
func sameDirectory(left, right string) bool {
	resolvedLeft, err := filepath.EvalSymlinks(left)
	if err != nil {
		resolvedLeft = filepath.Clean(left)
	}
	resolvedRight, err := filepath.EvalSymlinks(right)
	if err != nil {
		resolvedRight = filepath.Clean(right)
	}
	return resolvedLeft == resolvedRight
}

// reload re-opens the database after its file was replaced, then brings it to
// LatestVersion. An archive carrying an older schema is upgraded through the
// pending steps that are safe to replay on existing rows (index-only
// migrations); an archive that still needs a recorded step is refused here,
// because those statements cannot replay their data-dependent branches in
// place and the server must not serve traffic on a stale schema.
func (s *Service) reload(ctx context.Context) error {
	path := s.Config.DatabasePath()
	if s.Handle != nil {
		if err := s.Handle.Close(); err != nil {
			return err
		}
	}
	handle, err := db.Open(ctx, path, s.Key, db.Options{})
	if err != nil {
		return err
	}
	if _, err := store.Apply(ctx, handle); err != nil {
		handle.Close()
		return err
	}
	s.Handle = handle
	s.Store = store.New(handle)
	return s.InstallSchema(ctx)
}
