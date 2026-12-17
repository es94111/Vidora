package megas4

import (
	"context"
	"errors"
	"github.com/es94111/vidora/internal/store"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// seedMediaRows registers one video whose original lives under key in
// both the videos row and a live media_assets row, the two sources the
// migration enumerates.
func seedMediaRows(t *testing.T, service *Service, videoID, key string) {
	t.Helper()
	ctx := context.Background()
	if _, err := service.Handle.ExecContext(ctx,
		"INSERT INTO videos(id, title, media_key, settings_json, created_at) VALUES(?, ?, ?, '{}', ?)",
		videoID, "video "+videoID, key, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("insert video: %v", err)
	}
	if _, err := service.Handle.ExecContext(ctx,
		"INSERT INTO media_assets(id, video_id, owner, storage_key, created_at) VALUES(?, ?, 'owner', ?, ?)",
		videoID+"-asset", videoID, key, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("insert media asset: %v", err)
	}
}

func writeLocalMedia(t *testing.T, root, key, content string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write local media: %v", err)
	}
	return path
}

// bootWithStoredSettings simulates the main.go startup path: Storage()
// builds this process's backend client from the stored settings — which
// records the boot destination the migration gate compares against —
// and the process is flagged as running on the MEGA S4 backend. The
// settings must already be seeded.
func bootWithStoredSettings(t *testing.T, service *Service) {
	t.Helper()
	if _, wanted, err := service.Storage(context.Background()); err != nil || !wanted {
		t.Fatalf("boot storage: wanted=%v err=%v", wanted, err)
	}
	service.BackendActive = true
}

// waitForMigrate polls the status until the background run lands.
func waitForMigrate(t *testing.T, service *Service) Status {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		status, err := service.Get(context.Background())
		if err != nil {
			t.Fatalf("get status: %v", err)
		}
		if status.MigrateStatus != "running" && status.MigrateStatus != "" {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("migration did not finish; status = %+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestMigrateMovesLocalVideosToBucket(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	root := t.TempDir()
	service.MediaRoot = root
	bootWithStoredSettings(t, service)
	ctx := context.Background()

	// Key A is already in the bucket at the same size; key B is new;
	// key C is registered but its local file is gone.
	seedMediaRows(t, service, "v-a", "v-a/original.mp4")
	seedMediaRows(t, service, "v-b", "v-b/original.mp4")
	seedMediaRows(t, service, "v-c", "v-c/original.mp4")
	pathA := writeLocalMedia(t, root, "v-a/original.mp4", "aaaaaaaaaa")
	pathB := writeLocalMedia(t, root, "v-b/original.mp4", "bbbbbbbbbbbbbbbb")
	fake.objects["v-a/original.mp4"] = []byte("aaaaaaaaaa")

	status, err := service.StartMigrate(ctx)
	if err != nil {
		t.Fatalf("start migrate: %v", err)
	}
	if status.MigrateStatus != "running" {
		t.Fatalf("status after start = %+v, want running", status)
	}
	status = waitForMigrate(t, service)
	if status.MigrateStatus != "completed" {
		t.Fatalf("final status = %+v, want completed", status)
	}
	if status.MigrateTotal != 3 || status.MigrateDone != 2 || status.MigrateSkipped != 1 ||
		status.MigrateMissing != 1 || status.MigrateFailed != 0 {
		t.Fatalf("counters = %+v", status)
	}
	if status.MigrateBytes != int64(len("aaaaaaaaaa")+len("bbbbbbbbbbbbbbbb")) {
		t.Fatalf("bytes = %d", status.MigrateBytes)
	}
	if status.MigrateStartedAt == "" || status.MigrateFinishedAt == "" {
		t.Fatalf("timestamps missing: %+v", status)
	}
	// B landed in the bucket with its content; A was already there.
	if got, ok := fake.object("v-b/original.mp4"); !ok || string(got) != "bbbbbbbbbbbbbbbb" {
		t.Fatalf("bucket B = %q, %v", got, ok)
	}
	// Both local copies are gone (and their now-empty folders pruned).
	for _, path := range []string{pathA, pathB} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("local copy %s still exists (err=%v)", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "v-a")); !os.IsNotExist(err) {
		t.Fatalf("empty folder v-a not pruned (err=%v)", err)
	}
}

func TestMigrateFailureKeepsLocalCopyAndRerunResumes(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	root := t.TempDir()
	service.MediaRoot = root
	bootWithStoredSettings(t, service)
	ctx := context.Background()

	seedMediaRows(t, service, "v-a", "v-a/original.mp4")
	seedMediaRows(t, service, "v-b", "v-b/original.mp4")
	pathA := writeLocalMedia(t, root, "v-a/original.mp4", "aaaaaaaaaa")
	pathB := writeLocalMedia(t, root, "v-b/original.mp4", "bbbbbbbbbbbbbbbb")
	fake.objects["v-a/original.mp4"] = []byte("aaaaaaaaaa")
	fake.failKeys["v-b/original.mp4"] = 500

	if _, err := service.StartMigrate(ctx); err != nil {
		t.Fatalf("start migrate: %v", err)
	}
	status := waitForMigrate(t, service)
	if status.MigrateStatus != "partial" || status.MigrateFailed != 1 || status.MigrateDone != 1 {
		t.Fatalf("status after failed run = %+v, want partial with 1 done / 1 failed", status)
	}
	if len(status.MigrateFailedKeys) != 1 || status.MigrateFailedKeys[0] != "v-b/original.mp4" {
		t.Fatalf("failed keys = %v", status.MigrateFailedKeys)
	}
	if status.MigrateError == "" {
		t.Fatalf("error summary missing: %+v", status)
	}
	// The failed key keeps its local copy; the migrated one is gone.
	if _, err := os.Stat(pathB); err != nil {
		t.Fatalf("failed key lost its local copy: %v", err)
	}
	if _, err := os.Stat(pathA); !os.IsNotExist(err) {
		t.Fatalf("migrated key kept its local copy (err=%v)", err)
	}

	// Fix the bucket and re-run: the failed key moves now; the
	// already-migrated key's local file is gone, so it counts as
	// missing rather than failing the run.
	delete(fake.failKeys, "v-b/original.mp4")
	if _, err := service.StartMigrate(ctx); err != nil {
		t.Fatalf("restart migrate: %v", err)
	}
	status = waitForMigrate(t, service)
	if status.MigrateStatus != "completed" || status.MigrateFailed != 0 {
		t.Fatalf("status after rerun = %+v, want completed", status)
	}
	if got, ok := fake.object("v-b/original.mp4"); !ok || string(got) != "bbbbbbbbbbbbbbbb" {
		t.Fatalf("bucket B after rerun = %q, %v", got, ok)
	}
	if _, err := os.Stat(pathB); !os.IsNotExist(err) {
		t.Fatalf("local copy of B still exists after rerun (err=%v)", err)
	}
}

func TestStartMigratePreconditionsAndConflict(t *testing.T) {
	service := testService(t)
	ctx := context.Background()

	// Nothing configured: enabling is required first.
	if _, err := service.StartMigrate(ctx); err == nil {
		t.Fatal("migrate without settings succeeded")
	} else {
		var invalid *InvalidError
		if !errors.As(err, &invalid) {
			t.Fatalf("error = %v, want InvalidError", err)
		}
	}

	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	bootWithStoredSettings(t, service)
	// Enabled and complete, but no media root injected.
	if _, err := service.StartMigrate(ctx); err == nil {
		t.Fatal("migrate without a media root succeeded")
	}
	service.MediaRoot = filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := service.StartMigrate(ctx); err == nil {
		t.Fatal("migrate with a missing media root succeeded")
	} else {
		var invalid *InvalidError
		if !errors.As(err, &invalid) {
			t.Fatalf("error = %v, want InvalidError", err)
		}
	}

	// A run already in flight refuses a second start.
	service.MediaRoot = t.TempDir()
	service.migrateMu.Lock()
	service.migrateRunning = true
	service.migrateMu.Unlock()
	if _, err := service.StartMigrate(ctx); !errors.Is(err, ErrMigrateRunning) {
		t.Fatalf("second start error = %v, want ErrMigrateRunning", err)
	}
	service.migrateMu.Lock()
	service.migrateRunning = false
	service.migrateMu.Unlock()
}

// The safety gate: while this process has not itself switched to the
// MEGA S4 backend (settings saved, service not yet restarted), the
// migration must refuse — and touch nothing — because it deletes each
// verified local file and playback would have nowhere to read from.
func TestStartMigrateRefusesUntilBackendActive(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	root := t.TempDir()
	service.MediaRoot = root
	// BackendActive deliberately left false.
	ctx := context.Background()

	seedMediaRows(t, service, "v-a", "v-a/original.mp4")
	path := writeLocalMedia(t, root, "v-a/original.mp4", "aaaaaaaaaa")

	if _, err := service.StartMigrate(ctx); err == nil {
		t.Fatal("migrate started while the backend was not active")
	} else {
		var invalid *InvalidError
		if !errors.As(err, &invalid) {
			t.Fatalf("error = %v, want InvalidError", err)
		}
		if !strings.Contains(invalid.Message, "重啟服務") {
			t.Fatalf("error message = %q, want the restart guidance", invalid.Message)
		}
	}
	// Nothing moved: the local file is intact, the bucket is empty and
	// no run was recorded.
	if content, err := os.ReadFile(path); err != nil || string(content) != "aaaaaaaaaa" {
		t.Fatalf("local file after refusal = %q, %v", content, err)
	}
	if _, ok := fake.object("v-a/original.mp4"); ok {
		t.Fatal("bucket received an object from a refused migration")
	}
	status, err := service.Get(ctx)
	if err != nil {
		t.Fatalf("get status: %v", err)
	}
	if status.MigrateStatus == "running" {
		t.Fatalf("status after refusal = %+v, want no running run", status)
	}
	if status.MigrateBackendActive {
		t.Fatalf("status reports backend active: %+v", status)
	}

	// Flip the gate and the same call starts a run.
	bootWithStoredSettings(t, service)
	started, err := service.StartMigrate(ctx)
	if err != nil {
		t.Fatalf("start migrate with active backend: %v", err)
	}
	if !started.MigrateBackendActive {
		t.Fatalf("started status = %+v, want backend active reported", started)
	}
	if final := waitForMigrate(t, service); final.MigrateStatus != "completed" {
		t.Fatalf("final status = %+v, want completed", final)
	}
}

// After a migration the video must read back through the very client
// playback uses, byte for byte: same key, same content, no record
// changes involved.
func TestMigrateReadBackMatchesOriginalBytes(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	root := t.TempDir()
	service.MediaRoot = root
	bootWithStoredSettings(t, service)
	ctx := context.Background()

	original := []byte("video-bytes-\x00\x01\x02-that-must-survive-the-move")
	seedMediaRows(t, service, "v-read", "v-read/original.mp4")
	path := writeLocalMedia(t, root, "v-read/original.mp4", string(original))

	if _, err := service.StartMigrate(ctx); err != nil {
		t.Fatalf("start migrate: %v", err)
	}
	if status := waitForMigrate(t, service); status.MigrateStatus != "completed" {
		t.Fatalf("final status = %+v, want completed", status)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("local copy still exists after migrate (err=%v)", err)
	}

	storage, wanted, err := service.Storage(ctx)
	if err != nil || !wanted {
		t.Fatalf("storage = %v, %v, %v", storage, wanted, err)
	}
	reader, size, err := storage.OpenRange("v-read/original.mp4", 0, -1)
	if err != nil {
		t.Fatalf("open range: %v", err)
	}
	got, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if size != int64(len(original)) || string(got) != string(original) {
		t.Fatalf("read back = %d bytes %q, want the original %d bytes", size, got, len(original))
	}
}

// The destination gate: BackendActive only proves this process booted
// with SOME MEGA S4 destination. If the administrator then edits the
// endpoint, bucket or access key and saves without restarting, the
// migration would build its client from the new row — uploading to a
// bucket this process does not read from, then deleting the verified
// local files while playback keeps using the boot bucket. The run must
// refuse and touch nothing until a restart applies the stored
// destination.
func TestStartMigrateRefusesWhenDestinationChangedAfterBoot(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	root := t.TempDir()
	service.MediaRoot = root
	bootWithStoredSettings(t, service)
	ctx := context.Background()

	seedMediaRows(t, service, "v-a", "v-a/original.mp4")
	path := writeLocalMedia(t, root, "v-a/original.mp4", "aaaaaaaaaa")

	// Before any edit the status reports no destination change.
	status, err := service.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if status.MigrateDestinationChanged {
		t.Fatalf("status before edit = %+v, want no destination change", status)
	}

	// Repoint the stored settings at another bucket, as a saved panel
	// edit would, without restarting this process.
	if err := service.updateSettings(ctx, func(st *settings) error {
		st.Bucket = "another-bucket"
		return nil
	}); err != nil {
		t.Fatalf("edit bucket: %v", err)
	}

	if _, err := service.StartMigrate(ctx); err == nil {
		t.Fatal("migrate started after the destination changed")
	} else {
		var invalid *InvalidError
		if !errors.As(err, &invalid) {
			t.Fatalf("error = %v, want InvalidError", err)
		}
		if !strings.Contains(invalid.Message, "已在啟動後變更") ||
			!strings.Contains(invalid.Message, "請先重啟服務使目前設定生效後再執行搬移") {
			t.Fatalf("error message = %q, want the restart guidance", invalid.Message)
		}
	}
	// Nothing moved: the local file is intact, the bucket received
	// nothing and no run was recorded.
	if content, err := os.ReadFile(path); err != nil || string(content) != "aaaaaaaaaa" {
		t.Fatalf("local file after refusal = %q, %v", content, err)
	}
	if _, ok := fake.object("v-a/original.mp4"); ok {
		t.Fatal("bucket received an object from a refused migration")
	}
	status, err = service.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !status.MigrateDestinationChanged {
		t.Fatalf("status after edit = %+v, want the destination change reported", status)
	}
	if status.MigrateStatus == "running" {
		t.Fatalf("status after refusal = %+v, want no running run", status)
	}
}

// Rotating only the secret does not move the destination: the
// migration still uploads to the same bucket this process booted
// with, just with fresh credentials, so it stays allowed.
func TestStartMigrateAllowsSecretRotationAfterBoot(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	root := t.TempDir()
	service.MediaRoot = root
	bootWithStoredSettings(t, service)
	ctx := context.Background()

	seedMediaRows(t, service, "v-a", "v-a/original.mp4")
	path := writeLocalMedia(t, root, "v-a/original.mp4", "aaaaaaaaaa")

	rotated, err := fakeSeal("rotated-secret-key")
	if err != nil {
		t.Fatalf("seal rotated secret: %v", err)
	}
	if err := service.updateSettings(ctx, func(st *settings) error {
		st.SecretKey = rotated
		return nil
	}); err != nil {
		t.Fatalf("rotate secret: %v", err)
	}
	status, err := service.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if status.MigrateDestinationChanged {
		t.Fatalf("status after rotation = %+v, want no destination change", status)
	}
	if _, err := service.StartMigrate(ctx); err != nil {
		t.Fatalf("start migrate after secret rotation: %v", err)
	}
	if final := waitForMigrate(t, service); final.MigrateStatus != "completed" {
		t.Fatalf("final status = %+v, want completed", final)
	}
	if got, ok := fake.object("v-a/original.mp4"); !ok || string(got) != "aaaaaaaaaa" {
		t.Fatalf("bucket A = %q, %v", got, ok)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("local copy still exists after migrate (err=%v)", err)
	}
}

// Holding the only SQL connection must not block the migration worker
// or a second, canceled status request behind the first poll.
func TestStatusReadAllowsMigrationAndCancellation(t *testing.T) {
	service := testService(t)
	service.Handle.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := service.Handle.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	waits := service.Handle.Stats().WaitCount
	done := make(chan error, 1)
	go func() {
		_, err := service.Get(ctx)
		done <- err
	}()
	for service.Handle.Stats().WaitCount == waits {
		select {
		case err := <-done:
			t.Fatalf("status returned before waiting for its connection: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	if !service.migrateMu.TryLock() {
		cancel()
		t.Fatal("status read holds the worker lock while waiting for SQL")
	}
	service.migrateMu.Unlock()
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := service.Get(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("second canceled poll: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled read: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("canceled status read did not return")
	}
}

// Reproduce a worker finishing between the SQL read and the status check.
func TestPollSpanningMigrationCompletion(t *testing.T) {
	service := &Service{migrateRunning: true}
	_, before := service.migrationActivity()
	snapshot := settings{MigrateStatus: "running", MigrateTotal: 2, MigrateDone: 1}
	service.migrationExited()
	if status := service.migrationForPoll(snapshot, before); status.Status != "running" || status.Done != 1 {
		t.Fatalf("poll misclassified a live migration: %+v", status)
	}
	_, after := service.migrationActivity()
	completed := settings{MigrateStatus: "completed", MigrateTotal: 2, MigrateDone: 2}
	if status := service.migrationForPoll(completed, after); status.Status != "completed" || status.Done != 2 {
		t.Fatalf("lost final status: %+v", status)
	}
}

// A payload left at "running" by a process that exited mid-run reads
// back as interrupted, not as live progress.
func TestGetReportsInterruptedMigration(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	err := service.updateSettings(context.Background(), func(st *settings) error {
		st.MigrateStatus = "running"
		st.MigrateTotal = 4
		st.MigrateDone = 1
		return nil
	})
	if err != nil {
		t.Fatalf("seed migrate state: %v", err)
	}
	status, err := service.Get(context.Background())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if status.MigrateStatus != "interrupted" || status.MigrateDone != 1 || status.MigrateTotal != 4 {
		t.Fatalf("status = %+v, want interrupted with the stored counters", status)
	}
}

func TestMigratePrivateReadingSpeechVerifiesContent(t *testing.T) {
	service := testService(t)
	fake := newFakeS4(t)
	seedSettings(t, service, fake)
	service.MediaRoot = t.TempDir()
	bootWithStoredSettings(t, service)
	ctx := context.Background()
	database := store.New(service.Handle)
	video, err := database.CreateVideo(ctx, "saved speech", nil, nil, "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	g, err := database.StartReadingSpeech(ctx, store.StartReadingSpeech{RequestID: "migrate-reading",
		Document: store.ReadingSpeechDocument{Owner: "owner", VideoID: video["id"].(string), Kind: "intro_zh"},
		Total:    1, Part: -1})
	if err != nil {
		t.Fatal(err)
	}
	work, err := database.ClaimReadingSpeechPart(ctx, g.ID, 0)
	if err != nil || work == nil {
		t.Fatalf("claim: %v %v", work, err)
	}
	audio := "ID3-original-audio"
	path := writeLocalMedia(t, service.MediaRoot, work.StagingKey, audio)
	writeLocalMedia(t, service.MediaRoot, work.StagingKey+".json", "{}")
	fake.objects[work.StagingKey] = []byte(strings.Repeat("x", len(audio)))
	if err := database.MarkReadingSpeechDispatched(ctx, work); err != nil {
		t.Fatal(err)
	}
	if err := database.FinishReadingSpeechPart(ctx, g, work, int64(len(audio)), "verified-by-worker"); err != nil {
		t.Fatal(err)
	}
	other, err := database.StartReadingSpeech(ctx, store.StartReadingSpeech{RequestID: "retired-metering",
		Document: store.ReadingSpeechDocument{Owner: "owner", VideoID: video["id"].(string), Kind: "summary_zh"},
		Total:    1, Part: -1})
	if err != nil {
		t.Fatal(err)
	}
	outbox, err := database.ClaimReadingSpeechPart(ctx, other.ID, 0)
	if err != nil || outbox == nil {
		t.Fatalf("claim unmetered attempt: %v %v", outbox, err)
	}
	if err := database.MarkReadingSpeechDispatched(ctx, outbox); err != nil {
		t.Fatal(err)
	}
	writeLocalMedia(t, service.MediaRoot, outbox.StagingKey+".json", "{}")
	if err := database.ClearReadingSpeech(ctx, "owner", video["id"].(string), "summary_zh"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartMigrate(ctx); err != nil {
		t.Fatal(err)
	}
	status := waitForMigrate(t, service)
	if status.MigrateDone != 3 || status.MigrateFailed != 0 || status.MigrateSkipped != 0 {
		t.Fatalf("migration status = %+v", status)
	}
	if got, ok := fake.object(work.StagingKey); !ok || string(got) != audio {
		t.Fatalf("destination audio = %q, %v", got, ok)
	}
	if _, ok := fake.object(work.StagingKey + ".json"); !ok {
		t.Fatal("attempt receipt was omitted")
	}
	if _, ok := fake.object(outbox.StagingKey + ".json"); !ok {
		t.Fatal("retired generation's unmetered receipt was omitted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("local audio was not cleared after verification: %v", err)
	}
}
