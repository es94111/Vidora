package store

import (
	"context"
	"time"
)

// Push environments (migration v56): an APNs token is only valid on the host
// it was issued for, so every registration records which one.
const (
	PushEnvironmentProduction  = "production"
	PushEnvironmentDevelopment = "development"
)

// PushDevice is one iPhone that asked to be told when its owner's
// transcription finishes. A token belongs to exactly one account at a time.
type PushDevice struct {
	Token       string
	Owner       string
	SessionJTI  string
	Environment string
}

// RegisterPushDevice records or refreshes a device token. Registering a token
// that another account (or another session) held moves it to the caller: the
// same phone signed in again belongs to whoever signed in last.
func (s *Store) RegisterPushDevice(ctx context.Context, token, owner, sessionJTI, environment string) error {
	now := s.timestamp()
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO push_devices(device_token, owner, session_jti, environment, created_at, updated_at) "+
			"VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(device_token) DO UPDATE SET "+
			"owner = excluded.owner, session_jti = excluded.session_jti, "+
			"environment = excluded.environment, updated_at = excluded.updated_at",
		token, owner, sessionJTI, environment, now, now)
	return err
}

// UnregisterPushDevice removes one of the caller's own registrations. A token
// owned by someone else is left alone and reported as not removed.
func (s *Store) UnregisterPushDevice(ctx context.Context, token, owner string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		"DELETE FROM push_devices WHERE device_token = ? AND owner = ?", token, owner)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

// PushDevicesFor lists the registrations of one account.
func (s *Store) PushDevicesFor(ctx context.Context, owner string) ([]PushDevice, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT device_token, owner, session_jti, environment FROM push_devices "+
			"WHERE owner = ? ORDER BY created_at, device_token", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []PushDevice{}
	for rows.Next() {
		var device PushDevice
		if err := rows.Scan(&device.Token, &device.Owner, &device.SessionJTI, &device.Environment); err != nil {
			return nil, err
		}
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

// ForgetPushDevice drops a token APNs reported as no longer valid.
func (s *Store) ForgetPushDevice(ctx context.Context, token string) (int64, error) {
	return s.execAffected(ctx, "DELETE FROM push_devices WHERE device_token = ?", token)
}

// ForgetSessionPushDevices drops the registrations made from one signed-out
// session. An empty email matches any owner, like MarkDeviceRevoked.
func (s *Store) ForgetSessionPushDevices(ctx context.Context, sessionJTI, email string) (int64, error) {
	if sessionJTI == "" {
		return 0, nil
	}
	if email == "" {
		return s.execAffected(ctx, "DELETE FROM push_devices WHERE session_jti = ?", sessionJTI)
	}
	return s.execAffected(ctx,
		"DELETE FROM push_devices WHERE session_jti = ? AND owner = ?", sessionJTI, email)
}

// ForgetAccountPushDevices drops every registration of one account; signing
// out everywhere must silence every phone.
func (s *Store) ForgetAccountPushDevices(ctx context.Context, email string) (int64, error) {
	return s.execAffected(ctx, "DELETE FROM push_devices WHERE owner = ?", email)
}

// PrunePushDevices drops registrations no app has refreshed for days. The app
// re-registers on every launch, so a stale row belongs to a phone that no
// longer runs Vidora.
func (s *Store) PrunePushDevices(ctx context.Context, days int) (int64, error) {
	cutoff := FormatTimestamp(s.now().Add(-time.Duration(days) * 24 * time.Hour))
	return s.execAffected(ctx, "DELETE FROM push_devices WHERE updated_at < ?", cutoff)
}

func (s *Store) execAffected(ctx context.Context, statement string, args ...any) (int64, error) {
	result, err := s.db.ExecContext(ctx, statement, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
