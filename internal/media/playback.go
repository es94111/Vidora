package media

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Playback constants, copied from streaming.py.
const (
	// PlaybackProfile names the transcode recipe; bumping it invalidates every
	// derived artifact.
	PlaybackProfile    = "vp9-opus-720p30-v1"
	PlaybackMimeType   = `video/webm; codecs="vp9, opus"`
	PlaybackExtension  = ".webm"
	PlaybackCacheBytes = int64(10) << 30
	PlaybackCacheAge   = 7 * 24 * time.Hour
	// PlaybackMaxPending bounds concurrent encodes.
	PlaybackMaxPending = 2
)

// ErrEncodedUnavailable reports an artifact that could not be produced.
var ErrEncodedUnavailable = errors.New("encoded stream is unavailable")

// PlaybackCache derives browser-playable WebM copies of stored originals.
type PlaybackCache struct {
	state     cacheState
	originals Storage
	root      string
	ffmpeg    func() (string, error)
	slots     chan struct{}
	now       func() time.Time
}

func NewPlaybackCache(originals Storage, root string) *PlaybackCache {
	return &PlaybackCache{
		state:     newCacheState(),
		originals: originals,
		root:      root,
		ffmpeg:    func() (string, error) { return exec.LookPath("ffmpeg") },
		slots:     make(chan struct{}, PlaybackMaxPending),
		now:       time.Now,
	}
}

// SetFFmpeg overrides how the encoder binary is located. Tests use it to point
// at a stub script.
func (c *PlaybackCache) SetFFmpeg(lookup func() (string, error)) {
	if lookup != nil {
		c.ffmpeg = lookup
	}
}

func (c *PlaybackCache) Root() string { return c.root }

func (c *PlaybackCache) path(sourceID string) string {
	return filepath.Join(c.root, sourceID+PlaybackExtension)
}

// Describe reports the current state of a derived artifact and, when prepare is
// true, starts an encode in the background.
func (c *PlaybackCache) Describe(key string, revision int64, prepare bool) DerivedStatus {
	sourceID := derivedID(PlaybackProfile, namespaceOf(c.originals), key, revision)
	now := c.now()

	c.state.mu.Lock()
	c.state.expireFailuresLocked(now)
	if _, err := os.Stat(c.path(sourceID)); err == nil {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackMimeType, State: StateReady}
	}
	if _, ok := c.state.failures[sourceID]; ok {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackMimeType, State: StateFailed}
	}
	if c.state.closed {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackMimeType, State: StatePreparing}
	}
	if c.state.pending[sourceID] {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackMimeType, State: StatePreparing}
	}
	if reason := c.ffmpegMissingLocked(); reason != "" {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackMimeType, State: StateIdle, Error: reason}
	}
	if !prepare {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackMimeType, State: StateIdle}
	}
	c.state.pending[sourceID] = true
	c.state.mu.Unlock()

	// encode releases the pending marker, so Describe must not clear it.
	go c.encode(sourceID, key)
	return DerivedStatus{SourceID: sourceID, MimeType: PlaybackMimeType, State: StatePreparing}
}

// Ensure blocks until the artifact exists, returning its path.
func (c *PlaybackCache) Ensure(key string, revision int64) (string, error) {
	sourceID := derivedID(PlaybackProfile, namespaceOf(c.originals), key, revision)
	path := c.path(sourceID)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if reason := c.ffmpegMissing(); reason != "" {
		return "", fmt.Errorf("%w: %s", ErrEncodedUnavailable, reason)
	}
	if !c.claim(sourceID) {
		if err := c.waitFor(sourceID); err != nil {
			return "", err
		}
		return path, nil
	}
	if err := c.encode(sourceID, key); err != nil {
		return "", err
	}
	return path, nil
}

// ffmpegMissing reports a cached "no encoder" result as a message.
func (c *PlaybackCache) ffmpegMissing() string {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	return c.ffmpegMissingLocked()
}

// ffmpegMissingLocked answers the same question while the caller holds the
// mutex, which Describe already does.
func (c *PlaybackCache) ffmpegMissingLocked() string {
	now := c.now()
	if c.state.missingFFmpegTill.After(now) {
		return "伺服器缺少影片轉檔工具。"
	}
	if _, err := c.ffmpeg(); err != nil {
		c.state.missingFFmpegTill = now.Add(RetrySeconds * time.Second)
		return "伺服器缺少影片轉檔工具。"
	}
	return ""
}

func (c *PlaybackCache) claim(sourceID string) bool {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	if c.state.pending[sourceID] {
		return false
	}
	if c.state.closed {
		return false
	}
	c.state.pending[sourceID] = true
	return true
}

func (c *PlaybackCache) release(sourceID string) {
	c.state.mu.Lock()
	delete(c.state.pending, sourceID)
	c.state.mu.Unlock()
}

// encode produces one artifact. The caller owns the pending marker for
// sourceID; encode always clears it, even on failure.
func (c *PlaybackCache) encode(sourceID, key string) (err error) {
	defer c.release(sourceID)
	// A panic here runs outside any request and would end the process; surface
	// it as the encode's error instead so Ensure reports a failure (審查 B).
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("影片播放檔編碼發生未預期錯誤：%v", recovered)
			err = fmt.Errorf("影片播放檔編碼發生未預期錯誤：%v", recovered)
		}
	}()

	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-time.After(PlaybackCacheAge):
		return fmt.Errorf("%w: encoder queue is full", ErrEncodedUnavailable)
	}

	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return err
	}
	prune(c.root, PlaybackExtension, sourceID, PlaybackCacheBytes, PlaybackCacheAge)
	pruneWorkDirs(c.root, PlaybackCacheAge)

	workDir, err := c.workDir(sourceID)
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)

	// lock 檔名必須固定（依 sourceID）：隨機後綴等於每次唯一名，flock 永遠
	// 取得，跨程序互斥完全失效。釋放後不得 unlink 鎖檔（原因見
	// pruneWorkDirs 的說明）；鎖檔是 0-byte、每 source 固定一個，永留無害。
	lockPath := filepath.Join(c.root, fmt.Sprintf(".%s.work.lock", sourceID))
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close()
	acquired, err := tryLock(lock)
	if err != nil {
		return err
	}
	if !acquired {
		return c.waitFor(sourceID)
	}
	defer unlock(lock)

	if _, err := os.Stat(c.path(sourceID)); err == nil {
		return nil
	}

	source := filepath.Join(workDir, "source")
	if err := c.originals.DownloadTo(key, source); err != nil {
		return c.fail(sourceID, err)
	}
	output := filepath.Join(workDir, "output"+PlaybackExtension)
	binary, err := c.ffmpeg()
	if err != nil {
		return c.fail(sourceID, err)
	}
	args := []string{
		"-hide_banner", "-nostdin", "-y", "-loglevel", "error",
		"-protocol_whitelist", "file,pipe",
		"-i", source,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-map_metadata", "-1", "-map_chapters", "-1",
		"-vf", "scale=-2:720",
		"-c:v", "libvpx-vp9", "-crf", "34", "-b:v", "0", "-row-mt", "1",
		"-threads", "2",
		"-c:a", "libopus", "-b:a", "96k", "-ac", "2",
		"-f", "webm", output,
	}
	timeout := PlaybackTimeout(0)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...)
	command.Stdout = nil
	command.Stderr = nil
	// 註冊進行中的程序，Close 才能真正中止轉檔（map 未接線時 Kill 迴圈是
	// 死碼，關閉只能乾等 ffmpeg 自己逾時）。註冊與 closed 檢查必須同屬
	// 一個臨界區：否則程序可能在 Close 的 Kill 掃描之後才啟動，永遠漏殺。
	if err := command.Start(); err != nil {
		return c.fail(sourceID, err)
	}
	c.state.mu.Lock()
	if c.state.closed {
		c.state.mu.Unlock()
		_ = command.Process.Kill()
		_ = command.Wait()
		return fmt.Errorf("%w: cache closed", ErrEncodedUnavailable)
	}
	c.state.processes[sourceID] = command.Process
	c.state.mu.Unlock()
	runErr := command.Wait()
	c.state.mu.Lock()
	delete(c.state.processes, sourceID)
	c.state.mu.Unlock()
	if runErr != nil {
		return c.fail(sourceID, runErr)
	}
	if err := ValidateWebM(output); err != nil {
		return c.fail(sourceID, err)
	}
	if err := os.Rename(output, c.path(sourceID)); err != nil {
		return c.fail(sourceID, err)
	}
	c.state.mu.Lock()
	delete(c.state.failures, sourceID)
	c.state.mu.Unlock()
	return nil
}

// PlaybackTimeout returns how long an encode may run. A zero duration means the
// probe failed, so the generic ceiling applies.
func PlaybackTimeout(duration float64) time.Duration {
	seconds := 1800.0
	if duration > 0 {
		seconds = duration * 4
		if seconds < 1800 {
			seconds = 1800
		}
	}
	return time.Duration(seconds * float64(time.Second))
}

func (c *PlaybackCache) workDir(sourceID string) (string, error) {
	suffix, err := randomHex(16)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(c.root, fmt.Sprintf(".%s-%s.work", sourceID, suffix))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func (c *PlaybackCache) fail(sourceID string, err error) error {
	c.state.mu.Lock()
	c.state.recordFailureLocked(sourceID, err.Error(), c.now())
	c.state.mu.Unlock()
	return fmt.Errorf("%w: %v", ErrEncodedUnavailable, err)
}

func (c *PlaybackCache) waitFor(sourceID string) error {
	// The deadline has to use the wall clock: `now` is injectable, and a
	// frozen clock would spin here until the test binary's own timeout.
	deadline := time.Now().Add(PlaybackTimeout(0))
	for time.Now().Before(deadline) {
		if _, err := os.Stat(c.path(sourceID)); err == nil {
			return nil
		}
		c.state.mu.Lock()
		entry, failed := c.state.failures[sourceID]
		closed := c.state.closed
		pending := c.state.pending[sourceID]
		if failed && entry.until.After(c.now()) {
			c.state.mu.Unlock()
			return fmt.Errorf("%w: %s", ErrEncodedUnavailable, entry.code)
		}
		c.state.mu.Unlock()
		if closed {
			return fmt.Errorf("%w: cache closed", ErrEncodedUnavailable)
		}
		if !pending {
			// encode 在清除 pending 之前就產出 artifact；上面的 stat 可能
			// 落在那個窗口裡，回報前再確認一次。
			if _, err := os.Stat(c.path(sourceID)); err == nil {
				return nil
			}
			return fmt.Errorf("%w: encoder produced no artifact", ErrEncodedUnavailable)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("%w: timed out waiting for the encoder", ErrEncodedUnavailable)
}

// Prune trims the cache to its age and byte budget, keeping whichever artifact
// was just requested.
func (c *PlaybackCache) Prune(keep string) {
	prune(c.root, PlaybackExtension, keep, PlaybackCacheBytes, PlaybackCacheAge)
}

// Close stops accepting new encodes and kills any encode in flight.
func (c *PlaybackCache) Close() {
	c.state.mu.Lock()
	c.state.closed = true
	for _, process := range c.state.processes {
		process.Kill()
	}
	c.state.processes = map[string]*os.Process{}
	c.state.mu.Unlock()
}

// ValidateWebM checks the EBML magic and the DocType string that browsers
// require before they will play a file.
func ValidateWebM(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() < 4 {
		return errors.New("encoded file is empty")
	}
	header := make([]byte, 4096)
	count, _ := file.Read(header)
	header = header[:count]
	if count < 4 || header[0] != 0x1a || header[1] != 0x45 || header[2] != 0xdf || header[3] != 0xa3 {
		return errors.New("encoded file is not a WebM stream")
	}
	if !strings.Contains(string(header), "webm") {
		return errors.New("encoded file is not a WebM stream")
	}
	return nil
}

func randomHex(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}
