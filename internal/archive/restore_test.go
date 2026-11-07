package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
)

// confirmed is the flag combination every real restore needs.
var confirmed = RestoreOptions{Confirmed: true, AcknowledgeSeparateSecrets: true}

// markDatabase adds a table the backup cannot contain, so a restore is
// observable from the live database alone.
func markDatabase(t *testing.T, service *Service) {
	t.Helper()
	ctx := context.Background()
	if _, err := service.Handle.ExecContext(ctx, `CREATE TABLE restore_marker (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatalf("create marker: %v", err)
	}
	if _, err := service.Handle.ExecContext(ctx, `INSERT INTO restore_marker (id) VALUES (1)`); err != nil {
		t.Fatalf("insert marker: %v", err)
	}
}

// hasMarker reports whether the database on disk carries the marker table. It
// opens its own connection so it always inspects the file a restore installed
// and never the inode a live pool may still hold.
func hasMarker(t *testing.T, service *Service) bool {
	t.Helper()
	ctx := context.Background()
	handle, err := db.Open(ctx, service.Config.DatabasePath(), testKey, db.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("open restored database: %v", err)
	}
	defer handle.Close()
	var name string
	if err := handle.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'restore_marker'`).Scan(&name); err != nil {
		return false
	}
	return name == "restore_marker"
}

// queryInt runs one scalar query through the service pool.
func queryInt(t *testing.T, service *Service, query string) int {
	t.Helper()
	var value int
	if err := service.Handle.QueryRowContext(context.Background(), query).Scan(&value); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return value
}

// buildBackup produces one complete local archive and returns its path.
func buildBackup(t *testing.T, service *Service) string {
	t.Helper()
	id := newBackupID()
	if _, _, err := service.Build(context.Background(), id, ModeLocal, HardBytes); err != nil {
		t.Fatalf("build: %v", err)
	}
	path, err := service.ArchivePath(id)
	if err != nil {
		t.Fatalf("archive path: %v", err)
	}
	return path
}

func TestRestoreRequiresExplicitConfirmation(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	archive := buildBackup(t, service)
	cases := []RestoreOptions{
		{},
		{Confirmed: true},
		{AcknowledgeSeparateSecrets: true},
	}
	for _, options := range cases {
		if _, err := service.Restore(ctx, archive, options); err == nil {
			t.Fatalf("restore accepted %+v", options)
		}
	}
	if hasMarker(t, service) {
		t.Fatal("a refused restore changed the database")
	}
}

func TestRestoreInstallsTheArchiveAndKeepsRollback(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	archive := buildBackup(t, service)
	markDatabase(t, service)

	result, err := service.Restore(ctx, archive, confirmed)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !result.Restored || result.Warning != RestoreWarning {
		t.Fatalf("unexpected result: %+v", result)
	}
	if hasMarker(t, service) {
		t.Fatal("restore kept the post-backup marker")
	}
	rollback := filepath.Join(service.Config.DataDir, result.RollbackDirectory)
	if !strings.HasPrefix(result.RollbackDirectory, "restore-rollback-") {
		t.Fatalf("unexpected rollback name %q", result.RollbackDirectory)
	}
	info, err := os.Stat(filepath.Join(rollback, "vidora.sqlite3"))
	if err != nil || info.Size() == 0 {
		t.Fatalf("rollback database missing: %v", err)
	}
	if _, ok := service.PendingJournal(); ok {
		t.Fatal("journal survived a committed restore")
	}
}

// TestRestoreBackupSurvivesCallerCancellation pins the online restore to the
// service, not the request: a confirmed restore must finish even when the
// operator's connection (and its context) dies before the work starts.
func TestRestoreBackupSurvivesCallerCancellation(t *testing.T) {
	service := openService(t)
	row, err := service.CreateBackup(context.Background(), "tester")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	markDatabase(t, service)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := service.RestoreBackup(canceled, "tester", row.ID, map[string]any{
		"confirm":                      "RESTORE",
		"acknowledge_separate_secrets": true,
	})
	if err != nil {
		t.Fatalf("restore backup: %v", err)
	}
	if restored, _ := result["restored"].(bool); !restored {
		t.Fatalf("unexpected result: %+v", result)
	}
	if hasMarker(t, service) {
		t.Fatal("restore kept the post-backup marker")
	}
}

func TestRestoreRefusesAStorageModeMismatch(t *testing.T) {
	service := openService(t)
	archive := buildBackup(t, service)
	t.Setenv("VIDORA_S3_BUCKET", "vidora-backups")
	_, err := service.Restore(context.Background(), archive, confirmed)
	if err == nil || !strings.Contains(err.Error(), "storage mode differs") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRestoreRefusesSymlinksAndBadArchives(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	archive := buildBackup(t, service)

	link := filepath.Join(service.Config.DataDir, "linked.vdb")
	if err := os.Symlink(archive, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := service.Restore(ctx, link, confirmed); err == nil ||
		!strings.Contains(err.Error(), "regular local file") {
		t.Fatalf("symlinked archive accepted: %v", err)
	}

	broken := filepath.Join(service.Config.DataDir, "broken.vdb")
	if err := os.WriteFile(broken, []byte("not an archive"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := service.Restore(ctx, broken, confirmed); err == nil {
		t.Fatal("corrupt archive accepted")
	}
}

func TestOnlineRestoreReloadsTheDatabase(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	archive := buildBackup(t, service)
	markDatabase(t, service)
	synced := 0
	service.SyncUsers = func(context.Context) error {
		synced++
		return nil
	}

	options := confirmed
	options.Online = true
	result, err := service.Restore(ctx, archive, options)
	if err != nil {
		t.Fatalf("online restore: %v", err)
	}
	if !result.Restored || synced != 1 {
		t.Fatalf("result %+v after %d syncs", result, synced)
	}
	// The reopened handle must serve the restored database, not the old inode.
	if hasMarker(t, service) {
		t.Fatal("online restore kept the post-backup marker")
	}
	queryInt(t, service, `SELECT COUNT(*) FROM admin_backups`)
}

func TestOnlineRestoreRollsBackWhenPostInstallFails(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	archive := buildBackup(t, service)
	markDatabase(t, service)
	service.SyncUsers = func(context.Context) error { return errors.New("sync exploded") }

	options := confirmed
	options.Online = true
	if _, err := service.Restore(ctx, archive, options); err == nil ||
		!strings.Contains(err.Error(), "sync exploded") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !hasMarker(t, service) {
		t.Fatal("rollback did not restore the pre-restore database")
	}
	if rows := queryInt(t, service, `SELECT COUNT(*) FROM restore_marker`); rows != 1 {
		t.Fatalf("marker rows = %d", rows)
	}
	if _, ok := service.PendingJournal(); ok {
		t.Fatal("journal survived a rolled back restore")
	}
	// WAL mode keeps a write-ahead log beside an open database, so the absence
	// of -wal is no longer the invariant. What must hold is that the file pair
	// left behind recovers as one coherent database: the failed install's log
	// is removed before the rename back, so any surviving WAL belongs to the
	// restored file and recovery keeps serving the pre-restore rows.
	var coherence string
	if err := service.Handle.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&coherence); err != nil || coherence != "ok" {
		t.Fatalf("rolled back database failed quick_check: %q, %v", coherence, err)
	}
}

func TestRestoreRefusesWhileAJournalIsPending(t *testing.T) {
	service := openService(t)
	archive := buildBackup(t, service)
	state := RestoreJournalState{Rollback: "restore-rollback-manual", Database: "vidora.sqlite3"}
	if err := service.journalFile(state); err != nil {
		t.Fatalf("write journal: %v", err)
	}
	_, err := service.Restore(context.Background(), archive, confirmed)
	if err == nil || !strings.Contains(err.Error(), "Unfinished restore") {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := os.Remove(service.journalPath()); err != nil {
		t.Fatalf("remove journal: %v", err)
	}
}

func TestRecoverPendingRestoresTheRolledBackDatabase(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	databasePath := service.Config.DatabasePath()

	rollback := filepath.Join(service.Config.DataDir, "restore-rollback-"+newBackupID())
	if err := os.Mkdir(rollback, 0o700); err != nil {
		t.Fatalf("mkdir rollback: %v", err)
	}
	if err := service.Handle.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	service.Handle = nil
	if err := os.Rename(databasePath, filepath.Join(rollback, "vidora.sqlite3")); err != nil {
		t.Fatalf("park database: %v", err)
	}
	// A half installed archive leaves a database the key cannot open.
	if err := os.WriteFile(databasePath, []byte("half installed"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	state := RestoreJournalState{Rollback: filepath.Base(rollback), Database: "vidora.sqlite3"}
	if err := service.journalFile(state); err != nil {
		t.Fatalf("write journal: %v", err)
	}

	result, err := service.RecoverPending(ctx, "offline-cli")
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if !result.Recovered || len(result.Restored) != 1 || result.Restored[0] != "vidora.sqlite3" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, ok := service.PendingJournal(); ok {
		t.Fatal("journal survived recovery")
	}
	body, err := os.ReadFile(databasePath)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(body) == "half installed" {
		t.Fatal("recovery left the half installed database in place")
	}
}

func TestRecoverPendingIsANoOpWithoutAJournal(t *testing.T) {
	service := openService(t)
	result, err := service.RecoverPending(context.Background(), "offline-cli")
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if result.Recovered || len(result.Restored) != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestSafeJournalNameRejectsTraversal(t *testing.T) {
	cases := map[string]bool{
		"":                          false,
		".":                         false,
		"..":                        false,
		"restore-rollback-abc":      true,
		"../restore-rollback-abc":   false,
		"restore/rollback":          false,
		"restore-rollback-abc/../x": false,
	}
	for name, want := range cases {
		if got := safeJournalName(name); got != want {
			t.Fatalf("safeJournalName(%q) = %v, want %v", name, got, want)
		}
	}
}
