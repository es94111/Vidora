// Package account ports the product-membership half of vidora/admin.py and
// vidora/membership.py: who may sign in, which product role they hold, and the
// guest allowance that gates AI calls.
//
// Deployment roles (VIDORA_ADMIN_EMAILS and friends) still win over the
// database: they come from the environment the operator controls, so a damaged
// or restored database can never demote them.
package account

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"strings"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/store"
)

// Roles a product account can hold.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
	RoleGuest = "guest"
)

var (
	emailPattern       = regexp.MustCompile(`^[^\s@/]+@[^\s@/]+\.[^\s@/]+$`)
	selfServiceSession = regexp.MustCompile(`^/api/user/sessions/[0-9a-fA-F]{32}$`)
)

// guestEndpoints are the only routes a guest may reach: everything needed to
// read its own history, sign out, or end another of its sessions.
var guestEndpoints = map[string]bool{
	"GET /api/user/history":                 true,
	"GET /api/user/sessions":                true,
	"GET /api/user/login-activity":          true,
	"POST /auth/logout":                     true,
	"POST /api/user/sessions/revoke-others": true,
}

// Allowed reports whether an email may hold a session, mirroring
// admin.account_allowed.
func Allowed(ctx context.Context, handle *store.Store, email string, environment map[string]bool) (bool, error) {
	return AllowedWithin(ctx, handle.DB(), email, environment)
}

// AllowedWithin is the same decision on a connection the caller already holds.
// Callers inside a transaction must use this: the database allows one open
// connection, so reaching for the pool from inside a transaction deadlocks.
func AllowedWithin(ctx context.Context, queryer Queryer, email string, environment map[string]bool) (bool, error) {
	if access.Role(email) != "" {
		return true, nil
	}
	var enabled int
	var source string
	err := queryer.QueryRowContext(ctx,
		"SELECT enabled, source FROM admin_users WHERE email = ?", email).Scan(&enabled, &source)
	if errors.Is(err, sql.ErrNoRows) || missingTable(err) {
		return environment[email], nil
	}
	if err != nil {
		return false, err
	}
	if enabled == 0 {
		return false, nil
	}
	return environment[email] || source == "database", nil
}

// Role returns the persisted product role, with deployment admins staying
// protected admins.
func Role(ctx context.Context, handle *store.Store, email string) string {
	role, err := RoleWithin(ctx, handle.DB(), email)
	if err != nil {
		// A database that cannot answer is a closed door, not an open one.
		if access.Role(email) != "" {
			return RoleWithinFallback(email)
		}
		return RoleGuest
	}
	return role
}

// RoleWithin is the same decision on a connection the caller already holds.
func RoleWithin(ctx context.Context, queryer Queryer, email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return "", nil
	}
	deployment := access.Role(email)
	if deployment == "admin" {
		return RoleAdmin, nil
	}
	if deployment == "operator" || deployment == "viewer" {
		return RoleUser, nil
	}
	var role sql.NullString
	err := queryer.QueryRowContext(ctx,
		"SELECT membership_role FROM admin_users WHERE email = ?", email).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) || missingTable(err) {
		return RoleUser, nil
	}
	if err != nil {
		return "", err
	}
	if !role.Valid || role.String == "" {
		return "", nil
	}
	return role.String, nil
}

// RoleWithinFallback is the deployment-only part of RoleWithin, used when the
// database is unreadable.
func RoleWithinFallback(email string) string {
	switch access.Role(strings.ToLower(strings.TrimSpace(email))) {
	case "admin":
		return RoleAdmin
	case "operator", "viewer":
		return RoleUser
	}
	return ""
}

// IsFullAdmin reports whether the account is both a product admin and a
// deployment admin, which is what sensitive settings require.
func IsFullAdmin(ctx context.Context, handle *store.Store, email string) bool {
	return email != "" && Role(ctx, handle, email) == RoleAdmin && access.Role(email) == "admin"
}

// APIAllowed keeps guests out of private assets while retaining account
// self-service.
func APIAllowed(ctx context.Context, handle *store.Store, email, method, path string) bool {
	if Role(ctx, handle, email) != RoleGuest {
		return true
	}
	if guestEndpoints[method+" "+path] {
		return true
	}
	return method == "DELETE" && selfServiceSession.MatchString(path)
}

// Policy is the membership settings row.
type Policy struct {
	RegistrationOpen bool
	// GuestMonthlyLimit is nil when the global guest allowance is unlimited.
	GuestMonthlyLimit *int
}

// Settings reads the membership policy.
func Settings(ctx context.Context, handle *store.Store) (Policy, error) {
	return SettingsWithin(ctx, handle.DB())
}

// SettingsWithin reads the membership policy on a caller-held connection.
func SettingsWithin(ctx context.Context, queryer Queryer) (Policy, error) {
	var open int
	var limit sql.NullInt64
	err := queryer.QueryRowContext(ctx,
		"SELECT registration_open, guest_monthly_limit FROM membership_settings WHERE id = 1").
		Scan(&open, &limit)
	if err != nil {
		return Policy{}, err
	}
	policy := Policy{RegistrationOpen: open != 0}
	if limit.Valid {
		value := int(limit.Int64)
		policy.GuestMonthlyLimit = &value
	}
	return policy, nil
}

// EnsureAccount atomically admits an existing account, a protected deployment
// account, or an open-registration guest. It never admits anybody else.
func EnsureAccount(ctx context.Context, handle *store.Store, email string, environmentEmails []string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !emailPattern.MatchString(email) {
		return false, nil
	}
	environment := map[string]bool{}
	for _, value := range environmentEmails {
		if trimmed := strings.ToLower(strings.TrimSpace(value)); trimmed != "" {
			environment[trimmed] = true
		}
	}
	protected := access.Role(email)
	now := handle.Timestamp()
	admitted := false
	err := handle.Transaction(ctx, func(tx *sql.Tx) error {
		var enabled sql.NullInt64
		err := tx.QueryRowContext(ctx,
			"SELECT enabled FROM admin_users WHERE email = ?", email).Scan(&enabled)
		switch {
		case err == nil:
			if enabled.Int64 != 0 || protected != "" {
				admitted = true
			}
			return nil
		case !errors.Is(err, sql.ErrNoRows) && !missingTable(err):
			return err
		}
		source := "database"
		productRole := RoleGuest
		if protected != "" || environment[email] {
			source = "environment"
			productRole = RoleUser
			if protected == "admin" {
				productRole = RoleAdmin
			}
		} else {
			policy, err := SettingsWithin(ctx, tx)
			if err != nil {
				return err
			}
			if !policy.RegistrationOpen {
				return nil
			}
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO admin_users(email, enabled, source, membership_role, created_at, updated_at) "+
				"VALUES (?, 1, ?, ?, ?, ?)", email, source, productRole, now, now)
		if err != nil {
			// A parallel sign-in may have inserted the row first; the outcome is
			// still "admitted", which is what the caller asked.
			if strings.Contains(err.Error(), "UNIQUE") {
				admitted = true
				return nil
			}
			return err
		}
		admitted = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return admitted, nil
}

// GuestLimitWithin resolves the guest monthly allowance on the caller's
// transaction. A nil limit means unlimited; zero means no AI calls at all.
func GuestLimitWithin(ctx context.Context, queryer Queryer, email string) (*int, error) {
	var mode sql.NullString
	var limit sql.NullInt64
	err := queryer.QueryRowContext(ctx,
		"SELECT guest_quota_mode, guest_monthly_limit FROM admin_users WHERE email = ?",
		strings.ToLower(strings.TrimSpace(email))).Scan(&mode, &limit)
	switch {
	case errors.Is(err, sql.ErrNoRows) || missingTable(err):
		mode = sql.NullString{}
	case err != nil:
		return nil, err
	}
	var global sql.NullInt64
	if err := queryer.QueryRowContext(ctx,
		"SELECT guest_monthly_limit FROM membership_settings WHERE id = 1").Scan(&global); err != nil {
		return nil, err
	}
	if !mode.Valid || mode.String == "inherit" {
		if !global.Valid {
			return nil, nil
		}
		value := int(global.Int64)
		return &value, nil
	}
	if mode.String == "unlimited" {
		return nil, nil
	}
	value := 0
	if limit.Valid {
		value = int(limit.Int64)
	}
	return &value, nil
}

// EffectiveGuestLimit resolves the allowance for an account.
func EffectiveGuestLimit(ctx context.Context, handle *store.Store, email string) (*int, error) {
	return GuestLimitWithin(ctx, handle.DB(), email)
}

// UpdateSettings changes the global membership policy. Only a full admin may.
func UpdateSettings(ctx context.Context, handle *store.Store, actor string, registrationOpen bool, guestMonthlyLimit *int) (Policy, error) {
	if !IsFullAdmin(ctx, handle, actor) {
		return Policy{}, &store.ValidationError{Reason: "只有完整管理員可以變更會員政策。"}
	}
	now := handle.Timestamp()
	var limit any
	if guestMonthlyLimit != nil {
		limit = *guestMonthlyLimit
	}
	_, err := handle.DB().ExecContext(ctx,
		"UPDATE membership_settings SET registration_open = ?, guest_monthly_limit = ?, updated_at = ? WHERE id = 1",
		boolToInt(registrationOpen), limit, now)
	if err != nil {
		return Policy{}, err
	}
	return Settings(ctx, handle)
}

// SyncUsers mirrors configured staff into admin_users without touching rows
// that already exist.
func SyncUsers(ctx context.Context, handle *store.Store) error {
	emails := map[string]bool{}
	for email := range access.StaffEmails() {
		emails[strings.ToLower(email)] = true
	}
	for _, value := range strings.Split(os.Getenv("VIDORA_AUTH_ALLOWED_EMAILS"), ",") {
		if email := strings.ToLower(strings.TrimSpace(value)); email != "" {
			emails[email] = true
		}
	}
	now := handle.Timestamp()
	tx, err := handle.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for email := range emails {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO admin_users(email, source, created_at, updated_at) "+
				"VALUES (?, 'environment', ?, ?) ON CONFLICT(email) DO NOTHING",
			email, now, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RecordLogin stamps the last successful sign-in; account metadata never blocks
// signing in, so callers ignore its error.
func RecordLogin(ctx context.Context, handle *store.Store, email string) error {
	if err := SyncUsers(ctx, handle); err != nil {
		return err
	}
	_, err := handle.DB().ExecContext(ctx,
		"UPDATE admin_users SET last_login_at = ? WHERE email = ?",
		handle.Timestamp(), email)
	return err
}

// DisplayName returns the operator-chosen label, or "" when there is none.
func DisplayName(ctx context.Context, handle *store.Store, email string) string {
	if email == "" {
		return ""
	}
	var name string
	err := handle.DB().QueryRowContext(ctx,
		"SELECT display_name FROM admin_users WHERE email = ?", strings.ToLower(email)).Scan(&name)
	if err != nil {
		return ""
	}
	return name
}

// Queryer is the read surface shared by *sql.DB and *sql.Tx.
type Queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func missingTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
