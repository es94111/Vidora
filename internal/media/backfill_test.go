package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// backfillFixture is a store, a local storage and a cache whose fake encoder
// writes an MP4 header and logs one line per run.
type backfillFixture struct {
	t        *testing.T
	records  *store.Store
	storage  *LocalStorage
	cache    *PlaybackCache
	backfill *PlaybackBackfill
	calls    string
}

func newBackfillFixture(t *testing.T, encoderBody string) *backfillFixture {
	t.Helper()
	storage, _ := newTestStorage(t)
	records := openSwitchStore(t)
	cache := NewPlaybackCache(storage, t.TempDir())
	t.Cleanup(cache.Close)
	binary, calls := scriptedEncoder(t, encoderBody)
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus"}, nil)
	backfill := NewPlaybackBackfill(cache, records)
	backfill.FreeBytes = func(string) (int64, error) { return 100 << 30, nil }
	return &backfillFixture{t: t, records: records, storage: storage, cache: cache, backfill: backfill, calls: calls}
}

// video creates a video whose current file is key.
func (f *backfillFixture) video(key string, playable bool) {
	f.t.Helper()
	ctx := context.Background()
	videoID := mustCreateVideo(f.t, f.records, "owner-1")
	seedObject(f.t, f.storage, key)
	if _, _, err := f.records.ReplaceMedia(ctx, videoID, filepath.Base(key), key, "video/webm"); err != nil {
		f.t.Fatalf("replace media: %v", err)
	}
	if playable {
		if err := f.records.SetMediaWebPlayable(ctx, videoID, key, true); err != nil {
			f.t.Fatalf("mark playable: %v", err)
		}
	}
}

// revision is the source version the store assigned to key.
func (f *backfillFixture) revision(key string) int64 {
	f.t.Helper()
	sources, err := f.records.PlaybackSources(context.Background())
	if err != nil {
		f.t.Fatalf("sources: %v", err)
	}
	for _, source := range sources {
		if source.MediaKey == key {
			return source.Revision
		}
	}
	f.t.Fatalf("no source for %s", key)
	return 0
}

func (f *backfillFixture) tick() {
	f.t.Helper()
	if err := f.backfill.Tick(context.Background()); err != nil {
		f.t.Fatalf("tick: %v", err)
	}
}

func (f *backfillFixture) settle(key string) DerivedStatus {
	f.t.Helper()
	revision := f.revision(key)
	return waitForState(f.t, func() DerivedStatus { return f.cache.Describe(key, revision, false) })
}

func (f *backfillFixture) waitIdle() {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for f.cache.Busy() {
		if time.Now().After(deadline) {
			f.t.Fatalf("the background encode never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPlaybackSourcesListsNewestFirst(t *testing.T) {
	fixture := newBackfillFixture(t, "")
	fixture.video("v1/old.webm", false)
	fixture.video("v2/new.mp4", true)
	sources, err := fixture.records.PlaybackSources(context.Background())
	if err != nil {
		t.Fatalf("sources: %v", err)
	}
	if len(sources) != 2 || sources[0].MediaKey != "v2/new.mp4" || !sources[0].WebPlayable ||
		sources[1].MediaKey != "v1/old.webm" || sources[1].WebPlayable || sources[1].Revision < 1 {
		t.Fatalf("sources = %+v", sources)
	}
	// Earlier releases marked every MP3. Those get a copy now, like a new one.
	fixture.video("v3/lecture.MP3", true)
	if sources, err = fixture.records.PlaybackSources(context.Background()); err != nil || sources[0].MediaKey != "v3/lecture.MP3" || sources[0].WebPlayable {
		t.Fatalf("an MP3 needs a copy: %+v (%v)", sources, err)
	}
	marked, err := fixture.records.SetMediaWebPlayableByKey(context.Background(), "v1/old.webm")
	if err != nil || !marked {
		t.Fatalf("mark by key = %v, %v", marked, err)
	}
	if marked, err := fixture.records.SetMediaWebPlayableByKey(context.Background(), "v9/gone.mp4"); err != nil || marked {
		t.Fatalf("a key no video uses must mark nothing: %v, %v", marked, err)
	}
}

// TestBackfillConvertsNewestFirstAndSkipsDirectVideos walks the library one
// encode per tick, newest first, never touching a directly playable video.
func TestBackfillConvertsNewestFirstAndSkipsDirectVideos(t *testing.T) {
	fixture := newBackfillFixture(t, "")
	fixture.video("v1/old.webm", false)
	fixture.video("v2/new.mkv", false)
	fixture.video("v3/direct.mp4", true)

	fixture.tick()
	if status := fixture.settle("v2/new.mkv"); status.State != StateReady {
		t.Fatalf("newest video = %+v, want ready first", status)
	}
	fixture.waitIdle()
	if status := fixture.cache.Describe("v1/old.webm", fixture.revision("v1/old.webm"), false); status.State != StateIdle {
		t.Fatalf("older video = %+v, want untouched after one tick", status)
	}
	fixture.tick()
	if status := fixture.settle("v1/old.webm"); status.State != StateReady {
		t.Fatalf("older video = %+v, want ready on the next tick", status)
	}
	fixture.waitIdle()
	fixture.tick()
	if fixture.cache.Busy() {
		t.Fatalf("a directly playable video must not be encoded")
	}
	if runs := encoderCalls(t, fixture.calls); len(runs) != 2 {
		t.Fatalf("runs = %q, want one per converted video", runs)
	}
}

// TestBackfillDoesNotRetryAFailedVideo keeps a file that cannot be converted
// from being retried every five minutes until the process restarts.
func TestBackfillDoesNotRetryAFailedVideo(t *testing.T) {
	fixture := newBackfillFixture(t, "exit 1")
	clock := time.Unix(1_700_000_000, 0)
	fixture.cache.now = func() time.Time { return clock }
	fixture.video("v1/broken.avi", false)

	fixture.tick()
	if status := fixture.settle("v1/broken.avi"); status.State != StateFailed {
		t.Fatalf("status = %+v, want failed", status)
	}
	fixture.waitIdle()
	clock = clock.Add(time.Hour)
	fixture.tick()
	if fixture.cache.Busy() {
		t.Fatalf("a failed video must not be retried by the backfill")
	}
	if runs := encoderCalls(t, fixture.calls); len(runs) != 1 {
		t.Fatalf("runs = %q, want the single attempt and no retry", runs)
	}
}

func TestBackfillWaitsForIdleCacheAndFreeDisk(t *testing.T) {
	fixture := newBackfillFixture(t, "")
	fixture.video("v1/a.webm", false)

	fixture.backfill.FreeBytes = func(string) (int64, error) { return PlaybackBackfillReserveBytes - 1, nil }
	fixture.tick()
	if fixture.cache.Busy() {
		t.Fatalf("the backfill must keep the free-space reserve")
	}

	fixture.backfill.FreeBytes = func(string) (int64, error) { return 100 << 30, nil }
	fixture.cache.state.mu.Lock()
	fixture.cache.state.pending["viewer"] = true
	fixture.cache.state.mu.Unlock()
	fixture.tick()
	if runs := encoderCalls(t, fixture.calls); len(runs) != 0 {
		t.Fatalf("the backfill started while a viewer's encode ran: %q", runs)
	}
	fixture.cache.release("viewer")

	fixture.tick()
	if status := fixture.settle("v1/a.webm"); status.State != StateReady {
		t.Fatalf("status = %+v, want ready once the cache is idle", status)
	}
}

// TestBackfillSweepsLegacyAndOrphanedCopies keeps exactly the copies of
// current sources.
func TestBackfillSweepsLegacyAndOrphanedCopies(t *testing.T) {
	fixture := newBackfillFixture(t, "")
	fixture.backfill.FreeBytes = func(string) (int64, error) { return 0, nil }
	fixture.video("v1/current.webm", false)
	fixture.video("v2/direct.mp4", true)
	root := fixture.cache.Root()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	current := fixture.cache.SourceID("v1/current.webm", fixture.revision("v1/current.webm"))
	direct := fixture.cache.SourceID("v2/direct.mp4", fixture.revision("v2/direct.mp4"))
	orphan := strings.Repeat("a", 64)
	young := strings.Repeat("b", 64)
	legacy := filepath.Join(root, strings.Repeat("c", 64)+".webm")
	for _, name := range []string{current, direct, orphan, young} {
		writeFile(t, filepath.Join(root, name+PlaybackExtension), mp4Header)
	}
	for _, name := range []string{current, direct, orphan} {
		ageFile(t, filepath.Join(root, name+PlaybackExtension), 2*time.Hour)
	}
	writeFile(t, legacy, "\x1aE\xdf\xa3webm")

	fixture.tick()
	for name, want := range map[string]bool{
		filepath.Join(root, current+PlaybackExtension): true,
		filepath.Join(root, young+PlaybackExtension):   true,
		filepath.Join(root, direct+PlaybackExtension):  false,
		filepath.Join(root, orphan+PlaybackExtension):  false,
		legacy: false,
	} {
		_, err := os.Stat(name)
		if exists := err == nil; exists != want {
			t.Errorf("%s exists = %v, want %v", filepath.Base(name), exists, want)
		}
	}
}
