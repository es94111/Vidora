package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// hangingStorage is an object storage whose Size never answers until the
// test releases it: a bucket that stopped responding mid-request.
type hangingStorage struct {
	objectStorage
	release chan struct{}
}

func (s hangingStorage) Size(string) (int64, error) {
	<-s.release
	return 0, errors.New("bucket unavailable")
}

// objectStorage is a Storage over a local directory that also carries the
// upload and presign surface of an S3 backend, so cache tests can watch a
// finished copy being mirrored without a bucket. Uploaded objects land
// under the same root at their key, like objects in a bucket.
type objectStorage struct {
	*LocalStorage
}

func (s objectStorage) Upload(_ context.Context, key string, body io.Reader, _ int64, _ string) error {
	path := filepath.Join(s.Root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, body); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func (s objectStorage) PresignedGetURL(key string, _ time.Duration) (string, error) {
	return "https://objects.example.test/" + key + "?signature=fake", nil
}

func (s objectStorage) StreamOrigin() string { return "https://objects.example.test" }

// waitForPublished polls PublishedKey until the mirror exists.
func waitForPublished(t *testing.T, cache *PlaybackCache, sourceID string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if key, ok := cache.PublishedKey(sourceID, PlaybackMimeType); ok {
			return key
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("copy %s was never published", sourceID)
	return ""
}

// waitForMirrorSettled waits until no mirror upload for sourceID is in
// flight, so a following orphan sweep is not skipped as "still uploading".
func waitForMirrorSettled(t *testing.T, cache *PlaybackCache, sourceID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cache.state.mu.Lock()
		publishing := cache.publishing[sourceID]
		cache.state.mu.Unlock()
		if !publishing {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("mirror upload for %s never settled", sourceID)
}

// encodeOneCopy drives one encode of key through the cache and returns the
// copy's source id once the local file exists.
func encodeOneCopy(t *testing.T, cache *PlaybackCache, key string) string {
	t.Helper()
	if _, err := cache.Ensure(key, 1); err != nil {
		t.Fatalf("ensure copy: %v", err)
	}
	sourceID := cache.SourceID(key, 1)
	if _, err := os.Stat(cache.path(sourceID)); err != nil {
		t.Fatalf("local copy missing: %v", err)
	}
	return sourceID
}

func TestPlaybackCopyIsMirroredToObjectStorage(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := objectStorage{bucket}
	cache := NewPlaybackCache(storage, t.TempDir())
	binary := fakeEncoder(t, t.TempDir(), "ffmpeg", mp4Payload, 0)
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, storage, "video-1/clip.mkv")

	sourceID := encodeOneCopy(t, cache, "video-1/clip.mkv")
	key := waitForPublished(t, cache, sourceID)
	if want := CopyObjectKey(sourceID); key != want {
		t.Fatalf("published key = %q, want %q", key, want)
	}
	mirror, err := os.ReadFile(filepath.Join(bucket.Root, filepath.FromSlash(key)))
	if err != nil {
		t.Fatalf("read mirror: %v", err)
	}
	if string(mirror) != mp4Header {
		t.Fatalf("mirror bytes = %q, want the encoded MP4 header", mirror)
	}
	// The local copy stays: it is the fallback the routes serve.
	if _, err := os.Stat(cache.path(sourceID)); err != nil {
		t.Fatalf("local copy was consumed by publishing: %v", err)
	}
}

func TestPlaybackBackgroundCopyIsMirroredToo(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := objectStorage{bucket}
	cache := NewPlaybackCache(storage, t.TempDir())
	binary := fakeEncoder(t, t.TempDir(), "ffmpeg", mp4Payload, 0)
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, storage, "video-1/clip.mkv")

	// The mirror state is unknown, so StartBackground declines and
	// probes first; the encode starts once the probe confirms the
	// mirror is absent, and its copy is mirrored like any other.
	cache.StartBackground("video-1/clip.mkv", 1)
	sourceID := cache.SourceID("video-1/clip.mkv", 1)
	waitForPublished(t, cache, sourceID)
}

func TestPlaybackCopyStaysLocalOnLocalBackend(t *testing.T) {
	originals, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("originals: %v", err)
	}
	cache := NewPlaybackCache(originals, t.TempDir())
	binary := fakeEncoder(t, t.TempDir(), "ffmpeg", mp4Payload, 0)
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, originals, "video-1/clip.mkv")

	sourceID := encodeOneCopy(t, cache, "video-1/clip.mkv")
	if key, ok := cache.PublishedKey(sourceID, PlaybackMimeType); ok {
		t.Fatalf("local backend published key %q, want local-only copies", key)
	}
}

func TestPlaybackRemoveOrphansDeletesTheMirror(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := objectStorage{bucket}
	cache := NewPlaybackCache(storage, t.TempDir())
	binary := fakeEncoder(t, t.TempDir(), "ffmpeg", mp4Payload, 0)
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, storage, "video-1/clip.mkv")

	sourceID := encodeOneCopy(t, cache, "video-1/clip.mkv")
	key := waitForPublished(t, cache, sourceID)
	waitForMirrorSettled(t, cache, sourceID)

	if removed, _ := cache.RemoveOrphans(map[string]bool{}, 0); removed != 1 {
		t.Fatalf("RemoveOrphans removed %d, want 1", removed)
	}
	if _, err := os.Stat(filepath.Join(bucket.Root, filepath.FromSlash(key))); !os.IsNotExist(err) {
		t.Fatalf("mirror object survived orphan removal: %v", err)
	}
	if _, ok := cache.PublishedKey(sourceID, PlaybackMimeType); ok {
		t.Fatalf("orphaned copy still reports a published key")
	}
}

// TestPublishedKeyNeverWaitsOnTheStore pins the request-path contract:
// resolving a copy's mirror state happens in the background, so a bucket
// that stops answering cannot stall playback of a ready local copy.
func TestPublishedKeyNeverWaitsOnTheStore(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := hangingStorage{objectStorage: objectStorage{bucket}, release: make(chan struct{})}
	t.Cleanup(func() { close(storage.release) })
	cache := NewPlaybackCache(storage, t.TempDir())

	done := make(chan bool, 1)
	go func() {
		_, ok := cache.PublishedKey("some-source-id", PlaybackMimeType)
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Fatalf("PublishedKey reported a mirror against a dead bucket")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("PublishedKey blocked on the object store")
	}
}

// TestPlaybackCopyIsMirroredToVerifyingS3 runs the whole mirror path
// against the signature-verifying S3 stub: the encode downloads the
// original over signed GET, the mirror lands through a signed PUT, and
// the presigned URL PublishedKey enables is one the stub accepts.
func TestPlaybackCopyIsMirroredToVerifyingS3(t *testing.T) {
	store, storage := newVerifyingS3(t)
	cache := NewPlaybackCache(storage, t.TempDir())
	binary := fakeEncoder(t, t.TempDir(), "ffmpeg", mp4Payload, 0)
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, storage, "video-1/clip.mkv")

	sourceID := encodeOneCopy(t, cache, "video-1/clip.mkv")
	key := waitForPublished(t, cache, sourceID)
	if !store.hasObject(key) {
		t.Fatalf("mirror %q never reached the bucket", key)
	}

	direct, err := storage.PresignedGetURL(key, time.Minute)
	if err != nil {
		t.Fatalf("presign mirror: %v", err)
	}
	response, err := http.Get(direct)
	if err != nil {
		t.Fatalf("fetch mirror through presigned URL: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read mirror: %v", err)
	}
	if response.StatusCode != http.StatusOK || string(body) != mp4Header {
		t.Fatalf("presigned mirror fetch = %d %q, want 200 with the MP4 header", response.StatusCode, body)
	}

	waitForMirrorSettled(t, cache, sourceID)
	if removed, _ := cache.RemoveOrphans(map[string]bool{}, 0); removed != 1 {
		t.Fatalf("RemoveOrphans removed %d, want 1", removed)
	}
	if store.hasObject(key) {
		t.Fatalf("mirror object survived orphan removal")
	}
}
