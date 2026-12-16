package media

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/store"
)

// PlaybackBackfillReserveBytes is the free space the backfill always leaves on
// the playback disk; below it, the remaining videos wait until space is freed.
const PlaybackBackfillReserveBytes = int64(5) << 30

const (
	// playbackSweepInterval is how often orphaned copies are looked for.
	playbackSweepInterval = time.Hour
	// playbackOrphanMinAge protects a copy whose video row changed after the
	// sweep read the source list.
	playbackOrphanMinAge = time.Hour
)

// PlaybackBackfill brings the existing library onto MP4 playback copies in the
// background, and keeps the playback directory holding only the copies of
// current sources. Tick runs once per maintenance pass on the active instance.
type PlaybackBackfill struct {
	Cache *PlaybackCache
	Store *store.Store
	// FreeBytes reports a directory's free space; nil means the real disk.
	// Tests replace it.
	FreeBytes func(directory string) (int64, error)

	mu        sync.Mutex
	started   bool
	lastSweep time.Time
	// attempted holds the sources this process already queued, so a file
	// that cannot be converted is not retried until the next restart.
	attempted map[string]bool
}

func NewPlaybackBackfill(cache *PlaybackCache, records *store.Store) *PlaybackBackfill {
	return &PlaybackBackfill{Cache: cache, Store: records, attempted: map[string]bool{}}
}

// Tick removes the legacy WebM copies once, sweeps orphaned copies hourly and,
// when nothing else is encoding and the disk has room, starts one background
// encode for the newest video that still needs a copy.
func (b *PlaybackBackfill) Tick(ctx context.Context) error {
	if b == nil || b.Cache == nil || b.Store == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.attempted == nil {
		b.attempted = map[string]bool{}
	}
	if !b.started {
		b.started = true
		if removed := b.Cache.RemoveLegacy(); removed > 0 {
			logging.Emit(b.Cache.Logf, logging.LevelInfo, "已移除 %d 個舊版 WebM 播放副本", removed)
		}
	}
	sources, err := b.Store.PlaybackSources(ctx)
	if err != nil {
		return err
	}
	if now := time.Now(); b.lastSweep.IsZero() || now.Sub(b.lastSweep) >= playbackSweepInterval {
		current := make(map[string]bool, len(sources))
		for _, source := range sources {
			if !source.WebPlayable {
				current[b.Cache.SourceID(source.MediaKey, source.Revision)] = true
			}
		}
		_, failedLocal := b.Cache.RemoveOrphans(current, playbackOrphanMinAge)
		// Mirrors whose local copy is already gone are invisible to the
		// directory walk above; sweep the bucket prefix against the same
		// database-derived current set.
		_, failedMirrors := b.Cache.RemoveOrphanMirrors(ctx, current, playbackOrphanMinAge)
		// A mirror that could not be deleted is owed, not orphaned: the
		// pending-deletion outbox retries it until it is gone.
		failed := append(failedLocal, failedMirrors...)
		if len(failed) > 0 {
			if err := b.Store.EnqueuePendingDeletions(ctx, store.PendingDeletionStorage, failed); err != nil {
				logging.Emit(b.Cache.Logf, logging.LevelWarn,
					"記錄待刪播放副本鏡像失敗（%d 個）：%v", len(failed), err)
			}
		}
		// Reclaim local copies over the byte budget whose mirrors are
		// confirmed, and probe a batch of unknown mirrors so the next
		// sweep can reclaim those too. This is what brings the cache
		// back under budget after a restart, when no mirror is known
		// yet and no encode or upload has triggered eviction.
		b.Cache.evictLocalCopies("")
		b.lastSweep = now
	}
	if b.Cache.Busy() || !b.roomForCopy() {
		return nil
	}
	for _, source := range sources {
		if source.WebPlayable {
			continue
		}
		sourceID := b.Cache.SourceID(source.MediaKey, source.Revision)
		if b.attempted[sourceID] {
			continue
		}
		status := b.Cache.Describe(source.MediaKey, source.Revision, false)
		if status.Error != "" {
			// No encoder: nothing in the library can be converted.
			return nil
		}
		if status.State != StateIdle {
			continue
		}
		if b.Cache.StartBackground(source.MediaKey, source.Revision) {
			b.attempted[sourceID] = true
		}
		return nil
	}
	return nil
}

// roomForCopy reports whether the playback disk keeps the reserve. A platform
// that cannot report free space does not stop the backfill.
func (b *PlaybackBackfill) roomForCopy() bool {
	free := b.FreeBytes
	if free == nil {
		free = diskFree
	}
	root := b.Cache.Root()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return false
	}
	available, err := free(root)
	if err != nil {
		return true
	}
	return available >= PlaybackBackfillReserveBytes
}
