package web

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// failingStorage is a media.Storage whose deletes fail for named keys
// until the test flips them healthy, modelling a bucket outage.
type failingStorage struct {
	objects map[string]bool
	fail    map[string]bool
}

func (s *failingStorage) Save(key, _, _ string) (string, error) {
	s.objects[key] = true
	return key, nil
}

func (s *failingStorage) OpenRange(string, int64, int64) (io.ReadCloser, int64, error) {
	return nil, 0, errors.New("not implemented")
}

func (s *failingStorage) Size(key string) (int64, error) {
	if s.objects[key] {
		return 1, nil
	}
	return 0, errors.New("missing")
}

func (s *failingStorage) DownloadTo(string, string) error {
	return errors.New("not implemented")
}

func (s *failingStorage) Delete(key string) error {
	if s.fail[key] {
		return errors.New("bucket unavailable")
	}
	delete(s.objects, key)
	return nil
}

func pendingDeletionServer(t *testing.T) (*Server, *store.Store, *failingStorage) {
	t.Helper()
	ctx := context.Background()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}
	records := store.New(handle)
	storage := &failingStorage{
		objects: map[string]bool{"a.mp4": true, "b.mp4": true},
		fail:    map[string]bool{"b.mp4": true},
	}
	server := &Server{
		store:   records,
		storage: storage,
		logger:  slog.New(slog.DiscardHandler),
	}
	return server, records, storage
}

func TestSweepPendingDeletionsRetriesUntilGone(t *testing.T) {
	ctx := context.Background()
	server, records, storage := pendingDeletionServer(t)
	if err := records.EnqueuePendingDeletions(ctx, store.PendingDeletionStorage,
		[]string{"a.mp4", "b.mp4"}); err != nil {
		t.Fatal(err)
	}
	if err := records.EnqueuePendingDeletions(ctx, store.PendingDeletionGDrive,
		[]string{"drive-file-1"}); err != nil {
		t.Fatal(err)
	}

	server.SweepPendingDeletions(ctx)
	pending, err := records.ListPendingDeletions(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]store.PendingDeletion{}
	for _, item := range pending {
		byKey[item.Kind+"/"+item.ObjectKey] = item
	}
	if storage.objects["a.mp4"] {
		t.Fatal("a.mp4 object survived the sweep")
	}
	if _, owed := byKey["storage/a.mp4"]; owed {
		t.Fatal("a.mp4 outbox row survived its successful deletion")
	}
	stuck, owed := byKey["storage/b.mp4"]
	if !owed || stuck.Attempts != 1 || stuck.LastError == "" {
		t.Fatalf("b.mp4 row = %#v owed=%v, want one recorded failed attempt", stuck, owed)
	}
	// No Drive account is connected on this server: the row waits without
	// burning attempts.
	drive, owed := byKey["gdrive/drive-file-1"]
	if !owed || drive.Attempts != 0 {
		t.Fatalf("drive row = %#v owed=%v, want untouched while disconnected", drive, owed)
	}

	// The bucket recovers: the next sweep finishes the job.
	storage.fail["b.mp4"] = false
	server.SweepPendingDeletions(ctx)
	pending, err = records.ListPendingDeletions(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Kind != store.PendingDeletionGDrive {
		t.Fatalf("pending after recovery = %#v, want only the Drive row", pending)
	}
	if storage.objects["b.mp4"] {
		t.Fatal("b.mp4 object survived the recovery sweep")
	}
}

func TestDiscardMediaFailureLandsInOutbox(t *testing.T) {
	ctx := context.Background()
	server, records, _ := pendingDeletionServer(t)

	if removed := server.discardMedia(ctx, []string{"a.mp4", "b.mp4"}); removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	pending, err := records.ListPendingDeletions(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ObjectKey != "b.mp4" || pending[0].Attempts != 1 {
		t.Fatalf("pending = %#v, want b.mp4 owed with one failed attempt", pending)
	}
}

// TestSweepPendingDeletionsDoesNotStarveBehindUnavailableBackend seeds a
// full batch of Drive deletions that cannot run (no account connected)
// ahead of one storage deletion: the stuck rows must rotate behind it
// instead of blocking it forever.
func TestSweepPendingDeletionsDoesNotStarveBehindUnavailableBackend(t *testing.T) {
	ctx := context.Background()
	server, records, storage := pendingDeletionServer(t)
	for i := 0; i < pendingDeletionBatch; i++ {
		if _, err := records.DB().ExecContext(ctx,
			"INSERT INTO pending_object_deletions (kind, object_key, created_at, updated_at) "+
				"VALUES ('gdrive', ?, '2026-01-01T00:00:00.000000+00:00', '2026-01-01T00:00:00.000000+00:00')",
			"drive-stuck-"+strings.Repeat("x", 1)+string(rune('a'+i%26))+string(rune('0'+i/26))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := records.DB().ExecContext(ctx,
		"INSERT INTO pending_object_deletions (kind, object_key, created_at, updated_at) "+
			"VALUES ('storage', 'a.mp4', '2026-01-02T00:00:00.000000+00:00', '2026-01-02T00:00:00.000000+00:00')"); err != nil {
		t.Fatal(err)
	}

	server.SweepPendingDeletions(ctx)
	server.SweepPendingDeletions(ctx)
	if storage.objects["a.mp4"] {
		t.Fatal("storage deletion starved behind unavailable Drive rows")
	}
	pending, err := records.ListPendingDeletions(ctx, pendingDeletionBatch+10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != pendingDeletionBatch {
		t.Fatalf("pending = %d rows, want the %d stuck Drive rows only",
			len(pending), pendingDeletionBatch)
	}
	for _, item := range pending {
		if item.Attempts != 0 {
			t.Fatalf("stuck row %s burned %d attempts while disconnected",
				item.ObjectKey, item.Attempts)
		}
	}
}
