// Package alerts ports vidora/alerts.py: one persistent row per operational
// condition, aggregated across jobs and accounts, reminded at a cooldown
// interval, acknowledged by an operator, and delivered to a webhook.
//
// Budget warnings never reserve or deny usage. Webhook URLs are write-only and
// signing keys live only in deployment environment. Delivery is at-least-once
// with a five-attempt cap, ten sends per tick and a 60-second recoverable
// lease.
package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/costs"
	"github.com/es94111/vidora/internal/store"
)

// SettingKeys is the canonical order settings are validated and stored in.
var SettingKeys = []string{
	"enabled", "failure_enabled", "failure_lookback_minutes",
	"failure_threshold_percent", "failure_min_samples", "stuck_enabled",
	"stuck_minutes", "quota_enabled", "quota_percent", "budget_enabled",
	"cooldown_minutes", "webhook_enabled", "webhook_url", "rate_limit_enabled",
	"rate_limit_min_samples", "login_risk_enabled", "login_risk_min_events",
}

// ErrUnknownSetting rejects a payload outside the editable contract.
var (
	ErrUnknownSetting   = admin.New(400, "Unknown alert setting.")
	ErrFlag             = admin.New(400, "Enable flags must be booleans.")
	ErrWebhookURL       = admin.New(400, "Webhook must be a public HTTPS URL on port 443 without userinfo, query or fragment.")
	ErrWebhookDisabled  = admin.New(400, "Configure a webhook URL before enabling delivery.")
	ErrPagination       = admin.New(400, "Invalid pagination.")
	ErrFilter           = admin.New(400, "Invalid alert filter.")
	ErrAcknowledgement  = admin.New(400, "Only acknowledgement is supported.")
	ErrAlertNotFound    = admin.New(404, "Alert not found.")
	ErrSettingsMissing  = errors.New("alert settings migration missing")
	ErrUnsupportedValue = errors.New("unsupported alert setting value")
)

// bounded reports the inclusive integer range each numeric setting accepts.
var bounded = map[string][2]int64{
	"failure_lookback_minutes":  {1, 10080},
	"failure_threshold_percent": {1, 100},
	"failure_min_samples":       {1, 100000},
	"stuck_minutes":             {1, 10080},
	"quota_percent":             {1, 100},
	"cooldown_minutes":          {1, 10080},
	"rate_limit_min_samples":    {1, 100000},
	"login_risk_min_events":     {1, 1000},
}

// flagKeys are the boolean settings; every other key is an integer or the URL.
var flagKeys = map[string]bool{
	"enabled": true, "failure_enabled": true, "stuck_enabled": true,
	"quota_enabled": true, "budget_enabled": true, "webhook_enabled": true,
	"rate_limit_enabled": true, "login_risk_enabled": true,
}

// Bound returns the configured range for an integer setting.
func Bound(key string) (int64, int64, bool) {
	limits, ok := bounded[key]
	return limits[0], limits[1], ok
}

// Defaults returns a fresh copy of the shipped settings.
func Defaults() map[string]any {
	return map[string]any{
		"enabled": true, "failure_enabled": true, "failure_lookback_minutes": int64(60),
		"failure_threshold_percent": int64(20), "failure_min_samples": int64(10),
		"stuck_enabled": true, "stuck_minutes": int64(30), "quota_enabled": true,
		"quota_percent": int64(80), "budget_enabled": true,
		"cooldown_minutes": int64(60), "webhook_enabled": false, "webhook_url": "",
		"rate_limit_enabled": true, "rate_limit_min_samples": int64(10),
		"login_risk_enabled": true, "login_risk_min_events": int64(1),
	}
}

// Settings is the merged defaults-plus-overrides view of the single row.
type Settings map[string]any

// Bool reads a boolean setting.
func (s Settings) Bool(key string) bool { value, _ := s[key].(bool); return value }

// Int reads an integer setting.
func (s Settings) Int(key string) int64 { value, _ := pyInt(s[key]); return value }

// String reads a string setting.
func (s Settings) String(key string) string { value, _ := s[key].(string); return value }

// Equal compares two settings maps by value, so a racing edit is detected.
func Equal(left, right Settings) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		other, ok := right[key]
		if !ok || !reflectValueEqual(value, other) {
			return false
		}
	}
	return true
}

func reflectValueEqual(left, right any) bool {
	leftJSON, err := json.Marshal(left)
	if err != nil {
		return false
	}
	rightJSON, err := json.Marshal(right)
	if err != nil {
		return false
	}
	return string(leftJSON) == string(rightJSON)
}

// Execer is the write surface schema installation and audit rows need.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// InstallSchema creates the alert tables. Migrations already own this; the
// exported form exists for the parity tests and for a database created by hand.
func InstallSchema(ctx context.Context, exec Execer) error {
	statements := []string{
		"CREATE TABLE IF NOT EXISTS alert_settings (id INTEGER PRIMARY KEY CHECK(id=1), payload TEXT NOT NULL)",
		`CREATE TABLE IF NOT EXISTS admin_alerts (
            id TEXT PRIMARY KEY, dedup_key TEXT NOT NULL UNIQUE, kind TEXT NOT NULL,
            title TEXT NOT NULL, message TEXT NOT NULL, severity TEXT NOT NULL,
            metadata TEXT NOT NULL, active INTEGER NOT NULL DEFAULT 1,
            created_at TEXT NOT NULL, updated_at TEXT NOT NULL, last_notified_at TEXT NOT NULL,
            occurrences INTEGER NOT NULL DEFAULT 1, acknowledged_at TEXT, acknowledged_by TEXT,
            resolved_at TEXT, webhook_state TEXT NOT NULL DEFAULT 'disabled',
            attempts INTEGER NOT NULL DEFAULT 0, next_attempt_at TEXT, claim_token TEXT,
            claim_until TEXT, delivery_error TEXT, delivered_at TEXT)`,
		"CREATE INDEX IF NOT EXISTS idx_alert_delivery ON admin_alerts(webhook_state,next_attempt_at)",
	}
	for _, statement := range statements {
		if _, err := exec.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(Defaults())
	if err != nil {
		return err
	}
	_, err = exec.ExecContext(ctx,
		"INSERT INTO alert_settings VALUES (1, ?) ON CONFLICT DO NOTHING", string(payload))
	return err
}

// normalize turns decoded JSON into the integer types Python's json module
// produces, so settings compare and re-encode identically.
func normalize(value any) any {
	switch typed := value.(type) {
	case json.Number:
		if integer, err := typed.Int64(); err == nil {
			return integer
		}
		if number, err := typed.Float64(); err == nil {
			return number
		}
		return typed.String()
	case map[string]any:
		for key, item := range typed {
			typed[key] = normalize(item)
		}
		return typed
	case []any:
		for index, item := range typed {
			typed[index] = normalize(item)
		}
		return typed
	default:
		return value
	}
}

// Decode reads arbitrary JSON with Python's int/float distinction preserved.
func Decode(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return normalize(value), nil
}

// Load reads the merged settings; a missing row means migrations never ran.
func Load(ctx context.Context, q querier) (Settings, error) {
	var payload string
	err := q.QueryRowContext(ctx, "SELECT payload FROM alert_settings WHERE id=1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSettingsMissing
	}
	if err != nil {
		return nil, err
	}
	settings := Settings(Defaults())
	stored, err := Decode(payload)
	if err != nil {
		return nil, err
	}
	overrides, ok := stored.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: settings payload is not an object", ErrUnsupportedValue)
	}
	for key, value := range overrides {
		settings[key] = value
	}
	return settings, nil
}

// Public is the operator-visible projection: the write-only URL is replaced by
// two readiness flags so a stored secret is never echoed back.
func Public(settings Settings, getenv func(string) string) map[string]any {
	result := make(map[string]any, len(settings)+2)
	for key, value := range settings {
		if key == "webhook_url" {
			continue
		}
		result[key] = value
	}
	result["webhook_url_configured"] = settings.String("webhook_url") != ""
	result["webhook_secret_ready"] = getenv("VIDORA_ALERT_WEBHOOK_SECRET") != ""
	return result
}

func boundedError(key string, low, high int64) error {
	return admin.Errorf(400, "%s must be an integer between %d and %d.", key, low, high)
}

// Save validates a patch, persists the merged settings and audits the keys that
// changed. Validation mirrors Python: booleans must be bools and integers must
// be integers, so a JSON float or string is rejected even when it looks numeric.
func Save(ctx context.Context, handle *sql.DB, actor string, patch map[string]any) (Settings, error) {
	if patch == nil {
		return nil, ErrUnknownSetting
	}
	for key := range patch {
		if _, ok := Defaults()[key]; !ok {
			return nil, ErrUnknownSetting
		}
	}
	transaction, err := handle.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = transaction.Rollback() }()
	settings, err := Load(ctx, transaction)
	if err != nil {
		return nil, err
	}
	for _, key := range SettingKeys {
		value, ok := patch[key]
		if !ok {
			continue
		}
		switch {
		case flagKeys[key]:
			if _, isBool := value.(bool); !isBool {
				return nil, ErrFlag
			}
		case key == "webhook_url":
			text, isString := value.(string)
			if !isString || text != "" {
				if err := ValidateURL(text); err != nil {
					return nil, err
				}
			}
		default:
			low, high, limited := Bound(key)
			number, isInt := strictInt(value)
			if !limited || !isInt || number < low || number > high {
				if !limited {
					return nil, ErrUnknownSetting
				}
				return nil, boundedError(key, low, high)
			}
		}
		settings[key] = value
	}
	if settings.Bool("webhook_enabled") && settings.String("webhook_url") == "" {
		return nil, ErrWebhookDisabled
	}
	payload, err := json.Marshal(map[string]any(settings))
	if err != nil {
		return nil, err
	}
	if _, err := transaction.ExecContext(ctx,
		"UPDATE alert_settings SET payload=? WHERE id=1", string(payload)); err != nil {
		return nil, err
	}
	if err := admin.Audit(ctx, transaction, actor, "alerts.settings", "alerts", describePatch(patch)); err != nil {
		return nil, err
	}
	if err := transaction.Commit(); err != nil {
		return nil, err
	}
	return settings, nil
}

// describePatch matches json.dumps(sorted(payload)): bracketed, quoted, and
// separated by ", " like Python's default encoder.
func describePatch(patch map[string]any) string {
	keys := make([]string, 0, len(patch))
	for key := range patch {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	quoted := make([]string, 0, len(keys))
	for _, key := range keys {
		encoded, _ := json.Marshal(key)
		quoted = append(quoted, string(encoded))
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// strictInt accepts only values Python's `type(value) is int` accepts.
func strictInt(value any) (int64, bool) {
	switch typed := value.(type) {
	case json.Number:
		number, err := typed.Int64()
		return number, err == nil
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	default:
		return 0, false
	}
}

// pyInt mirrors Python's int(): strings parse, floats truncate, and booleans
// count as one or zero.
func pyInt(value any) (int64, bool) {
	switch typed := value.(type) {
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case json.Number:
		if number, err := typed.Int64(); err == nil {
			return number, true
		}
		if number, err := typed.Float64(); err == nil {
			return int64(math.Trunc(number)), true
		}
		return 0, false
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	case float64:
		return int64(math.Trunc(typed)), true
	case string:
		number, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return number, err == nil
	default:
		return 0, false
	}
}

// truthy mirrors Python's truth test for the filter values the API accepts.
func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case int64:
		return typed != 0
	case int:
		return typed != 0
	case float64:
		return typed != 0
	case string:
		return typed != ""
	default:
		return true
	}
}

// alertFilter accepts the boolean spellings list_alerts allows: booleans, the
// integers zero and one, and the four strings.
func alertFilter(value any) (bool, bool) {
	switch typed := value.(type) {
	case bool:
		return typed, true
	case int64:
		if typed == 0 || typed == 1 {
			return typed == 1, true
		}
	case int:
		if typed == 0 || typed == 1 {
			return typed == 1, true
		}
	case float64:
		if typed == 0 || typed == 1 {
			return typed == 1, true
		}
	case json.Number:
		number, err := typed.Int64()
		if err == nil && (number == 0 || number == 1) {
			return number == 1, true
		}
	case string:
		switch typed {
		case "true", "1":
			return true, true
		case "false", "0":
			return false, true
		}
	}
	return false, false
}

// Item is one alert as the admin API exposes it. The claim columns stay
// internal so a lease can never be forged from outside.
type Item struct {
	ID             string         `json:"id"`
	DedupKey       string         `json:"dedup_key"`
	Kind           string         `json:"kind"`
	Title          string         `json:"title"`
	Message        string         `json:"message"`
	Severity       string         `json:"severity"`
	Metadata       map[string]any `json:"metadata"`
	Active         bool           `json:"active"`
	CreatedAt      string         `json:"created_at"`
	UpdatedAt      string         `json:"updated_at"`
	LastNotifiedAt string         `json:"last_notified_at"`
	Occurrences    int64          `json:"occurrences"`
	AcknowledgedAt *string        `json:"acknowledged_at"`
	AcknowledgedBy *string        `json:"acknowledged_by"`
	ResolvedAt     *string        `json:"resolved_at"`
	WebhookState   string         `json:"webhook_state"`
	Attempts       int64          `json:"attempts"`
	NextAttemptAt  *string        `json:"next_attempt_at"`
	DeliveryError  *string        `json:"delivery_error"`
	DeliveredAt    *string        `json:"delivered_at"`
}

// itemColumns is `SELECT *` minus the two claim columns _item pops.
const itemColumns = `id,dedup_key,kind,title,message,severity,metadata,active,created_at,
	updated_at,last_notified_at,occurrences,acknowledged_at,acknowledged_by,resolved_at,
	webhook_state,attempts,next_attempt_at,delivery_error,delivered_at`

type scanner interface {
	Scan(dest ...any) error
}

func scanItem(row scanner) (Item, error) {
	var item Item
	var metadata string
	var active int64
	if err := row.Scan(&item.ID, &item.DedupKey, &item.Kind, &item.Title, &item.Message,
		&item.Severity, &metadata, &active, &item.CreatedAt, &item.UpdatedAt,
		&item.LastNotifiedAt, &item.Occurrences, &item.AcknowledgedAt, &item.AcknowledgedBy,
		&item.ResolvedAt, &item.WebhookState, &item.Attempts, &item.NextAttemptAt,
		&item.DeliveryError, &item.DeliveredAt); err != nil {
		return Item{}, err
	}
	item.Active = active != 0
	decoded, err := Decode(metadata)
	if err != nil {
		return Item{}, err
	}
	object, _ := decoded.(map[string]any)
	if object == nil {
		object = map[string]any{}
	}
	item.Metadata = object
	return item, nil
}

// Page is one page of alerts plus the counters the table footer renders.
type Page struct {
	Items    []Item `json:"items"`
	Total    int64  `json:"total"`
	Page     int64  `json:"page"`
	PageSize int64  `json:"page_size"`
	Limit    int64  `json:"limit"`
	Offset   int64  `json:"offset"`
}

// List returns the filtered, paginated alert table.
func List(ctx context.Context, q querier, filters map[string]any) (Page, error) {
	size := int64(25)
	if value, ok := filters["limit"]; ok {
		number, valid := pyInt(value)
		if !valid {
			return Page{}, ErrPagination
		}
		size = number
	} else if value, ok := filters["page_size"]; ok {
		number, valid := pyInt(value)
		if !valid {
			return Page{}, ErrPagination
		}
		size = number
	}
	page := int64(1)
	if value, ok := filters["page"]; ok {
		number, valid := pyInt(value)
		if !valid {
			return Page{}, ErrPagination
		}
		page = number
	}
	offset := (page - 1) * size
	if value, ok := filters["offset"]; ok {
		number, valid := pyInt(value)
		if !valid {
			return Page{}, ErrPagination
		}
		offset = number
	}
	if page < 1 || offset < 0 || size < 1 || size > 100 {
		return Page{}, ErrPagination
	}
	clauses := []string{}
	args := []any{}
	for _, key := range []string{"kind", "severity"} {
		if value, ok := filters[key]; ok && truthy(value) {
			clauses = append(clauses, key+"=?")
			args = append(args, pyString(value))
		}
	}
	for _, key := range []string{"active", "acknowledged"} {
		value, ok := filters[key]
		if !ok {
			continue
		}
		yes, valid := alertFilter(value)
		if !valid {
			return Page{}, ErrFilter
		}
		if key == "active" {
			clauses = append(clauses, fmt.Sprintf("active=%d", boolInt(yes)))
		} else if yes {
			clauses = append(clauses, "acknowledged_at IS NOT NULL")
		} else {
			clauses = append(clauses, "acknowledged_at IS NULL")
		}
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	result := Page{Items: []Item{}, Page: page, PageSize: size, Limit: size, Offset: offset}
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_alerts"+where, args...).
		Scan(&result.Total); err != nil {
		return Page{}, err
	}
	rows, err := q.QueryContext(ctx,
		"SELECT "+itemColumns+" FROM admin_alerts"+where+
			" ORDER BY updated_at DESC,id LIMIT ? OFFSET ?",
		append(append([]any{}, args...), size, offset)...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return Page{}, err
		}
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	return result, nil
}

func pyString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// Acknowledge records the operator who silenced an alert. Only the empty
// payload or an explicit `true` is accepted; a second call is a no-op.
func Acknowledge(ctx context.Context, handle *sql.DB, actor, alertID string, payload map[string]any) (Item, error) {
	if payload == nil {
		return Item{}, ErrAcknowledgement
	}
	for key := range payload {
		if key != "acknowledged" {
			return Item{}, ErrAcknowledgement
		}
	}
	if value, ok := payload["acknowledged"]; ok {
		yes, isBool := value.(bool)
		if !isBool || !yes {
			return Item{}, ErrAcknowledgement
		}
	}
	transaction, err := handle.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer func() { _ = transaction.Rollback() }()
	var existing Item
	found := false
	row := transaction.QueryRowContext(ctx, "SELECT "+itemColumns+" FROM admin_alerts WHERE id=?", alertID)
	existing, err = scanItem(row)
	switch {
	case err == nil:
		found = true
	case errors.Is(err, sql.ErrNoRows):
	default:
		return Item{}, err
	}
	if !found {
		return Item{}, ErrAlertNotFound
	}
	if existing.AcknowledgedAt == nil {
		if _, err := transaction.ExecContext(ctx,
			"UPDATE admin_alerts SET acknowledged_at=?,acknowledged_by=? WHERE id=?",
			store.Now(), actor, alertID); err != nil {
			return Item{}, err
		}
		if err := admin.Audit(ctx, transaction, actor, "alerts.acknowledge", alertID, ""); err != nil {
			return Item{}, err
		}
	}
	updated, err := scanItem(transaction.QueryRowContext(ctx,
		"SELECT "+itemColumns+" FROM admin_alerts WHERE id=?", alertID))
	if err != nil {
		return Item{}, err
	}
	if err := transaction.Commit(); err != nil {
		return Item{}, err
	}
	return updated, nil
}

// pythonISO matches datetime.isoformat(): microseconds are omitted when zero
// and always rendered with six digits otherwise.
func pythonISO(value time.Time) string {
	utc := value.UTC()
	base := utc.Format("2006-01-02T15:04:05")
	if micros := utc.Nanosecond() / 1000; micros != 0 {
		base += fmt.Sprintf(".%06d", micros)
	}
	return base + "+00:00"
}

func parseTimestamp(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.UTC(), nil
}

// Service owns one database and the injectable seams the tests replace.
type Service struct {
	DB *sql.DB
	// Now returns the tick's wall clock.
	Now func() time.Time
	// Getenv reports whether the signing secret and URL guard see configuration.
	Getenv func(string) string
	// Budgets supplies the cost module's warning rows.
	Budgets func(ctx context.Context) ([]costs.Alert, error)
	// Sender delivers one payload; the default performs the pinned HTTPS POST.
	Sender Sender
	// Logf reports an unavailable source without failing the tick.
	Logf func(format string, args ...any)
}

// New wires a service over an open database.
func New(db *sql.DB) *Service {
	return &Service{
		DB:     db,
		Now:    time.Now,
		Getenv: defaultGetenv,
		Sender: HTTPSender{},
		Logf: func(format string, args ...any) {
			_ = format
			_ = args
		},
	}
}

func defaultGetenv(key string) string { return os.Getenv(key) }
