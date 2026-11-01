package media

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeEncoder writes a fixed prefix to its last argument, which is how the real
// ffmpeg is invoked: the output path always comes last.
func fakeEncoder(t *testing.T, directory, name string, payload string, exitCode int) string {
	t.Helper()
	path := filepath.Join(directory, name)
	script := "#!/bin/sh\nfor last; do :; done\nprintf '" + payload + "' > \"$last\"\nexit " + itoa(int64(exitCode)) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake encoder: %v", err)
	}
	return path
}

func seedObject(t *testing.T, storage Storage, key string) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "source.bin")
	writeFile(t, source, "original-bytes")
	if _, err := storage.Save(key, source, "video/mp4"); err != nil {
		t.Fatalf("seed %s: %v", key, err)
	}
}

func waitForState(t *testing.T, describe func() DerivedStatus) DerivedStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		status := describe()
		if status.State != StatePreparing && status.State != StateBusy {
			return status
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("artifact never settled")
	return DerivedStatus{}
}

func TestDerivedIDIsStableAndScoped(t *testing.T) {
	base := derivedID(PlaybackProfile, "local:/media", "video-1/a.mp4", 3)
	if base != derivedID(PlaybackProfile, "local:/media", "video-1/a.mp4", 3) {
		t.Fatalf("derivedID is not deterministic")
	}
	if len(base) != 64 {
		t.Fatalf("derivedID length = %d", len(base))
	}
	variants := []string{
		derivedID(StoryboardProfile, "local:/media", "video-1/a.mp4", 3),
		derivedID(PlaybackProfile, "local:/other", "video-1/a.mp4", 3),
		derivedID(PlaybackProfile, "local:/media", "video-1/b.mp4", 3),
		derivedID(PlaybackProfile, "local:/media", "video-1/a.mp4", 4),
	}
	for _, variant := range variants {
		if variant == base {
			t.Fatalf("derivedID ignored part of its input")
		}
	}
}

func TestPlaybackDescribeStates(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	root := t.TempDir()
	cache := NewPlaybackCache(storage, root)
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) {
		return fakeEncoder(t, t.TempDir(), "ffmpeg", "\\032\\105\\337\\243webm", 0), nil
	})

	status := cache.Describe("video-1/a.mp4", 1, false)
	if status.State != StateIdle || status.MimeType != PlaybackMimeType {
		t.Fatalf("status = %+v", status)
	}

	status = cache.Describe("video-1/a.mp4", 1, true)
	if status.State != StatePreparing {
		t.Fatalf("prepare status = %+v", status)
	}
	// A second prepare while the first runs must not queue a second encode.
	if again := cache.Describe("video-1/a.mp4", 1, true); again.State != StatePreparing {
		t.Fatalf("second prepare = %+v", again)
	}

	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, false)
	})
	if settled.State != StateReady {
		t.Fatalf("settled = %+v", settled)
	}
	path := filepath.Join(root, settled.SourceID+PlaybackExtension)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("artifact missing: %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "\x1aE\xdf\xa3webm" {
		t.Fatalf("artifact content = %q, %v", content, err)
	}
}

func TestPlaybackFailureKeepsTheErrorForFiveMinutes(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) {
		return fakeEncoder(t, t.TempDir(), "ffmpeg", "garbage", 1), nil
	})
	clock := time.Unix(1_700_000_000, 0)
	cache.now = func() time.Time { return clock }

	if status := cache.Describe("video-1/a.mp4", 1, true); status.State != StatePreparing {
		t.Fatalf("status = %+v", status)
	}
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, false)
	})
	if settled.State != StateFailed {
		t.Fatalf("settled = %+v", settled)
	}
	if _, err := cache.Ensure("video-1/a.mp4", 1); err == nil {
		t.Fatalf("Ensure should fail after a failed encode")
	}
	// Inside the retry window the state stays failed.
	if status := cache.Describe("video-1/a.mp4", 1, true); status.State != StateFailed {
		t.Fatalf("retry window status = %+v", status)
	}
}

// A pending encode that fails must not leave Ensure spinning on a frozen
// injectable clock; the wait has to notice the recorded failure.
func TestEnsureDoesNotHangWhenThePendingEncodeFails(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) { return "/usr/bin/true", nil })
	clock := time.Unix(1_700_000_000, 0)
	cache.now = func() time.Time { return clock }

	sourceID := derivedID(PlaybackProfile, namespaceOf(cache.originals), "video-1/a.mp4", 1)
	cache.state.mu.Lock()
	cache.state.pending[sourceID] = true
	cache.state.recordFailureLocked(sourceID, "encoding_failed", clock)
	cache.state.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := cache.Ensure("video-1/a.mp4", 1)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("Ensure should report the failed encode")
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("Ensure hung waiting for a failed encode")
	}
}

func TestPlaybackReportsMissingEncoder(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) { return "", os.ErrNotExist })

	status := cache.Describe("video-1/a.mp4", 1, true)
	if status.State != StateIdle || status.Error != "伺服器缺少影片轉檔工具。" {
		t.Fatalf("status = %+v", status)
	}
	if _, err := cache.Ensure("video-1/a.mp4", 1); err == nil {
		t.Fatalf("Ensure should report the missing encoder")
	}
}

func TestPlaybackEnsureProducesArtifact(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) {
		return fakeEncoder(t, t.TempDir(), "ffmpeg", "\\032\\105\\337\\243webm", 0), nil
	})
	path, err := cache.Ensure("video-1/a.mp4", 7)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := ValidateWebM(path); err != nil {
		t.Fatalf("validate: %v", err)
	}
	// A second Ensure reuses the artifact instead of re-encoding.
	if again, err := cache.Ensure("video-1/a.mp4", 7); err != nil || again != path {
		t.Fatalf("second ensure = %q, %v", again, err)
	}
}

func TestValidateWebMRejectsNonWebM(t *testing.T) {
	directory := t.TempDir()
	good := filepath.Join(directory, "good.webm")
	writeFile(t, good, "\x1aE\xdf\xa3....webm")
	if err := ValidateWebM(good); err != nil {
		t.Fatalf("good = %v", err)
	}
	for name, content := range map[string]string{
		"empty.webm":   "",
		"short.webm":   "\x1aE\xdf",
		"matroska.mkv": "\x1aE\xdf\xa3matroska",
		"wrong.webm":   "not a webm at all",
	} {
		path := filepath.Join(directory, name)
		writeFile(t, path, content)
		if err := ValidateWebM(path); err == nil {
			t.Errorf("%s should not validate", name)
		}
	}
	if err := ValidateWebM(filepath.Join(directory, "missing.webm")); err == nil {
		t.Fatalf("missing file should not validate")
	}
}

func TestPlaybackPruneDropsOldArtifacts(t *testing.T) {
	root := t.TempDir()
	keep := strings.Repeat("a", 64)
	fresh := strings.Repeat("b", 64)
	stale := strings.Repeat("c", 64)
	writeFile(t, filepath.Join(root, keep+PlaybackExtension), "keep")
	writeFile(t, filepath.Join(root, fresh+PlaybackExtension), "fresh")
	writeFile(t, filepath.Join(root, stale+PlaybackExtension), "stale")
	old := time.Now().Add(-2 * PlaybackCacheAge)
	if err := os.Chtimes(filepath.Join(root, stale+PlaybackExtension), old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	prune(root, PlaybackExtension, keep, PlaybackCacheBytes, PlaybackCacheAge)
	if _, err := os.Stat(filepath.Join(root, stale+PlaybackExtension)); !os.IsNotExist(err) {
		t.Fatalf("stale artifact survived: %v", err)
	}
	for _, name := range []string{keep, fresh} {
		if _, err := os.Stat(filepath.Join(root, name+PlaybackExtension)); err != nil {
			t.Fatalf("%s was removed: %v", name, err)
		}
	}
}

func TestPlaybackTimeoutScalesWithDuration(t *testing.T) {
	if got := PlaybackTimeout(0); got != 30*time.Minute {
		t.Fatalf("PlaybackTimeout(0) = %s", got)
	}
	if got := PlaybackTimeout(100); got != 30*time.Minute {
		t.Fatalf("PlaybackTimeout(100) = %s", got)
	}
	if got := PlaybackTimeout(3600); got != 4*time.Hour {
		t.Fatalf("PlaybackTimeout(3600) = %s", got)
	}
}

func TestStoryboardDescribeStates(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	root := t.TempDir()
	cache := NewStoryboardCache(storage, root)
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) {
		return fakeEncoder(t, t.TempDir(), "ffmpeg", "\\377\\330jpeg", 0), nil
	})

	if status := cache.Describe("video-1/a.mp4", 1, 0, true); status.State != StateUnsupported {
		t.Fatalf("zero duration status = %+v", status)
	}
	if status := cache.Describe("video-1/a.mp4", 1, 60, false); status.State != StateIdle {
		t.Fatalf("idle status = %+v", status)
	}
	if status := cache.Describe("video-1/a.mp4", 1, 60, true); status.State != StateBusy {
		t.Fatalf("prepare status = %+v", status)
	}
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, 60, false)
	})
	if settled.State != StateReady {
		t.Fatalf("settled = %+v", settled)
	}
	content, err := os.ReadFile(filepath.Join(root, settled.SourceID+StoryboardExtension))
	if err != nil || string(content) != "\xff\xd8jpeg" {
		t.Fatalf("sprite = %q, %v", content, err)
	}
}

func TestStoryboardEnsureRejectsUnknownDuration(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewStoryboardCache(storage, t.TempDir())
	defer cache.Close()
	if _, err := cache.Ensure("video-1/a.mp4", 1, 0); err == nil {
		t.Fatalf("Ensure with no duration should fail")
	}
}

func TestValidateJPEG(t *testing.T) {
	directory := t.TempDir()
	good := filepath.Join(directory, "good.jpg")
	writeFile(t, good, "\xff\xd8rest")
	if err := ValidateJPEG(good); err != nil {
		t.Fatalf("good = %v", err)
	}
	bad := filepath.Join(directory, "bad.jpg")
	writeFile(t, bad, "\x89P")
	if err := ValidateJPEG(bad); err == nil {
		t.Fatalf("PNG header should not validate as JPEG")
	}
}

func TestStoryboardTimeoutFloor(t *testing.T) {
	if got := StoryboardTimeout(10); got != 10*time.Minute {
		t.Fatalf("StoryboardTimeout(10) = %s", got)
	}
	if got := StoryboardTimeout(600); got != 40*time.Minute {
		t.Fatalf("StoryboardTimeout(600) = %s", got)
	}
}

func TestFormatFloat(t *testing.T) {
	cases := map[float64]string{
		1:       "1",
		0.5:     "0.5",
		1.0 / 3: "0.333333",
		0:       "0",
		2.25:    "2.25",
	}
	for value, want := range cases {
		if got := formatFloat(value); got != want {
			t.Errorf("formatFloat(%v) = %q, want %q", value, got, want)
		}
	}
}
