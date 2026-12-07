package store

import (
	"context"
	"database/sql"
	"time"
)

type ReadingSpeechUnmeteredAttempt struct {
	Generation   ReadingSpeechGeneration
	Work         ReadingSpeechWork
	MayBeMissing bool
}

// ReadingSpeechUnmeteredAttempts is a bounded replay queue. The receipts are
// private storage objects; their stable IDs make the usage write idempotent.
func (s *Store) ReadingSpeechUnmeteredAttempts(ctx context.Context) ([]ReadingSpeechUnmeteredAttempt, error) {
	var attempts []ReadingSpeechUnmeteredAttempt
	now := s.now()
	err := s.query(ctx, `SELECT a.generation_id, a.owner, a.video_id, a.provider, a.model,
			a.part, a.id, a.object_key, a.request_id, a.started_at<=?
		FROM reading_speech_attempts a
		WHERE a.dispatched=1 AND a.metered=0 AND a.meter_after<=?
		AND NOT EXISTS(SELECT 1 FROM reading_speech_parts p WHERE p.attempt_id=a.id AND p.state='working' AND p.lease_until>?)
		ORDER BY a.meter_after, a.started_at, a.id LIMIT 30`,
		[]any{now.Add(-2 * ReadingSpeechPartLease).UnixMilli(), now.UnixMilli(), now.UnixMilli()}, func(rows *sql.Rows) error {
			var attempt ReadingSpeechUnmeteredAttempt
			g, w := &attempt.Generation, &attempt.Work
			if err := rows.Scan(&g.ID, &g.Owner, &g.VideoID, &g.Provider, &g.Model, &w.Part, &w.AttemptID, &w.StagingKey, &w.RequestID, &attempt.MayBeMissing); err != nil {
				return err
			}
			w.GenerationID = g.ID
			attempts = append(attempts, attempt)
			return nil
		})
	return attempts, err
}

// DeferReadingSpeechMetering rotates failures out of the current batch and
// prevents other live nodes from retrying the same receipt at the same time.
func (s *Store) DeferReadingSpeechMetering(ctx context.Context, attemptID string) (bool, error) {
	now := s.now()
	result, err := s.db.ExecContext(ctx, `UPDATE reading_speech_attempts SET meter_after=?
		WHERE id=? AND metered=0 AND meter_after<=?`, now.Add(time.Minute).UnixMilli(), attemptID, now.UnixMilli())
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *Store) MarkReadingSpeechMetered(ctx context.Context, attemptID, recordID, errorCode string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE reading_speech_attempts SET metered=1 WHERE id=?", attemptID); err != nil {
			return err
		}
		if errorCode == "" {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE reading_speech_parts SET event_id=?
			WHERE attempt_id=? AND state='failed' AND event_id='' AND error_code=?`, recordID, attemptID, errorCode)
		return err
	})
}
