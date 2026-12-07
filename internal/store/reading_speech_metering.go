package store

import (
	"context"
	"database/sql"
	"time"
)

type ReadingSpeechUnmeteredAttempt struct {
	Generation ReadingSpeechGeneration
	Work       ReadingSpeechWork
}

// ReadingSpeechUnmeteredAttempts is a bounded replay queue. The receipts are
// private storage objects; their stable IDs make the usage write idempotent.
func (s *Store) ReadingSpeechUnmeteredAttempts(ctx context.Context) ([]ReadingSpeechUnmeteredAttempt, error) {
	var attempts []ReadingSpeechUnmeteredAttempt
	err := s.query(ctx, `SELECT g.id, g.owner, g.video_id, g.provider, g.model,
			a.part, a.id, a.object_key, a.request_id
		FROM reading_speech_attempts a JOIN reading_speech_generations g ON g.id=a.generation_id
		WHERE a.dispatched=1 AND a.metered=0 AND a.started_at>?
		AND NOT EXISTS(SELECT 1 FROM reading_speech_parts p WHERE p.attempt_id=a.id AND p.state='working')
		ORDER BY a.started_at, a.id LIMIT 30`, []any{s.now().Add(-24 * time.Hour).UnixMilli()}, func(rows *sql.Rows) error {
		var attempt ReadingSpeechUnmeteredAttempt
		g, w := &attempt.Generation, &attempt.Work
		if err := rows.Scan(&g.ID, &g.Owner, &g.VideoID, &g.Provider, &g.Model, &w.Part, &w.AttemptID, &w.StagingKey, &w.RequestID); err != nil {
			return err
		}
		w.GenerationID = g.ID
		attempts = append(attempts, attempt)
		return nil
	})
	return attempts, err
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
