package media

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// failingSizeStorage is an object storage whose mirror probe always fails
// inconclusively: the bucket errors without saying the object is absent.
type failingSizeStorage struct {
	objectStorage
}

func (s failingSizeStorage) Size(string) (int64, error) {
	return 0, errors.New("bucket unavailable")
}

// blockingSizeStorage holds the mirror probe open until released, then
// reports the mirror absent, so a test can observe Describe while the
// mirror state is still unknown.
type blockingSizeStorage struct {
	objectStorage
	release chan struct{}
}

func (s blockingSizeStorage) Size(string) (int64, error) {
	<-s.release
	return 0, fs.ErrNotExist
}

func waitForCondition(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition never held: %s", what)
}

func mirrorProbeState(cache *PlaybackCache, sourceID string) (mirrorProbe, bool) {
	cache.state.mu.Lock()
	defer cache.state.mu.Unlock()
	probed, ok := cache.mirrorProbed[sourceID]
	return probed, ok
}

// A standby instance with no local copy must recognize the mirror another
// instance published: Describe probes, reports ready, and never encodes —
// even with no encoder installed, because mirror playback needs none.
func TestDescribeRecognizesMirrorWithoutLocalCopy(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := objectStorage{bucket}
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) { return "", os.ErrNotExist })
	seedObject(t, storage, "video-1/clip.mkv")
	sourceID := cache.SourceID("video-1/clip.mkv", 1)
	seedMirror(t, bucket, CopyObjectKey(sourceID))

	status := cache.Describe("video-1/clip.mkv", 1, true)
	if status.State != StatePreparing {
		t.Fatalf("first describe = %+v, want preparing while the mirror is probed", status)
	}
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/clip.mkv", 1, true)
	})
	if settled.State != StateReady {
		t.Fatalf("settled = %+v, want ready from the mirror", settled)
	}
	if _, err := os.Stat(cache.path(sourceID)); !os.IsNotExist(err) {
		t.Fatalf("standby produced a local copy instead of using the mirror: %v", err)
	}
	if key, ok := cache.PublishedKey(sourceID, PlaybackMimeType); !ok || key != CopyObjectKey(sourceID) {
		t.Fatalf("PublishedKey = %q, %v, want the mirror key", key, ok)
	}
}

// While the mirror probe is still in flight, Describe must not start an
// encode that could duplicate the mirror; once the probe confirms the
// mirror is absent, the encode proceeds.
func TestDescribeWaitsForMirrorProbeBeforeEncoding(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := blockingSizeStorage{objectStorage: objectStorage{bucket}, release: make(chan struct{})}
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	binary, logPath := scriptedEncoder(t, "")
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, storage, "video-1/clip.mkv")

	if status := cache.Describe("video-1/clip.mkv", 1, true); status.State != StatePreparing {
		t.Fatalf("describe during probe = %+v, want preparing", status)
	}
	if status := cache.Describe("video-1/clip.mkv", 1, true); status.State != StatePreparing {
		t.Fatalf("second describe during probe = %+v, want preparing", status)
	}
	if calls := encoderCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("encoder ran %d times before the mirror state was known", len(calls))
	}

	close(storage.release)
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/clip.mkv", 1, true)
	})
	if settled.State != StateReady {
		t.Fatalf("settled = %+v, want ready after encoding", settled)
	}
	if calls := encoderCalls(t, logPath); len(calls) != 1 {
		t.Fatalf("encoder ran %d times, want exactly one encode after the absent probe", len(calls))
	}
}

// An inconclusive probe (bucket error, not a definitive absence) holds
// the encode off through its grace window and one retry; after repeated
// failures the encode falls back so an unavailable bucket cannot block
// playback forever.
func TestDescribeInconclusiveProbeGraceThenEncodeFallback(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := failingSizeStorage{objectStorage{bucket}}
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	binary, logPath := scriptedEncoder(t, "")
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, storage, "video-1/clip.mkv")
	clock := time.Unix(1_700_000_000, 0)
	cache.now = func() time.Time { return clock }
	sourceID := cache.SourceID("video-1/clip.mkv", 1)

	if status := cache.Describe("video-1/clip.mkv", 1, true); status.State != StatePreparing {
		t.Fatalf("describe = %+v, want preparing", status)
	}
	waitForCondition(t, "first inconclusive probe recorded", func() bool {
		probed, ok := mirrorProbeState(cache, sourceID)
		return ok && !probed.absent && probed.failures == 1
	})
	if status := cache.Describe("video-1/clip.mkv", 1, true); status.State != StatePreparing {
		t.Fatalf("describe in grace window = %+v, want preparing", status)
	}
	if calls := encoderCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("encoder ran during the probe grace window")
	}

	clock = clock.Add(mirrorProbeGrace + time.Second)
	if status := cache.Describe("video-1/clip.mkv", 1, true); status.State != StatePreparing {
		t.Fatalf("describe after grace = %+v, want preparing while re-probing", status)
	}
	waitForCondition(t, "second inconclusive probe recorded", func() bool {
		probed, ok := mirrorProbeState(cache, sourceID)
		return ok && probed.failures == 2
	})
	if calls := encoderCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("encoder ran before the fallback grace passed")
	}

	clock = clock.Add(mirrorProbeGrace + time.Second)
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/clip.mkv", 1, true)
	})
	if settled.State != StateReady {
		t.Fatalf("settled = %+v, want ready from the fallback encode", settled)
	}
	if calls := encoderCalls(t, logPath); len(calls) != 1 {
		t.Fatalf("encoder ran %d times, want one fallback encode", len(calls))
	}
	// StateReady only guarantees the local copy. Don't let TempDir cleanup
	// race the asynchronous write to the test bucket.
	waitForPublished(t, cache, sourceID)
	waitForMirrorSettled(t, cache, sourceID)
}

// StartBackground on a standby must not re-encode a copy the bucket
// already mirrors.
func TestStartBackgroundSkipsMirroredCopy(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := objectStorage{bucket}
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	binary, logPath := scriptedEncoder(t, "")
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, storage, "video-1/clip.mkv")
	sourceID := cache.SourceID("video-1/clip.mkv", 1)
	seedMirror(t, bucket, CopyObjectKey(sourceID))

	if cache.StartBackground("video-1/clip.mkv", 1) {
		t.Fatalf("StartBackground started before the mirror state was known")
	}
	waitForPublished(t, cache, sourceID)
	if calls := encoderCalls(t, logPath); len(calls) != 0 {
		t.Fatalf("encoder ran %d times for an already mirrored copy", len(calls))
	}
	if status := cache.Describe("video-1/clip.mkv", 1, false); status.State != StateReady {
		t.Fatalf("describe = %+v, want ready from the mirror", status)
	}
}

// A StartBackground that declined while probing starts its encode once
// the probe confirms the mirror is absent, without waiting for the
// periodic backfill.
func TestStartBackgroundIntentEncodesAfterAbsentProbe(t *testing.T) {
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	storage := objectStorage{bucket}
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	binary, logPath := scriptedEncoder(t, "")
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 1}, nil)
	seedObject(t, storage, "video-1/clip.mkv")
	sourceID := cache.SourceID("video-1/clip.mkv", 1)

	if cache.StartBackground("video-1/clip.mkv", 1) {
		t.Fatalf("StartBackground started before the mirror state was known")
	}
	waitForPublished(t, cache, sourceID)
	if calls := encoderCalls(t, logPath); len(calls) != 1 {
		t.Fatalf("encoder ran %d times, want the intent encode", len(calls))
	}
}

func seedLocalCopy(t *testing.T, cache *PlaybackCache, sourceID string, size int, modified time.Time) string {
	t.Helper()
	path := cache.path(sourceID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	return path
}

func newEvictionCache(t *testing.T, budget int64) (*PlaybackCache, *LocalStorage) {
	t.Helper()
	bucket, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("bucket: %v", err)
	}
	cache := NewPlaybackCache(objectStorage{bucket}, t.TempDir())
	cache.cacheBytes = budget
	t.Cleanup(cache.Close)
	return cache, bucket
}

// Eviction removes the least recently played mirrored copies until the
// cache is under budget, and never removes an unmirrored copy — that
// copy is the only playable form of its video.
func TestEvictionRemovesOldestMirroredOnly(t *testing.T) {
	cache, _ := newEvictionCache(t, 250)
	now := time.Now()
	oldest := seedLocalCopy(t, cache, "oldest", 100, now.Add(-4*time.Hour))
	unmirrored := seedLocalCopy(t, cache, "unmirrored", 100, now.Add(-3*time.Hour))
	middle := seedLocalCopy(t, cache, "middle", 100, now.Add(-2*time.Hour))
	newest := seedLocalCopy(t, cache, "newest", 100, now.Add(-time.Hour))
	cache.published["oldest"] = true
	cache.published["middle"] = true
	cache.published["newest"] = true
	cache.mirrorProbed["unmirrored"] = mirrorProbe{absent: true, until: now.Add(time.Hour)}

	cache.evictLocalCopies("")

	for _, path := range []string{oldest, middle} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s survived eviction: %v", filepath.Base(path), err)
		}
	}
	for _, path := range []string{unmirrored, newest} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s must be kept: %v", filepath.Base(path), err)
		}
	}
}

// Over budget with nothing mirrored, eviction removes nothing: the cache
// stays over budget rather than destroying playable copies.
func TestEvictionKeepsUnmirroredCopiesOverBudget(t *testing.T) {
	cache, _ := newEvictionCache(t, 50)
	now := time.Now()
	first := seedLocalCopy(t, cache, "first", 100, now.Add(-2*time.Hour))
	second := seedLocalCopy(t, cache, "second", 100, now.Add(-time.Hour))
	cache.mirrorProbed["first"] = mirrorProbe{absent: true, until: now.Add(time.Hour)}
	cache.mirrorProbed["second"] = mirrorProbe{absent: true, until: now.Add(time.Hour)}

	cache.evictLocalCopies("")

	for _, path := range []string{first, second} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unmirrored copy %s was evicted: %v", filepath.Base(path), err)
		}
	}
}

// A successful probe publishes the key before its own eviction pass
// finishes. The next pass uses TryLock and would otherwise skip the test.
func waitForProbeEviction(t *testing.T, cache *PlaybackCache) {
	waitForCondition(t, "mirror probe finished its eviction pass", func() bool {
		return len(cache.probeSlots) == 0
	})
}

// A copy whose mirror state is unknown (after a restart, say) is probed
// by an eviction pass instead of removed; once the mirror is confirmed,
// the next pass may evict it.
func TestEvictionProbesUnknownMirrorBeforeEvicting(t *testing.T) {
	cache, bucket := newEvictionCache(t, 50)
	path := seedLocalCopy(t, cache, "copy1", 100, time.Now().Add(-time.Hour))
	seedMirror(t, bucket, CopyObjectKey("copy1"))

	cache.evictLocalCopies("")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("copy evicted before its mirror was confirmed: %v", err)
	}
	waitForPublished(t, cache, "copy1")
	waitForProbeEviction(t, cache)

	cache.evictLocalCopies("")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("confirmed mirrored copy survived eviction: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bucket.Root, filepath.FromSlash(CopyObjectKey("copy1")))); err != nil {
		t.Fatalf("eviction removed the mirror itself: %v", err)
	}
}

// Copies being encoded or uploaded are never evicted, even when their
// mirror is confirmed.
func TestEvictionSkipsPendingAndPublishing(t *testing.T) {
	cache, _ := newEvictionCache(t, 50)
	now := time.Now()
	pending := seedLocalCopy(t, cache, "pending", 100, now.Add(-2*time.Hour))
	publishing := seedLocalCopy(t, cache, "publishing", 100, now.Add(-time.Hour))
	cache.published["pending"] = true
	cache.published["publishing"] = true
	cache.state.pending["pending"] = true
	cache.publishing["publishing"] = true

	cache.evictLocalCopies("")

	for _, path := range []string{pending, publishing} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s must be kept while in flight: %v", filepath.Base(path), err)
		}
	}
}

// A playback hit refreshes the copy's mtime, so eviction order follows
// last-played time rather than encode time.
func TestPlaybackHitTouchDrivesEvictionOrder(t *testing.T) {
	cache, _ := newEvictionCache(t, 150)
	now := time.Now()
	played := seedLocalCopy(t, cache, "played", 100, now.Add(-4*time.Hour))
	idle := seedLocalCopy(t, cache, "idle", 100, now.Add(-time.Hour))
	cache.published["played"] = true
	cache.published["idle"] = true

	if _, ok := cache.PublishedKey("played", PlaybackMimeType); !ok {
		t.Fatalf("PublishedKey did not report the confirmed mirror")
	}
	info, err := os.Stat(played)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(info.ModTime()) > time.Minute {
		t.Fatalf("playback hit did not refresh mtime: %v", info.ModTime())
	}

	cache.evictLocalCopies("")
	if _, err := os.Stat(idle); !os.IsNotExist(err) {
		t.Fatalf("idle copy survived eviction: %v", err)
	}
	if _, err := os.Stat(played); err != nil {
		t.Fatalf("recently played copy was evicted: %v", err)
	}
}

// On a local-only backend nothing is ever mirrored, so eviction must
// never remove a copy.
func TestEvictionNeverRunsOnLocalBackend(t *testing.T) {
	originals, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("originals: %v", err)
	}
	cache := NewPlaybackCache(originals, t.TempDir())
	defer cache.Close()
	cache.cacheBytes = 50
	path := seedLocalCopy(t, cache, "copy1", 100, time.Now().Add(-time.Hour))
	cache.published["copy1"] = true

	cache.evictLocalCopies("")

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("local-backend copy was evicted: %v", err)
	}
}

// Settled-absent copies must not occupy the bounded eviction probe
// batch: with eight unmirrored copies older than an unconfirmed mirrored
// one, the mirrored copy still gets probed and becomes evictable.
func TestEvictionProbeBatchNotStarvedBySettledAbsent(t *testing.T) {
	cache, bucket := newEvictionCache(t, 850)
	now := time.Now()
	for i := 0; i < mirrorProbeBatch; i++ {
		sourceID := "absent-" + itoa(int64(i))
		seedLocalCopy(t, cache, sourceID, 100, now.Add(-time.Duration(10-i)*time.Hour))
		cache.mirrorProbed[sourceID] = mirrorProbe{absent: true, until: now.Add(time.Hour)}
	}
	mirrored := seedLocalCopy(t, cache, "mirrored", 100, now.Add(-time.Hour))
	seedMirror(t, bucket, CopyObjectKey("mirrored"))

	cache.evictLocalCopies("")
	waitForPublished(t, cache, "mirrored")
	waitForProbeEviction(t, cache)

	cache.evictLocalCopies("")
	if _, err := os.Stat(mirrored); !os.IsNotExist(err) {
		t.Fatalf("confirmed mirrored copy survived eviction: %v", err)
	}
}

// A maintenance status check (prepare=false) must not count as a
// playback hit; only viewer-facing prepares refresh eviction order.
func TestDescribeTouchOnlyOnPrepare(t *testing.T) {
	cache, _ := newEvictionCache(t, PlaybackCacheBytes)
	sourceID := cache.SourceID("video-1/clip.mkv", 1)
	old := time.Now().Add(-4 * time.Hour)
	path := seedLocalCopy(t, cache, sourceID, 100, old)

	if status := cache.Describe("video-1/clip.mkv", 1, false); status.State != StateReady {
		t.Fatalf("describe = %+v, want ready", status)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Fatalf("maintenance describe refreshed mtime to %v", info.ModTime())
	}

	if status := cache.Describe("video-1/clip.mkv", 1, true); status.State != StateReady {
		t.Fatalf("describe = %+v, want ready", status)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(info.ModTime()) > time.Minute {
		t.Fatalf("viewer describe did not refresh mtime: %v", info.ModTime())
	}
}

// An inconclusive eviction probe is retried after its grace deadline, so
// a transient bucket outage does not leave a mirrored cache over budget
// until playback or a restart.
func TestEvictionRetriesExpiredInconclusiveProbe(t *testing.T) {
	cache, bucket := newEvictionCache(t, 50)
	path := seedLocalCopy(t, cache, "copy1", 100, time.Now().Add(-time.Hour))
	seedMirror(t, bucket, CopyObjectKey("copy1"))
	cache.mirrorProbed["copy1"] = mirrorProbe{failures: 1, until: time.Now().Add(-time.Minute)}

	cache.evictLocalCopies("")
	waitForPublished(t, cache, "copy1")
	waitForProbeEviction(t, cache)

	cache.evictLocalCopies("")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("mirrored copy survived eviction after probe retry: %v", err)
	}
}

// Expired settled probes retry only in batch slots genuinely unknown
// copies did not use: eight expired inconclusive copies older than an
// unknown mirrored one do not starve it.
func TestEvictionRetryDoesNotStarveUnknown(t *testing.T) {
	cache, bucket := newEvictionCache(t, 850)
	now := time.Now()
	for i := 0; i < mirrorProbeBatch; i++ {
		sourceID := "stale-" + itoa(int64(i))
		seedLocalCopy(t, cache, sourceID, 100, now.Add(-time.Duration(10-i)*time.Hour))
		cache.mirrorProbed[sourceID] = mirrorProbe{failures: 1, until: now.Add(-time.Minute)}
	}
	seedLocalCopy(t, cache, "mirrored", 100, now.Add(-time.Hour))
	seedMirror(t, bucket, CopyObjectKey("mirrored"))

	cache.evictLocalCopies("")
	waitForPublished(t, cache, "mirrored")
}

// Expired retries rotate by last probe time: eight absent copies probed
// more recently than a mirrored copy whose probe failed transiently do
// not keep it out of the retry batch.
func TestEvictionRetryRotatesByProbeTime(t *testing.T) {
	cache, bucket := newEvictionCache(t, 850)
	now := time.Now()
	for i := 0; i < mirrorProbeBatch; i++ {
		sourceID := "absent-" + itoa(int64(i))
		seedLocalCopy(t, cache, sourceID, 100, now.Add(-time.Duration(10-i)*time.Hour))
		cache.mirrorProbed[sourceID] = mirrorProbe{
			absent: true,
			until:  now.Add(-time.Minute),
			at:     now.Add(-time.Hour),
		}
	}
	seedLocalCopy(t, cache, "mirrored", 100, now.Add(-time.Hour))
	seedMirror(t, bucket, CopyObjectKey("mirrored"))
	cache.mirrorProbed["mirrored"] = mirrorProbe{
		failures: 1,
		until:    now.Add(-time.Minute),
		at:       now.Add(-2 * time.Hour),
	}

	cache.evictLocalCopies("")
	waitForPublished(t, cache, "mirrored")
}
