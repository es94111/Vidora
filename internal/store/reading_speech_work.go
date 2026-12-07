package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	ReadingSpeechPartLease = 3 * time.Minute
	ReadingSpeechSlots     = 4
	ReadingSpeechMediaDir  = "reading-speech/"
)

type ReadingSpeechPart struct {
	Number                         int
	State, ObjectKey, MIME, SHA256 string
	Size                           int64
	Problem, AttemptID, EventID    string
	NeedsNewAttempt                bool
	UpstreamStatus                 int
}

func (s *Store) ReadingSpeechPart(ctx context.Context, id string, part int) (ReadingSpeechPart, error) {
	result := ReadingSpeechPart{Number: part}
	err := s.db.QueryRowContext(ctx, `SELECT p.state, p.object_key, p.object_size, p.mime_type, p.sha256,
		p.error_code, p.attempt_id, p.event_id, p.upstream_status, p.needs_new_attempt
		FROM reading_speech_parts p JOIN reading_speech_generations g ON g.id=p.generation_id
		WHERE p.generation_id=? AND p.part=? AND g.state IN ('candidate','active')`, id, part).
		Scan(&result.State, &result.ObjectKey, &result.Size, &result.MIME, &result.SHA256,
			&result.Problem, &result.AttemptID, &result.EventID, &result.UpstreamStatus, &result.NeedsNewAttempt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return result, err
}

type ReadingSpeechWork struct {
	GenerationID, RequestID, Lease, AttemptID, StagingKey string
	Part                                                  int
	Dispatched                                            bool
}

type ReadingSpeechQueueItem struct {
	Owner, VideoID, GenerationID string
	Part                         int
}

func (s *Store) NextReadingSpeechPart(ctx context.Context) (ReadingSpeechQueueItem, error) {
	var next ReadingSpeechQueueItem
	err := s.db.QueryRowContext(ctx, `SELECT g.owner, g.video_id, g.id, p.part
		FROM reading_speech_parts p JOIN reading_speech_generations g ON g.id=p.generation_id
		WHERE g.state IN ('candidate','active') AND p.requested=1
		AND (p.state='waiting' OR (p.state='working' AND p.lease_until<=?))
		AND NOT EXISTS (SELECT 1 FROM reading_speech_parts earlier WHERE earlier.generation_id=g.id
			AND earlier.part<p.part AND earlier.requested=1 AND earlier.state<>'ready')
		ORDER BY g.created_at, g.id, p.part LIMIT 1`, s.now().UnixMilli()).
		Scan(&next.Owner, &next.VideoID, &next.GenerationID, &next.Part)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return next, err
}

func (s *Store) ClaimReadingSpeechPart(ctx context.Context, generationID string, part int) (work *ReadingSpeechWork, err error) {
	now := s.now()
	token := NewUUID()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		p := &ReadingSpeechWork{GenerationID: generationID, Part: part, Lease: token}
		claimed, err := tx.ExecContext(ctx, `UPDATE reading_speech_parts SET state='working', lease_token=?, lease_until=?
			WHERE generation_id=? AND part=? AND requested=1
			AND (state='waiting' OR (state='working' AND lease_until<=?))
			AND EXISTS (SELECT 1 FROM reading_speech_generations g WHERE g.id=generation_id AND g.state IN ('candidate','active'))`,
			token, now.Add(ReadingSpeechPartLease).UnixMilli(), generationID, part, now.UnixMilli())
		if err != nil {
			return err
		}
		count, err := claimed.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT request_id, attempt_id FROM reading_speech_parts WHERE generation_id=? AND part=?",
			generationID, part).Scan(&p.RequestID, &p.AttemptID); err != nil {
			return err
		}
		work = p
		if p.AttemptID != "" {
			return tx.QueryRowContext(ctx, `SELECT object_key, dispatched FROM reading_speech_attempts WHERE id=?`, p.AttemptID).
				Scan(&p.StagingKey, &p.Dispatched)
		}
		p.AttemptID = NewUUID()
		p.StagingKey = fmt.Sprintf("%s%s/%d/%s.mp3", ReadingSpeechMediaDir, generationID, part, p.AttemptID)
		if _, err := tx.ExecContext(ctx, `INSERT INTO reading_speech_attempts(id, generation_id, part, object_key, started_at, request_id, owner, video_id, provider, model)
			SELECT ?,id,?,?,?,?,owner,video_id,provider,model FROM reading_speech_generations WHERE id=?`,
			p.AttemptID, part, p.StagingKey, now.UnixMilli(), p.RequestID, generationID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE reading_speech_parts SET attempt_id=? WHERE generation_id=? AND part=?`,
			p.AttemptID, generationID, part)
		return err
	})
	return work, err
}

// RetryLegacyReadingSpeechPart handles a fresh request for a definitely
// rejected part, or one that only needs to re-commit durable bytes.
func (s *Store) RetryLegacyReadingSpeechPart(ctx context.Context, id string, part ReadingSpeechPart, requestID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE reading_speech_parts SET state='waiting', requested=1,
		attempt_id=CASE WHEN needs_new_attempt=1 THEN '' ELSE attempt_id END, request_id=?,
		error_code='', event_id='', upstream_status=0, needs_new_attempt=0, lease_token='', lease_until=0
		WHERE generation_id=? AND part=? AND state='failed' AND attempt_id=? AND error_code=?
		AND EXISTS (SELECT 1 FROM reading_speech_generations g WHERE g.id=generation_id AND g.state IN ('candidate','active'))`,
		requestID, id, part.Number, part.AttemptID, part.Problem)
	return err
}

func (s *Store) MarkReadingSpeechDispatched(ctx context.Context, work *ReadingSpeechWork) error {
	result, err := s.db.ExecContext(ctx, `UPDATE reading_speech_attempts SET dispatched=1, started_at=?
		WHERE id=? AND dispatched=0 AND EXISTS (
			SELECT 1 FROM reading_speech_parts p JOIN reading_speech_generations g ON g.id=p.generation_id
			WHERE p.generation_id=? AND p.part=? AND p.lease_token=? AND p.lease_until>?
			AND g.state IN ('candidate','active'))`,
		s.now().UnixMilli(), work.AttemptID, work.GenerationID, work.Part, work.Lease, s.now().UnixMilli())
	return readingSpeechAffected(result, err)
}

func readingSpeechAffected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrReadingSpeechChanged
	}
	return err
}

func (s *Store) YieldReadingSpeechPart(ctx context.Context, work *ReadingSpeechWork) error {
	_, err := s.db.ExecContext(ctx, `UPDATE reading_speech_parts SET state='waiting', lease_token='', lease_until=0
		WHERE generation_id=? AND part=? AND lease_token=?`, work.GenerationID, work.Part, work.Lease)
	return err
}

func (s *Store) FinishReadingSpeechPart(ctx context.Context, generation *ReadingSpeechGeneration, work *ReadingSpeechWork,
	size int64, checksum string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := lockReadingSpeechDocument(ctx, tx, generation.ReadingSpeechDocument); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE reading_speech_parts SET
			state='ready', object_key=?, object_size=?, sha256=?, mime_type='audio/mpeg', lease_token='', lease_until=0
			WHERE generation_id=? AND part=? AND lease_token=? AND lease_until>?
			AND EXISTS (SELECT 1 FROM reading_speech_generations g WHERE g.id=generation_id AND g.state IN ('candidate','active'))`,
			work.StagingKey, size, checksum, generation.ID, work.Part, work.Lease, s.now().UnixMilli())
		if err := readingSpeechAffected(result, err); err != nil {
			return err
		}
		var complete bool
		err = tx.QueryRowContext(ctx, `SELECT g.state='candidate' AND NOT EXISTS(
			SELECT 1 FROM reading_speech_parts p WHERE p.generation_id=g.id AND p.state<>'ready')
			FROM reading_speech_generations g WHERE g.id=?`, generation.ID).Scan(&complete)
		if err != nil || !complete {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE reading_speech_generations SET state='retired', retired_at=?
			WHERE owner=? AND video_id=? AND kind=? AND state='active'`,
			s.now().UnixMilli(), generation.Owner, generation.VideoID, generation.Kind); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE reading_speech_generations SET state='active', completed_at=? WHERE id=?`,
			s.timestamp(), generation.ID)
		return err
	})
}

type ReadingSpeechProblem struct {
	Code, EventID   string
	UpstreamStatus  int
	NeedsNewAttempt bool
}

func (s *Store) FailReadingSpeechPart(ctx context.Context, work *ReadingSpeechWork, problem ReadingSpeechProblem) error {
	result, err := s.db.ExecContext(ctx, `UPDATE reading_speech_parts SET state='failed', error_code=?, event_id=?, upstream_status=?, needs_new_attempt=?,
		lease_token='', lease_until=0 WHERE generation_id=? AND part=? AND lease_token=? AND lease_until>?`,
		problem.Code, problem.EventID, problem.UpstreamStatus, boolInt(problem.NeedsNewAttempt), work.GenerationID, work.Part, work.Lease, s.now().UnixMilli())
	return readingSpeechAffected(result, err)
}

func (s *Store) StaleReadingSpeech(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE reading_speech_generations SET state='stale', retired_at=? WHERE id=? AND state='candidate'`, s.now().UnixMilli(), id)
	return err
}

func (s *Store) DamageReadingSpeechPart(ctx context.Context, id string, part ReadingSpeechPart) error {
	_, err := s.db.ExecContext(ctx, `UPDATE reading_speech_parts SET state='failed', error_code='saved_audio_damaged', event_id='', upstream_status=0, needs_new_attempt=1
		WHERE generation_id=? AND part=? AND state='ready' AND object_key=?`, id, part.Number, part.ObjectKey)
	return err
}

// The slot is shared by legacy, preview and worker synthesis. No database
// transaction or slot is held while checking or streaming an existing object.
func (s *Store) AcquireReadingSpeechSlot(ctx context.Context) (string, error) {
	token := NewUUID()
	now := s.now()
	for range ReadingSpeechSlots {
		result, err := s.db.ExecContext(ctx, `UPDATE reading_speech_slots SET token=?, lease_until=?
			WHERE slot=(SELECT slot FROM reading_speech_slots WHERE lease_until<=? ORDER BY slot LIMIT 1)
			AND lease_until<=?`, token, now.Add(ReadingSpeechPartLease).UnixMilli(), now.UnixMilli(), now.UnixMilli())
		if err != nil {
			return "", err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 1 {
			return token, err
		}
	}
	return "", nil
}

func (s *Store) ReleaseReadingSpeechSlot(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE reading_speech_slots SET token='', lease_until=0 WHERE token=?`, token)
	return err
}

// The intent index outlives both retirement and FK cascades. Delay cleanup
// past the worker lease and its bounded storage I/O, so a late PUT can settle.
type ReadingSpeechOrphan struct {
	Key         string
	KeepReceipt bool
}

func (s *Store) ReadingSpeechOrphans(ctx context.Context) ([]ReadingSpeechOrphan, error) {
	var keys []ReadingSpeechOrphan
	err := s.query(ctx, `SELECT a.object_key, (a.dispatched=1 AND a.metered=0) FROM reading_speech_attempts a WHERE a.started_at <= ?
		AND NOT EXISTS (SELECT 1 FROM reading_speech_parts p
			JOIN reading_speech_generations g ON g.id=p.generation_id
			WHERE p.generation_id=a.generation_id AND p.part=a.part AND g.state<>'retired'
			AND (p.attempt_id=a.id OR p.object_key=a.object_key))
		ORDER BY (a.dispatched=1 AND a.metered=0), a.meter_after, a.started_at, a.id LIMIT 100`, []any{s.now().Add(-2 * ReadingSpeechPartLease).UnixMilli()}, func(rows *sql.Rows) error {
		var key ReadingSpeechOrphan
		if err := rows.Scan(&key.Key, &key.KeepReceipt); err != nil {
			return err
		}
		keys = append(keys, key)
		return nil
	})
	return keys, err
}

func (s *Store) ForgetReadingSpeechObject(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM reading_speech_attempts WHERE object_key=?", key)
	return err
}

// Age out retired metadata after the physical objects have been cleaned.
// A stale draft is kept long enough for its user to see why it stopped.
func (s *Store) PruneReadingSpeech(ctx context.Context) error {
	before := s.now().Add(-24 * time.Hour).UnixMilli()
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM reading_speech_playbacks WHERE touched_at<=?", before); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE reading_speech_generations SET state='retired' WHERE state='stale' AND retired_at<=?", before); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM reading_speech_generations WHERE id IN (
			SELECT g.id FROM reading_speech_generations g WHERE g.state='retired' AND g.retired_at<=?
			AND NOT EXISTS(SELECT 1 FROM reading_speech_attempts a WHERE a.generation_id=g.id)
			ORDER BY g.retired_at, g.id LIMIT 100)`, before)
		return err
	})
}
