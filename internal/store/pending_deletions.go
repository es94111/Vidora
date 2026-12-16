package store

import (
	"context"
	"database/sql"
	"strings"
)

// The sweep processes storage rows only. Existing Google Drive backup
// deletion records remain in the database as historical data.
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
	return s.listPendingDeletions(ctx, "", limit)
}

// ListPendingStorageDeletions excludes retired backends before applying the batch limit.
func (s *Store) ListPendingStorageDeletions(ctx context.Context, limit int) ([]PendingDeletion, error) {
	return s.listPendingDeletions(ctx, PendingDeletionStorage, limit)
}

func (s *Store) listPendingDeletions(ctx context.Context, kind string, limit int) ([]PendingDeletion, error) {
	if limit <= 0 {
		limit = 100
	}
	var pending []PendingDeletion
	query := "SELECT kind, object_key, attempts, last_error, created_at FROM pending_object_deletions"
	args := []any{}
	if kind != "" {
		query += " WHERE kind = ?"
		args = append(args, kind)
	}
	query += " ORDER BY updated_at, created_at, kind, object_key LIMIT ?"
	err := s.query(ctx, query, append(args, limit),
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
// is unavailable, rotating it
// behind rows that can make progress without recording a failed attempt.
func (s *Store) TouchPendingDeletion(ctx context.Context, kind, key string) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE pending_object_deletions SET updated_at = ? WHERE kind = ? AND object_key = ?",
		s.timestamp(), kind, key)
	return err
}

// ReconcileDeletedVideoOrphans clears share-history and report rows that
// raced a video or share deletion.
func (s *Store) ReconcileDeletedVideoOrphans(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, statement := range []string{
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
}

// purgeVideoOrphansTx removes share watch history and problem reports in
// the video deletion transaction because neither table has a video foreign key.
func (s *Store) purgeVideoOrphansTx(tx *sql.Tx, videoPredicate string, args []any) error {
	for _, table := range []string{"shared_video_history", "problem_reports"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE "+videoPredicate, args...); err != nil {
			return err
		}
	}
	return nil
}
