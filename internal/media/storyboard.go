package media

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/es94111/vidora/internal/logging"
)

// Storyboard constants, copied from storyboards.py.
const (
	// StoryboardProfile names the sprite recipe; bumping it invalidates every
	// derived sprite sheet.
	StoryboardProfile    = "hover-storyboard-v1"
	StoryboardMimeType   = "image/jpeg"
	StoryboardExtension  = ".jpg"
	StoryboardColumns    = 10
	StoryboardRows       = 10
	StoryboardTileWidth  = 160
	StoryboardTileHeight = 90
	StoryboardCacheBytes = int64(2) << 30
	StoryboardCacheAge   = 7 * 24 * time.Hour
	// StoryboardMaxPending bounds concurrent sprite builds.
	StoryboardMaxPending = 4
	// StoryboardWorkMaxAge is how old an abandoned work directory must be before
	// the sweeper removes it.
	StoryboardWorkMaxAge = time.Hour
)

// StoryboardCache derives hover scrub-preview sprite sheets.
type StoryboardCache struct {
	state     cacheState
	originals Storage
	root      string
	ffmpeg    func() (string, error)
	slots     chan struct{}
	now       func() time.Time

	// Logf receives operator-facing diagnostics with their level (e.g. an
	// ffmpeg stderr tail when a sprite build fails) for the process log. Nil
	// logs nothing.
	Logf logging.Sink
}

func NewStoryboardCache(originals Storage, root string) *StoryboardCache {
	return &StoryboardCache{
		state:     newCacheState(),
		originals: originals,
		root:      root,
		ffmpeg:    func() (string, error) { return exec.LookPath("ffmpeg") },
		slots:     make(chan struct{}, StoryboardMaxPending),
		now:       time.Now,
	}
}

func (c *StoryboardCache) SetFFmpeg(lookup func() (string, error)) {
	if lookup != nil {
		c.ffmpeg = lookup
	}
}

func (c *StoryboardCache) Root() string { return c.root }

func (c *StoryboardCache) path(sourceID string) string {
	return filepath.Join(c.root, sourceID+StoryboardExtension)
}

// Describe reports the sprite sheet state. A source without a usable duration
// can never produce one, so it is reported as unsupported rather than failing.
func (c *StoryboardCache) Describe(key string, revision int64, duration float64, prepare bool) DerivedStatus {
	sourceID := derivedID(StoryboardProfile, namespaceOf(c.originals), key, revision)
	now := c.now()

	if duration <= 0 {
		return DerivedStatus{SourceID: sourceID, State: StateUnsupported}
	}

	c.state.mu.Lock()
	c.state.expireFailuresLocked(now)
	if _, err := os.Stat(c.path(sourceID)); err == nil {
		c.state.mu.Unlock()
		c.sweep()
		return DerivedStatus{SourceID: sourceID, State: StateReady}
	}
	if _, ok := c.state.failures[sourceID]; ok {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, State: StateFailed}
	}
	if c.state.closed {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, State: StateBusy}
	}
	if c.state.pending[sourceID] {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, State: StateBusy}
	}
	if reason := c.ffmpegMissingLocked(); reason != "" {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, State: StateIdle, Error: reason}
	}
	if !prepare {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, State: StateIdle}
	}
	c.state.pending[sourceID] = true
	c.state.mu.Unlock()

	go c.build(sourceID, key, duration)
	return DerivedStatus{SourceID: sourceID, State: StateBusy}
}

// Ensure blocks until the sprite sheet exists, returning its path.
func (c *StoryboardCache) Ensure(key string, revision int64, duration float64) (string, error) {
	if duration <= 0 {
		return "", fmt.Errorf("%w: source has no duration", ErrEncodedUnavailable)
	}
	sourceID := derivedID(StoryboardProfile, namespaceOf(c.originals), key, revision)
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
	if err := c.build(sourceID, key, duration); err != nil {
		return "", err
	}
	return path, nil
}

func (c *StoryboardCache) claim(sourceID string) bool {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	if c.state.pending[sourceID] || c.state.closed {
		return false
	}
	c.state.pending[sourceID] = true
	return true
}

func (c *StoryboardCache) ffmpegMissing() string {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	return c.ffmpegMissingLocked()
}

// ffmpegMissingLocked answers the same question while the caller holds the
// mutex, which Describe already does.
func (c *StoryboardCache) ffmpegMissingLocked() string {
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

// build produces one sprite sheet. The caller owns the pending marker for
// sourceID; build always clears it, even on failure.
func (c *StoryboardCache) build(sourceID, key string, duration float64) (err error) {
	defer func() {
		c.state.mu.Lock()
		delete(c.state.pending, sourceID)
		c.state.mu.Unlock()
	}()
	// A panic here runs outside any request and would end the process; surface
	// it as the build's error instead so Ensure reports a failure (審查 B).
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("影片縮圖快取建立發生未預期錯誤：%v", recovered)
			err = fmt.Errorf("影片縮圖快取建立發生未預期錯誤：%v", recovered)
		}
	}()

	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-time.After(PlaybackCacheAge):
		return fmt.Errorf("%w: storyboard queue is full", ErrEncodedUnavailable)
	}

	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return err
	}
	c.sweep()
	prune(c.root, StoryboardExtension, sourceID, StoryboardCacheBytes, StoryboardCacheAge)

	workDir, err := c.workDir(sourceID)
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)

	source := filepath.Join(workDir, "source")
	if err := c.originals.DownloadTo(key, source); err != nil {
		return c.fail(sourceID, err)
	}
	binary, err := c.ffmpeg()
	if err != nil {
		return c.fail(sourceID, err)
	}
	interval := duration / float64(StoryboardColumns*StoryboardRows)
	if interval <= 0 {
		interval = 1
	}
	filter := fmt.Sprintf("fps=1/%s,scale=%d:%d,tile=%dx%d",
		formatFloat(interval), StoryboardTileWidth, StoryboardTileHeight,
		StoryboardColumns, StoryboardRows)
	output := filepath.Join(workDir, "output"+StoryboardExtension)
	args := []string{
		"-hide_banner", "-nostdin", "-y", "-loglevel", "error",
		"-protocol_whitelist", "file,pipe",
		"-i", source,
		"-vf", filter,
		"-frames:v", "1",
		"-q:v", "5",
		"-f", "image2", output,
	}
	timeout := StoryboardTimeout(duration)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...)
	stderr := logging.NewTailBuffer(logging.MaxCaptureBytes)
	// ffmpeg 診斷走 stderr，但 storyboard 沒有 -progress 管線，stdout 一併
	// 捕獲：同一個 writer 時 exec 套件序列化 Write，尾段涵蓋兩條串流。
	command.Stdout = stderr
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		logging.Emit(c.Logf, logging.LevelError, "ffmpeg 縮圖建立失敗（%s）%s", sourceID, logging.TailNote(stderr.Tail(logging.MaxTailRunes)))
		return c.fail(sourceID, err)
	}
	if err := ValidateJPEG(output); err != nil {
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

// StoryboardTimeout returns how long a sprite build may run.
func StoryboardTimeout(duration float64) time.Duration {
	seconds := 600.0
	if duration*4 > seconds {
		seconds = duration * 4
	}
	return time.Duration(seconds * float64(time.Second))
}

func (c *StoryboardCache) workDir(sourceID string) (string, error) {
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

// sweep removes work directories abandoned by a previous process. Unlike the
// playback cache there is no lock file, so only stale directories are safe.
func (c *StoryboardCache) sweep() {
	pruneWorkDirs(c.root, StoryboardWorkMaxAge)
}

func (c *StoryboardCache) fail(sourceID string, err error) error {
	c.state.mu.Lock()
	c.state.recordFailureLocked(sourceID, err.Error(), c.now())
	c.state.mu.Unlock()
	return fmt.Errorf("%w: %v", ErrEncodedUnavailable, err)
}

// waitFor blocks until the in-flight sprite build lands, failing fast when the
// build already failed, the cache closed, or no builder owns the source. The
// deadline has to use the wall clock: `now` is injectable, and a frozen clock
// would spin here until the test binary's own timeout.
func (c *StoryboardCache) waitFor(sourceID string) error {
	deadline := time.Now().Add(StoryboardTimeout(0))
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
			// build 在清除 pending 之前就產出 artifact；上面的 stat 可能
			// 落在那個窗口裡，回報前再確認一次。
			if _, err := os.Stat(c.path(sourceID)); err == nil {
				return nil
			}
			return fmt.Errorf("%w: sprite builder produced no artifact", ErrEncodedUnavailable)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("%w: timed out waiting for the sprite builder", ErrEncodedUnavailable)
}

// Close stops accepting new builds.
func (c *StoryboardCache) Close() {
	c.state.mu.Lock()
	c.state.closed = true
	c.state.mu.Unlock()
}

// ValidateJPEG checks the JPEG start-of-image marker.
func ValidateJPEG(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	header := make([]byte, 2)
	count, err := file.Read(header)
	if err != nil || count < 2 {
		return errors.New("sprite sheet is empty")
	}
	if header[0] != 0xff || header[1] != 0xd8 {
		return errors.New("sprite sheet is not a JPEG image")
	}
	return nil
}

// formatFloat renders a float without a trailing exponent or padded zeros, so
// ffmpeg parses the frame interval the same way Python's formatting does.
func formatFloat(value float64) string {
	text := fmt.Sprintf("%.6f", value)
	for len(text) > 0 && text[len(text)-1] == '0' {
		text = text[:len(text)-1]
	}
	if len(text) > 0 && text[len(text)-1] == '.' {
		text = text[:len(text)-1]
	}
	if text == "" {
		return "0"
	}
	return text
}
