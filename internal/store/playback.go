package store

import (
	"context"
	"path"
	"strings"

	"github.com/es94111/vidora/internal/db"
)

// PlaybackSource is one stored original that a playback copy may derive from.
type PlaybackSource struct {
	VideoID     string
	MediaKey    string
	Revision    int64
	WebPlayable bool
}

// PlaybackSources lists every video that has a stored file, newest first. The
// playback backfill converts in this order and keeps the copies of exactly
// these sources.
func (s *Store) PlaybackSources(ctx context.Context) ([]PlaybackSource, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, media_key, COALESCE(current_source_version, 0), COALESCE(media_web_playable, 0) "+
			"FROM videos WHERE COALESCE(media_key, '') <> '' ORDER BY created_at DESC, "+db.Ordinal(s.db)+" DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sources := []PlaybackSource{}
	for rows.Next() {
		var source PlaybackSource
		var playable int64
		if err := rows.Scan(&source.VideoID, &source.MediaKey, &source.Revision, &playable); err != nil {
			return nil, err
		}
		source.WebPlayable = playsDirectly(playable, source.MediaKey)
		sources = append(sources, source)
	}
	return sources, rows.Err()
}

// playsDirectly reports an original that needs no playback copy. Releases before v1.131.3
// said so of MP3 files too, in which players only jump by estimate.
func playsDirectly(marked int64, mediaKey string) bool {
	return marked != 0 && !strings.EqualFold(path.Ext(mediaKey), ".mp3")
}

// SetMediaWebPlayableByKey marks the video whose current file is mediaKey as
// directly playable. Storage keys carry a random part, so the key alone names
// one file; a key no video points at any more marks nothing. It reports
// whether a row was marked.
func (s *Store) SetMediaWebPlayableByKey(ctx context.Context, mediaKey string) (bool, error) {
	if strings.TrimSpace(mediaKey) == "" {
		return false, nil
	}
	result, err := s.db.ExecContext(ctx,
		"UPDATE videos SET media_web_playable = 1 WHERE media_key = ?", mediaKey)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return changed > 0, nil
}
