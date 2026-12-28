package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// SaveProofreading stores the report of a video's last AI proofreading and how
// many places in it still wait for a person. The report before it is replaced:
// it described cues the new run has read again.
func (s *Store) SaveProofreading(ctx context.Context, videoID string, open int, report any) error {
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		"INSERT INTO proofreading_reports(video_id, open_items, report_json, updated_at) VALUES (?, ?, ?, ?) "+
			"ON CONFLICT(video_id) DO UPDATE SET open_items = excluded.open_items, "+
			"report_json = excluded.report_json, updated_at = excluded.updated_at",
		videoID, open, string(data), s.timestamp())
	return err
}

// Proofreading decodes the stored report into report and returns when it was
// written, or "" when the video has none.
func (s *Store) Proofreading(ctx context.Context, videoID string, report any) (string, error) {
	var data, updatedAt string
	err := s.db.QueryRowContext(ctx,
		"SELECT report_json, updated_at FROM proofreading_reports WHERE video_id = ?", videoID).Scan(&data, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return updatedAt, json.Unmarshal([]byte(data), report)
}

// SetOpenProofreading updates how many places wait for a person.
func (s *Store) SetOpenProofreading(ctx context.Context, videoID string, open int) error {
	_, err := s.db.ExecContext(ctx, "UPDATE proofreading_reports SET open_items = ? WHERE video_id = ? AND open_items <> ?", open, videoID, open)
	return err
}

// OpenProofreading lists the owner's videos that still have places waiting for a
// person, with their number.
func (s *Store) OpenProofreading(ctx context.Context, owner string) (map[string]int64, error) {
	open := map[string]int64{}
	err := s.query(ctx, "SELECT p.video_id, p.open_items FROM proofreading_reports p JOIN videos v ON v.id = p.video_id "+
		"WHERE v.owner = ? AND p.open_items > 0", []any{owner}, func(rows *sql.Rows) error {
		var videoID string
		var items int64
		if err := rows.Scan(&videoID, &items); err != nil {
			return err
		}
		open[videoID] = items
		return nil
	})
	return open, err
}

// ChangeProofreading rewrites the stored report in one step, so two tabs that
// decide different items at once keep both decisions. change receives the
// current report and returns the new one with its open count; a nil report
// leaves everything as it is.
func (s *Store) ChangeProofreading(ctx context.Context, videoID string, change ProofreadingChange) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return changeProofreadingTx(ctx, tx, videoID, change) })
}

// ProofreadingChange returns the report that replaces the stored one, or nil to keep it.
type ProofreadingChange func(data []byte) (report any, open int, err error)

func changeProofreadingTx(ctx context.Context, tx *sql.Tx, videoID string, change ProofreadingChange) error {
	// Writing first takes the row lock before the report is read.
	if _, err := tx.ExecContext(ctx, "UPDATE proofreading_reports SET open_items = open_items WHERE video_id = ?", videoID); err != nil {
		return err
	}
	var data string
	err := tx.QueryRowContext(ctx, "SELECT report_json FROM proofreading_reports WHERE video_id = ?", videoID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	report, open, err := change([]byte(data))
	if err != nil || report == nil {
		return err
	}
	next, err := json.Marshal(report)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE proofreading_reports SET open_items = ?, report_json = ? WHERE video_id = ?",
		open, string(next), videoID)
	return err
}
