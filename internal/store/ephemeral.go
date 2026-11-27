package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Auth ephemeral row kinds (migration v49): pending OAuth states, used
// Turnstile challenges and the one-time codes the iPhone app trades for its
// session. Keys carry only fingerprints — the raw values never reach the
// database.
const (
	AuthEphemeralState      = "state"
	AuthEphemeralTurnstile  = "turnstile"
	AuthEphemeralMobileCode = "mobile_code"
)

// TryInsertAuthEphemeral records one short-lived value. inserted=false means
// the key is already reserved for this kind.
func (s *Store) TryInsertAuthEphemeral(ctx context.Context, key, kind, payload string, expiresAt time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO auth_ephemeral (key, kind, payload, expires_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
		key, kind, payload, FormatTimestamp(expiresAt))
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

// ConsumeAuthEphemeral atomically deletes a live row and returns its payload:
// concurrent consumers — including across processes — yield exactly one
// winner. A missing or expired row answers ok=false and stays for the next
// prune, so an expired value can never be revived.
func (s *Store) ConsumeAuthEphemeral(ctx context.Context, key, kind string, now time.Time) (string, bool, error) {
	var payload string
	err := s.db.QueryRowContext(ctx,
		"SELECT payload FROM auth_ephemeral WHERE key = ? AND kind = ?", key, kind).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	result, err := s.db.ExecContext(ctx,
		"DELETE FROM auth_ephemeral WHERE key = ? AND kind = ? AND expires_at > ?",
		key, kind, FormatTimestamp(now))
	if err != nil {
		return "", false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return "", false, err
	}
	if affected != 1 {
		return "", false, nil
	}
	return payload, true, nil
}

// CountAuthEphemeral counts live rows of one kind (admission limits).
func (s *Store) CountAuthEphemeral(ctx context.Context, kind string, now time.Time) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM auth_ephemeral WHERE kind = ? AND expires_at > ?",
		kind, FormatTimestamp(now)).Scan(&count)
	return count, err
}

// PruneAuthEphemeral deletes expired rows and reports how many went away.
func (s *Store) PruneAuthEphemeral(ctx context.Context, now time.Time) (int, error) {
	result, err := s.db.ExecContext(ctx,
		"DELETE FROM auth_ephemeral WHERE expires_at <= ?", FormatTimestamp(now))
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(affected), nil
}
