package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

// This file ports the session bookkeeping that vidora/store.py and
// vidora/user_sessions.py keep in the database: revoked-session fingerprints,
// account-wide revocation marks, and the per-device rows behind
// "manage your signed-in devices".
//
// The two revocation tables are part of the migration chain (see
// migrations.json), so nothing here creates schema.

// SessionRevocation reports whether a cookie was revoked by signing out, either
// individually or account-wide.
//
// A session issued in the same second as an account-wide sign-out counts as
// revoked too, so "sign out everywhere" cannot be beaten by an immediate login.
func (s *Store) SessionRevocation(ctx context.Context, fingerprint, email string, issuedAt int64) (bool, error) {
	fingerprint = strings.TrimSpace(fingerprint)
	email = strings.ToLower(strings.TrimSpace(email))
	if fingerprint != "" {
		var found int
		err := s.db.QueryRowContext(ctx,
			"SELECT 1 FROM revoked_sessions WHERE fingerprint = ?", fingerprint).Scan(&found)
		switch {
		case err == nil:
			return true, nil
		case !errors.Is(err, sql.ErrNoRows):
			return false, err
		}
	}
	if email == "" {
		return false, nil
	}
	var revokedBefore sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		"SELECT revoked_before FROM revoked_accounts WHERE email = ?", email).Scan(&revokedBefore)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return issuedAt <= revokedBefore.Int64, nil
}

// singleRowQuerier is satisfied by *sql.DB and *sql.Tx.
type singleRowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// credentialRevokedBy reports whether a credential created at the given
// timestamp predates the account's last account-wide sign-out. The mark is a
// whole second, so a credential from that same second counts as revoked only
// if it was created no later than the sign-out itself (revoked_at, which has
// microseconds): a key minted just after a sign-out stays usable.
func credentialRevokedBy(ctx context.Context, q singleRowQuerier, email, created string) (bool, error) {
	issued, err := ParseTimestamp(created)
	if err != nil {
		return true, nil
	}
	var revokedBefore sql.NullInt64
	var revokedAt string
	err = q.QueryRowContext(ctx, "SELECT revoked_before, revoked_at FROM revoked_accounts WHERE email = ?",
		strings.ToLower(strings.TrimSpace(email))).Scan(&revokedBefore, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !revokedBefore.Valid {
		return false, nil
	}
	second := issued.Unix()
	if second != revokedBefore.Int64 {
		return second < revokedBefore.Int64, nil
	}
	at, err := ParseTimestamp(revokedAt)
	if err != nil {
		return true, nil
	}
	return !issued.After(at), nil
}

// CredentialRevoked reports whether an API credential created at the given
// timestamp was cut off by an account-wide sign-out.
func (s *Store) CredentialRevoked(ctx context.Context, email, created string) (bool, error) {
	return credentialRevokedBy(ctx, s.db, email, created)
}

// RevokeSession remembers a signed-out cookie so it stops working immediately.
// Calling it twice is safe.
func (s *Store) RevokeSession(ctx context.Context, fingerprint, email, expiresAt string) (bool, error) {
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		return false, validationf("缺少 session 指紋。")
	}
	if len(email) > 200 {
		email = email[:200]
	}
	now := s.timestamp()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO revoked_sessions(fingerprint, email, expires_at, revoked_at) "+
				"VALUES (?, ?, ?, ?) ON CONFLICT(fingerprint) DO UPDATE SET revoked_at = excluded.revoked_at",
			// An empty expiry means "no known end": such a record is never pruned.
			fingerprint, strings.ToLower(email), expiresAt, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"DELETE FROM revoked_sessions WHERE expires_at != '' AND expires_at < ?", now)
		return err
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

// RevokeAccountSessions invalidates every session of an account issued at or
// before the given unix second, and returns that mark. A nil mark means "now".
func (s *Store) RevokeAccountSessions(ctx context.Context, email string, before *int64) (int64, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return 0, validationf("缺少帳號。")
	}
	moment := s.now().Unix()
	if before != nil {
		moment = *before
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?) "+
				"ON CONFLICT(email) DO UPDATE SET revoked_before = excluded.revoked_before, "+
				"revoked_at = excluded.revoked_at",
			email, moment, s.timestamp())
		if err != nil {
			return err
		}
		return RevokeOwnerAPITokensTx(ctx, tx, email, s.timestamp())
	})
	if err != nil {
		return 0, err
	}
	return moment, nil
}

// DeviceSession is one row of user_sessions.
type DeviceSession struct {
	JTI          string
	Email        string
	Fingerprint  string
	UserAgent    string
	IPAddress    string
	CreatedAt    string
	LastActiveAt string
	ExpiresAt    string
	RevokedAt    *string
}

// RegisterDevice records a freshly issued session; repeated registration is a
// no-op, matching user_sessions.register.
func (s *Store) RegisterDevice(ctx context.Context, row DeviceSession) (bool, error) {
	return s.insertDevice(ctx, row, row.CreatedAt)
}

// EnsureDevice backfills metadata for cookies issued before the device list
// existed. It differs from RegisterDevice only in which timestamp it calls
// "created".
func (s *Store) EnsureDevice(ctx context.Context, row DeviceSession, issuedAt string) (bool, error) {
	return s.insertDevice(ctx, row, issuedAt)
}

func (s *Store) insertDevice(ctx context.Context, row DeviceSession, created string) (bool, error) {
	if row.JTI == "" || row.Email == "" {
		return false, nil
	}
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO user_sessions(jti, email, fingerprint, user_agent, ip_address, "+
			"created_at, last_active_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING",
		row.JTI, row.Email, row.Fingerprint, CleanUserAgent(row.UserAgent), CleanIP(row.IPAddress),
		created, created, row.ExpiresAt)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return changed > 0, nil
}

// TouchDevice refreshes last_active_at for a live session.
func (s *Store) TouchDevice(ctx context.Context, jti, email string) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		"UPDATE user_sessions SET last_active_at = ? WHERE jti = ? AND email = ? "+
			"AND revoked_at IS NULL",
		s.timestamp(), jti, email)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// MarkDeviceRevoked stamps one device revoked. An empty email matches any owner.
func (s *Store) MarkDeviceRevoked(ctx context.Context, jti, email string) (int64, error) {
	if email == "" {
		result, err := s.db.ExecContext(ctx,
			"UPDATE user_sessions SET revoked_at = ? WHERE jti = ? AND revoked_at IS NULL",
			s.timestamp(), jti)
		if err != nil {
			return 0, err
		}
		return result.RowsAffected()
	}
	result, err := s.db.ExecContext(ctx,
		"UPDATE user_sessions SET revoked_at = ? WHERE jti = ? AND email = ? AND revoked_at IS NULL",
		s.timestamp(), jti, email)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// MarkAccountDevicesRevoked stamps every live device of one account revoked.
func (s *Store) MarkAccountDevicesRevoked(ctx context.Context, email string) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		"UPDATE user_sessions SET revoked_at = ? WHERE email = ? AND revoked_at IS NULL",
		s.timestamp(), email)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// GetDevice returns one live device row, or ErrNotFound.
func (s *Store) GetDevice(ctx context.Context, email, jti string) (DeviceSession, error) {
	var row DeviceSession
	err := s.db.QueryRowContext(ctx,
		"SELECT jti, email, fingerprint, user_agent, ip_address, created_at, last_active_at, "+
			"expires_at, revoked_at FROM user_sessions WHERE email = ? AND jti = ? AND revoked_at IS NULL",
		email, jti).Scan(
		&row.JTI, &row.Email, &row.Fingerprint, &row.UserAgent, &row.IPAddress,
		&row.CreatedAt, &row.LastActiveAt, &row.ExpiresAt, &row.RevokedAt)
	if err != nil {
		return DeviceSession{}, wrapNotFound(err)
	}
	return row, nil
}

// ListDevices returns the account's live, unexpired devices, newest activity
// first, capped at SessionDeviceLimit.
func (s *Store) ListDevices(ctx context.Context, email string) ([]DeviceSession, error) {
	if email == "" {
		return nil, nil
	}
	rows := []DeviceSession{}
	err := s.query(ctx,
		"SELECT jti, email, fingerprint, user_agent, ip_address, created_at, last_active_at, "+
			"expires_at, revoked_at FROM user_sessions WHERE email = ? AND revoked_at IS NULL "+
			"AND julianday(expires_at) > julianday('now') ORDER BY last_active_at DESC LIMIT ?",
		[]any{email, SessionDeviceLimit}, func(cursor *sql.Rows) error {
			var row DeviceSession
			if err := cursor.Scan(&row.JTI, &row.Email, &row.Fingerprint, &row.UserAgent,
				&row.IPAddress, &row.CreatedAt, &row.LastActiveAt, &row.ExpiresAt,
				&row.RevokedAt); err != nil {
				return err
			}
			rows = append(rows, row)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// ActiveDeviceCount counts an account's live, unexpired devices.
func (s *Store) ActiveDeviceCount(ctx context.Context, email string) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM user_sessions WHERE email = ? AND revoked_at IS NULL "+
			"AND julianday(expires_at) > julianday('now')", email).Scan(&count)
	return count, err
}

// PruneDevices drops devices that expired or were revoked more than
// revokedDays ago.
func (s *Store) PruneDevices(ctx context.Context, revokedDays int) (int64, error) {
	window := "-" + strconv.Itoa(revokedDays) + " days"
	total, err := PurgeBatched(ctx, s.db, "user_sessions", "jti",
		"julianday(expires_at) < julianday('now', ?) "+
			"OR (revoked_at IS NOT NULL AND julianday(revoked_at) < julianday('now', ?))",
		window, window)
	return int64(total), err
}

// PruneRevokedSessions drops revocation rows whose session would have expired.
func (s *Store) PruneRevokedSessions(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		"DELETE FROM revoked_sessions WHERE expires_at != '' AND expires_at < ?", s.timestamp())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
