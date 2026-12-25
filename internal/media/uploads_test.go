package media

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// openUploadStore builds the shared upload_sessions database the registry
// persists to — the same shape multiple processes share during restarts.
func openUploadStore(t *testing.T) *store.Store {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return store.New(handle)
}

func newTestRegistry(t *testing.T) (*UploadRegistry, string) {
	t.Helper()
	registry := NewUploadRegistry(openUploadStore(t), MinChunkBytes, DefaultUploadTTL)
	directory := t.TempDir()
	t.Cleanup(registry.Reset)
	return registry, directory
}

func requireUploadError(t *testing.T, err error, status int, message string) *UploadError {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %d %q, got nil", status, message)
	}
	var upload *UploadError
	if !errors.As(err, &upload) {
		t.Fatalf("expected *UploadError, got %T: %v", err, err)
	}
	if upload.Status != status || upload.Message != message {
		t.Fatalf("error = %d %q, want %d %q", upload.Status, upload.Message, status, message)
	}
	return upload
}

func TestUploadSpaceAtReserve(t *testing.T) {
	original := diskFreeFn
	t.Cleanup(func() { diskFreeFn = original })
	diskFreeFn = func(string) (int64, error) { return DiskReserveBytes + DefaultChunkBytes, nil }
	if !HasUploadSpace(t.TempDir(), DefaultChunkBytes) {
		t.Fatal("an upload leaving the full reserve should fit")
	}
}

func TestUploadRegistryDefaultsAreClamped(t *testing.T) {
	if got := NewUploadRegistry(nil, 1, 1); got.ChunkSize != MinChunkBytes || got.TTL != 60*time.Second {
		t.Fatalf("low clamp = %d/%s", got.ChunkSize, got.TTL)
	}
	if got := NewUploadRegistry(nil, 1<<30, 1<<30); got.ChunkSize != MaxChunkBytes || got.TTL != 7*24*time.Hour {
		t.Fatalf("high clamp = %d/%s", got.ChunkSize, got.TTL)
	}
	if got := NewUploadRegistry(nil, 0, 0); got.ChunkSize != DefaultChunkBytes || got.TTL != DefaultUploadTTL*time.Second {
		t.Fatalf("defaults = %d/%s", got.ChunkSize, got.TTL)
	}
	if got := EnvInt("nope", 7, 1, 10); got != 7 {
		t.Fatalf("EnvInt fallback = %d", got)
	}
	if got := EnvInt("99", 7, 1, 10); got != 10 {
		t.Fatalf("EnvInt clamp = %d", got)
	}
}

func TestRegistryFromEnvReadsUploadLimits(t *testing.T) {
	t.Setenv("VIDORA_UPLOAD_CHUNK_BYTES", "8388608")
	t.Setenv("VIDORA_UPLOAD_SESSION_TTL_SECONDS", "120")
	if got := NewRegistryFromEnv(nil); got.ChunkSize != 8*1024*1024 || got.TTL != 2*time.Minute {
		t.Fatalf("configured = %d/%s", got.ChunkSize, got.TTL)
	}
	t.Setenv("VIDORA_UPLOAD_CHUNK_BYTES", "nope")
	t.Setenv("VIDORA_UPLOAD_SESSION_TTL_SECONDS", "")
	if got := NewRegistryFromEnv(nil); got.ChunkSize != DefaultChunkBytes || got.TTL != DefaultUploadTTL*time.Second {
		t.Fatalf("defaults = %d/%s", got.ChunkSize, got.TTL)
	}
}

func TestUploadCreateRejectsEmptyFile(t *testing.T) {
	registry, directory := newTestRegistry(t)
	for _, size := range []int64{0, -1} {
		_, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", size, directory)
		requireUploadError(t, err, 400, "影片檔案是空的。")
	}
}

func TestUploadCreateReplacesSessionForSameVideo(t *testing.T) {
	registry, directory := newTestRegistry(t)
	first, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 100, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	firstPath := first.SessionPath()
	second, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 200, directory)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if second.ID == first.ID {
		t.Fatalf("replacement reused upload id %q", second.ID)
	}
	if _, err := os.Stat(firstPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("replaced temp file still exists: %v", err)
	}
	if registry.Get(first.ID, "video-1", "owner-a") != nil {
		t.Fatalf("replaced session is still reachable")
	}
}

func TestUploadCreateEnforcesOwnerAndGlobalCaps(t *testing.T) {
	registry, directory := newTestRegistry(t)
	if _, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 10, directory); err != nil {
		t.Fatalf("create 1: %v", err)
	}
	if _, err := registry.Create("video-2", "owner-a", "b.webm", "video/webm", 10, directory); err != nil {
		t.Fatalf("create 2: %v", err)
	}
	_, err := registry.Create("video-3", "owner-a", "c.webm", "video/webm", 10, directory)
	requireUploadError(t, err, 409, "已有其他上傳正在進行，請先完成或取消。")

	// Other owners are unaffected, but the registry as a whole is not.
	for index := 0; index < MaxUploadSessions-2; index++ {
		owner := "owner-" + itoa(int64(index))
		if _, err := registry.Create("other-"+itoa(int64(index)), owner, "x.webm", "video/webm", 1, directory); err != nil {
			t.Fatalf("create other %d: %v", index, err)
		}
	}
	_, err = registry.Create("video-4", "owner-c", "d.webm", "video/webm", 1, directory)
	requireUploadError(t, err, 503, "目前的上傳工作過多，請稍後再試。")
}

func TestUploadCreateEnforcesDeclaredByteCap(t *testing.T) {
	registry, directory := newTestRegistry(t)
	if _, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", MaxTotalBytes-1, directory); err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err := registry.Create("video-2", "owner-b", "b.webm", "video/webm", 10, directory)
	requireUploadError(t, err, 507, "上傳暫存空間已滿，請稍後再試。")
}

func TestUploadAppendResumesFromReportedOffset(t *testing.T) {
	registry, directory := newTestRegistry(t)
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 6, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	offset, err := session.Append(0, 3, strings.NewReader("abc"))
	if err != nil || offset != 3 {
		t.Fatalf("append = %d, %v", offset, err)
	}
	upload := requireUploadError(t, secondError(session.Append(0, 3, strings.NewReader("abc"))),
		409, "上傳位置已變更，請從目前位置續傳。")
	if !upload.HasOff || upload.Offset != 3 {
		t.Fatalf("offset payload = %+v", upload)
	}
	if _, err := session.Append(3, 3, strings.NewReader("def")); err != nil {
		t.Fatalf("resume append: %v", err)
	}
	content, err := os.ReadFile(session.SessionPath())
	if err != nil {
		t.Fatalf("read temp file: %v", err)
	}
	if string(content) != "abcdef" {
		t.Fatalf("content = %q", content)
	}
}

func secondError(_ int64, err error) error { return err }

func TestUploadAppendRejectsBadChunks(t *testing.T) {
	registry, directory := newTestRegistry(t)
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 10, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err = session.Append(0, 0, strings.NewReader(""))
	requireUploadError(t, err, 400, "上傳區塊是空的。")

	_, err = session.Append(0, MaxChunkBytes+1, strings.NewReader(""))
	requireUploadError(t, err, 413, "單一上傳區塊超過伺服器允許的大小。")

	_, err = session.Append(0, 11, strings.NewReader(""))
	requireUploadError(t, err, 413, "上傳區塊超過檔案大小。")
}

func TestUploadAppendTruncatedChunkIsResumable(t *testing.T) {
	registry, directory := newTestRegistry(t)
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 10, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	offset, err := session.Append(0, 6, bytes.NewReader([]byte("abc")))
	upload := requireUploadError(t, err, 400, "上傳中斷。")
	if offset != 3 || upload.Offset != 3 {
		t.Fatalf("offset = %d / %+v", offset, upload)
	}
}

func TestUploadTakeRequiresCompleteFile(t *testing.T) {
	registry, directory := newTestRegistry(t)
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 6, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := session.Append(0, 3, strings.NewReader("abc")); err != nil {
		t.Fatalf("append: %v", err)
	}
	_, err = registry.Take(session.ID, "video-1", "owner-a")
	upload := requireUploadError(t, err, 409, "影片尚未上傳完整。")
	if upload.Offset != 3 {
		t.Fatalf("offset = %d", upload.Offset)
	}
	if _, err := session.Append(3, 3, strings.NewReader("def")); err != nil {
		t.Fatalf("append rest: %v", err)
	}
	claimed, err := registry.Take(session.ID, "video-1", "owner-a")
	if err != nil {
		t.Fatalf("take: %v", err)
	}
	if claimed == nil || !claimed.Finished() {
		t.Fatalf("claimed = %+v", claimed)
	}
	if registry.Get(session.ID, "video-1", "owner-a") != nil {
		t.Fatalf("taken session is still registered")
	}
	if _, err := registry.Take(session.ID, "video-1", "owner-a"); err != nil {
		t.Fatalf("second take = %v, want nil error", err)
	}
}

func TestUploadTakeRejectsWrongOwner(t *testing.T) {
	registry, directory := newTestRegistry(t)
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 1, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	claimed, err := registry.Take(session.ID, "video-1", "owner-b")
	if claimed != nil || err != nil {
		t.Fatalf("cross-owner take = %v, %v", claimed, err)
	}
	if registry.Get("short", "video-1", "owner-a") != nil {
		t.Fatalf("malformed id resolved a session")
	}
}

func TestUploadExpiryDropsSession(t *testing.T) {
	registry, directory := newTestRegistry(t)
	clock := time.Unix(1_700_000_000, 0)
	registry.Now = func() time.Time { return clock }
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 4, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	path := session.SessionPath()
	if payload := session.Status(clock); payload == nil || payload["offset"] != int64(0) {
		t.Fatalf("status = %v", payload)
	}
	clock = clock.Add(registry.TTL + time.Second)
	if payload := session.Status(clock); payload != nil {
		t.Fatalf("expired status = %v", payload)
	}
	if registry.Cleanup() != 1 {
		t.Fatalf("cleanup removed nothing")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired temp file still exists: %v", err)
	}
	_, err = session.Append(0, 4, strings.NewReader("abcd"))
	requireUploadError(t, err, 404, "上傳工作已過期，請重新開始。")
}

func TestUploadCancelAndCancelForVideo(t *testing.T) {
	registry, directory := newTestRegistry(t)
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 4, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if cancelled, err := registry.Cancel(session.ID, "video-1", "owner-b"); cancelled || err != nil {
		t.Fatalf("cross-owner cancel = %v, %v", cancelled, err)
	}
	if cancelled, err := registry.Cancel(session.ID, "video-1", "owner-a"); !cancelled || err != nil {
		t.Fatalf("cancel = %v, %v", cancelled, err)
	}
	if cancelled, _ := registry.Cancel(session.ID, "video-1", "owner-a"); cancelled {
		t.Fatalf("cancel twice should report false")
	}

	// CancelForVideo removes both remaining sessions for the pair.
	for _, videoID := range []string{"video-2", "video-3"} {
		if _, err := registry.Create(videoID, "owner-a", "b.webm", "video/webm", 4, directory); err != nil {
			t.Fatalf("create %s: %v", videoID, err)
		}
	}
	if removed := registry.CancelForVideo("video-2", "owner-a"); removed != 1 {
		t.Fatalf("removed = %d", removed)
	}
	if removed := registry.CancelForVideo("video-2", "owner-a"); removed != 0 {
		t.Fatalf("second removal = %d", removed)
	}
}

func TestUploadPayloadMatchesPython(t *testing.T) {
	registry, directory := newTestRegistry(t)
	clock := time.Unix(1_700_000_000, 0)
	registry.Now = func() time.Time { return clock }
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 8, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	payload := session.Payload(clock)
	want := map[string]any{
		"upload_id": session.ID, "filename": "a.webm", "size": int64(8),
		"offset": int64(0), "chunk_size": int64(MinChunkBytes), "expires_in": int64(DefaultUploadTTL),
	}
	for field, value := range want {
		if payload[field] != value {
			t.Errorf("%s = %v, want %v", field, payload[field], value)
		}
	}
	if len(payload) != len(want) {
		t.Errorf("payload has %d fields, want %d", len(payload), len(want))
	}
}

func TestUploadResetRemovesTempFiles(t *testing.T) {
	registry, directory := newTestRegistry(t)
	session, err := registry.Create("video-1", "owner-a", "a.webm", "video/webm", 4, directory)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	path := session.SessionPath()
	registry.Reset()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp file survived reset: %v", err)
	}
	if registry.Get(session.ID, "video-1", "owner-a") != nil {
		t.Fatalf("session survived reset")
	}
}

func TestReclaimOrphansRemovesLeftoverTempFiles(t *testing.T) {
	records := openUploadStore(t)
	directory := t.TempDir()
	kept := filepath.Join(directory, "keep.webm")
	writeFile(t, kept, "x")
	orphan := filepath.Join(directory, "vidora-upload-abc")
	writeFile(t, orphan, "x")
	if removed := ReclaimOrphans(context.Background(), records, directory); removed != 1 {
		t.Fatalf("removed = %d", removed)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("unrelated file removed: %v", err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan survived: %v", err)
	}
}
