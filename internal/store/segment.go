package store

import (
	"context"
	"database/sql"

	"github.com/es94111/vidora/internal/captions"
)

// Transcript reads, mirrored from vidora/store.py.
//
// Segments and translation cues are separate tables with separate ordinals: a
// cue can cover several segments, so folding them into one list would lose the
// mapping the editor needs to highlight the right words.

// ListSegments returns a video's transcript segments in ordinal order. A video
// outside the caller's owner scope reads as empty, not as an error.
func (s *Store) ListSegments(ctx context.Context, videoID string, owner *string) ([]map[string]any, error) {
	segments, _, err := s.captionTracks(ctx, videoID, owner)
	return segments, err
}

// ListTranslationCues returns a video's translated cues in ordinal order.
func (s *Store) ListTranslationCues(ctx context.Context, videoID string, owner *string) ([]map[string]any, error) {
	_, cues, err := s.captionTracks(ctx, videoID, owner)
	return cues, err
}

// captionTracks reads the transcript and its translation. What nobody translated
// in a Chinese recording is its own Chinese subtitle.
func (s *Store) captionTracks(ctx context.Context, videoID string, owner *string) (segments, cues []map[string]any, err error) {
	segments, cues = []map[string]any{}, []map[string]any{}
	owned, err := s.owns(ctx, videoID, owner)
	if err != nil || !owned {
		return segments, cues, err
	}
	err = s.query(ctx, "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text, "+
		"word_timings_json, speaker FROM transcript_segments WHERE video_id = ? ORDER BY ordinal", []any{videoID}, func(rows *sql.Rows) error {
		segment, err := rowMap(rows)
		if err != nil {
			return err
		}
		segment["word_timings"] = jsonLoads(segment["word_timings_json"], []any{})
		delete(segment, "word_timings_json")
		segments = append(segments, segment)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	err = s.query(ctx, "SELECT id, ordinal, start_ms, end_ms, text, source_segment_ids_json, "+
		"source_word_ranges_json FROM translation_cues WHERE video_id = ? ORDER BY ordinal, id", []any{videoID}, func(rows *sql.Rows) error {
		cue, err := rowMap(rows)
		if err != nil {
			return err
		}
		cue["source_segment_ids"] = jsonLoads(cue["source_segment_ids_json"], []any{})
		cue["source_word_ranges"] = jsonLoads(cue["source_word_ranges_json"], []any{})
		delete(cue, "source_segment_ids_json")
		delete(cue, "source_word_ranges_json")
		cues = append(cues, cue)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	segments, cues = captions.OwnWords(segments, cues)
	return segments, cues, nil
}

// SubtitleRevision reports the live subtitle revision a client must echo back
// when saving, so a stale editor is rejected rather than silently overwriting.
func (s *Store) SubtitleRevision(ctx context.Context, videoID string, owner *string) (int64, error) {
	state, err := s.OwnedContext(ctx, videoID, owner)
	if err != nil {
		return 0, err
	}
	if state == nil {
		return 0, ErrNotFound
	}
	return toInt(state["current_subtitle_revision"]), nil
}

// VideoContextRow reads the bookkeeping columns for one video without decoding
// the whole row.
func (s *Store) VideoContextRow(ctx context.Context, videoID string) (map[string]any, error) {
	statement := "SELECT id AS video_id, owner, media_key, current_source_version, " +
		"current_subtitle_revision FROM videos WHERE id = ?"
	var context map[string]any
	err := s.query(ctx, statement, []any{videoID}, func(rows *sql.Rows) error {
		row, err := rowMap(rows)
		if err != nil {
			return err
		}
		context = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return context, nil
}

// OwnedContext reads the video context, returning nil when the video is absent
// or owned by someone else. Both cases are nil on purpose: the caller must not
// be able to probe for the existence of other owners' videos.
func (s *Store) OwnedContext(ctx context.Context, videoID string, owner *string) (map[string]any, error) {
	context, err := s.VideoContextRow(ctx, videoID)
	if err != nil || context == nil {
		return nil, err
	}
	if owner != nil && textOf(context["owner"]) != *owner {
		return nil, nil
	}
	return context, nil
}

// owns reports whether the caller can see the video. An unscoped caller can see
// everything, mirroring store._owns.
func (s *Store) owns(ctx context.Context, videoID string, owner *string) (bool, error) {
	if owner == nil {
		return true, nil
	}
	var found int
	err := s.db.QueryRowContext(ctx,
		"SELECT 1 FROM videos WHERE id = ? AND owner = ?", videoID, *owner).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
