package store

import (
	"context"
	"database/sql"
	"fmt"
)

// JobStage identifies the two independently scheduled media stages.
type JobStage string

const (
	StageTranscribe JobStage = "transcribe"
	StageAICorrect  JobStage = "ai_correct"

	AutomaticStageResumesKey = "automatic_stage_resumes"
)

func (stage JobStage) waitingStep() string {
	if stage == StageTranscribe {
		return "等待轉錄"
	}
	return "等待 AI 校正"
}

type StageAdmission int

const (
	StageLeaseLost StageAdmission = iota
	StageAdmitted
	StageParked
)

// A stage's first live ticket is the only one eligible to run. A background
// ticket follows its job through lease recovery, while an HTTP request renews
// its own deadline. Terminal jobs remove their tickets via the schema trigger.
const earlierStageTicket = `SELECT 1 FROM job_stage_queue AS earlier
	WHERE earlier.stage = ticket.stage AND earlier.position < ticket.position
	AND (earlier.job_id IS NOT NULL OR earlier.sync_expires_at >= ?)`

const jobStageReady = `NOT EXISTS (
	SELECT 1 FROM job_stage_queue AS ticket WHERE ticket.job_id = processing_jobs.id
	AND EXISTS (` + earlierStageTicket + `))`

// The first stage is already ready for standalone jobs, uploads and jobs
// resuming after a checkpoint. URL imports first require a completed download.
// Keep this selection in one place for job creation and v58 queue adoption.
const seedQueuedStages = `INSERT INTO job_stage_queue(stage, job_id)
	SELECT next_stage, id FROM (
		SELECT id, created_at, rowid, CASE
			WHEN kind = 'ai_correct' THEN 'ai_correct'
			WHEN NOT COALESCE(json_extract(checkpoint_json, '$.transcribe'), 0) THEN 'transcribe'
			WHEN NOT COALESCE(json_extract(checkpoint_json, '$.ai_correction_done'), 0) THEN 'ai_correct'
			ELSE '' END AS next_stage
		FROM processing_jobs
		WHERE status = 'queued' AND NOT EXISTS (
			SELECT 1 FROM job_stage_queue WHERE job_id = processing_jobs.id)
		AND (
			(kind = 'ai_correct' AND NOT COALESCE(json_extract(checkpoint_json, '$.ai_correction_done'), 0))
			OR kind = 'transcribe'
			OR (kind = 'pipeline' AND auto_process = 1 AND (
				TRIM(COALESCE(json_extract(params_json, '$.source_url'), '')) = ''
				OR COALESCE(json_extract(checkpoint_json, '$.download'), 0))))
		%s
	) WHERE next_stage <> '' ORDER BY created_at, rowid`

func stageSeedSQL(filter string) string { return fmt.Sprintf(seedQueuedStages, filter) }

func (s *Store) AdoptQueuedJobStages(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, stageSeedSQL(""))
	return err
}

// RunnableJobIDs lists general queued work and the eligible head of each media
// stage. ClaimJob repeats the same check within its lease transaction.
func (s *Store) RunnableJobIDs(ctx context.Context) ([]string, error) {
	return s.queuedJobIDs(ctx, " AND "+jobStageReady, s.timestamp())
}

// SetJobStage advances a leased job to its next media stage or, for an empty
// stage, releases its ticket. Enrollment and parking happen in one write
// transaction, including the handoff from transcription to correction.
func (s *Store) SetJobStage(ctx context.Context, jobID, leaseOwner string, stage JobStage) (StageAdmission, error) {
	admission := StageLeaseLost
	err := s.tx(ctx, func(tx *sql.Tx) error {
		// Take the write lock before checking time or reading the queue. A
		// different process may have committed while this worker was waiting.
		result, err := tx.ExecContext(ctx, `UPDATE processing_jobs SET lease_owner = lease_owner
			WHERE id = ? AND status = 'running' AND lease_owner = ? AND cancel_requested = 0`, jobID, leaseOwner)
		if err != nil {
			return err
		}
		matched, err := result.RowsAffected()
		if err != nil || matched == 0 {
			return err
		}
		var expiry sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT lease_expires_at FROM processing_jobs WHERE id = ?", jobID).Scan(&expiry); err != nil {
			return err
		}
		now := s.timestamp()
		if !expiry.Valid || expiry.String < now {
			return nil
		}
		current, err := txRow(ctx, tx, "SELECT stage FROM job_stage_queue WHERE job_id = ?", jobID)
		if err != nil {
			return err
		}
		if JobStage(textOf(current["stage"])) != stage {
			if _, err := tx.ExecContext(ctx, "DELETE FROM job_stage_queue WHERE job_id = ?", jobID); err != nil {
				return err
			}
			if stage != "" {
				if _, err := tx.ExecContext(ctx, "INSERT INTO job_stage_queue(stage, job_id) VALUES (?, ?)", stage, jobID); err != nil {
					return err
				}
			}
		}
		if stage != "" {
			var ready bool
			if err := tx.QueryRowContext(ctx, "SELECT "+jobStageReady+" FROM processing_jobs WHERE id = ?", now, jobID).Scan(&ready); err != nil {
				return err
			}
			if !ready {
				if _, err := tx.ExecContext(ctx, "UPDATE job_stage_queue SET resume_attempt = 1 WHERE job_id = ?", jobID); err != nil {
					return err
				}
				released, err := releaseJobTx(ctx, tx, jobID, leaseOwner, stage.waitingStep(), now)
				if err == nil && released {
					admission = StageParked
				}
				return err
			}
		}
		admission = StageAdmitted
		return nil
	})
	return admission, err
}

// EnqueueSyncTranscription registers a synchronous request in the shared FIFO.
// Zero means the video already has a job or a synchronous transcription.
func (s *Store) EnqueueSyncTranscription(ctx context.Context, videoID string) (int64, error) {
	now := s.timestamp()
	position := int64(0)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM job_stage_queue WHERE sync_expires_at < ?", now); err != nil {
			return err
		}
		inserted, err := tx.ExecContext(ctx, `INSERT INTO job_stage_queue(stage, sync_video_id, sync_expires_at)
			SELECT 'transcribe', ?, ? WHERE NOT EXISTS (
				SELECT 1 FROM processing_jobs WHERE video_id = ? AND status IN ('queued', 'running')
			) AND NOT EXISTS (SELECT 1 FROM job_stage_queue WHERE sync_video_id = ?)`,
			videoID, s.LeaseExpiry(LeaseSeconds), videoID, videoID)
		if err != nil {
			return err
		}
		count, err := inserted.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		position, err = inserted.LastInsertId()
		return err
	})
	return position, err
}

func (s *Store) RenewSyncTranscription(ctx context.Context, position int64) (alive, ready bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		update, err := tx.ExecContext(ctx, `UPDATE job_stage_queue SET sync_expires_at = sync_expires_at
			WHERE position = ? AND job_id IS NULL`, position)
		if err != nil {
			return err
		}
		count, err := update.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		var expiry string
		if err := tx.QueryRowContext(ctx, "SELECT sync_expires_at FROM job_stage_queue WHERE position = ?", position).Scan(&expiry); err != nil {
			return err
		}
		now := s.timestamp()
		if expiry < now {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE job_stage_queue SET sync_expires_at = ? WHERE position = ?",
			s.LeaseExpiry(LeaseSeconds), position); err != nil {
			return err
		}
		alive = true
		return tx.QueryRowContext(ctx, `SELECT NOT EXISTS (`+earlierStageTicket+`)
			FROM job_stage_queue AS ticket WHERE position = ?`, now, position).Scan(&ready)
	})
	return alive, ready, err
}

func (s *Store) ReleaseSyncTranscription(ctx context.Context, position int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM job_stage_queue WHERE position = ? AND job_id IS NULL", position)
	return err
}
