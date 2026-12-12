package store

import (
	"context"
	"database/sql"
	"strings"
)

// Pending deletion kinds: the two object stores a deleted video can leave
// bytes in. The storage kind is the media backend (local disk or the S3 /
// MEGA S4 bucket); the gdrive kind is the Google Drive backup copy, keyed
// by its Drive file id.
const (
	PendingDeletionStorage = "storage"
	PendingDeletionGDrive  = "gdrive"
)

// PendingDeletion is one object whose deletion is still owed: the database
// row that referenced it is already gone, so this outbox row is the only
// record that the bytes must still be removed.
type PendingDeletion struct {
	Kind      string
	ObjectKey string
	Attempts  int64
	LastError string
	CreatedAt string
}

// enqueuePendingDeletionsTx records owed deletions inside the caller's
// transaction. Deleting a video writes these rows in the same transaction
// that removes the video (write-ahead): a crash after commit but before the
// objects are deleted leaves the outbox rows for the background sweep, and
// a crash before commit deletes nothing at all. Re-enqueueing an object
// that is already owed is a no-op.
func (s *Store) enqueuePendingDeletionsTx(tx *sql.Tx, kind string, keys []string) error {
	now := s.timestamp()
	for _, key := range keys {
		if strings.TrimSpace(key) == "" {
			continue
		}
		if _, err := tx.Exec(
			"INSERT INTO pending_object_deletions (kind, object_key, created_at, updated_at) "+
				"VALUES (?, ?, ?, ?) ON CONFLICT (kind, object_key) DO NOTHING",
			kind, key, now, now); err != nil {
			return err
		}
	}
	return nil
}

// EnqueuePendingDeletions records owed deletions outside a larger
// transaction, for cleanup paths that discover an undeletable object after
// the fact (a playback mirror whose delete failed, for example).
func (s *Store) EnqueuePendingDeletions(ctx context.Context, kind string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		return s.enqueuePendingDeletionsTx(tx, kind, keys)
	})
}

// ListPendingDeletions returns owed deletions least-recently-attempted
// first. Every attempt — failed, or skipped because its backend is
// unavailable — stamps updated_at, so a block of stuck rows rotates to
// the back of the queue instead of starving every later deletion behind
// the batch limit forever.
func (s *Store) ListPendingDeletions(ctx context.Context, limit int) ([]PendingDeletion, error) {
	if limit <= 0 {
		limit = 100
	}
	var pending []PendingDeletion
	err := s.query(ctx,
		"SELECT kind, object_key, attempts, last_error, created_at "+
			"FROM pending_object_deletions ORDER BY updated_at, created_at, kind, object_key LIMIT ?",
		[]any{limit},
		func(rows *sql.Rows) error {
			var item PendingDeletion
			if err := rows.Scan(&item.Kind, &item.ObjectKey, &item.Attempts,
				&item.LastError, &item.CreatedAt); err != nil {
				return err
			}
			pending = append(pending, item)
			return nil
		})
	return pending, err
}

// CompletePendingDeletion drops the outbox row once the object is gone.
func (s *Store) CompletePendingDeletion(ctx context.Context, kind, key string) error {
	_, err := s.db.ExecContext(ctx,
		"DELETE FROM pending_object_deletions WHERE kind = ? AND object_key = ?", kind, key)
	return err
}

// FailPendingDeletion records one failed attempt. The row stays until a
// later sweep succeeds; attempts and last_error are the operator-visible
// evidence that an object is stuck.
func (s *Store) FailPendingDeletion(ctx context.Context, kind, key string, cause error) error {
	message := ""
	if cause != nil {
		message = truncateRunes(Redact(cause.Error()), 500)
	}
	_, err := s.db.ExecContext(ctx,
		"UPDATE pending_object_deletions SET attempts = attempts + 1, "+
			"last_error = ?, updated_at = ? WHERE kind = ? AND object_key = ?",
		message, s.timestamp(), kind, key)
	return err
}

// TouchPendingDeletion stamps a row the sweep skipped because its backend
// is unavailable (Drive disconnected, no storage configured), rotating it
// behind rows that can make progress without recording a failed attempt.
func (s *Store) TouchPendingDeletion(ctx context.Context, kind, key string) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE pending_object_deletions SET updated_at = ? WHERE kind = ? AND object_key = ?",
		s.timestamp(), kind, key)
	return err
}

// ReconcileDeletedVideoOrphans removes no-foreign-key rows whose video is
// already gone, however they got there: a Drive backup sync that captured
// a video before deletion and uploaded or re-registered its copy after
// the delete transaction, or a share-history/report write racing the
// delete. Orphaned Drive file ids are written to the pending-deletion
// outbox in the same transaction and returned so the caller can attempt
// them immediately; the sweep retries whatever remains.
func (s *Store) ReconcileDeletedVideoOrphans(ctx context.Context) ([]string, error) {
	var driveIDs []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(
			"SELECT drive_file_id FROM gdrive_media " +
				"WHERE video_id <> '' AND drive_file_id <> '' " +
				"AND video_id NOT IN (SELECT id FROM videos) " +
				"UNION SELECT drive_file_id FROM gdrive_superseded_files " +
				"WHERE video_id <> '' AND drive_file_id <> '' " +
				"AND video_id NOT IN (SELECT id FROM videos)")
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			if id != "" {
				driveIDs = append(driveIDs, id)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if err := s.enqueuePendingDeletionsTx(tx, PendingDeletionGDrive, driveIDs); err != nil {
			return err
		}
		for _, statement := range []string{
			"DELETE FROM gdrive_media WHERE video_id <> '' AND video_id NOT IN (SELECT id FROM videos)",
			"DELETE FROM gdrive_superseded_files WHERE video_id <> '' AND video_id NOT IN (SELECT id FROM videos)",
			"DELETE FROM shared_video_history WHERE video_id NOT IN (SELECT id FROM videos) " +
				"OR share_id NOT IN (SELECT id FROM video_shares)",
			"DELETE FROM problem_reports WHERE video_id <> '' AND video_id NOT IN (SELECT id FROM videos)",
		} {
			if _, err := tx.Exec(statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return driveIDs, nil
}

// purgeVideoOrphansTx removes the rows that reference a video without a
// foreign key, so the videos-table cascade cannot reach them: share watch
// history (viewer emails and progress), problem reports (title and
// description), and the Google Drive backup registry. The Drive file ids
// are written to the pending-deletion outbox in the same transaction, so
// the backup copies are deleted by the sweep even if this process dies
// before attempting them. videoPredicate selects the videos being deleted
// ("video_id = ?" for one video, a folder subquery for a folder delete);
// it is reused verbatim for every statement with the same arguments.
//
// Application-layer deletion inside the delete transaction is deliberate
// instead of adding foreign keys: problem_reports.video_id is ” for
// general reports, so a plain FK would reject those rows, and rebuilding
// both tables in SQLite to add one is far riskier than deleting in the
// transaction that already owns the video row.
func (s *Store) purgeVideoOrphansTx(tx *sql.Tx, videoPredicate string, args []any) ([]string, error) {
	// Current and superseded backup copies alike: a subtitle re-backup
	// replaces the registered file id, and the earlier copy must not
	// survive an explicit deletion just because it was superseded.
	rows, err := tx.Query(
		"SELECT drive_file_id FROM gdrive_media WHERE "+videoPredicate+" AND drive_file_id <> '' "+
			"UNION SELECT drive_file_id FROM gdrive_superseded_files WHERE "+videoPredicate+
			" AND drive_file_id <> ''",
		append(append([]any{}, args...), args...)...)
	if err != nil {
		return nil, err
	}
	var driveIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if id != "" {
			driveIDs = append(driveIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, table := range []string{"shared_video_history", "problem_reports", "gdrive_media", "gdrive_superseded_files"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE "+videoPredicate, args...); err != nil {
			return nil, err
		}
	}
	if err := s.enqueuePendingDeletionsTx(tx, PendingDeletionGDrive, driveIDs); err != nil {
		return nil, err
	}
	return driveIDs, nil
}
