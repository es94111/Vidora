package media

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	playable := s.webPlayable(ctx, sourcePath, filename)
	key, err := NewKey(videoID, filename)
	if err != nil {
		return nil, err
	}
	savedKey, err := s.Storage.Save(key, sourcePath, mediaType)
	if err != nil {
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

func (s *Switcher) discard(key string) {
	if err := s.Storage.Delete(key); err != nil {
		logging.Emit(s.Logf, logging.LevelWarn, "Unable to remove media object %s: %v", key, err)
	}
}
