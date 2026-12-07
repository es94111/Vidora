package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/store"
)

// ErrVideoMissing reports a switch whose video row disappeared mid-flight.
var ErrVideoMissing = errors.New("無法建立影片資料。")

// Switcher saves a new media file and moves the video record onto it.
type Switcher struct {
	Storage Storage
	Store   *store.Store
	// Probe decides whether the new file plays without a playback copy; nil
	// means WebPlayable. Tests replace it to avoid depending on ffprobe.
	Probe func(ctx context.Context, path, filename string) bool
	// Audio describes an already validated audio upload.
	Audio *AudioInfo
	// FFmpeg locates the ffmpeg binary for the faststart remux; nil means
	// exec.LookPath. Tests replace it to avoid depending on ffmpeg.
	FFmpeg func() (string, error)
	// OnSwitched receives the updated video row once the record points at the
	// new file, so its playback copy can start right away. nil skips it.
	OnSwitched func(video map[string]any)
	// Logf receives operator-facing diagnostics with their level for the
	// process log. Nil logs nothing.
	Logf logging.Sink
}

func (s *Switcher) webPlayable(ctx context.Context, path, filename string) bool {
	if s.Probe != nil {
		return s.Probe(ctx, path, filename)
	}
	return WebPlayable(ctx, path, filename)
}

// NewKey builds a storage key that cannot collide with an earlier upload:
// the video id scopes it and a random prefix makes overwrites impossible.
func NewKey(videoID, filename string) (string, error) {
	suffix, err := randomHex(8)
	if err != nil {
		return "", err
	}
	extension := strings.ToLower(filepath.Ext(filename))
	return videoID + "/" + suffix + extension, nil
}

// Switch stores sourcePath and repoints videoID at it.
//
// Storage backends consume the source file when saving, so the size is read
// and the direct-play probe runs first. The old object is only removed once
// the record points at the new one, and the new object is removed again if the
// record could not be switched.
func (s *Switcher) Switch(ctx context.Context, videoID, sourcePath, filename, mediaType string, values map[string]any, owner *string) (map[string]any, error) {
	if s == nil || s.Storage == nil || s.Store == nil {
		return nil, errors.New("media switcher is not configured")
	}
	info, err := os.Stat(sourcePath)
	if err != nil {
		return nil, err
	}
	size := info.Size()
	var playable bool
	if s.Audio != nil {
		playable = s.Audio.Direct
	} else {
		playable = s.webPlayable(ctx, sourcePath, filename)
	}
	originalPath := sourcePath
	if playable && s.Audio == nil {
		// A directly playable MP4 is served as it is, so its own layout
		// decides how fast playback starts: a moov box at the tail forces
		// the browser to fetch the end of the file first. Rearrange it
		// losslessly before it is stored; any failure keeps the original.
		sourcePath, size = s.ensureFaststart(ctx, sourcePath, size)
	}
	// When the remux replaced the upload temporary, the caller still only
	// knows (and cleans up) the original pathname, which ensureFaststart
	// already removed. A failed save would then leak the full-sized
	// replacement into the data directory until orphan reclamation, so
	// Switch removes it itself on any failure before the save lands.
	remuxed := sourcePath != originalPath
	key, err := NewKey(videoID, filename)
	if err != nil {
		if remuxed {
			os.Remove(sourcePath)
		}
		return nil, err
	}
	savedKey, err := s.Storage.Save(key, sourcePath, mediaType)
	if err != nil {
		if remuxed {
			os.Remove(sourcePath)
		}
		return nil, err
	}
	_, previousKey, err := s.Store.ReplaceMedia(ctx, videoID, filename, savedKey, mediaType)
	if err != nil {
		// A first upload legitimately has no previous key, so only a missing
		// row counts as a vanished video.
		if errors.Is(err, store.ErrNotFound) {
			err = ErrVideoMissing
		}
		s.discard(savedKey)
		return nil, err
	}
	if previousKey != nil && *previousKey != "" && *previousKey != savedKey {
		s.discard(*previousKey)
	}
	if err := s.Store.SetMediaWebPlayable(ctx, videoID, savedKey, playable); err != nil {
		return nil, fmt.Errorf("switch media: %w", err)
	}
	merged := make(map[string]any, len(values)+1)
	for field, value := range values {
		merged[field] = value
	}
	merged["media_size_bytes"] = size
	updated, err := s.Store.UpdateVideo(ctx, videoID, merged, owner)
	if err != nil {
		return nil, fmt.Errorf("switch media: %w", err)
	}
	if s.OnSwitched != nil {
		s.OnSwitched(updated)
	}
	return updated, nil
}

// ensureFaststart returns the path to store for a directly playable MP4:
// the original when it already leads with its moov box, otherwise a
// losslessly remuxed sibling (the original is removed once the remux
// exists, since the storage backend consumes the file it is given). A
// file that cannot be checked, a missing ffmpeg and a failed remux all
// keep the original and only log — faststart is an optimization, never a
// reason to refuse an upload.
func (s *Switcher) ensureFaststart(ctx context.Context, sourcePath string, size int64) (string, int64) {
	faststart, err := IsFaststart(sourcePath)
	if err != nil {
		logging.Emit(s.Logf, logging.LevelWarn, "無法檢查 %s 的 moov 位置，保留原片：%v", sourcePath, err)
		return sourcePath, size
	}
	if faststart {
		return sourcePath, size
	}
	ffmpeg := s.FFmpeg
	if ffmpeg == nil {
		ffmpeg = func() (string, error) { return exec.LookPath("ffmpeg") }
	}
	binary, err := ffmpeg()
	if err != nil {
		logging.Emit(s.Logf, logging.LevelWarn, "找不到 ffmpeg，%s 未做 faststart 重排，保留原片。", sourcePath)
		return sourcePath, size
	}
	rearranged, err := RearrangeFaststart(ctx, binary, sourcePath)
	if err != nil {
		logging.Emit(s.Logf, logging.LevelWarn, "%s 的 faststart 重排失敗，保留原片：%v", sourcePath, err)
		return sourcePath, size
	}
	info, err := os.Stat(rearranged)
	if err != nil {
		os.Remove(rearranged)
		logging.Emit(s.Logf, logging.LevelWarn, "無法讀取 faststart 重排後的 %s，保留原片：%v", rearranged, err)
		return sourcePath, size
	}
	if err := os.Remove(sourcePath); err != nil {
		os.Remove(rearranged)
		logging.Emit(s.Logf, logging.LevelWarn, "無法移除重排前的原片 %s，保留原片：%v", sourcePath, err)
		return sourcePath, size
	}
	logging.Emit(s.Logf, logging.LevelInfo, "已將 %s 重排為 faststart（moov 前置）。", sourcePath)
	return rearranged, info.Size()
}

func (s *Switcher) discard(key string) {
	if err := s.Storage.Delete(key); err != nil {
		logging.Emit(s.Logf, logging.LevelWarn, "Unable to remove media object %s: %v", key, err)
	}
}
