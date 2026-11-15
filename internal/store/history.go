package store

import (
	"context"
	"database/sql"
	"strings"
)

// Shared-link playback positions, ported from vidora/membership.py.
//
// The row is keyed by the viewer's Google address, so one viewer keeps a
// separate resume point per share and per video inside a folder share.

// HistoryProgress is membership.history_progress: the saved position, if any.
func (s *Store) HistoryProgress(ctx context.Context, email, shareID, videoID string) (*int64, error) {
	var position int64
	err := s.db.QueryRowContext(ctx,
		"SELECT position_ms FROM shared_video_history "+
			"WHERE viewer_email = ? AND share_id = ? AND video_id = ?",
		normalizeViewer(email), shareID, videoID).Scan(&position)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &position, nil
}

// ShareHistoryProgress is every saved position of one viewer inside one share
// link, so a folder listing can show which videos are already finished.
func (s *Store) ShareHistoryProgress(ctx context.Context, email, shareID string) (map[string]int64, error) {
	result := map[string]int64{}
	if shareID == "" {
		return result, nil
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT video_id, position_ms FROM shared_video_history "+
			"WHERE viewer_email = ? AND share_id = ?",
		normalizeViewer(email), shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var videoID string
		var position int64
		if err := rows.Scan(&videoID, &position); err != nil {
			return nil, err
		}
		result[videoID] = position
	}
	return result, rows.Err()
}

// SaveHistory is membership.save_history: an upsert that reports whether the
// input was usable at all.
func (s *Store) SaveHistory(ctx context.Context, email, shareID, videoID string, positionMS int64) (bool, error) {
	viewer := normalizeViewer(email)
	if viewer == "" || shareID == "" || videoID == "" || positionMS < 0 {
		return false, nil
	}
	if _, err := s.db.ExecContext(ctx,
		"INSERT INTO shared_video_history(viewer_email, share_id, video_id, position_ms, updated_at) "+
			"VALUES (?, ?, ?, ?, ?) ON CONFLICT(viewer_email, share_id, video_id) DO UPDATE SET "+
			"position_ms = excluded.position_ms, updated_at = excluded.updated_at",
		viewer, shareID, videoID, positionMS, s.timestamp()); err != nil {
		return false, err
	}
	return true, nil
}

// normalizeViewer mirrors membership's str(email or "").strip().lower().
func normalizeViewer(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
