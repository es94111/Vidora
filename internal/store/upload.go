package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Upload session states. A taken session keeps its row until expiry so a
// crashed finalize can still be reclaimed; callers looking for work only ever
// see active rows.
const (
	UploadStateActive = "active"
	UploadStateTaken  = "taken"
)

// UploadRecord is one resumable upload session (migration v48). The row is the
// cross-process source of truth; the bytes live in the session's temp file.
type UploadRecord struct {
	ID        string
	VideoID   string
	Owner     string
	Filename  string
	MediaType string
	Size      int64
	Path      string
	ChunkSize int64
	State     string
	CreatedAt time.Time
	ExpiresAt time.Time
}

const uploadColumns = "id, video_id, owner, filename, media_type, size, path, " +
	"chunk_size, state, created_at, expires_at"

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUpload(row rowScanner) (*UploadRecord, error) {
	record := &UploadRecord{}
	var createdAt, expiresAt string
	err := row.Scan(&record.ID, &record.VideoID, &record.Owner, &record.Filename,
		&record.MediaType, &record.Size, &record.Path, &record.ChunkSize,
		&record.State, &createdAt, &expiresAt)
	if err != nil {
		return nil, err
	}
	if record.CreatedAt, err = ParseTimestamp(createdAt); err != nil {
		return nil, err
	}
	if record.ExpiresAt, err = ParseTimestamp(expiresAt); err != nil {
		return nil, err
	}
	return record, nil
}

// uploadOrNil maps "no such row" to (nil, nil), matching the rest of the store:
// a missing upload is a normal answer, not an error.
func uploadOrNil(row rowScanner) (*UploadRecord, error) {
	record, err := scanUpload(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return record, err
}

// InsertUploadSession records a new active session.
func (s *Store) InsertUploadSession(ctx context.Context, record UploadRecord) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO upload_sessions ("+uploadColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		record.ID, record.VideoID, record.Owner, record.Filename, record.MediaType,
		record.Size, record.Path, record.ChunkSize, UploadStateActive,
		FormatTimestamp(record.CreatedAt), FormatTimestamp(record.ExpiresAt))
	return err
}

// GetUploadSession returns the active session scoped to one video and owner.
func (s *Store) GetUploadSession(ctx context.Context, id, videoID, owner string) (*UploadRecord, error) {
	return uploadOrNil(s.db.QueryRowContext(ctx,
		"SELECT "+uploadColumns+" FROM upload_sessions "+
			"WHERE id = ? AND video_id = ? AND owner = ? AND state = ?",
		id, videoID, owner, UploadStateActive))
}

// GetFinalizingAudioUpload finds an audio upload claimed by a finalizer,
// which may be on another application instance.
func (s *Store) GetFinalizingAudioUpload(ctx context.Context, id, videoID, owner string, now time.Time) (*UploadRecord, error) {
	return uploadOrNil(s.db.QueryRowContext(ctx,
		"SELECT "+uploadColumns+" FROM upload_sessions "+
			"WHERE id = ? AND video_id = ? AND owner = ? AND state = ? AND expires_at > ? AND media_type LIKE 'audio/%'",
		id, videoID, owner, UploadStateTaken, FormatTimestamp(now)))
}

// FindUploadSessionByPath returns the session row owning path, any state.
func (s *Store) FindUploadSessionByPath(ctx context.Context, path string) (*UploadRecord, error) {
	return uploadOrNil(s.db.QueryRowContext(ctx,
		"SELECT "+uploadColumns+" FROM upload_sessions WHERE path = ?", path))
}

// ListUploadSessions returns the active sessions of one video and owner.
func (s *Store) ListUploadSessions(ctx context.Context, videoID, owner string) ([]UploadRecord, error) {
	return s.listUploads(ctx,
		"SELECT "+uploadColumns+" FROM upload_sessions "+
			"WHERE video_id = ? AND owner = ? AND state = ? ORDER BY created_at, id",
		videoID, owner, UploadStateActive)
}

// ListActiveUploadSessions returns every active session.
func (s *Store) ListActiveUploadSessions(ctx context.Context) ([]UploadRecord, error) {
	return s.listUploads(ctx,
		"SELECT "+uploadColumns+" FROM upload_sessions WHERE state = ? ORDER BY created_at, id LIMIT 5000",
		UploadStateActive)
}

// ListExpiredUploadSessions returns rows (any state) whose expiry has passed.
func (s *Store) ListExpiredUploadSessions(ctx context.Context, now time.Time) ([]UploadRecord, error) {
	return s.listUploads(ctx,
		"SELECT "+uploadColumns+" FROM upload_sessions WHERE expires_at <= ? ORDER BY id LIMIT 5000",
		FormatTimestamp(now))
}

// ListAllUploadSessions returns every row; the reset path uses it to unlink
// temp files before dropping the rows.
func (s *Store) ListAllUploadSessions(ctx context.Context) ([]UploadRecord, error) {
	return s.listUploads(ctx,
		"SELECT "+uploadColumns+" FROM upload_sessions ORDER BY created_at, id LIMIT 5000")
}

func (s *Store) listUploads(ctx context.Context, query string, args ...any) ([]UploadRecord, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []UploadRecord{}
	for rows.Next() {
		record, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, *record)
	}
	return records, rows.Err()
}

// TouchUploadSession extends an active session's expiry after an accepted
// chunk.
func (s *Store) TouchUploadSession(ctx context.Context, id string, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE upload_sessions SET expires_at = ? WHERE id = ? AND state = ?",
		FormatTimestamp(expiresAt), id, UploadStateActive)
	return err
}

// TakeUploadSession atomically moves one active session to taken and extends
// its expiry: the fresh window covers the finalisation that follows the claim,
// so cleanup cannot reap the file mid-probe. The state transition is the
// cross-process claim: a second Take finds no active row and gets nil instead
// of the same session.
func (s *Store) TakeUploadSession(ctx context.Context, id string, expiresAt time.Time) (*UploadRecord, error) {
	result, err := s.db.ExecContext(ctx,
		"UPDATE upload_sessions SET state = ?, expires_at = ? WHERE id = ? AND state = ?",
		UploadStateTaken, FormatTimestamp(expiresAt), id, UploadStateActive)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected != 1 {
		return nil, nil
	}
	return uploadOrNil(s.db.QueryRowContext(ctx,
		"SELECT "+uploadColumns+" FROM upload_sessions WHERE id = ?", id))
}

// DeleteUploadSession removes one row in any state and reports whether the
// delete landed. Callers may only unlink the temp file when it did.
func (s *Store) DeleteUploadSession(ctx context.Context, id string) (bool, error) {
	result, err := s.db.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id = ?", id)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

// DeleteActiveUploadSession removes one active row only. The state guard keeps
// a cancel from destroying a session another process claimed with Take between
// the lookup and the delete — the finalisation owns that file now.
func (s *Store) DeleteActiveUploadSession(ctx context.Context, id string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		"DELETE FROM upload_sessions WHERE id = ? AND state = ?", id, UploadStateActive)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}
