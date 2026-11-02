package store

import (
	"context"
	"sort"
)

// Reading assets: the summaries and transcripts generated from one subtitle
// revision. A product made from an older revision is still readable, but the
// interface marks it stale instead of pretending it describes the live text.

// ReadingStatus reports which reading assets no longer match the live subtitles.
// A video that does not exist answers nil, which the caller renders as defaults.
func (s *Store) ReadingStatus(ctx context.Context, videoID string) (map[string]any, error) {
	state, err := s.VideoContextRow(ctx, videoID)
	if err != nil || state == nil {
		return nil, err
	}
	revision := toInt(state["current_subtitle_revision"])
	rows, err := s.getRows(ctx,
		"SELECT kind, source_revision FROM reading_assets WHERE video_id = ?", videoID)
	if err != nil {
		return nil, err
	}
	stale := make([]string, 0, 4)
	for _, row := range rows {
		if toInt(row["source_revision"]) != revision {
			stale = append(stale, textOf(row["kind"]))
		}
	}
	sort.Strings(stale)
	return map[string]any{
		"revision":     revision,
		"needs_update": len(stale) > 0,
		"stale_kinds":  stale,
	}, nil
}

// GetReadingAssets returns each stored reading body keyed by kind, together with
// whether it still matches the live subtitles. A video the caller does not own
// answers an empty map, never an error.
func (s *Store) GetReadingAssets(ctx context.Context, videoID string, owner *string) (map[string]any, error) {
	empty := map[string]any{}
	owned, err := s.owns(ctx, videoID, owner)
	if err != nil || !owned {
		return empty, err
	}
	state, err := s.VideoContextRow(ctx, videoID)
	if err != nil || state == nil {
		return empty, err
	}
	revision := toInt(state["current_subtitle_revision"])
	rows, err := s.getRows(ctx,
		"SELECT kind, body, updated_at, source_revision, model FROM reading_assets WHERE video_id = ?",
		videoID)
	if err != nil {
		return nil, err
	}
	assets := make(map[string]any, len(rows))
	for _, row := range rows {
		sourceRevision := toInt(row["source_revision"])
		assets[textOf(row["kind"])] = map[string]any{
			"body":            textOf(row["body"]),
			"updated_at":      row["updated_at"],
			"source_revision": sourceRevision,
			"model":           textOf(row["model"]),
			"needs_update":    sourceRevision != revision,
		}
	}
	return assets, nil
}
