package media

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

func openSwitchStore(t *testing.T) *store.Store {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ctx := context.Background()
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return store.New(handle)
}

func newSwitcher(t *testing.T) (*Switcher, *LocalStorage, string, *store.Store) {
	t.Helper()
	storage, root := newTestStorage(t)
	records := openSwitchStore(t)
	return &Switcher{Storage: storage, Store: records}, storage, root, records
}

// failingSaveStorage fails every Save the way an unreachable object store
// does: the input file is left on disk, untouched.
type failingSaveStorage struct {
	Storage
}

func (failingSaveStorage) Save(string, string, string) (string, error) {
	return "", errors.New("storage unavailable")
}

// toInt64 normalises the numeric types SQLite drivers hand back.
func toInt64(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	}
	return -1
}

func mustCreateVideo(t *testing.T, records *store.Store, owner string) string {
	t.Helper()
	created, err := records.CreateVideo(context.Background(), "測試影片", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatalf("created video has no id: %v", created)
	}
	return id
}

func TestNewKeyShape(t *testing.T) {
	key, err := NewKey("video-1", "Clip.MP4")
	if err != nil {
		t.Fatalf("new key: %v", err)
	}
	if !regexp.MustCompile(`^video-1/[0-9a-f]{16}\.mp4$`).MatchString(key) {
		t.Fatalf("key = %q", key)
	}
	// A file without an extension keeps the bare random name.
	bare, err := NewKey("video-1", "clip")
	if err != nil {
		t.Fatalf("new key: %v", err)
	}
	if !regexp.MustCompile(`^video-1/[0-9a-f]{16}$`).MatchString(bare) {
		t.Fatalf("bare key = %q", bare)
	}
	// Two calls must not collide, otherwise a re-upload would overwrite itself.
	first, _ := NewKey("video-1", "clip.mp4")
	second, _ := NewKey("video-1", "clip.mp4")
	if first == second {
		t.Fatalf("keys collided: %q", first)
	}
}

func TestSwitchPointsRecordAtNewObject(t *testing.T) {
	switcher, _, root, records := newSwitcher(t)
	videoID := mustCreateVideo(t, records, "owner-1")

	source := filepath.Join(t.TempDir(), "first.mp4")
	writeFile(t, source, "0123456789")
	updated, err := switcher.Switch(context.Background(), videoID, source, "first.mp4",
		"video/mp4", map[string]any{"title": "新標題"}, nil)
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	if got := updated["title"]; got != "新標題" {
		t.Fatalf("title = %v", got)
	}
	if got := updated["filename"]; got != "first.mp4" {
		t.Fatalf("filename = %v", got)
	}
	if got := updated["media_type"]; got != "video/mp4" {
		t.Fatalf("media_type = %v", got)
	}
	if got := toInt64(updated["media_size_bytes"]); got != 10 {
		t.Fatalf("media_size_bytes = %v", got)
	}
	key, _ := updated["media_key"].(string)
	if !strings.HasPrefix(key, videoID+"/") {
		t.Fatalf("media_key = %q", key)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(key))); err != nil {
		t.Fatalf("stored object is missing: %v", err)
	}
	// The storage backend consumes the staging file.
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source should have been moved away: %v", err)
	}
}

func TestSwitchRetiresPreviousObject(t *testing.T) {
	switcher, _, root, records := newSwitcher(t)
	videoID := mustCreateVideo(t, records, "owner-1")

	first := filepath.Join(t.TempDir(), "first.mp4")
	writeFile(t, first, "aaaa")
	created, err := switcher.Switch(context.Background(), videoID, first, "first.mp4", "video/mp4", nil, nil)
	if err != nil {
		t.Fatalf("first switch: %v", err)
	}
	oldKey, _ := created["media_key"].(string)

	second := filepath.Join(t.TempDir(), "second.webm")
	writeFile(t, second, "bbbbbb")
	updated, err := switcher.Switch(context.Background(), videoID, second, "second.webm", "video/webm", nil, nil)
	if err != nil {
		t.Fatalf("second switch: %v", err)
	}
	newKey, _ := updated["media_key"].(string)
	if newKey == oldKey {
		t.Fatalf("media_key did not change: %q", newKey)
	}
	if got := toInt64(updated["media_size_bytes"]); got != 6 {
		t.Fatalf("media_size_bytes = %v", got)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(oldKey))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("previous object should be gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(newKey))); err != nil {
		t.Fatalf("new object is missing: %v", err)
	}
}

func TestSwitchMissingVideoDiscardsUpload(t *testing.T) {
	switcher, _, root, _ := newSwitcher(t)
	source := filepath.Join(t.TempDir(), "clip.mp4")
	writeFile(t, source, "0123456789")
	_, err := switcher.Switch(context.Background(), "does-not-exist", source, "clip.mp4", "video/mp4", nil, nil)
	if !errors.Is(err, ErrVideoMissing) {
		t.Fatalf("error = %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "does-not-exist"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("orphan object was kept: %v", entries)
	}
}

func TestSwitchOwnerScopesUpdate(t *testing.T) {
	switcher, _, _, records := newSwitcher(t)
	videoID := mustCreateVideo(t, records, "owner-1")
	source := filepath.Join(t.TempDir(), "clip.mp4")
	writeFile(t, source, "0123456789")
	other := "owner-2"
	if _, err := switcher.Switch(context.Background(), videoID, source, "clip.mp4",
		"video/mp4", map[string]any{"title": "偷改"}, &other); err == nil {
		t.Fatalf("a foreign owner must not be able to switch")
	}
	current, err := records.GetVideo(context.Background(), videoID, nil)
	if err != nil {
		t.Fatalf("get video: %v", err)
	}
	if got := current["title"]; got == "偷改" {
		t.Fatalf("title was modified across owners")
	}
}

func TestSwitchRequiresConfiguration(t *testing.T) {
	var empty *Switcher
	if _, err := empty.Switch(context.Background(), "video-1", "x", "x.mp4", "video/mp4", nil, nil); err == nil {
		t.Fatalf("nil switcher should fail")
	}
	if _, err := (&Switcher{}).Switch(context.Background(), "video-1", "x", "x.mp4", "video/mp4", nil, nil); err == nil {
		t.Fatalf("empty switcher should fail")
	}
}

func TestSwitchMissingSourceIsReported(t *testing.T) {
	switcher, _, _, records := newSwitcher(t)
	videoID := mustCreateVideo(t, records, "owner-1")
	if _, err := switcher.Switch(context.Background(), videoID,
		filepath.Join(t.TempDir(), "absent.mp4"), "absent.mp4", "video/mp4", nil, nil); err == nil {
		t.Fatalf("a missing source file should fail")
	}
}

// TestSwitchRecordsDirectPlayback checks the probe result lands on the new
// file and that the next replacement starts over from "not playable".
func TestSwitchRecordsDirectPlayback(t *testing.T) {
	switcher, _, _, records := newSwitcher(t)
	probed := []string{}
	switcher.Probe = func(_ context.Context, path, filename string) bool {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("the probe must run before storage consumes the file: %v", err)
		}
		probed = append(probed, filename)
		return filename == "clip.mp4"
	}
	videoID := mustCreateVideo(t, records, "owner-1")

	first := filepath.Join(t.TempDir(), "clip.mp4")
	writeFile(t, first, "aaaa")
	updated, err := switcher.Switch(context.Background(), videoID, first, "clip.mp4", "video/mp4", nil, nil)
	if err != nil {
		t.Fatalf("first switch: %v", err)
	}
	if updated["media_web_playable"] != true {
		t.Fatalf("media_web_playable = %#v, want true", updated["media_web_playable"])
	}

	second := filepath.Join(t.TempDir(), "clip.mkv")
	writeFile(t, second, "bbbb")
	updated, err = switcher.Switch(context.Background(), videoID, second, "clip.mkv", "video/x-matroska", nil, nil)
	if err != nil {
		t.Fatalf("second switch: %v", err)
	}
	if updated["media_web_playable"] != false {
		t.Fatalf("media_web_playable = %#v, want false after the replacement", updated["media_web_playable"])
	}
	if strings.Join(probed, ",") != "clip.mp4,clip.mkv" {
		t.Fatalf("probed %v, want one probe per replacement", probed)
	}
}

// TestReplaceMediaResetsDirectPlayback pins the store half: a replacement
// clears the flag, and a late probe result for an older key is ignored.
func TestReplaceMediaResetsDirectPlayback(t *testing.T) {
	records := openSwitchStore(t)
	ctx := context.Background()
	videoID := mustCreateVideo(t, records, "owner-1")
	if _, _, err := records.ReplaceMedia(ctx, videoID, "a.mp4", videoID+"/a.mp4", "video/mp4"); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := records.SetMediaWebPlayable(ctx, videoID, videoID+"/a.mp4", true); err != nil {
		t.Fatalf("set playable: %v", err)
	}
	video, err := records.GetVideo(ctx, videoID, nil)
	if err != nil || video["media_web_playable"] != true {
		t.Fatalf("media_web_playable = %#v (%v), want true", video["media_web_playable"], err)
	}
	if _, _, err := records.ReplaceMedia(ctx, videoID, "b.mp4", videoID+"/b.mp4", "video/mp4"); err != nil {
		t.Fatalf("replace again: %v", err)
	}
	if err := records.SetMediaWebPlayable(ctx, videoID, videoID+"/a.mp4", true); err != nil {
		t.Fatalf("late set: %v", err)
	}
	video, err = records.GetVideo(ctx, videoID, nil)
	if err != nil || video["media_web_playable"] != false {
		t.Fatalf("media_web_playable = %#v (%v), want false for the new file", video["media_web_playable"], err)
	}
}

// TestSwitchHandsTheUpdatedVideoToOnSwitched lets the server start the
// playback copy from the final row: new key, new revision, probe result.
func TestSwitchHandsTheUpdatedVideoToOnSwitched(t *testing.T) {
	switcher, _, _, records := newSwitcher(t)
	switcher.Probe = func(context.Context, string, string) bool { return false }
	var seen []map[string]any
	switcher.OnSwitched = func(video map[string]any) { seen = append(seen, video) }
	videoID := mustCreateVideo(t, records, "owner-1")
	source := filepath.Join(t.TempDir(), "clip.mkv")
	writeFile(t, source, "mkv")
	updated, err := switcher.Switch(context.Background(), videoID, source, "clip.mkv", "video/x-matroska", nil, nil)
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	if len(seen) != 1 || seen[0]["media_key"] != updated["media_key"] || seen[0]["media_web_playable"] != false ||
		toInt64(seen[0]["current_source_version"]) < 1 {
		t.Fatalf("OnSwitched saw %v, want the updated row", seen)
	}
	missing := filepath.Join(t.TempDir(), "absent.mkv")
	if _, err := switcher.Switch(context.Background(), videoID, missing, "absent.mkv", "video/x-matroska", nil, nil); err == nil {
		t.Fatalf("a missing source must fail")
	}
	if len(seen) != 1 {
		t.Fatalf("a failed switch must not notify: %v", seen)
	}
}

// TestSwitchRearrangesNonFaststartOriginals covers the upload-time
// faststart pass: a directly playable MP4 whose moov sits at the tail is
// stored in its remuxed form, while a failing remux keeps the upload on
// the original bytes instead of refusing it.
func TestSwitchRearrangesNonFaststartOriginals(t *testing.T) {
	nonFaststart := joinBytes(
		mp4Box("ftyp", []byte("isom0000")),
		mp4Box("mdat", []byte("0123456789")),
		mp4Box("moov", []byte("meta")),
	)
	faststart := joinBytes(
		mp4Box("ftyp", []byte("isom0000")),
		mp4Box("moov", []byte("meta")),
		mp4Box("mdat", []byte("0123456789")),
	)

	t.Run("rearranged before storing", func(t *testing.T) {
		switcher, storage, _, records := newSwitcher(t)
		switcher.Probe = func(context.Context, string, string) bool { return true }
		// A stub ffmpeg whose whole job is to write the faststart layout
		// to the output path (the last argument), like -c copy would.
		stub := filepath.Join(t.TempDir(), "ffmpeg-stub")
		payload := filepath.Join(t.TempDir(), "payload.mp4")
		writeFile(t, payload, string(faststart))
		script := "#!/bin/sh\nfor last; do :; done\ncat '" + payload + "' > \"$last\"\n"
		writeFile(t, stub, script)
		if err := os.Chmod(stub, 0o755); err != nil {
			t.Fatalf("chmod stub: %v", err)
		}
		switcher.FFmpeg = func() (string, error) { return stub, nil }

		videoID := mustCreateVideo(t, records, "owner-1")
		source := filepath.Join(t.TempDir(), "clip.mp4")
		writeFile(t, source, string(nonFaststart))
		updated, err := switcher.Switch(context.Background(), videoID, source, "clip.mp4", "video/mp4", nil, nil)
		if err != nil {
			t.Fatalf("switch: %v", err)
		}
		key, _ := updated["media_key"].(string)
		stored, err := os.ReadFile(filepath.Join(storage.Root, filepath.FromSlash(key)))
		if err != nil {
			t.Fatalf("read stored: %v", err)
		}
		if string(stored) != string(faststart) {
			t.Fatalf("stored bytes = %q, want the rearranged faststart layout", stored)
		}
		if _, err := os.Stat(source); !os.IsNotExist(err) {
			t.Fatalf("the pre-remux source should be consumed, stat err = %v", err)
		}
	})

	t.Run("already faststart stays untouched", func(t *testing.T) {
		switcher, storage, _, records := newSwitcher(t)
		switcher.Probe = func(context.Context, string, string) bool { return true }
		called := false
		switcher.FFmpeg = func() (string, error) { called = true; return "", errors.New("must not run") }
		videoID := mustCreateVideo(t, records, "owner-1")
		source := filepath.Join(t.TempDir(), "clip.mp4")
		writeFile(t, source, string(faststart))
		updated, err := switcher.Switch(context.Background(), videoID, source, "clip.mp4", "video/mp4", nil, nil)
		if err != nil {
			t.Fatalf("switch: %v", err)
		}
		if called {
			t.Fatal("ffmpeg must not run for an already-faststart original")
		}
		key, _ := updated["media_key"].(string)
		stored, err := os.ReadFile(filepath.Join(storage.Root, filepath.FromSlash(key)))
		if err != nil || string(stored) != string(faststart) {
			t.Fatalf("stored = %q, %v", stored, err)
		}
	})

	t.Run("a failing save removes the remuxed replacement", func(t *testing.T) {
		switcher, _, _, records := newSwitcher(t)
		switcher.Probe = func(context.Context, string, string) bool { return true }
		switcher.Storage = failingSaveStorage{Storage: switcher.Storage}
		stub := filepath.Join(t.TempDir(), "ffmpeg-stub")
		payload := filepath.Join(t.TempDir(), "payload.mp4")
		writeFile(t, payload, string(faststart))
		script := "#!/bin/sh\nfor last; do :; done\ncat '" + payload + "' > \"$last\"\n"
		writeFile(t, stub, script)
		if err := os.Chmod(stub, 0o755); err != nil {
			t.Fatalf("chmod stub: %v", err)
		}
		switcher.FFmpeg = func() (string, error) { return stub, nil }

		videoID := mustCreateVideo(t, records, "owner-1")
		dir := t.TempDir()
		source := filepath.Join(dir, "clip.mp4")
		writeFile(t, source, string(nonFaststart))
		if _, err := switcher.Switch(context.Background(), videoID, source, "clip.mp4", "video/mp4", nil, nil); err == nil {
			t.Fatal("switch must surface the save failure")
		}
		// The caller only knows the original pathname; the remuxed
		// sibling must not be left behind either.
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read dir: %v", err)
		}
		if len(entries) != 0 {
			names := make([]string, 0, len(entries))
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			t.Fatalf("leftover files after a failed save: %v", names)
		}
	})

	t.Run("a failing remux keeps the original", func(t *testing.T) {
		switcher, storage, _, records := newSwitcher(t)
		switcher.Probe = func(context.Context, string, string) bool { return true }
		switcher.FFmpeg = func() (string, error) { return "", errors.New("no ffmpeg") }
		videoID := mustCreateVideo(t, records, "owner-1")
		source := filepath.Join(t.TempDir(), "clip.mp4")
		writeFile(t, source, string(nonFaststart))
		updated, err := switcher.Switch(context.Background(), videoID, source, "clip.mp4", "video/mp4", nil, nil)
		if err != nil {
			t.Fatalf("switch must not fail over faststart: %v", err)
		}
		key, _ := updated["media_key"].(string)
		stored, err := os.ReadFile(filepath.Join(storage.Root, filepath.FromSlash(key)))
		if err != nil || string(stored) != string(nonFaststart) {
			t.Fatalf("stored = %q, %v, want the original bytes", stored, err)
		}
	})
}
