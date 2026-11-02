package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

// ChapterSource is vidora.store._chapter_source: the provenance a saved chapter
// set has to be checked against, plus the timed segments a generator reads.
type ChapterSource struct {
	VideoID        string
	Owner          string
	SourceVersion  string
	SourceRevision int64
	DurationMS     int64
	MediaKey       string
	SourceURL      string
	SourceHash     string
	Segments       []map[string]any
}

// ChapterSource reads the current provenance of a video's chapters, scoped to an
// owner when one is given. It returns nil when the video is absent or foreign,
// which callers render as "gone", never "forbidden".
func (s *Store) ChapterSource(ctx context.Context, videoID string, owner *string) (*ChapterSource, error) {
	video, err := s.getRow(ctx, "SELECT id, owner, media_key, source_url, duration_ms, "+
		"current_source_version, current_subtitle_revision FROM videos WHERE id = ?", videoID)
	if err != nil || video == nil {
		return nil, err
	}
	if owner != nil && textOf(video["owner"]) != *owner {
		return nil, nil
	}
	segments, err := s.getRows(ctx,
		"SELECT id, start_ms, end_ms, source_text, translated_text FROM transcript_segments "+
			"WHERE video_id = ? ORDER BY start_ms, id", videoID)
	if err != nil {
		return nil, err
	}
	return buildChapterSource(videoID, video, segments)
}

// chapterSourceTx is ChapterSource inside an open write transaction. The pool
// holds a single connection, so a chapter validation that runs under a
// transaction has to read through it rather than deadlock on the handle.
func chapterSourceTx(ctx context.Context, tx *sql.Tx, videoID string, owner *string) (*ChapterSource, error) {
	video, err := txRow(ctx, tx, "SELECT id, owner, media_key, source_url, duration_ms, "+
		"current_source_version, current_subtitle_revision FROM videos WHERE id = ?", videoID)
	if err != nil || video == nil {
		return nil, err
	}
	if owner != nil && textOf(video["owner"]) != *owner {
		return nil, nil
	}
	segments, err := txRows(ctx, tx,
		"SELECT id, start_ms, end_ms, source_text, translated_text FROM transcript_segments "+
			"WHERE video_id = ? ORDER BY start_ms, id", videoID)
	if err != nil {
		return nil, err
	}
	return buildChapterSource(videoID, video, segments)
}

func buildChapterSource(videoID string, video map[string]any, segments []map[string]any) (*ChapterSource, error) {
	source := &ChapterSource{
		VideoID:        videoID,
		Owner:          textOf(video["owner"]),
		SourceVersion:  strconv.FormatInt(toInt(video["current_source_version"]), 10),
		SourceRevision: toInt(video["current_subtitle_revision"]),
		DurationMS:     toInt(video["duration_ms"]),
		MediaKey:       textOf(video["media_key"]),
		SourceURL:      textOf(video["source_url"]),
		Segments:       segments,
	}
	digest, err := source.digest()
	if err != nil {
		return nil, err
	}
	source.SourceHash = digest
	return source, nil
}

// digest hashes the snapshot with sorted keys, exactly like the Python version:
// a manually edited set must be comparable with a regenerated one.
func (s *ChapterSource) digest() (string, error) {
	snapshot := map[string]any{
		"source_version":  s.SourceVersion,
		"source_revision": s.SourceRevision,
		"duration_ms":     s.DurationMS,
		"media_key":       optionalText(s.MediaKey),
		"source_url":      optionalText(s.SourceURL),
		"segments":        s.Segments,
	}
	encoded, err := json.Marshal(canonicalValue(snapshot))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// canonicalValue rewrites maps as [key, value, ...] pairs in sorted key order so
// encoding/json cannot depend on Go's map iteration order.
// optionalText maps an empty TEXT column to NULL, like the Python snapshot dict.
func optionalText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func canonicalValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		ordered := make([]any, 0, len(keys)*2)
		for _, key := range keys {
			ordered = append(ordered, key, canonicalValue(typed[key]))
		}
		return ordered
	case []map[string]any:
		result := make([]any, len(typed))
		for index, item := range typed {
			result[index] = canonicalValue(item)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, item := range typed {
			result[index] = canonicalValue(item)
		}
		return result
	default:
		return value
	}
}

// ChapterPayload is vidora.store._chapter_payload: the saved revision rendered
// against the current source, so a stale set is visible rather than hidden.
func ChapterPayload(source *ChapterSource, saved map[string]any) map[string]any {
	if saved == nil {
		return map[string]any{
			"video_id":        source.VideoID,
			"revision":        int64(0),
			"source_revision": source.SourceRevision,
			"source_version":  source.SourceVersion,
			"needs_update":    false,
			"manually_edited": false,
			"model":           "",
			"updated_at":      nil,
			"chapters":        []any{},
		}
	}
	stale := toInt(saved["source_revision"]) != source.SourceRevision ||
		textOf(saved["source_version"]) != source.SourceVersion ||
		textOf(saved["source_hash"]) != source.SourceHash ||
		toInt(saved["duration_ms"]) != source.DurationMS
	return map[string]any{
		"video_id":        source.VideoID,
		"revision":        toInt(saved["revision"]),
		"source_revision": toInt(saved["source_revision"]),
		"source_version":  textOf(saved["source_version"]),
		"needs_update":    stale,
		"manually_edited": toInt(saved["manually_edited"]) != 0,
		"model":           textOf(saved["model"]),
		"updated_at":      saved["updated_at"],
		"chapters":        jsonLoads(textOf(saved["chapters_json"]), []any{}),
	}
}

// LatestChapters reads the newest saved revision, if any.
func (s *Store) LatestChapters(ctx context.Context, videoID string) (map[string]any, error) {
	return s.getRow(ctx,
		"SELECT * FROM video_chapter_revisions WHERE video_id = ? ORDER BY revision DESC LIMIT 1", videoID)
}

// GetChapters is vidora.store.get_chapters.
func (s *Store) GetChapters(ctx context.Context, videoID string, owner *string) (map[string]any, error) {
	source, err := s.ChapterSource(ctx, videoID, owner)
	if err != nil || source == nil {
		return nil, err
	}
	saved, err := s.LatestChapters(ctx, videoID)
	if err != nil {
		return nil, err
	}
	return ChapterPayload(source, saved), nil
}

// getRow runs one statement and returns its first row, or nil.
func (s *Store) getRow(ctx context.Context, statement string, args ...any) (map[string]any, error) {
	entries, err := s.getRows(ctx, statement, args...)
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	return entries[0], nil
}

// getRows collects every row of one statement.
func (s *Store) getRows(ctx context.Context, statement string, args ...any) ([]map[string]any, error) {
	result := make([]map[string]any, 0, 8)
	err := s.query(ctx, statement, args, func(rows *sql.Rows) error {
		entry, err := rowMap(rows)
		if err != nil {
			return err
		}
		result = append(result, entry)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	return result, nil
}
