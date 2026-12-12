package media

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/logging"
)

// Playback constants. The copy is an H.264/AAC MP4 because every browser and
// the iPhone app play it, and a source that already holds H.264 only needs a
// new container, which takes seconds instead of a full encode.
const (
	// PlaybackProfile names the transcode recipe; bumping it invalidates every
	// derived artifact.
	PlaybackProfile   = "h264-aac-mp4-v1"
	PlaybackMimeType  = `video/mp4; codecs="avc1.640028, mp4a.40.2"`
	PlaybackExtension = ".mp4"
	// PlaybackCacheAge bounds how long an encode waits for a free slot and how
	// old an abandoned work directory must be before it is swept. Finished
	// copies do not expire: they live as long as their source is current.
	PlaybackCacheAge = 7 * 24 * time.Hour
	// PlaybackMaxPending bounds concurrent encodes.
	PlaybackMaxPending = 2
	// PlaybackMaxResolution caps the shorter side of a re-encoded copy (1080p);
	// smaller sources are never scaled up.
	PlaybackMaxResolution = 1080
	// PlaybackWaitLimit bounds how long a caller waits for an encode another
	// request or process is already running.
	PlaybackWaitLimit = 6 * time.Hour
	// PlaybackBackgroundThreads keeps a backfill encode from taking every core
	// away from the requests a viewer is waiting for.
	PlaybackBackgroundThreads = 2

	// PlaybackObjectPrefix is the object-store prefix under which finished
	// copies are mirrored when the originals live on a backend that can
	// presign (S3 / MEGA S4), so a copy can stream straight from the object
	// store exactly like a directly playable original does. The mirror is a
	// cache like the local file: always regenerable, never part of a backup.
	PlaybackObjectPrefix = "playback/"

	// legacyPlaybackExtension names the WebM copies earlier releases produced.
	legacyPlaybackExtension = ".webm"
	playbackProbeTimeout    = time.Minute
)

// CopyObjectKey names the object-store mirror of one finished copy.
func CopyObjectKey(sourceID string) string {
	return PlaybackObjectPrefix + sourceID + PlaybackExtension
}

// ErrEncodedUnavailable reports an artifact that could not be produced.
var ErrEncodedUnavailable = errors.New("encoded stream is unavailable")

// PlaybackCache derives H.264/AAC MP4 copies of stored originals that browsers
// and the iPhone app cannot play as they are.
type PlaybackCache struct {
	state     cacheState
	originals Storage
	root      string
	ffmpeg    func() (string, error)
	probe     func(ctx context.Context, path string) (SourceInfo, error)
	slots     chan struct{}
	now       func() time.Time
	// progress holds the 0–99 percentage of each running encode; state.mu
	// guards it.
	progress map[string]int

	// published and publishing track, by source id, the copies already
	// mirrored to the object store and the mirrors currently uploading;
	// probing tracks the background existence probes PublishedKey starts.
	// state.mu guards all three.
	published  map[string]bool
	publishing map[string]bool
	probing    map[string]bool

	// OnDirectSource records that the original stored under key already plays
	// as it is (an H.264/AAC MP4 that was never probed, from before 1.88.0).
	// It reports whether a video row was marked; when one was, no copy is
	// made. nil keeps encoding such files like any other.
	OnDirectSource func(key string) (bool, error)

	// Logf receives operator-facing diagnostics with their level (e.g. an
	// ffmpeg stderr tail when an encode fails) for the process log. Nil logs
	// nothing.
	Logf logging.Sink
}

func NewPlaybackCache(originals Storage, root string) *PlaybackCache {
	return &PlaybackCache{
		state:      newCacheState(),
		originals:  originals,
		root:       root,
		ffmpeg:     func() (string, error) { return exec.LookPath("ffmpeg") },
		probe:      ProbeSource,
		slots:      make(chan struct{}, PlaybackMaxPending),
		now:        time.Now,
		progress:   map[string]int{},
		published:  map[string]bool{},
		publishing: map[string]bool{},
		probing:    map[string]bool{},
	}
}

// SetFFmpeg overrides how the encoder binary is located. Tests use it to point
// at a stub script.
func (c *PlaybackCache) SetFFmpeg(lookup func() (string, error)) {
	if lookup != nil {
		c.ffmpeg = lookup
	}
}

// SetProbe overrides how an original's streams are read. Tests use it to avoid
// depending on ffprobe.
func (c *PlaybackCache) SetProbe(probe func(ctx context.Context, path string) (SourceInfo, error)) {
	if probe != nil {
		c.probe = probe
	}
}

func (c *PlaybackCache) Root() string { return c.root }

func (c *PlaybackCache) path(sourceID string) string {
	return filepath.Join(c.root, sourceID+PlaybackExtension)
}

// SourceID names the copy of one source revision.
func (c *PlaybackCache) SourceID(key string, revision int64) string {
	return derivedID(PlaybackProfile, namespaceOf(c.originals), key, revision)
}

// publishTarget returns the upload surface finished copies are mirrored
// through: the originals' backend, when it can both receive streamed
// uploads and presign downloads. A local backend reports false and copies
// stay local-only, exactly as before.
func (c *PlaybackCache) publishTarget() (Uploader, bool) {
	uploader, canUpload := c.originals.(Uploader)
	_, canPresign := c.originals.(Presigner)
	if !canUpload || !canPresign {
		return nil, false
	}
	return uploader, true
}

// PublishedKey returns the object key of a copy's mirror once the mirror
// is known to exist, so the caller can presign it and let the client
// stream straight from the object store. It never waits on the store:
// while the mirror's state is unknown it starts a background probe (and,
// when the probe finds nothing, the upload) and reports false, and the
// caller serves the local copy meanwhile. Serving a ready local copy
// therefore never depends on object-store responsiveness — an
// unavailable bucket costs the direct path for a while, never playback.
// Backends that cannot presign report false at once.
func (c *PlaybackCache) PublishedKey(sourceID, mimeType string) (string, bool) {
	if _, ok := c.publishTarget(); !ok {
		return "", false
	}
	c.state.mu.Lock()
	done := c.published[sourceID]
	c.state.mu.Unlock()
	if done {
		return CopyObjectKey(sourceID), true
	}
	c.probePublish(sourceID, mimeType)
	return "", false
}

// probePublish resolves a copy's unknown mirror state in the background:
// a mirror that already exists (written before a restart, say) is
// recorded as published, and a missing one starts its upload. Concurrent
// probes for the same copy collapse into one.
func (c *PlaybackCache) probePublish(sourceID, mimeType string) {
	c.state.mu.Lock()
	if c.published[sourceID] || c.probing[sourceID] || c.publishing[sourceID] || c.state.closed {
		c.state.mu.Unlock()
		return
	}
	c.probing[sourceID] = true
	c.state.mu.Unlock()
	go func() {
		defer func() {
			c.state.mu.Lock()
			delete(c.probing, sourceID)
			c.state.mu.Unlock()
		}()
		if _, err := c.originals.Size(CopyObjectKey(sourceID)); err == nil {
			c.state.mu.Lock()
			c.published[sourceID] = true
			c.state.mu.Unlock()
			return
		}
		c.publish(sourceID, mimeType)
	}()
}

// publish mirrors one finished local copy to the object store in the
// background. Concurrent calls for the same copy collapse into one
// upload, and a failed upload leaves the copy unmirrored — a later
// PublishedKey call retries it.
func (c *PlaybackCache) publish(sourceID, mimeType string) {
	if _, ok := c.publishTarget(); !ok {
		return
	}
	c.state.mu.Lock()
	if c.published[sourceID] || c.publishing[sourceID] || c.state.closed {
		c.state.mu.Unlock()
		return
	}
	c.publishing[sourceID] = true
	c.state.mu.Unlock()
	go c.uploadCopy(sourceID, mimeType)
}

// uploadCopy streams the local copy to its object key. The local file
// stays: it is the fallback the routes serve whenever the mirror or its
// presigned URL is unavailable.
func (c *PlaybackCache) uploadCopy(sourceID, mimeType string) {
	defer func() {
		c.state.mu.Lock()
		delete(c.publishing, sourceID)
		c.state.mu.Unlock()
	}()
	uploader, ok := c.publishTarget()
	if !ok {
		return
	}
	path := c.path(sourceID)
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return
	}
	key := CopyObjectKey(sourceID)
	contentType, _, _ := strings.Cut(mimeType, ";")
	if err := uploader.Upload(context.Background(), key, file, info.Size(), contentType); err != nil {
		logging.Emit(c.Logf, logging.LevelWarn, "播放副本上傳物件儲存失敗（%s）：%v", sourceID, err)
		return
	}
	// The local copy may have been swept as an orphan while the upload was
	// in flight; a mirror whose source is no longer current is an orphan
	// too, so remove it instead of leaving it behind.
	if _, err := os.Stat(path); err != nil {
		_ = c.originals.Delete(key)
		return
	}
	c.state.mu.Lock()
	c.published[sourceID] = true
	c.state.mu.Unlock()
}

// Describe reports the current state of a derived artifact and, when prepare is
// true, starts an encode in the background.
func (c *PlaybackCache) Describe(key string, revision int64, prepare bool) DerivedStatus {
	sourceID := c.SourceID(key, revision)
	now := c.now()

	c.state.mu.Lock()
	c.state.expireFailuresLocked(now)
	if _, err := os.Stat(c.path(sourceID)); err == nil {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackTypeForSource(key), State: StateReady}
	}
	if _, ok := c.state.failures[sourceID]; ok {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackTypeForSource(key), State: StateFailed}
	}
	if c.state.closed {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackTypeForSource(key), State: StatePreparing}
	}
	if c.state.pending[sourceID] {
		progress := c.progress[sourceID]
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackTypeForSource(key), State: StatePreparing, Progress: progress}
	}
	if reason := c.ffmpegMissingLocked(); reason != "" {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackTypeForSource(key), State: StateIdle, Error: reason}
	}
	if !prepare {
		c.state.mu.Unlock()
		return DerivedStatus{SourceID: sourceID, MimeType: PlaybackTypeForSource(key), State: StateIdle}
	}
	c.state.pending[sourceID] = true
	c.state.mu.Unlock()

	// encode releases the pending marker, so Describe must not clear it.
	go c.encode(sourceID, key, false)
	return DerivedStatus{SourceID: sourceID, MimeType: PlaybackTypeForSource(key), State: StatePreparing}
}

// StartBackground begins a low-priority encode for a source nobody is waiting
// for. It only starts while no other encode is pending, so a viewer's request
// never queues behind the backfill, and it reports whether it started.
func (c *PlaybackCache) StartBackground(key string, revision int64) bool {
	sourceID := c.SourceID(key, revision)
	c.state.mu.Lock()
	c.state.expireFailuresLocked(c.now())
	if c.state.closed || len(c.state.pending) > 0 {
		c.state.mu.Unlock()
		return false
	}
	if _, failed := c.state.failures[sourceID]; failed {
		c.state.mu.Unlock()
		return false
	}
	if _, err := os.Stat(c.path(sourceID)); err == nil {
		c.state.mu.Unlock()
		return false
	}
	if reason := c.ffmpegMissingLocked(); reason != "" {
		c.state.mu.Unlock()
		return false
	}
	c.state.pending[sourceID] = true
	c.state.mu.Unlock()
	go c.encode(sourceID, key, true)
	return true
}

// Busy reports whether any encode is pending or running.
func (c *PlaybackCache) Busy() bool {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	return len(c.state.pending) > 0
}

// Ensure blocks until the artifact exists, returning its path.
func (c *PlaybackCache) Ensure(key string, revision int64) (string, error) {
	sourceID := c.SourceID(key, revision)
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
	if err := c.encode(sourceID, key, false); err != nil {
		return "", err
	}
	// An original that turned out to play as it is gets no copy.
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("%w: %v", ErrEncodedUnavailable, err)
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
	delete(c.progress, sourceID)
	c.state.mu.Unlock()
}

// encode produces one artifact. The caller owns the pending marker for
// sourceID; encode always clears it, even on failure. A background encode is
// one nobody waits for, so it runs on fewer threads.
func (c *PlaybackCache) encode(sourceID, key string, background bool) (err error) {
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
	// Finished copies stay as long as their source is current (the backfill
	// removes orphans); only work directories a crashed process left behind
	// are swept here.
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
	binary, err := c.ffmpeg()
	if err != nil {
		return c.fail(sourceID, err)
	}
	info, probeErr := c.probe(context.Background(), source)
	if probeErr == nil && info.Direct && directPlayableName(key) && c.OnDirectSource != nil {
		recorded, err := c.OnDirectSource(key)
		if err != nil {
			return c.fail(sourceID, err)
		}
		if recorded {
			return nil
		}
	}

	output := filepath.Join(workDir, "output"+PlaybackExtension)
	plan := planPlayback(info, probeErr == nil)
	if AudioContentType(key) != "" {
		plan = playbackPlan{audioOnly: true}
	}
	tail, runErr := c.transcode(sourceID, binary, source, output, plan, background, info.Duration)
	if runErr != nil && plan.remuxes() {
		// A stream that would not move into MP4 as it is (odd timestamps, a
		// broken bitstream) usually still decodes, so encode everything. The
		// failed remux is a handled path: one Warn line, never an error.
		logging.Emit(c.Logf, logging.LevelWarn, "ffmpeg 轉封裝失敗，改為完整轉檔（%s）%s", sourceID, logging.TailNote(tail))
		_ = os.Remove(output)
		tail, runErr = c.transcode(sourceID, binary, source, output, playbackPlan{}, background, info.Duration)
	}
	if runErr != nil {
		logging.Emit(c.Logf, logging.LevelError, "ffmpeg 轉檔失敗（%s）%s", sourceID, logging.TailNote(tail))
		return c.fail(sourceID, runErr)
	}
	if err := os.Rename(output, c.path(sourceID)); err != nil {
		return c.fail(sourceID, err)
	}
	c.state.mu.Lock()
	delete(c.state.failures, sourceID)
	c.state.mu.Unlock()
	// Mirror the finished copy to the object store (a no-op on local
	// backends) so the first viewer can already stream it directly; the
	// upload runs in the background and never delays the encode's caller.
	c.publish(sourceID, PlaybackTypeForSource(key))
	return nil
}

// transcode runs one ffmpeg pass and checks that it wrote an MP4. It returns
// ffmpeg's stderr tail alongside the error so the caller logs it at the
// severity the situation deserves; the error itself keeps its fixed wording
// and never carries tool output.
func (c *PlaybackCache) transcode(sourceID, binary, source, output string, plan playbackPlan, background bool, duration float64) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), PlaybackTimeout(duration))
	defer cancel()
	command := exec.CommandContext(ctx, binary, playbackArgs(source, output, plan, background)...)
	stderr := logging.NewTailBuffer(logging.MaxCaptureBytes)
	command.Stderr = stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		return "", err
	}
	// 註冊進行中的程序，Close 才能真正中止轉檔（map 未接線時 Kill 迴圈是
	// 死碼，關閉只能乾等 ffmpeg 自己逾時）。註冊與 closed 檢查必須同屬
	// 一個臨界區：否則程序可能在 Close 的 Kill 掃描之後才啟動，永遠漏殺。
	if err := command.Start(); err != nil {
		return "", err
	}
	c.state.mu.Lock()
	if c.state.closed {
		c.state.mu.Unlock()
		_ = command.Process.Kill()
		_, _ = io.Copy(io.Discard, stdout)
		_ = command.Wait()
		return "", fmt.Errorf("%w: cache closed", ErrEncodedUnavailable)
	}
	c.state.processes[sourceID] = command.Process
	c.progress[sourceID] = 0
	c.state.mu.Unlock()
	c.followProgress(sourceID, stdout, duration)
	runErr := command.Wait()
	c.state.mu.Lock()
	delete(c.state.processes, sourceID)
	c.state.mu.Unlock()
	if runErr != nil {
		return stderr.Tail(logging.MaxTailRunes), runErr
	}
	if err := ValidateMP4(output); err != nil {
		return stderr.Tail(logging.MaxTailRunes), err
	}
	return "", nil
}

// followProgress reads ffmpeg's -progress stream until the process closes it.
func (c *PlaybackCache) followProgress(sourceID string, reader io.Reader, duration float64) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		percent, ok := encodeProgress(scanner.Text(), duration)
		if !ok {
			continue
		}
		c.state.mu.Lock()
		if c.state.pending[sourceID] {
			c.progress[sourceID] = percent
		}
		c.state.mu.Unlock()
	}
	// A line too long for the scanner stops it early; keep draining so ffmpeg
	// never blocks on a full pipe.
	_, _ = io.Copy(io.Discard, reader)
}

// encodeProgress turns one ffmpeg -progress line into a 0–99 percentage of
// duration (seconds). ffmpeg reports out_time_ms in microseconds as well.
func encodeProgress(line string, duration float64) (int, bool) {
	key, value, found := strings.Cut(strings.TrimSpace(line), "=")
	if !found || duration <= 0 || (key != "out_time_us" && key != "out_time_ms") {
		return 0, false
	}
	micros, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || micros < 0 {
		return 0, false
	}
	percent := int(micros / 1e6 / duration * 100)
	if percent > 99 {
		percent = 99
	}
	return percent, true
}

// SourceInfo is what the encoder needs to know about an original.
type SourceInfo struct {
	VideoCodec string
	PixFmt     string
	// AudioCodec is empty when the file has no audio.
	AudioCodec string
	Width      int
	Height     int
	// Duration is in seconds; 0 when unknown.
	Duration float64
	// Direct reports the WebPlayable stream rules: an MP4 container holding
	// 8-bit 4:2:0 H.264 with AAC/MP3 audio or none.
	Direct bool
}

// ProbeSource reads an original's streams with ffprobe. Only local files may
// be opened.
func ProbeSource(ctx context.Context, path string) (SourceInfo, error) {
	output, err := probePlaybackSource(ctx, path)
	if err != nil {
		return SourceInfo{}, err
	}
	return sourceInfoReport(output)
}

func probePlaybackSource(ctx context.Context, path string) ([]byte, error) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, playbackProbeTimeout)
	defer cancel()
	return exec.CommandContext(ctx, ffprobe,
		"-v", "error", "-protocol_whitelist", "file",
		"-show_entries", "format=format_name,duration:format_tags=major_brand:"+
			"stream=codec_type,codec_name,pix_fmt,width,height:stream_disposition=attached_pic",
		"-of", "json", path).Output()
}

// sourceInfoReport reads an ffprobe report. The first video stream that is not
// cover art and the first audio stream are the ones the encoder maps.
func sourceInfoReport(output []byte) (SourceInfo, error) {
	var report probeReport
	if err := json.Unmarshal(output, &report); err != nil {
		return SourceInfo{}, err
	}
	info := SourceInfo{Direct: webPlayableReport(output)}
	videoFound, audioFound := false, false
	for _, stream := range report.Streams {
		switch stream.CodecType {
		case "video":
			if videoFound || stream.Disposition.AttachedPic != 0 {
				continue
			}
			videoFound = true
			info.VideoCodec = stream.CodecName
			info.PixFmt = stream.PixFmt
			info.Width = stream.Width
			info.Height = stream.Height
		case "audio":
			if audioFound {
				continue
			}
			audioFound = true
			info.AudioCodec = stream.CodecName
		}
	}
	if duration, err := strconv.ParseFloat(strings.TrimSpace(report.Format.Duration), 64); err == nil && duration > 0 {
		info.Duration = duration
	}
	if !videoFound {
		return info, errors.New("source has no video stream")
	}
	return info, nil
}

// playbackPlan is how one encode treats each stream: copied as it is, or
// encoded to H.264/AAC.
type playbackPlan struct {
	audioOnly bool
	copyVideo bool
	copyAudio bool
}

// planPlayback keeps every stream the MP4 copy can carry unchanged. A source
// the probe could not read is fully encoded.
func planPlayback(info SourceInfo, known bool) playbackPlan {
	if !known {
		return playbackPlan{}
	}
	return playbackPlan{
		copyVideo: info.VideoCodec == "h264" && (info.PixFmt == "yuv420p" || info.PixFmt == "yuvj420p"),
		copyAudio: info.AudioCodec == "aac",
	}
}

func (p playbackPlan) remuxes() bool { return p.copyVideo || p.copyAudio }

// playbackScale caps the shorter side at PlaybackMaxResolution without
// upscaling, keeps the aspect ratio and keeps both sides even for H.264.
var playbackScale = fmt.Sprintf(
	"scale='if(gt(iw,ih),-2,trunc(min(%[1]d,iw)/2)*2)':'if(gt(iw,ih),trunc(min(%[1]d,ih)/2)*2,-2)'",
	PlaybackMaxResolution)

// playbackArgs builds one ffmpeg invocation. The output path is always the last
// argument.
func playbackArgs(source, output string, plan playbackPlan, background bool) []string {
	args := []string{
		"-hide_banner", "-nostdin", "-y", "-loglevel", "error",
		"-protocol_whitelist", "file,pipe",
	}
	if plan.copyVideo {
		// Containers such as AVI may carry packets without timestamps, which
		// MP4 cannot store.
		args = append(args, "-fflags", "+genpts")
	}
	args = append(args, "-i", source)
	if plan.audioOnly {
		args = append(args, "-map", "0:a:0", "-vn")
	} else {
		args = append(args, "-map", "0:V:0", "-map", "0:a:0?")
	}
	args = append(args, "-sn", "-dn", "-map_metadata", "-1", "-map_chapters", "-1")
	if plan.copyVideo {
		args = append(args, "-c:v", "copy", "-tag:v", "avc1")
	} else if !plan.audioOnly {
		args = append(args,
			"-vf", playbackScale,
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "23",
			"-profile:v", "high", "-pix_fmt", "yuv420p",
		)
	}
	if plan.copyAudio {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "aac", "-b:a", "160k", "-ac", "2")
	}
	if background {
		args = append(args, "-threads", strconv.Itoa(PlaybackBackgroundThreads))
	}
	return append(args,
		"-max_muxing_queue_size", "1024",
		"-movflags", "+faststart",
		"-progress", "pipe:1", "-nostats",
		"-f", "mp4", output,
	)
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
	deadline := time.Now().Add(PlaybackWaitLimit)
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

// RemoveOrphans deletes copies whose source is no longer current: the video
// was deleted, its file was replaced, or it now plays as it is. current holds
// the source ids that must stay. A copy still being encoded, one whose
// object-store mirror is still uploading, or one younger than minAge, is
// kept, because the caller's list may predate it. A removed copy's mirror
// object is deleted with it; mirror keys whose deletion failed are
// returned so the caller can record them in the pending-deletion outbox
// instead of orphaning them in the bucket.
func (c *PlaybackCache) RemoveOrphans(current map[string]bool, minAge time.Duration) (int, []string) {
	matches, err := filepath.Glob(filepath.Join(c.root, "*"+PlaybackExtension))
	if err != nil {
		return 0, nil
	}
	// File times come from the real clock, so the cutoff must as well.
	cutoff := time.Now().Add(-minAge)
	removed := 0
	var failedMirrors []string
	for _, path := range matches {
		sourceID := strings.TrimSuffix(filepath.Base(path), PlaybackExtension)
		if current[sourceID] {
			continue
		}
		c.state.mu.Lock()
		pending := c.state.pending[sourceID]
		publishing := c.publishing[sourceID]
		c.state.mu.Unlock()
		if pending || publishing {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.ModTime().After(cutoff) {
			continue
		}
		if os.Remove(path) == nil {
			removed++
			// The object-store mirror belongs to the same orphan: delete
			// it alongside the local file so superseded copies do not
			// accumulate in the bucket.
			if _, ok := c.publishTarget(); ok {
				if err := c.originals.Delete(CopyObjectKey(sourceID)); err != nil {
					failedMirrors = append(failedMirrors, CopyObjectKey(sourceID))
				}
				c.state.mu.Lock()
				delete(c.published, sourceID)
				c.state.mu.Unlock()
			}
		}
	}
	return removed, failedMirrors
}

// RemoveOrphanMirrors deletes mirrored copies in the object store whose
// source is no longer current, including mirrors whose local copy is
// already gone — the case RemoveOrphans cannot see, because it walks the
// local directory. current is the caller's database-derived set of source
// ids that must stay; a mirror is deleted only when its source id is
// absent from that set, it is not being encoded or uploaded, and the
// object is at least minAge old, so a mirror published after the caller
// read the database is never mistaken for an orphan. Only keys shaped
// exactly like a copy mirror (playback/<source id>.mp4) are considered;
// anything else under the prefix is left alone. Mirror keys whose
// deletion failed are returned for the pending-deletion outbox. A backend
// that cannot list, or that never mirrors, reports nothing.
func (c *PlaybackCache) RemoveOrphanMirrors(ctx context.Context, current map[string]bool, minAge time.Duration) (int, []string) {
	if _, ok := c.publishTarget(); !ok {
		return 0, nil
	}
	lister, ok := c.originals.(Lister)
	if !ok {
		return 0, nil
	}
	objects, err := lister.List(ctx, PlaybackObjectPrefix)
	if err != nil {
		logging.Emit(c.Logf, logging.LevelWarn, "列出播放副本鏡像失敗，略過本次孤兒掃除：%v", err)
		return 0, nil
	}
	cutoff := time.Now().Add(-minAge)
	removed := 0
	var failed []string
	for _, object := range objects {
		sourceID, shaped := mirrorSourceID(object.Key)
		if !shaped || current[sourceID] {
			continue
		}
		c.state.mu.Lock()
		pending := c.state.pending[sourceID]
		publishing := c.publishing[sourceID]
		c.state.mu.Unlock()
		if pending || publishing {
			continue
		}
		// An object without a usable timestamp is treated as young:
		// deleting on missing evidence is how a live mirror disappears.
		if object.Modified.IsZero() || object.Modified.After(cutoff) {
			continue
		}
		if err := c.originals.Delete(object.Key); err != nil {
			failed = append(failed, object.Key)
			continue
		}
		removed++
		c.state.mu.Lock()
		delete(c.published, sourceID)
		c.state.mu.Unlock()
	}
	return removed, failed
}

// mirrorSourceID extracts the source id from a mirror object key, reporting
// false for anything that is not exactly playback/<source id>.mp4.
func mirrorSourceID(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, PlaybackObjectPrefix)
	if !ok || !strings.HasSuffix(rest, PlaybackExtension) {
		return "", false
	}
	sourceID := strings.TrimSuffix(rest, PlaybackExtension)
	if sourceID == "" || strings.Contains(sourceID, "/") {
		return "", false
	}
	return sourceID, true
}

// RemoveLegacy deletes the WebM copies releases before 1.91.0 produced; no URL
// points at them any more. It returns how many were removed.
func (c *PlaybackCache) RemoveLegacy() int {
	matches, err := filepath.Glob(filepath.Join(c.root, "*"+legacyPlaybackExtension))
	if err != nil {
		return 0
	}
	removed := 0
	for _, path := range matches {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			continue
		}
		if os.Remove(path) == nil {
			removed++
		}
	}
	return removed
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

// ValidateMP4 checks that a file starts with the ISO BMFF "ftyp" box every MP4
// player looks for first.
func ValidateMP4(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	header := make([]byte, 8)
	if _, err := io.ReadFull(file, header); err != nil {
		return errors.New("encoded file is not an MP4 file")
	}
	if string(header[4:8]) != "ftyp" {
		return errors.New("encoded file is not an MP4 file")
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
