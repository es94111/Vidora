package archive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// testKey is a throwaway 256-bit key; it never protects real data.
var testKey = func() []byte {
	key, err := hex.DecodeString(strings.Repeat("2f", 32))
	if err != nil {
		panic(err)
	}
	return key
}()

// openService builds a migrated data directory the way the server does.
func openService(t *testing.T) *Service {
	t.Helper()
	return openServiceWithKey(t, testKey)
}

// openServiceWithKey is openService with an explicit database key, so the
// cross-language tests can work with an archive both toolchains can open.
func openServiceWithKey(t *testing.T, key []byte) *Service {
	t.Helper()
	directory := t.TempDir()
	cfg := config.Config{DataDir: directory, DatabaseKey: hex.EncodeToString(key)}
	ctx := context.Background()
	handle, err := db.Open(ctx, cfg.DatabasePath(), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	service := New(cfg, key)
	service.Handle = handle
	service.Store = store.New(handle)
	if err := service.InstallSchema(ctx); err != nil {
		t.Fatalf("install registry: %v", err)
	}
	return service
}

// saveSettings persists a settings row through the public API.
func saveSettings(t *testing.T, service *Service, values map[string]any) SettingsView {
	t.Helper()
	view, err := service.SaveSettings(context.Background(), "tester", values)
	if err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return view
}

func TestSettingsDefaultsMatchPython(t *testing.T) {
	service := openService(t)
	view, err := service.Settings(context.Background())
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	if view.Enabled || view.DailyUTC != "03:00" || view.RetainCount != 7 || view.MaxArchiveBytes != HardBytes {
		t.Fatalf("unexpected defaults: %+v", view)
	}
	if view.StorageMode != ModeLocal {
		t.Fatalf("storage mode = %q, want %q", view.StorageMode, ModeLocal)
	}
	if !strings.Contains(view.RestoreGuide, "vidora-archive restore") {
		t.Fatalf("restore guidance lost the manual command: %q", view.RestoreGuide)
	}
}

func TestSaveSettingsRejectsOutOfRangeValues(t *testing.T) {
	service := openService(t)
	cases := []map[string]any{
		{"retain_count": 0},
		{"retain_count": 366},
		{"max_archive_bytes": MinArchiveBytes - 1},
		{"max_archive_bytes": HardBytes + 1},
		{"daily_utc": "24:00"},
		{"daily_utc": "3:00"},
	}
	for _, payload := range cases {
		if _, err := service.SaveSettings(context.Background(), "tester", payload); err == nil {
			t.Fatalf("accepted invalid settings %v", payload)
		} else if status := admin.StatusOf(err); status != 400 {
			t.Fatalf("status for %v = %d, want 400", payload, status)
		}
	}
	view := saveSettings(t, service, map[string]any{"enabled": true, "retain_count": 3})
	if !view.Enabled || view.RetainCount != 3 || view.DailyUTC != "03:00" {
		t.Fatalf("partial update did not merge: %+v", view)
	}
}

func TestListBackupsAcceptsQueryStringPagination(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	// The HTTP query adapter hands every filter over as a string.
	result, err := service.ListBackups(ctx, map[string]any{"limit": "25", "offset": "0"})
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if result.Limit != 25 || result.Offset != 0 || result.Page != 1 || len(result.Items) != 0 {
		t.Fatalf("unexpected page: %+v", result)
	}
	result, err = service.ListBackups(ctx, map[string]any{"limit": "10", "page": "2"})
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if result.Limit != 10 || result.Offset != 10 || result.Page != 2 {
		t.Fatalf("unexpected page: %+v", result)
	}
	result, err = service.ListBackups(ctx, map[string]any{"page_size": "30", "offset": "3"})
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if result.PageSize != 30 || result.Offset != 3 {
		t.Fatalf("unexpected page: %+v", result)
	}
	for _, filters := range []map[string]any{
		{"limit": "x"}, {"limit": ""}, {"offset": "-1"}, {"limit": "101"}, {"page": "0"},
	} {
		if _, err := service.ListBackups(ctx, filters); err == nil {
			t.Fatalf("accepted invalid pagination %v", filters)
		} else if status := admin.StatusOf(err); status != 400 {
			t.Fatalf("status for %v = %d, want 400", filters, status)
		}
	}
}

func TestCreateBackupRoundTrip(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	row, err := service.CreateBackup(ctx, "tester")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if row.Status != "complete" || row.SizeBytes <= 0 || len(row.SHA256) != 64 {
		t.Fatalf("unexpected row: %+v", row)
	}
	path, err := service.ArchivePath(row.ID)
	if err != nil {
		t.Fatalf("archive path: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != row.SizeBytes {
		t.Fatalf("stored archive does not match the registry: %v", err)
	}

	validated, err := service.Validate(ctx, "tester", row.ID)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if validated.Status != "complete" {
		t.Fatalf("validated status = %q", validated.Status)
	}

	download, name, release, err := service.OpenDownload(ctx, row.ID)
	if err != nil {
		t.Fatalf("open download: %v", err)
	}
	if download != path || name != "vidora-backup-"+row.ID+".vdb" {
		t.Fatalf("unexpected download %q %q", download, name)
	}
	if !service.Downloading() {
		t.Fatal("download counter did not rise")
	}
	release()
	if service.Downloading() {
		t.Fatal("download counter did not fall")
	}

	if err := service.Delete(ctx, "tester", row.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("archive survived deletion: %v", err)
	}
	if _, err := service.Registered(ctx, row.ID); admin.StatusOf(err) != 404 {
		t.Fatalf("registry row survived deletion: %v", err)
	}
}

// TestStartBackupSurvivesCallerCancellation pins that the background build
// outlives the request context: the HTTP handler answers 202 and its context
// is cancelled at once, which must not abort the running build.
func TestStartBackupSurvivesCallerCancellation(t *testing.T) {
	service := openService(t)
	ctx, cancel := context.WithCancel(context.Background())
	row, err := service.StartBackup(ctx, "tester")
	if err != nil {
		t.Fatalf("start backup: %v", err)
	}
	if row.Status != "running" {
		t.Fatalf("initial status = %q, want running", row.Status)
	}
	cancel()
	if err := service.WaitForWorker(context.Background()); err != nil {
		t.Fatalf("wait for worker: %v", err)
	}
	finished, err := service.Registered(context.Background(), row.ID)
	if err != nil {
		t.Fatalf("registered: %v", err)
	}
	if finished.Status != "complete" || finished.SizeBytes <= 0 || len(finished.SHA256) != 64 {
		t.Fatalf("background backup did not survive caller cancellation: %+v", finished)
	}
}

// TestProduceRecordsFailureAfterCancellation pins that a build killed by
// caller cancellation records its failure instead of leaving a running row
// for Recover to relabel as an interrupted-by-restart backup.
func TestProduceRecordsFailureAfterCancellation(t *testing.T) {
	service := openService(t)
	id, settings, mode, ready, err := service.Begin(context.Background(), "tester", false)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if !ready {
		t.Fatal("begin was not ready")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Produce(canceled, "tester", id, settings, mode, false); err != nil {
		t.Fatalf("produce: %v", err)
	}
	row, err := service.Registered(context.Background(), id)
	if err != nil {
		t.Fatalf("registered: %v", err)
	}
	if row.Status != "failed" || row.Error != messageFailed {
		t.Fatalf("unexpected row after cancelled build: %+v", row)
	}
}

func TestValidateMarksCorruptArchiveInvalid(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	row, err := service.CreateBackup(ctx, "tester")
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	path, err := service.ArchivePath(row.ID)
	if err != nil {
		t.Fatalf("archive path: %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	body[len(body)-1] ^= 0xff
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("corrupt archive: %v", err)
	}
	validated, err := service.Validate(ctx, "tester", row.ID)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if validated.Status != "invalid" {
		t.Fatalf("status = %q, want invalid", validated.Status)
	}
	if _, _, _, err := service.OpenDownload(ctx, row.ID); admin.StatusOf(err) != 409 {
		t.Fatalf("download of an invalid archive: %v", err)
	}
}

func TestDeleteRefusesRunningBackup(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	id := newBackupID()
	if _, err := service.Handle.ExecContext(ctx,
		"INSERT INTO admin_backups(id,status,created_at,storage_mode) VALUES(?,'running',?,'local')",
		id, service.timestamp()); err != nil {
		t.Fatalf("insert running row: %v", err)
	}
	if err := service.Delete(ctx, "tester", id); admin.StatusOf(err) != 409 {
		t.Fatalf("delete running: %v", err)
	}
}

func TestRecoverFailsInterruptedRowsAndClearsPartials(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	id := newBackupID()
	if _, err := service.Handle.ExecContext(ctx,
		"INSERT INTO admin_backups(id,status,created_at,storage_mode,claim_until) VALUES(?,'running',?,'local',?)",
		id, service.timestamp(), service.timestamp()+ClaimSeconds); err != nil {
		t.Fatalf("insert running row: %v", err)
	}
	root, err := service.Root()
	if err != nil {
		t.Fatalf("root: %v", err)
	}
	stale := filepath.Join(root, ".partial-"+newBackupID()+".vdb")
	if err := os.WriteFile(stale, []byte("stale"), 0o600); err != nil {
		t.Fatalf("write partial: %v", err)
	}
	_ = service.SetRestoreIntent()
	if err := service.Recover(ctx); err != nil {
		t.Fatalf("recover: %v", err)
	}
	row, err := service.Registered(ctx, id)
	if err != nil {
		t.Fatalf("registered: %v", err)
	}
	if row.Status != "failed" || row.Error != interruptedMessage || row.ClaimUntil != 0 {
		t.Fatalf("unexpected recovered row: %+v", row)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale partial survived: %v", err)
	}
	if service.RestoreIntent() {
		t.Fatal("restore intent marker survived recovery")
	}
}

func TestRetainKeepsNewestArchives(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	root, err := service.Root()
	if err != nil {
		t.Fatalf("root: %v", err)
	}
	ids := make([]string, 0, 4)
	for index := 0; index < 4; index++ {
		id := newBackupID()
		path := filepath.Join(root, id+".vdb")
		if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
			t.Fatalf("write archive: %v", err)
		}
		if _, err := service.Handle.ExecContext(ctx,
			"INSERT INTO admin_backups(id,status,created_at,finished_at,size_bytes,sha256,storage_mode) "+
				"VALUES(?,'complete',?,?,7,'digest','local')",
			id, float64(index), float64(index)); err != nil {
			t.Fatalf("insert row: %v", err)
		}
		ids = append(ids, id)
	}
	if err := service.Retain(ctx, 2); err != nil {
		t.Fatalf("retain: %v", err)
	}
	remaining, err := service.queryBackups(ctx, " ORDER BY created_at")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(remaining) != 2 || remaining[0].ID != ids[2] || remaining[1].ID != ids[3] {
		t.Fatalf("retention kept the wrong rows: %+v", remaining)
	}
	for _, id := range ids[:2] {
		if _, err := os.Stat(filepath.Join(root, id+".vdb")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("archive %s survived retention", id)
		}
	}
}

func TestBeginRejectsAFullRegistry(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	for index := 0; index < RegistryLimit; index++ {
		if _, err := service.Handle.ExecContext(ctx,
			"INSERT INTO admin_backups(id,status,created_at,storage_mode) VALUES(?,'failed',?,'local')",
			newBackupID(), float64(index)); err != nil {
			t.Fatalf("insert row: %v", err)
		}
	}
	_, _, _, _, err := service.Begin(ctx, "tester", false)
	if admin.StatusOf(err) != 409 || !strings.Contains(err.Error(), "100") {
		t.Fatalf("begin on a full registry: %v", err)
	}
}

func TestBuildRejectsAnOversizedArchive(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	_, _, err := service.Build(ctx, newBackupID(), ModeLocal, 4096)
	if err == nil {
		t.Fatal("build accepted an archival limit below the database size")
	}
}

func TestUploadRoundTrip(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	builtID := newBackupID()
	built, _, err := service.Build(ctx, builtID, ModeLocal, HardBytes)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	path, err := service.ArchivePath(builtID)
	if err != nil {
		t.Fatalf("archive path: %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read built archive: %v", err)
	}
	if int64(len(body)) != built {
		t.Fatalf("built size %d does not match %d", built, len(body))
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("drop built archive: %v", err)
	}

	uploaded, err := service.Upload(ctx, "tester", bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if uploaded.Status != "complete" || uploaded.SizeBytes != int64(len(body)) || uploaded.StorageMode != ModeLocal {
		t.Fatalf("unexpected upload row: %+v", uploaded)
	}
	digest := sha256.Sum256(body)
	if uploaded.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("upload digest %q is not the archive digest", uploaded.SHA256)
	}
	if _, err := service.Validate(ctx, "tester", uploaded.ID); err != nil {
		t.Fatalf("validate upload: %v", err)
	}
}

func TestUploadRejectsShortStream(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	if _, err := service.Upload(ctx, "tester", bytes.NewReader([]byte("truncated")), 4096); err == nil {
		t.Fatal("upload accepted a short stream")
	} else if admin.StatusOf(err) != 400 || !strings.Contains(err.Error(), "Unexpected end of upload stream") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUploadRejectsOversizedBodyUpFront(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	_, err := service.Upload(ctx, "tester", bytes.NewReader([]byte("tiny")), HardBytes+1)
	if admin.StatusOf(err) != 413 {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUploadRejectsAnUnreadableArchive(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	body := bytes.Repeat([]byte("not an archive"), 64)
	_, err := service.Upload(ctx, "tester", bytes.NewReader(body), int64(len(body)))
	if admin.StatusOf(err) != 400 || !strings.Contains(err.Error(), "無效或已損毀的備份檔案") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestTickHonoursTheDailySlot(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	saveSettings(t, service, map[string]any{"enabled": false, "daily_utc": "03:00"})

	service.Now = func() time.Time { return time.Date(2024, 5, 1, 4, 0, 0, 0, time.UTC) }
	if row, err := service.Tick(ctx); err != nil || row != nil {
		t.Fatalf("disabled backup ran: %v %v", row, err)
	}

	saveSettings(t, service, map[string]any{"enabled": true})
	service.Now = func() time.Time { return time.Date(2024, 5, 1, 2, 59, 0, 0, time.UTC) }
	if row, err := service.Tick(ctx); err != nil || row != nil {
		t.Fatalf("backup ran before its slot: %v %v", row, err)
	}

	service.Now = func() time.Time { return time.Date(2024, 5, 1, 3, 0, 0, 0, time.UTC) }
	row, err := service.Tick(ctx)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if row == nil || row.Status != "complete" {
		t.Fatalf("scheduled backup did not complete: %+v", row)
	}
	if again, err := service.Tick(ctx); err != nil || again != nil {
		t.Fatalf("second tick duplicated the day: %v %v", again, err)
	}
}

func TestRestoreIncludesPrivateReadingSpeech(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	video, err := service.Store.CreateVideo(ctx, "reading backup", nil, nil, "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	audio := []byte("ID3-restored")
	g, err := service.Store.StartReadingSpeech(ctx, store.StartReadingSpeech{
		Document:  store.ReadingSpeechDocument{Owner: "owner", VideoID: video["id"].(string), Kind: "intro_zh"},
		RequestID: "archive-fixture", Total: 1, Part: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	part, err := service.Store.ClaimReadingSpeechPart(ctx, g.ID, 0)
	if err != nil || part == nil {
		t.Fatalf("claim: %v %v", part, err)
	}
	disk := filepath.Join(service.Config.DataDir, "media", part.StagingKey)
	if err := os.MkdirAll(filepath.Dir(disk), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(disk, audio, 0o600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(audio)
	if err := service.Store.FinishReadingSpeechPart(ctx, g, part, int64(len(audio)), hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	staged, err := service.Store.StartReadingSpeech(ctx, store.StartReadingSpeech{
		Document:  store.ReadingSpeechDocument{Owner: "owner", VideoID: video["id"].(string), Kind: "summary_zh"},
		RequestID: "archive-staging", Total: 1, Part: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := service.Store.ClaimReadingSpeechPart(ctx, staged.ID, 0)
	if err != nil || attempt == nil {
		t.Fatalf("claim staging: %v %v", attempt, err)
	}
	if err := service.Store.MarkReadingSpeechDispatched(ctx, attempt); err != nil {
		t.Fatal(err)
	}
	stagedPath := filepath.Join(service.Config.DataDir, "media", attempt.StagingKey)
	if err := os.MkdirAll(filepath.Dir(stagedPath), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, bytes := range map[string][]byte{stagedPath: audio, stagedPath + ".json": []byte("{\"Reported\":44}")} {
		if err := os.WriteFile(path, bytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	path := buildBackup(t, service)
	if err := os.WriteFile(disk, []byte("different media"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Restore(ctx, path, confirmed); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(disk)
	if err != nil || !bytes.Equal(restored, audio) {
		t.Fatalf("restored private audio = %q, %v", restored, err)
	}
	for path, expected := range map[string][]byte{stagedPath: audio, stagedPath + ".json": []byte("{\"Reported\":44}")} {
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, expected) {
			t.Fatalf("private staging %s = %q, %v", filepath.Base(path), data, err)
		}
	}

	_, refs, err := CheckDB(ctx, service.Config.DatabasePath(), service.Key, nil)
	if err != nil || !slices.Contains(refs, part.StagingKey) {
		t.Fatalf("restored DB does not reference private audio: %v, %v", refs, err)
	}
}
