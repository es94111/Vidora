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

const (
	// PosterProfile names the recipe; bumping it invalidates every saved poster.
	PosterProfile  = "library-poster-v1"
	PosterMimeType = "image/jpeg"
	PosterWidth    = 480
	PosterHeight   = 270
	// Posters are a few dozen kilobytes each and the library asks for them on
	// every visit, so they outlive the much larger sprite sheets.
	PosterCacheBytes = int64(256) << 20
	PosterCacheAge   = 365 * 24 * time.Hour

	posterExtension  = ".jpg"
	posterMaxPending = 2
	posterTimeout    = time.Minute
	// posterFrames is how many consecutive frames are compared to find one that
	// is not halfway through a fade.
	posterFrames = 48
	// posterFormats keeps ffmpeg to containers that hold their own streams.
	// Playlist and concat formats can name other addresses, and the poster is
	// the one place a stored file is opened over the network.
	posterFormats = "mov,matroska,webm,avi,mpegts,mpeg,flv,asf,ogg"
)

// PosterCache derives the still frame that stands for a recording in the
// library. It only needs the picture around one moment, so it reads that part in
// place instead of copying the whole recording first.
type PosterCache struct {
	state     cacheState
	originals Storage
	root      string
	ffmpeg    func() (string, error)
	slots     chan struct{}
	now       func() time.Time

	// Logf receives operator-facing diagnostics. Nil logs nothing.
	Logf logging.Sink
}

func NewPosterCache(originals Storage, root string) *PosterCache {
	return &PosterCache{
		state:     newCacheState(),
		originals: originals,
		root:      root,
		ffmpeg:    func() (string, error) { return exec.LookPath("ffmpeg") },
		slots:     make(chan struct{}, posterMaxPending),
		now:       time.Now,
	}
}

func (c *PosterCache) Root() string { return c.root }

// Name is the file a ready poster is stored under.
func (c *PosterCache) Name(status DerivedStatus) string { return status.SourceID + posterExtension }

// Describe reports the poster's state and starts making a missing one.
func (c *PosterCache) Describe(key string, revision int64, duration float64) DerivedStatus {
	sourceID := derivedID(PosterProfile, namespaceOf(c.originals), key, revision)
	status := DerivedStatus{SourceID: sourceID, MimeType: PosterMimeType, State: StateBusy, RetryAfter: 2}
	if duration <= 0 {
		return DerivedStatus{SourceID: sourceID, State: StateUnsupported}
	}
	if _, err := os.Stat(filepath.Join(c.root, sourceID+posterExtension)); err == nil {
		status.State, status.RetryAfter = StateReady, 0
		return status
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.expireFailuresLocked(c.now())
	if entry, failed := c.state.failures[sourceID]; failed {
		return DerivedStatus{SourceID: sourceID, State: StateFailed, Error: entry.code, RetryAfter: RetrySeconds}
	}
	if c.state.closed || c.state.pending[sourceID] {
		return status
	}
	c.state.pending[sourceID] = true
	go c.build(sourceID, key, duration)
	return status
}

func (c *PosterCache) build(sourceID, key string, duration float64) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("影片代表畫面建立發生未預期錯誤：%v", recovered)
		}
		c.state.mu.Lock()
		delete(c.state.pending, sourceID)
		c.state.mu.Unlock()
	}()
	c.slots <- struct{}{}
	defer func() { <-c.slots }()
	if err := c.render(sourceID, key, duration); err != nil {
		logging.Emit(c.Logf, logging.LevelWarn, "影片代表畫面建立失敗（%s）：%v", sourceID, err)
		c.state.mu.Lock()
		c.state.recordFailureLocked(sourceID, "無法建立代表畫面。", c.now())
		c.state.mu.Unlock()
	}
}

func (c *PosterCache) render(sourceID, key string, duration float64) error {
	binary, err := c.ffmpeg()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return err
	}
	pruneWorkDirs(c.root, StoryboardWorkMaxAge)
	prune(c.root, posterExtension, sourceID, PosterCacheBytes, PosterCacheAge)
	workDir, err := os.MkdirTemp(c.root, "."+sourceID+"-*.work")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)

	source, protocols, err := c.source(key, workDir)
	if err != nil {
		return err
	}
	output := filepath.Join(workDir, "output"+posterExtension)
	// A tenth of the way in is past titles and black openings. A file that
	// cannot be read there still has its first frame.
	for _, at := range []float64{duration / 10, 0} {
		if err = c.frame(binary, source, protocols, at, output); err == nil {
			return os.Rename(output, filepath.Join(c.root, sourceID+posterExtension))
		}
	}
	return err
}

// source names something ffmpeg can seek in, and the protocols that takes.
func (c *PosterCache) source(key, workDir string) (string, string, error) {
	if located, ok := c.originals.(Locator); ok {
		path, err := located.LocalPath(key)
		return path, "file,pipe", err
	}
	if signer, ok := c.originals.(Presigner); ok {
		address, err := signer.PresignedGetURL(key, 2*posterTimeout+time.Minute)
		return address, "http,https,tcp,tls,crypto,file,pipe", err
	}
	path := filepath.Join(workDir, "source")
	return path, "file,pipe", c.originals.DownloadTo(key, path)
}

func (c *PosterCache) frame(binary, source, protocols string, at float64, output string) error {
	ctx, cancel := context.WithTimeout(context.Background(), posterTimeout)
	defer cancel()
	filter := fmt.Sprintf("thumbnail=n=%d,scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d",
		posterFrames, PosterWidth, PosterHeight, PosterWidth, PosterHeight)
	command := exec.CommandContext(ctx, binary,
		"-hide_banner", "-nostdin", "-y", "-loglevel", "error",
		"-protocol_whitelist", protocols, "-format_whitelist", posterFormats,
		"-ss", formatFloat(at), "-i", source,
		"-map", "0:v:0", "-an", "-vf", filter, "-frames:v", "1", "-q:v", "4",
		"-f", "image2", output)
	stderr := logging.NewTailBuffer(logging.MaxCaptureBytes)
	command.Stdout, command.Stderr = stderr, stderr
	if err := command.Run(); err != nil {
		// The address of a remote file is a short-lived credential, so the
		// message that quotes it stays out of the log.
		if ctx.Err() != nil {
			return errors.New("ffmpeg timed out")
		}
		return fmt.Errorf("ffmpeg: %w", err)
	}
	return ValidateJPEG(output)
}

// Close stops accepting new posters.
func (c *PosterCache) Close() {
	c.state.mu.Lock()
	c.state.closed = true
	c.state.mu.Unlock()
}
