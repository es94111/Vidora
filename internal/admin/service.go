package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/textlayout"
)

// Service owns the operator-facing reads and writes. Environment is injected
// so tests control the allowlists and key material the process would see.
type Service struct {
	Store       *store.Store
	Environment map[string]string
	Now         func() time.Time
	// Complete and Transcribe are wired to the provider HTTP layer in PR-11d;
	// tests inject them so the administrator interface needs no network.
	Complete   Completer
	Transcribe Transcriber
}

// NewService builds a Service over an open, migrated database.
func NewService(handle *store.Store, environment map[string]string) *Service {
	if environment == nil {
		environment = environmentMap()
	}
	return &Service{Store: handle, Environment: environment, Now: time.Now}
}

func environmentMap() map[string]string {
	values := map[string]string{}
	for _, entry := range os.Environ() {
		name, value, found := strings.Cut(entry, "=")
		if found {
			values[name] = value
		}
	}
	return values
}

func (s *Service) now() string { return store.FormatTimestamp(s.Now()) }

func (s *Service) env(name string) string { return s.Environment[name] }

func (s *Service) allowedEmails() map[string]bool {
	result := map[string]bool{}
	for _, value := range strings.Split(s.env("VIDORA_AUTH_ALLOWED_EMAILS"), ",") {
		if trimmed := strings.ToLower(strings.TrimSpace(value)); trimmed != "" {
			result[trimmed] = true
		}
	}
	return result
}

// IsAdmin reports whether the address is in the admin allowlist.
func (s *Service) IsAdmin(email string) bool {
	return email != "" && access.Emails("admin")[strings.ToLower(email)]
}

// available mirrors admin._available: the admin_users table exists once the
// database has been migrated.
func (s *Service) available(ctx context.Context) bool {
	var name string
	err := s.Store.DB().QueryRowContext(ctx,
		"SELECT name FROM sqlite_master WHERE name = 'admin_users'").Scan(&name)
	return err == nil
}

// AccountAllowed mirrors admin.account_allowed.
func (s *Service) AccountAllowed(ctx context.Context, email string) (bool, error) {
	if access.Role(email) != "" {
		return true, nil
	}
	var enabled int
	var source string
	found := false
	if s.available(ctx) {
		err := s.Store.DB().QueryRowContext(ctx,
			"SELECT enabled, source FROM admin_users WHERE email = ?", email).Scan(&enabled, &source)
		if err == nil {
			found = true
		} else if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	if found && enabled == 0 {
		return false, nil
	}
	return s.allowedEmails()[email] || (found && source == "database"), nil
}

// SyncUsers inserts every staff and environment-allowed address.
func (s *Service) SyncUsers(ctx context.Context) error {
	return account.SyncUsers(ctx, s.Store)
}

// RecordLogin stamps the last sign-in of an existing account.
func (s *Service) RecordLogin(ctx context.Context, email string) error {
	if err := s.SyncUsers(ctx); err != nil {
		return err
	}
	_, err := s.Store.DB().ExecContext(ctx,
		"UPDATE admin_users SET last_login_at = ? WHERE email = ?", s.now(), email)
	return err
}

// DisplayName returns the stored display name, or "" when unknown.
func (s *Service) DisplayName(ctx context.Context, email string) string {
	if email == "" || !s.available(ctx) {
		return ""
	}
	return account.DisplayName(ctx, s.Store, strings.ToLower(email))
}

// Page parses limit/offset like admin._page: values out of range are clamped,
// anything non-numeric is a 400.
func Page(query map[string]string, maximum int) (limit, offset int, err error) {
	limit = 25
	if raw, ok := query["limit"]; ok {
		value, convErr := strconv.Atoi(raw)
		if convErr != nil {
			return 0, 0, New(400, "分頁參數不正確。")
		}
		limit = value
	}
	if raw, ok := query["offset"]; ok {
		value, convErr := strconv.Atoi(raw)
		if convErr != nil {
			return 0, 0, New(400, "分頁參數不正確。")
		}
		offset = value
	}
	return clamp(limit, 1, maximum), max(offset, 0), nil
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

// Integer validates a JSON integer the way admin._integer does: booleans and
// floats are rejected, not coerced.
func Integer(value any, label string, minimum, maximum int) (int, error) {
	number, ok := pyInt(value)
	if !ok || number < minimum || number > maximum {
		return 0, Errorf(400, "%s必須是 %d–%d 的整數。", label, minimum, maximum)
	}
	return number, nil
}

// Boolean validates a JSON boolean the way admin._boolean does.
func Boolean(value any, label string) (int, error) {
	flag, ok := value.(bool)
	if !ok {
		return 0, Errorf(400, "%s必須是布林值。", label)
	}
	if flag {
		return 1, nil
	}
	return 0, nil
}

func pyInt(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case json.Number:
		number, err := strconv.ParseInt(string(typed), 10, 64)
		return int(number), err == nil
	case float64:
		if typed == float64(int(typed)) {
			return int(typed), true
		}
	}
	return 0, false
}

// Like builds the escaped LIKE pattern admin._like produces.
func Like(value string) string {
	if len([]rune(value)) > 160 {
		value = string([]rune(value)[:160])
	}
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "%", "\\%")
	value = strings.ReplaceAll(value, "_", "\\_")
	return "%" + value + "%"
}

// ListUsers mirrors admin.list_users, including the effective membership and
// enabled fields the UI derives from deployment roles.
func (s *Service) ListUsers(ctx context.Context, query map[string]string) (map[string]any, error) {
	if err := s.SyncUsers(ctx); err != nil {
		return nil, err
	}
	clauses := []string{}
	args := []any{}
	if needle := query["q"]; needle != "" {
		clauses = append(clauses, "(u.email LIKE ? ESCAPE '\\' OR u.display_name LIKE ? ESCAPE '\\')")
		args = append(args, Like(needle), Like(needle))
	}
	membership := query["membership_role"]
	if membership != "" && membership != "admin" && membership != "user" && membership != "guest" {
		return nil, New(400, "產品會員身分篩選不正確。")
	}
	if membership != "" {
		cases := []string{}
		for _, pair := range [][2]string{{"admin", "admin"}, {"operator", "user"}, {"viewer", "user"}} {
			emails := sortedKeys(access.Emails(pair[0]))
			if len(emails) > 0 {
				cases = append(cases, "WHEN lower(u.email) IN ("+placeholders(len(emails))+") THEN '"+pair[1]+"'")
				for _, email := range emails {
					args = append(args, email)
				}
			}
		}
		effective := "u.membership_role"
		if len(cases) > 0 {
			effective = "CASE " + strings.Join(cases, " ") + " ELSE u.membership_role END"
		}
		clauses = append(clauses, effective+" = ?")
		args = append(args, membership)
	}
	enabled := query["enabled"]
	if enabled != "" && enabled != "0" && enabled != "1" {
		return nil, New(400, "帳號狀態篩選不正確。")
	}
	staff := sortedKeys(access.StaffEmails())
	if enabled != "" {
		protected := ""
		if len(staff) > 0 {
			protected = " OR lower(u.email) IN (" + placeholders(len(staff)) + ")"
		}
		if enabled == "1" {
			clauses = append(clauses, "(u.enabled = 1"+protected+")")
		} else {
			clause := "u.enabled = 0"
			if len(staff) > 0 {
				clause += " AND lower(u.email) NOT IN (" + placeholders(len(staff)) + ")"
			}
			clauses = append(clauses, clause)
		}
		for _, email := range staff {
			args = append(args, email)
		}
	}
	month := s.Now().UTC().Format("2006-01")
	selectSQL := "u.*, (SELECT COUNT(*) FROM videos v WHERE v.owner = u.email) AS video_count, " +
		"COALESCE((SELECT requests FROM ai_monthly_usage m WHERE m.owner = u.email AND m.month = ?), 0) AS month_used"
	rows, total, limit, offset, err := s.list(ctx, selectSQL, []any{month}, "admin_users u", clauses,
		args, query, "u.created_at DESC, u.email", 100)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		email := stringValue(row["email"])
		item := map[string]any{}
		for key, value := range row {
			item[key] = value
		}
		item["is_admin"] = s.IsAdmin(email)
		item["admin_role"] = access.Role(email)
		item["membership_role"] = account.Role(ctx, s.Store, email)
		limitValue, limitErr := account.EffectiveGuestLimit(ctx, s.Store, email)
		if limitErr != nil {
			return nil, limitErr
		}
		if limitValue != nil {
			item["guest_effective_limit"] = *limitValue
		} else {
			item["guest_effective_limit"] = nil
		}
		allowed, allowErr := s.AccountAllowed(ctx, email)
		if allowErr != nil {
			return nil, allowErr
		}
		item["enabled"] = allowed
		items = append(items, item)
	}
	return map[string]any{"items": items, "total": total, "limit": limit, "offset": offset}, nil
}

func (s *Service) list(ctx context.Context, selectSQL string, selectArgs []any, source string,
	clauses []string, args []any, query map[string]string, order string,
	maximum int) ([]map[string]any, int, int, int, error) {
	limit, offset, err := Page(query, maximum)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	var total int
	if err := s.Store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM "+source+where, args...).Scan(&total); err != nil {
		return nil, 0, 0, 0, err
	}
	rows, err := queryMaps(ctx, s.Store.DB(),
		"SELECT "+selectSQL+" FROM "+source+where+" ORDER BY "+order+" LIMIT ? OFFSET ?",
		append(append(append([]any{}, selectArgs...), args...), limit, offset)...)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	return rows, total, limit, offset, nil
}

// SaveUser creates or updates one account. role/admin_role/is_admin and
// capabilities are rejected outright because deployment roles are environment
// configuration, not API state.
func (s *Service) SaveUser(ctx context.Context, actor string, payload map[string]any, email *string) (map[string]any, error) {
	for _, name := range []string{"role", "admin_role", "is_admin", "capabilities"} {
		if _, ok := payload[name]; ok {
			return nil, New(400, "管理角色只能由部署環境設定，不能透過 API 指定。")
		}
	}
	membershipFields := false
	for _, name := range []string{"membership_role", "guest_quota_mode", "guest_monthly_limit"} {
		if _, ok := payload[name]; ok {
			membershipFields = true
		}
	}
	if membershipFields && access.Role(actor) != "admin" {
		return nil, New(403, "只有完整管理員可以變更產品會員身分與訪客額度。")
	}
	creating := email == nil
	rawEmail := ""
	if creating {
		rawEmail = stringValue(payload["email"])
	} else {
		rawEmail = *email
	}
	target, err := Text(rawEmail, "電子郵件", 254)
	if err != nil {
		return nil, err
	}
	target = strings.ToLower(target)
	if !emailPattern.MatchString(target) {
		return nil, New(400, "電子郵件格式不正確。")
	}
	if access.Role(actor) == "operator" && access.Role(target) != "" {
		return nil, New(403, "營運角色只能管理一般使用者；部署角色由環境設定管理。")
	}
	if err := s.SyncUsers(ctx); err != nil {
		return nil, err
	}
	var result map[string]any
	err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		row, err := queryMaps(ctx, tx, "SELECT * FROM admin_users WHERE email = ?", target)
		if err != nil {
			return err
		}
		if creating && len(row) > 0 {
			return New(409, "此使用者已存在。")
		}
		if !creating && len(row) == 0 {
			return New(404, "找不到使用者。")
		}
		old := map[string]any{}
		if len(row) > 0 {
			old = row[0]
		}
		name, err := OptionalText(valueOr(payload, "display_name", stringValue(old["display_name"])), "顯示名稱", 120)
		if err != nil {
			return err
		}
		enabled, err := Boolean(valueOr(payload, "enabled", defaultBool(old)), "帳號狀態")
		if err != nil {
			return err
		}
		var monthly *int
		if raw, ok := payload["monthly_limit"]; ok {
			if raw != nil {
				value, convErr := Integer(raw, "每月配額", 0, 1_000_000_000)
				if convErr != nil {
					return convErr
				}
				monthly = &value
			}
		} else if value, ok := pyInt(old["monthly_limit"]); ok {
			monthly = &value
		}
		memberRole := stringValue(valueOr(payload, "membership_role", defaultString(old["membership_role"], "user")))
		if memberRole != "user" && memberRole != "guest" {
			return New(400, "產品會員身分只能設定為使用者或登入訪客。")
		}
		if access.Role(target) != "" && memberRole == "guest" {
			return New(409, "部署管理角色不可降級為登入訪客。")
		}
		guestMode := stringValue(valueOr(payload, "guest_quota_mode", defaultString(old["guest_quota_mode"], "inherit")))
		if guestMode != "inherit" && guestMode != "limited" && guestMode != "unlimited" {
			return New(400, "登入訪客個人額度模式不正確。")
		}
		var guestLimit *int
		if guestMode == "limited" {
			raw, ok := payload["guest_monthly_limit"]
			if !ok {
				raw, ok = old["guest_monthly_limit"]
			}
			if !ok || raw == nil {
				return New(400, "自訂登入訪客額度必須提供每月整數上限。")
			}
			value, convErr := Integer(raw, "登入訪客每月額度", 0, 1_000_000_000)
			if convErr != nil {
				return convErr
			}
			guestLimit = &value
		}
		if enabled == 0 && access.Role(target) != "" {
			return New(409, "管理角色由部署環境管理，不能在後台停用；請先移除環境角色授權。")
		}
		now := s.now()
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO admin_users(email, display_name, enabled, monthly_limit, membership_role, "+
				"guest_quota_mode, guest_monthly_limit, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) "+
				"ON CONFLICT(email) DO UPDATE SET display_name = excluded.display_name, enabled = excluded.enabled, "+
				"monthly_limit = excluded.monthly_limit, membership_role = excluded.membership_role, "+
				"guest_quota_mode = excluded.guest_quota_mode, guest_monthly_limit = excluded.guest_monthly_limit, "+
				"updated_at = excluded.updated_at",
			target, name, enabled, monthly, memberRole, guestMode, guestLimit, now, now); err != nil {
			return err
		}
		if stringValue(old["membership_role"]) != "guest" && memberRole == "guest" {
			if err := cancelNotStartedJobs(ctx, tx, target, now); err != nil {
				return err
			}
		}
		if enabled == 0 {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?) "+
					"ON CONFLICT(email) DO UPDATE SET revoked_before = excluded.revoked_before, revoked_at = excluded.revoked_at",
				target, s.Now().Unix(), now); err != nil {
				return err
			}
		}
		action := "user.update"
		if creating {
			action = "user.create"
		}
		detail := jsonDetail(
			"enabled", enabled == 1,
			"monthly_limit", monthly,
			"membership_role", memberRole,
			"guest_quota_mode", guestMode,
			"guest_monthly_limit", guestLimit,
		)
		if err := Audit(ctx, tx, actor, action, target, detail); err != nil {
			return err
		}
		result = map[string]any{"email": target, "display_name": name, "enabled": enabled == 1,
			"monthly_limit": monthly, "membership_role": memberRole, "guest_quota_mode": guestMode,
			"guest_monthly_limit": guestLimit}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// RevokeUser bumps revoked_before so every existing session stops working.
func (s *Service) RevokeUser(ctx context.Context, actor, email string) (map[string]any, error) {
	if access.Role(actor) == "operator" && access.Role(email) != "" {
		return nil, New(403, "營運角色只能管理一般使用者；部署角色由環境設定管理。")
	}
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var exists int
		err := tx.QueryRowContext(ctx, "SELECT 1 FROM admin_users WHERE email = ?", email).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return New(404, "找不到使用者。")
		}
		if err != nil {
			return err
		}
		now := s.now()
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?) "+
				"ON CONFLICT(email) DO UPDATE SET revoked_before = excluded.revoked_before, revoked_at = excluded.revoked_at",
			email, s.Now().Unix(), now); err != nil {
			return err
		}
		return Audit(ctx, tx, actor, "user.revoke_sessions", email, "")
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"revoked": true}, nil
}

func cancelNotStartedJobs(ctx context.Context, tx *sql.Tx, email, now string) error {
	queued, err := queryMaps(ctx, tx,
		"SELECT j.id FROM processing_jobs j JOIN videos v ON v.id = j.video_id "+
			"WHERE v.owner = ? AND j.status = 'queued'", email)
	if err != nil {
		return err
	}
	ids := make([]any, 0, len(queued))
	for _, row := range queued {
		ids = append(ids, stringValue(row["id"]))
	}
	if len(ids) > 0 {
		if _, err := tx.ExecContext(ctx,
			"UPDATE processing_jobs SET status = 'cancelled', step = '會員權限已變更', error = '', "+
				"cancel_requested = 1, lease_owner = '', lease_expires_at = NULL, finished_at = ?, updated_at = ? "+
				"WHERE id IN ("+placeholders(len(ids))+") AND status = 'queued'",
			append([]any{now, now}, ids...)...); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO job_events(job_id, level, stage, message, created_at) "+
					"VALUES (?, 'warn', '會員權限', '工作尚未開始，因會員權限變更而取消。', ?)", id, now); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx,
		"UPDATE processing_jobs SET membership_cancel_on_requeue = 1, updated_at = ? "+
			"WHERE status = 'running' AND id IN (SELECT j.id FROM processing_jobs j "+
			"JOIN videos v ON v.id = j.video_id WHERE v.owner = ?)", now, email)
	return err
}

func sortedKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func placeholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

func stringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	case nil:
		return ""
	}
	return fmt.Sprint(value)
}

func defaultString(value any, fallback string) any {
	if text := stringValue(value); text != "" {
		return text
	}
	return fallback
}

func valueOr(payload map[string]any, name string, fallback any) any {
	if value, ok := payload[name]; ok {
		return value
	}
	return fallback
}

func numberValue(value any) int {
	number, _ := pyInt(value)
	return number
}

var _ = textlayout.IsSpace
