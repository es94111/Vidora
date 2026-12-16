package media

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listingStorage is an objectStorage that also enumerates a fixed object
// listing, so the mirror sweep can be tested without a bucket. Deletes go
// to the local directory unless failDelete names the key.
type listingStorage struct {
	objectStorage
	objects    []ListedObject
	failDelete map[string]bool
}

func (s listingStorage) List(_ context.Context, prefix string) ([]ListedObject, error) {
	var listed []ListedObject
	for _, object := range s.objects {
		if strings.HasPrefix(object.Key, prefix) {
			listed = append(listed, object)
		}
	}
	return listed, nil
}

func (s listingStorage) Delete(key string) error {
	if s.failDelete[key] {
		return errors.New("bucket unavailable")
	}
	return s.LocalStorage.Delete(key)
}

func seedMirror(t *testing.T, bucket *LocalStorage, key string) string {
	t.Helper()
	path := filepath.Join(bucket.Root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mirror"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRemoveOrphanMirrorsSweepsOnlyStaleUnreferencedMirrors(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	young := time.Now()
	storage := listingStorage{
		objectStorage: objectStorage{bucket},
		objects: []ListedObject{
			{Key: "playback/current.mp4", Modified: old},
			{Key: "playback/orphan.mp4", Modified: old},
			{Key: "playback/young-orphan.mp4", Modified: young},
			{Key: "playback/undated-orphan.mp4"},
			{Key: "playback/uploading.mp4", Modified: old},
			{Key: "playback/nested/orphan.mp4", Modified: old},
			{Key: "playback/readme.txt", Modified: old},
			{Key: "originals/orphan.mp4", Modified: old},
		},
	}
	paths := map[string]string{}
	for _, object := range storage.objects {
		paths[object.Key] = seedMirror(t, bucket, object.Key)
	}
	cache := NewPlaybackCache(storage, t.TempDir())
	cache.publishing["uploading"] = true

	removed, failed := cache.RemoveOrphanMirrors(context.Background(),
		map[string]bool{"current": true}, time.Hour)
	if removed != 1 || len(failed) != 0 {
		t.Fatalf("removed=%d failed=%v, want exactly the stale orphan", removed, failed)
	}
	if _, err := os.Stat(paths["playback/orphan.mp4"]); !os.IsNotExist(err) {
		t.Fatalf("stale orphan mirror survived: %v", err)
	}
	for _, key := range []string{
		"playback/current.mp4", "playback/young-orphan.mp4",
		"playback/undated-orphan.mp4", "playback/uploading.mp4",
		"playback/nested/orphan.mp4", "playback/readme.txt",
		"originals/orphan.mp4",
	} {
		if _, err := os.Stat(paths[key]); err != nil {
			t.Fatalf("%s must be kept: %v", key, err)
		}
	}
}

func TestRemoveOrphanMirrorsReportsFailedDeletes(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storage := listingStorage{
		objectStorage: objectStorage{bucket},
		objects: []ListedObject{
			{Key: "playback/orphan.mp4", Modified: time.Now().Add(-2 * time.Hour)},
		},
		failDelete: map[string]bool{"playback/orphan.mp4": true},
	}
	seedMirror(t, bucket, "playback/orphan.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())

	removed, failed := cache.RemoveOrphanMirrors(context.Background(),
		map[string]bool{}, time.Hour)
	if removed != 0 || len(failed) != 1 || failed[0] != "playback/orphan.mp4" {
		t.Fatalf("removed=%d failed=%v, want the failed key reported for the outbox",
			removed, failed)
	}
}

func TestRemoveOrphansReportsFailedMirrorDeletes(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storage := listingStorage{
		objectStorage: objectStorage{bucket},
		failDelete:    map[string]bool{"playback/copy1.mp4": true},
	}
	seedMirror(t, bucket, "playback/copy1.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	if err := os.WriteFile(cache.path("copy1"), []byte("copy"), 0o644); err != nil {
		t.Fatal(err)
	}

	removed, failed := cache.RemoveOrphans(map[string]bool{}, 0)
	if removed != 1 || len(failed) != 1 || failed[0] != "playback/copy1.mp4" {
		t.Fatalf("removed=%d failed=%v, want local copy gone and mirror key reported",
			removed, failed)
	}
}

func TestS3ListFollowsContinuationTokens(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Query().Get("continuation-token") == "" {
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
<IsTruncated>true</IsTruncated><NextContinuationToken>page-2</NextContinuationToken>
<Contents><Key>playback/a.mp4</Key><LastModified>2026-12-01T00:00:00.000Z</LastModified></Contents>
</ListBucketResult>`))
			return
		}
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
<IsTruncated>false</IsTruncated>
<Contents><Key>playback/b.mp4</Key><LastModified>2026-12-02T00:00:00.000Z</LastModified></Contents>
</ListBucketResult>`))
	}))
	t.Cleanup(server.Close)
	storage := &S3Storage{
		Bucket: "vidora-test", Region: "ap-northeast-1", Endpoint: server.URL,
		Credentials: Credentials{AccessKey: "AKIDEXAMPLE", SecretKey: "secret"},
		Client:      server.Client(),
	}

	objects, err := storage.List(context.Background(), "playback/")
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 2 || objects[0].Key != "playback/a.mp4" ||
		objects[1].Key != "playback/b.mp4" || objects[0].Modified.IsZero() {
		t.Fatalf("objects = %#v", objects)
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "prefix=playback%2F") ||
		!strings.Contains(queries[1], "continuation-token=page-2") {
		t.Fatalf("queries = %v", queries)
	}
}

// TestBackfillSweepEnqueuesFailedMirrorDeletes proves the hourly sweep
// wiring: a stale mirror whose bucket delete fails is recorded in the
// pending-deletion outbox instead of being forgotten.
func TestBackfillSweepEnqueuesFailedMirrorDeletes(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storage := listingStorage{
		objectStorage: objectStorage{bucket},
		objects: []ListedObject{
			{Key: "playback/orphan.mp4", Modified: time.Now().Add(-2 * time.Hour)},
		},
		failDelete: map[string]bool{"playback/orphan.mp4": true},
	}
	seedMirror(t, bucket, "playback/orphan.mp4")
	records := openSwitchStore(t)
	cache := NewPlaybackCache(storage, t.TempDir())
	t.Cleanup(cache.Close)
	backfill := NewPlaybackBackfill(cache, records)
	backfill.FreeBytes = func(string) (int64, error) { return 100 << 30, nil }

	if err := backfill.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	pending, err := records.ListPendingDeletions(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Kind != "storage" ||
		pending[0].ObjectKey != "playback/orphan.mp4" {
		t.Fatalf("pending = %#v, want the failed mirror owed in the outbox", pending)
	}
}

// TestBackfillSweepEvictsMirroredCopiesOverBudget proves the hourly sweep
// wiring: a mirrored local copy over the byte budget is reclaimed, while
// the mirror itself stays for direct playback.
func TestBackfillSweepEvictsMirroredCopiesOverBudget(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storage := objectStorage{bucket}
	records := openSwitchStore(t)
	cache := NewPlaybackCache(storage, t.TempDir())
	t.Cleanup(cache.Close)
	cache.cacheBytes = 50
	local := seedLocalCopy(t, cache, "copy1", 100, time.Now().Add(-30*time.Minute))
	mirror := seedMirror(t, bucket, CopyObjectKey("copy1"))
	cache.published["copy1"] = true
	backfill := NewPlaybackBackfill(cache, records)
	backfill.FreeBytes = func(string) (int64, error) { return 100 << 30, nil }

	if err := backfill.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("over-budget mirrored copy survived the sweep: %v", err)
	}
	if _, err := os.Stat(mirror); err != nil {
		t.Fatalf("sweep removed the mirror itself: %v", err)
	}
}
