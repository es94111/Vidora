package media

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Derived-artifact states, matching streaming.describe and
// storyboards.describe.
const (
	StateReady       = "ready"
	StatePreparing   = "preparing"
	StateIdle        = "idle"
	StateBusy        = "busy"
	StateFailed      = "failed"
	StateUnsupported = "unsupported"

	// RetrySeconds is how long a failed encode stays failed.
	RetrySeconds = 300
)

// DerivedStatus is the payload the playback and storyboard routes return.
type DerivedStatus struct {
	SourceID   string `json:"source_id"`
	MimeType   string `json:"mime_type,omitempty"`
	State      string `json:"state"`
	Error      string `json:"error,omitempty"`
	RetryAfter int64  `json:"retry_after"`
	// Progress is the 0–99 percentage of a playback encode that is preparing.
	Progress int `json:"progress,omitempty"`
}

type failure struct {
	until time.Time
	code  string
}

// cacheState is the concurrency and bookkeeping shared by both caches. It
// deliberately knows nothing about ffmpeg; the caches own their own commands.
type cacheState struct {
	mu                sync.Mutex
	pending           map[string]bool
	failures          map[string]failure
	processes         map[string]*os.Process
	closed            bool
	missingFFmpegTill time.Time
}

func newCacheState() cacheState {
	return cacheState{
		pending:   map[string]bool{},
		failures:  map[string]failure{},
		processes: map[string]*os.Process{},
	}
}

// derivedID hashes everything that makes an artifact unique: the encoder
// profile, the storage namespace, the object key and the source revision.
func derivedID(profile, namespace, key string, revision int64) string {
	identity := profile + "\x00" + namespace + "\x00" + key + "\x00" + itoa(revision)
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	var digits [20]byte
	index := len(digits)
	for value > 0 {
		index--
		digits[index] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		index--
		digits[index] = '-'
	}
	return string(digits[index:])
}

// namespaceOf names the originals backend so a cache built from one storage is
// never reused for another.
func namespaceOf(storage Storage) string {
	if namer, ok := storage.(Namer); ok {
		return namer.Namespace()
	}
	return strings.TrimSpace(typeName(storage))
}

func typeName(value any) string {
	return fmt.Sprintf("%T", value)
}

// expireFailuresLocked drops failures whose retry window passed. The caller
// holds the mutex.
func (s *cacheState) expireFailuresLocked(now time.Time) {
	for key, value := range s.failures {
		if !value.until.After(now) {
			delete(s.failures, key)
		}
	}
}

// recordFailureLocked stores a bounded retry entry. The caller holds the mutex.
func (s *cacheState) recordFailureLocked(sourceID, code string, now time.Time) {
	s.failures[sourceID] = failure{until: now.Add(RetrySeconds * time.Second), code: code}
	if len(s.failures) > 1024 {
		for key := range s.failures {
			delete(s.failures, key)
			break
		}
	}
}

// prune removes artifacts that are past their age and over the byte budget,
// oldest first, never touching keep.
func prune(root, extension, keep string, maxBytes int64, maxAge time.Duration) {
	matches, err := filepath.Glob(filepath.Join(root, "*"+extension))
	if err != nil {
		return
	}
	type entry struct {
		modified time.Time
		size     int64
		path     string
	}
	entries := make([]entry, 0, len(matches))
	var total int64
	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		entries = append(entries, entry{modified: info.ModTime(), size: info.Size(), path: path})
		total += info.Size()
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].modified.Equal(entries[j].modified) {
			return entries[i].modified.Before(entries[j].modified)
		}
		if entries[i].size != entries[j].size {
			return entries[i].size < entries[j].size
		}
		return entries[i].path < entries[j].path
	})
	cutoff := time.Now().Add(-maxAge)
	for _, item := range entries {
		if filepath.Base(item.path) == keep+extension {
			continue
		}
		if item.modified.After(cutoff) && total <= maxBytes {
			continue
		}
		if err := os.Remove(item.path); err == nil {
			total -= item.size
		}
	}
}

// pruneMirroredCopies enforces a byte budget over the finished playback
// copies in root, removing least recently played (oldest mtime) first,
// but only copies classify reports as evictable — for playback copies,
// those whose object-store mirror is confirmed, so eviction never
// destroys the only playable form of a video. Copies classify reports
// as unknown are returned oldest first (at most mirrorProbeBatch) so the
// caller can probe their mirrors and a later pass can evict them.
// Copies classify reports as retry — a settled probe whose result has
// expired, stamped with when it was last probed — fill only the batch
// slots the genuinely unknown copies did not use, least recently probed
// first, so retrying old probes rotates through the cache instead of
// always choosing the same oldest files and starving the rest.
// Every
// other copy counts toward the budget but is never removed, so the
// cache may legitimately stay over budget. keep names one copy this
// pass must not remove. Work directories and lock files never match the
// glob. A copy touched (played) between the scan and its removal is
// re-checked and kept, so a playback that just started is not evicted
// from under its viewer.
func pruneMirroredCopies(root, keep string, maxBytes int64, classify func(sourceID string) (evictable, unknown bool, retryAt time.Time)) []string {
	matches, err := filepath.Glob(filepath.Join(root, "*"+PlaybackExtension))
	if err != nil {
		return nil
	}
	type entry struct {
		sourceID string
		modified time.Time
		size     int64
		path     string
	}
	entries := make([]entry, 0, len(matches))
	var total int64
	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		entries = append(entries, entry{
			sourceID: strings.TrimSuffix(filepath.Base(path), PlaybackExtension),
			modified: info.ModTime(),
			size:     info.Size(),
			path:     path,
		})
		total += info.Size()
	}
	if total <= maxBytes {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].modified.Equal(entries[j].modified) {
			return entries[i].modified.Before(entries[j].modified)
		}
		if entries[i].size != entries[j].size {
			return entries[i].size < entries[j].size
		}
		return entries[i].path < entries[j].path
	})
	var unknown []string
	type retryEntry struct {
		sourceID string
		at       time.Time
	}
	var retries []retryEntry
	for _, item := range entries {
		if total <= maxBytes {
			break
		}
		if item.sourceID == keep {
			continue
		}
		evictable, isUnknown, retryAt := classify(item.sourceID)
		if isUnknown {
			if len(unknown) < mirrorProbeBatch {
				unknown = append(unknown, item.sourceID)
			}
			continue
		}
		if !retryAt.IsZero() {
			retries = append(retries, retryEntry{sourceID: item.sourceID, at: retryAt})
			continue
		}
		if !evictable {
			continue
		}
		info, err := os.Stat(item.path)
		if err != nil || info.IsDir() || !info.ModTime().Equal(item.modified) {
			continue
		}
		if err := os.Remove(item.path); err == nil {
			total -= item.size
		}
	}
	sort.Slice(retries, func(i, j int) bool {
		if !retries[i].at.Equal(retries[j].at) {
			return retries[i].at.Before(retries[j].at)
		}
		return retries[i].sourceID < retries[j].sourceID
	})
	for _, retry := range retries {
		if len(unknown) >= mirrorProbeBatch {
			break
		}
		unknown = append(unknown, retry.sourceID)
	}
	return unknown
}

// pruneWorkDirs removes work directories a previous process left behind (the
// artifact prune globs neither ".*.work" nor "*.work.lock"). Lock files are
// deliberately NEVER unlinked: the fixed per-source name bounds them at one
// empty file per source, and unlinking a lock file — even one that probes as
// unheld — races a process sitting between OpenFile and flock（flock ABA：
// 兩個編碼程序各自持有同路徑不同 inode 的鎖，互斥完全失效）。
func pruneWorkDirs(root string, olderThan time.Duration) {
	matches, err := filepath.Glob(filepath.Join(root, ".*.work"))
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-olderThan)
	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			continue
		}
		if info.ModTime().Before(cutoff) {
			os.RemoveAll(path)
		}
	}
}
