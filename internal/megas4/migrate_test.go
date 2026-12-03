package megas4

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
