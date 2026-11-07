package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestUploadContinuesAcrossInstances models the blue-green overlap: a
// chunked upload starts on one instance and continues on the other without
// starting over (plan T4).
func TestUploadContinuesAcrossInstances(t *testing.T) {
	records := openUploadStore(t)
	directory := t.TempDir()
	first := NewUploadRegistry(records, MinChunkBytes, DefaultUploadTTL)
	second := NewUploadRegistry(records, MinChunkBytes, DefaultUploadTTL)

	created, err := first.Create("video-1", "owner-a", "a.webm", "video/webm", 8, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := created.Append(0, 4, bytes.NewReader([]byte("abcd"))); err != nil {
		t.Fatalf("first chunk: %v", err)
	}

	resumed := second.Get(created.ID, "video-1", "owner-a")
	if resumed == nil {
		t.Fatal("second instance cannot see the session")
	}
	payload := resumed.Status(second.NowTime())
	if payload == nil || payload["offset"] != int64(4) {
		t.Fatalf("resumed status = %v", payload)
	}
	if _, err := resumed.Append(4, 4, bytes.NewReader([]byte("efgh"))); err != nil {
		t.Fatalf("resume chunk: %v", err)
	}
	content, err := os.ReadFile(resumed.SessionPath())
	if err != nil || string(content) != "abcdefgh" {
		t.Fatalf("content = %q (%v)", content, err)
	}
}

// TestUploadTakeIsAtomicAcrossInstances pins the cross-process claim: exactly
// one instance wins a Take race, the other is told the session is gone.
func TestUploadTakeIsAtomicAcrossInstances(t *testing.T) {
	records := openUploadStore(t)
	directory := t.TempDir()
	first := NewUploadRegistry(records, MinChunkBytes, DefaultUploadTTL)
	second := NewUploadRegistry(records, MinChunkBytes, DefaultUploadTTL)

	created, err := first.Create("video-1", "owner-a", "a.webm", "video/webm", 4, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := created.Append(0, 4, bytes.NewReader([]byte("abcd"))); err != nil {
		t.Fatalf("append: %v", err)
	}
	claimed, err := first.Take(created.ID, "video-1", "owner-a")
	if err != nil || claimed == nil || !claimed.Finished() {
		t.Fatalf("first take = %+v, %v", claimed, err)
	}
	stolen, err := second.Take(created.ID, "video-1", "owner-a")
	if err != nil || stolen != nil {
		t.Fatalf("second take = %+v, %v, want nil", stolen, err)
	}
}

// TestCancelCannotDestroyAFinalisingSession pins the finalize-window guard
// (review issue 11): a cancel that races a claim must not unlink the file the
// winner is finalising, and the claim's extended expiry keeps cleanup away
// until the window closes.
func TestCancelCannotDestroyAFinalisingSession(t *testing.T) {
	records := openUploadStore(t)
	directory := t.TempDir()
	registry := NewUploadRegistry(records, MinChunkBytes, DefaultUploadTTL)
	clock := time.Unix(1_700_000_000, 0)
	registry.Now = func() time.Time { return clock }

	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 4, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := session.Append(0, 4, bytes.NewReader([]byte("abcd"))); err != nil {
		t.Fatalf("append: %v", err)
	}
	claimed, err := registry.Take(session.ID, "video-1", "owner-a")
	if err != nil || claimed == nil {
		t.Fatalf("take = %+v, %v", claimed, err)
	}

	// A stale cancel must lose to the claim and leave the file alone.
	cancelled, err := registry.Cancel(session.ID, "video-1", "owner-a")
	if err != nil || cancelled {
		t.Fatalf("cancel after take = %v, %v", cancelled, err)
	}
	if content, err := os.ReadFile(claimed.SessionPath()); err != nil || string(content) != "abcd" {
		t.Fatalf("finalising file = %q, %v", content, err)
	}

	// The claim extended the expiry: cleanup stays away inside the window...
	clock = clock.Add(registry.TTL - time.Second)
	if removed := registry.Cleanup(); removed != 0 {
		t.Fatalf("cleanup inside finalize window removed %d", removed)
	}
	// ...and reaps the orphaned claim once the window closes.
	clock = clock.Add(2 * time.Second)
	if removed := registry.Cleanup(); removed != 1 {
		t.Fatalf("cleanup after window removed %d", removed)
	}
	if _, err := os.Stat(claimed.SessionPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired claim file survived: %v", err)
	}
}

// TestReclaimOrphansKeepsLiveAndBusyFiles pins the startup reclaim contract
// (plan T3): a candidate boot may only remove files no live session owns, and
// never a file another process is writing right now.
func TestReclaimOrphansKeepsLiveAndBusyFiles(t *testing.T) {
	records := openUploadStore(t)
	directory := t.TempDir()
	registry := NewUploadRegistry(records, MinChunkBytes, DefaultUploadTTL)

	live, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 4, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// A row-less file whose flock is held is a create in flight: it stays.
	busy := filepath.Join(directory, "vidora-upload-busy")
	writeFile(t, busy, "x")
	busyFile, err := os.OpenFile(busy, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open busy: %v", err)
	}
	defer busyFile.Close()
	if ok, err := tryLock(busyFile); err != nil || !ok {
		t.Fatalf("lock busy file: %v, %v", ok, err)
	}
	// A crash leftover without a row goes.
	orphan := filepath.Join(directory, "vidora-upload-leftover")
	writeFile(t, orphan, "x")

	if removed := ReclaimOrphans(context.Background(), records, directory); removed != 1 {
		t.Fatalf("removed = %d, want 1 (row-less orphan)", removed)
	}
	if _, err := os.Stat(live.SessionPath()); err != nil {
		t.Fatalf("live session file removed: %v", err)
	}
	if _, err := os.Stat(busy); err != nil {
		t.Fatalf("busy file removed: %v", err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan survived: %v", err)
	}
	unlock(busyFile)

	// Once the session expires and nobody holds the files, the expired session
	// and the now-free busy leftover are both reclaimed.
	past := registry.NowTime().Add(-registry.TTL - time.Second)
	if err := records.TouchUploadSession(context.Background(), live.ID, past); err != nil {
		t.Fatalf("expire session: %v", err)
	}
	if removed := ReclaimOrphans(context.Background(), records, directory); removed != 2 {
		t.Fatalf("expired reclaim = %d, want 2", removed)
	}
	if _, err := os.Stat(live.SessionPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired session file survived: %v", err)
	}
	if row, err := records.FindUploadSessionByPath(context.Background(), live.SessionPath()); err != nil || row != nil {
		t.Fatalf("expired session row survived: %+v, %v", row, err)
	}
}
