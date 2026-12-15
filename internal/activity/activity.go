// Package activity ports the administrator half of vidora/activity.py: the
// 90-day, full-admin-only activity history and its CSV export.
//
// Recording watch events and Ask AI questions still happens through the
// existing store code; this package only reads and prunes already-recorded
// rows so the SQL has exactly one owner.
package activity

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/admin"
	vidoradb "github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

// RetentionDays is how much history the administrator interface shows.
const RetentionDays = 90

// timestampLayout matches store.FormatTimestamp and Python's isoformat().
const timestampLayout = "2006-01-02T15:04:05.000000+00:00"

var commonFields = []string{
	"id", "type", "owner", "viewer_type", "created_at", "updated_at",
	"status", "video_id", "video_title", "share_id",
}

var detailFields = map[string][]string{
	"watch": {"session_id", "position", "duration", "watch_seconds", "progress", "event_count"},
	"login": {"ip_address", "device_type", "reason", "risk", "_user_agent", "device_fp", "device_signals"},
	"ai": {"operation", "kind", "service_name", "model", "input_tokens",
		"output_tokens", "total_tokens", "duration_ms", "question", "snapshot_time_ms", "answer"},
	// web is a signed-in write in the workspace; api is an AI tool call made
	// through /api/v1 or /mcp (reads included). Both record the action and
	// the object only.
	"web": {"source", "action", "method", "target", "status_code", "ip_address"},
	"api": {"source", "action", "method", "target", "status_code", "token_id", "client_id", "ip_address"},
}

// activityKinds lists the record types in projection order.
var activityKinds = []string{"watch", "login", "ai", "web", "api"}

// allFields is activity._FIELDS: every value the UNION projects for every
// type, each once.
var allFields = func() []string {
	result := append([]string{}, commonFields...)
	for _, kind := range activityKinds {
		for _, field := range detailFields[kind] {
			if !contains(result, field) {
				result = append(result, field)
			}
		}
	}
	return result
}()

var filterFields = []string{
	"owner", "video_title", "id", "video_id", "operation",
	"model", "service_name", "ip_address", "device_type", "device_fp", "status", "question",
	"action", "target", "source",
}

// Service reads the activity history from the management database and records
// explicit playback events.
type Service struct {
	Admin *admin.Service
	// Shares authorizes share viewers; watch recording needs it.
	Shares *share.Service
	// Now supplies the retention boundary and the session-age checks; tests
	// freeze it.
	Now func() time.Time
}

// New builds a Service over the management database.
func New(service *admin.Service) *Service {
	return &Service{Admin: service, Now: time.Now}
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

func (s *Service) retentionStart() string {
	return s.now().AddDate(0, 0, -RetentionDays).Format(timestampLayout)
}

// selectSQL renders activity._select: one alias per field, NULL where the
// source has no value.
func selectSQL(source string, expressions map[string]string) string {
	projected := make([]string, 0, len(allFields))
	for _, field := range allFields {
		expression := "CAST(NULL AS TEXT)"
		switch field {
		case "position", "duration", "watch_seconds", "progress":
			expression = "CAST(NULL AS DOUBLE PRECISION)"
		case "event_count", "input_tokens", "output_tokens", "total_tokens", "duration_ms", "snapshot_time_ms", "status_code":
			expression = "CAST(NULL AS BIGINT)"
		}
		if value, ok := expressions[field]; ok {
			expression = value
		}
		projected = append(projected, expression+" AS "+field)
	}
	return "SELECT " + strings.Join(projected, ", ") + " FROM " + source
}

// sourceSQL renders activity._source: watch rows, login rows and Ask AI rows
// projected into one shape. answerLimit > 0 cuts stored Ask AI answers to that
// many characters (the CSV export), so a large export stays bounded in memory.
func sourceSQL(answerLimit int) string {
	watch := map[string]string{}
	for _, field := range append(append([]string{}, commonFields...), detailFields["watch"]...) {
		switch field {
		case "type", "viewer_type", "progress", "event_count":
			continue
		}
		watch[field] = "w." + field
	}
	watch["type"] = "'watch'"
	watch["owner"] = "CASE WHEN w.owner = '' THEN 'anonymous' ELSE w.owner END"
	watch["viewer_type"] = "CASE WHEN w.owner = '' THEN 'anonymous' ELSE 'account' END"
	watch["progress"] = "CASE WHEN w.position >= w.duration THEN 100.0 ELSE w.position * 100.0 / w.duration END"
	watch["event_count"] = "(SELECT COUNT(*) FROM video_watch_events e WHERE e.activity_id = w.id)"

	login := map[string]string{
		"id": "l.id", "type": "'login'", "owner": "l.email", "viewer_type": "'account'",
		"created_at": "l.created_at", "updated_at": "l.created_at", "status": "l.status",
		"video_id": "''", "video_title": "''", "share_id": "''", "_user_agent": "l.user_agent",
	}
	for _, field := range detailFields["login"] {
		if field != "_user_agent" {
			login[field] = "l." + field
		}
	}

	ai := map[string]string{}
	for _, field := range append([]string{"id", "created_at", "status", "video_id"}, detailFields["ai"]...) {
		switch field {
		case "total_tokens", "question", "snapshot_time_ms", "answer":
			continue
		}
		ai[field] = "a." + field
	}
	ai["type"] = "'ai'"
	ai["viewer_type"] = "a.viewer_type"
	ai["updated_at"] = "a.updated_at"
	ai["owner"] = "a.owner"
	ai["share_id"] = "a.share_id"
	ai["video_title"] = "COALESCE(v.title, a.video_title)"
	ai["question"] = "q.question"
	ai["snapshot_time_ms"] = "q.snapshot_time_ms"
	ai["answer"] = "q.answer"
	if answerLimit > 0 {
		ai["answer"] = "SUBSTR(q.answer, 1, " + strconv.Itoa(answerLimit) + ")"
	}
	ai["total_tokens"] = "CASE WHEN a.input_tokens IS NOT NULL AND a.output_tokens IS NOT NULL " +
		"THEN a.input_tokens + a.output_tokens END"

	operation := func(kind string) map[string]string {
		fields := map[string]string{
			"id": "u.id", "owner": "u.owner", "viewer_type": "'account'",
			"created_at": "u.created_at", "updated_at": "u.created_at",
			"status":      "CASE WHEN u.status_code >= 400 THEN 'failed' ELSE 'success' END",
			"video_id":    "u.video_id",
			"video_title": "COALESCE(uv.title, '')",
			"share_id":    "''",
		}
		fields["type"] = "'" + kind + "'"
		for _, field := range detailFields[kind] {
			fields[field] = "u." + field
		}
		return fields
	}

	parts := []string{
		selectSQL("video_watch_activity w", watch),
		selectSQL("user_login_activity l", login),
		selectSQL("ai_activity a LEFT JOIN videos v ON v.id = a.video_id AND v.owner = a.owner "+
			"LEFT JOIN ai_activity_questions q ON q.activity_id = a.id", ai),
		selectSQL("user_activity_log u LEFT JOIN videos uv ON uv.id = u.video_id AND uv.owner = u.owner "+
			"WHERE u.source = 'web'", operation("web")),
		selectSQL("user_activity_log u LEFT JOIN videos uv ON uv.id = u.video_id AND uv.owner = u.owner "+
			"WHERE u.source <> 'web'", operation("api")),
	}
	return "(" + strings.Join(parts, " UNION ALL ") + ") activity"
}

var source = sourceSQL(0)

// csvAnswerLimit is how much of each Ask AI answer the CSV export carries; the
// full answer stays readable in the console. 10000 rows stay near 30 MB.
const csvAnswerLimit = 1000

var exportSource = sourceSQL(csvAnswerLimit)

// filters builds the WHERE clauses and arguments activity._filters produces.
func (s *Service) filters(query map[string]string) ([]string, []any, error) {
	clauses := []string{"julianday(created_at) >= julianday(?)"}
	args := []any{s.retentionStart()}
	kind := query["type"]
	if kind != "" && !contains(activityKinds, kind) {
		return nil, nil, admin.New(400, "活動類型篩選不正確。")
	}
	for _, field := range []string{"type", "owner", "video_id"} {
		if query[field] == "" {
			continue
		}
		maximum := 64
		if field == "owner" {
			maximum = 320
		}
		value, err := admin.Text(query[field], field, maximum)
		if err != nil {
			return nil, nil, err
		}
		clauses = append(clauses, field+" = ?")
		if field == "owner" {
			value = strings.ToLower(value)
		}
		args = append(args, value)
	}
	var from, to time.Time
	for _, spec := range []struct{ field, comparator string }{{"from", ">="}, {"to", "<"}} {
		value := query[spec.field]
		if value == "" {
			continue
		}
		date, err := parseDate(value)
		if err != nil {
			return nil, nil, err
		}
		boundary := date
		if spec.field == "to" {
			if date.Year() == 9999 && date.Month() == time.December && date.Day() == 31 {
				return nil, nil, admin.New(400, "日期請使用 YYYY-MM-DD（UTC）。")
			}
			boundary = date.AddDate(0, 0, 1)
			to = date
		} else {
			from = date
		}
		clauses = append(clauses, "julianday(created_at) "+spec.comparator+" julianday(?)")
		args = append(args, boundary.Format(timestampLayout))
	}
	if !from.IsZero() && !to.IsZero() && from.After(to) {
		return nil, nil, admin.New(400, "開始日期不可晚於結束日期。")
	}
	if query["q"] != "" {
		parts := make([]string, 0, len(filterFields))
		needle := admin.Like(query["q"])
		for _, field := range filterFields {
			parts = append(parts, vidoradb.LikeText(s.Admin.Store.DB(), field))
			args = append(args, needle)
		}
		clauses = append(clauses, "("+strings.Join(parts, " OR ")+")")
	}
	return clauses, args, nil
}

// parseDate mirrors datetime.strptime with a strict YYYY-MM-DD prefix check.
func parseDate(value string) (time.Time, error) {
	if len(value) != 10 || value[4] != '-' || value[7] != '-' {
		return time.Time{}, admin.New(400, "日期請使用 YYYY-MM-DD（UTC）。")
	}
	for index, character := range value {
		if index == 4 || index == 7 {
			continue
		}
		if character < '0' || character > '9' {
			return time.Time{}, admin.New(400, "日期請使用 YYYY-MM-DD（UTC）。")
		}
	}
	date, err := time.ParseInLocation("2006-01-02", value, time.UTC)
	if err != nil || date.Year() == 0 {
		return time.Time{}, admin.New(400, "日期請使用 YYYY-MM-DD（UTC）。")
	}
	return date, nil
}

// page applies admin._page plus the large-offset guard list_records adds.
func page(query map[string]string, maximum int) (int, int, error) {
	limit, offset, err := admin.Page(query, maximum)
	if err != nil {
		return 0, 0, err
	}
	if offset > 2147483647 {
		return 0, 0, admin.New(400, "分頁參數不正確。")
	}
	return limit, offset, nil
}

// ListRecords is activity.list_records.
func (s *Service) ListRecords(ctx context.Context, actor string, query map[string]string, maximum int) (map[string]any, error) {
	return s.listRecords(ctx, actor, query, maximum, source)
}

func (s *Service) listRecords(ctx context.Context, actor string, query map[string]string, maximum int, source string) (map[string]any, error) {
	if err := s.requireFullAdmin(ctx, actor); err != nil {
		return nil, err
	}
	clauses, args, err := s.filters(query)
	if err != nil {
		return nil, err
	}
	limit, offset, err := page(query, maximum)
	if err != nil {
		return nil, err
	}
	where := " WHERE " + strings.Join(clauses, " AND ")

	db := s.Admin.Store.DB()
	var total int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+source+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := queryMaps(ctx, db, "SELECT * FROM "+source+where+
		" ORDER BY julianday(updated_at) DESC, type, id DESC LIMIT ? OFFSET ?",
		append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		kind, _ := row["type"].(string)
		details, known := detailFields[kind]
		if !known {
			continue
		}
		item := make(map[string]any, len(commonFields)+len(details))
		for _, field := range append(append([]string{}, commonFields...), details...) {
			item[field] = row[field]
		}
		if kind == "login" {
			agent, _ := item["_user_agent"].(string)
			delete(item, "_user_agent")
			item["device"] = store.DescribeAgent(agent).Payload()
			if raw, _ := item["device_signals"].(string); raw != "" {
				signals := map[string]any{}
				if err := json.Unmarshal([]byte(raw), &signals); err == nil {
					item["device_signals"] = signals
				}
			}
		}
		items = append(items, item)
	}
	return map[string]any{
		"items":          items,
		"total":          total,
		"limit":          limit,
		"offset":         offset,
		"retention_days": RetentionDays,
	}, nil
}

// ListWatchEvents is activity.list_watch_events: one watch record's timeline.
func (s *Service) ListWatchEvents(ctx context.Context, actor, identifier string, query map[string]string) (map[string]any, error) {
	if err := s.requireFullAdmin(ctx, actor); err != nil {
		return nil, err
	}
	limit, offset, err := page(query, 200)
	if err != nil {
		return nil, err
	}
	db := s.Admin.Store.DB()
	var id string
	err = db.QueryRowContext(ctx,
		"SELECT id FROM video_watch_activity WHERE id = ? AND julianday(created_at) >= julianday(?)",
		identifier, s.retentionStart()).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, admin.New(404, "找不到有效的觀看紀錄。")
	}
	if err != nil {
		return nil, err
	}
	var total int
	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM video_watch_events WHERE activity_id = ?", identifier).Scan(&total); err != nil {
		return nil, err
	}
	var legacy int
	err = db.QueryRowContext(ctx,
		"SELECT 1 FROM video_watch_events WHERE activity_id = ? AND event = 'snapshot' LIMIT 1",
		identifier).Scan(&legacy)
	hasLegacy := err == nil
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	rows, err := queryMaps(ctx, db,
		"SELECT id, sequence, created_at, received_at, event, position, duration, watch_seconds "+
			"FROM video_watch_events WHERE activity_id = ? ORDER BY julianday(created_at), "+vidoradb.Ordinal(db)+" LIMIT ? OFFSET ?",
		identifier, limit, offset)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	return map[string]any{
		"items":            rows,
		"total":            total,
		"limit":            limit,
		"offset":           offset,
		"history_complete": total > 0 && !hasLegacy,
		"retention_days":   RetentionDays,
	}, nil
}

// ExportCSV is activity.export_csv: at most 10000 rows, spreadsheet-safe, with
// a UTF-8 BOM so Excel reads the Chinese headers correctly.
func (s *Service) ExportCSV(ctx context.Context, actor string, query map[string]string) ([]byte, int, error) {
	copied := make(map[string]string, len(query)+2)
	for key, value := range query {
		copied[key] = value
	}
	copied["limit"] = "10000"
	copied["offset"] = "0"
	result, err := s.listRecords(ctx, actor, copied, 10000, exportSource)
	if err != nil {
		return nil, 0, err
	}
	fields := append([]string{}, commonFields...)
	for _, field := range allFields {
		if field == "_user_agent" || contains(commonFields, field) {
			continue
		}
		fields = append(fields, field)
	}
	fields = append(fields, "browser", "os")

	var builder strings.Builder
	builder.WriteString("\ufeff")
	builder.WriteString(admin.CSVLine(fields))
	items, _ := result["items"].([]map[string]any)
	for _, item := range items {
		row := make(map[string]any, len(item)+2)
		for key, value := range item {
			row[key] = value
		}
		if device, ok := item["device"].(map[string]any); ok {
			for _, key := range []string{"browser", "os"} {
				row[key] = device[key]
			}
		}
		values := make([]string, 0, len(fields))
		for _, field := range fields {
			value := ""
			if raw, ok := row[field]; ok && raw != nil {
				value = spreadsheetValue(raw)
			}
			values = append(values, guardFormula(value))
		}
		builder.WriteString(admin.CSVLine(values))
	}
	// Viewing and exporting are deliberately not audited (owner decision,
	// 2026-12-15): the activity history records what users do, not what
	// administrators read.
	return []byte(builder.String()), intValueOf(result["total"]), nil
}

// Prune deletes watch, Ask AI and user operation rows past the retention
// window.
func (s *Service) Prune(ctx context.Context) (map[string]int, error) {
	counts := map[string]int{}
	for _, table := range []struct{ kind, name string }{
		{"watch", "video_watch_activity"},
		{"ai", "ai_activity"},
		{"operations", "user_activity_log"},
	} {
		affected, err := store.PurgeBatched(ctx, s.Admin.Store.DB(), table.name, "id",
			"julianday(created_at) < julianday(?)", s.retentionStart())
		if err != nil {
			return nil, err
		}
		counts[table.kind] = affected
	}
	return counts, nil
}

func (s *Service) requireFullAdmin(ctx context.Context, actor string) error {
	if s.Admin == nil || s.Admin.Store == nil {
		return admin.New(503, "管理資料庫尚未就緒。")
	}
	if !account.IsFullAdmin(ctx, s.Admin.Store, actor) {
		return admin.New(403, "只有完整管理員可以檢視使用者活動紀錄。")
	}
	return nil
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// queryMaps scans arbitrary SELECT * rows into JSON-ready maps.
func queryMaps(ctx context.Context, db *sql.DB, query string, args ...any) ([]map[string]any, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for index := range values {
			pointers[index] = &values[index]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		item := make(map[string]any, len(columns))
		for index, column := range columns {
			if raw, ok := values[index].([]byte); ok {
				item[column] = string(raw)
			} else {
				item[column] = values[index]
			}
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// spreadsheetValue renders a value the way Python's str() does, so the CSV is
// byte-identical for the numeric columns activity exposes.
func spreadsheetValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		if math.Abs(typed) < 1e16 && math.Trunc(typed) == typed {
			return strconv.FormatFloat(typed, 'f', 1, 64)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case nil:
		return ""
	default:
		return fmt.Sprint(typed)
	}
}

// guardFormula mirrors the spreadsheet-injection guard in activity.export_csv,
// which strips leading whitespace before testing the first character.
func guardFormula(value string) string {
	trimmed := strings.TrimLeftFunc(value, unicode.IsSpace)
	if trimmed != "" && strings.ContainsRune("=+-@", []rune(trimmed)[0]) {
		return "'" + value
	}
	if strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") || strings.HasPrefix(value, "\n") {
		return "'" + value
	}
	return value
}

func intValueOf(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	default:
		return 0
	}
}

// ownKinds are the record types a user may read about themselves.
var ownKinds = []string{"web", "api", "ai"}

// ownFields is what a user sees of their own records: never another
// account's data, and no administrator-only device fingerprints.
var ownFields = map[string][]string{
	"web": {"source", "action", "method", "target", "status_code", "ip_address"},
	"api": {"source", "action", "method", "target", "status_code", "token_id", "client_id", "ip_address"},
	"ai":  {"operation", "model", "question", "answer", "snapshot_time_ms"},
}

// OwnRecords lists the signed-in user's own operations, AI tool calls and
// Ask AI questions (with answers) from the last 90 days, newest first.
// The owner comes from the verified session, never from the query.
func (s *Service) OwnRecords(ctx context.Context, owner string, query map[string]string) (map[string]any, error) {
	if s.Admin == nil || s.Admin.Store == nil {
		return nil, admin.New(503, "活動紀錄尚未就緒。")
	}
	owner = strings.ToLower(strings.TrimSpace(owner))
	if owner == "" {
		return nil, admin.New(401, "請先登入。")
	}
	// The own view shows Ask AI questions, not every background AI usage row
	// (transcription, summaries): those carry no question and stay in the
	// admin view.
	clauses := []string{"julianday(created_at) >= julianday(?)", "owner = ?", "viewer_type = 'account'",
		"(type <> 'ai' OR question IS NOT NULL)"}
	args := []any{s.retentionStart(), owner}
	kind := query["type"]
	switch {
	case kind == "":
		clauses = append(clauses, "type IN ('web', 'api', 'ai')")
	case contains(ownKinds, kind):
		clauses = append(clauses, "type = ?")
		args = append(args, kind)
	default:
		return nil, admin.New(400, "活動類型篩選不正確。")
	}
	limit, offset, err := page(query, 100)
	if err != nil {
		return nil, err
	}
	where := " WHERE " + strings.Join(clauses, " AND ")
	db := s.Admin.Store.DB()
	var total int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+source+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := queryMaps(ctx, db, "SELECT * FROM "+source+where+
		" ORDER BY julianday(created_at) DESC, id DESC LIMIT ? OFFSET ?",
		append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		kind, _ := row["type"].(string)
		details, known := ownFields[kind]
		if !known {
			continue
		}
		item := map[string]any{}
		for _, field := range append([]string{"id", "type", "created_at", "status", "video_id", "video_title"}, details...) {
			item[field] = row[field]
		}
		items = append(items, item)
	}
	return map[string]any{
		"items":          items,
		"total":          total,
		"limit":          limit,
		"offset":         offset,
		"retention_days": RetentionDays,
	}, nil
}
