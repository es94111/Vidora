package admin

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// LogTables maps an export kind to its table.
var LogTables = map[string]string{"usage": "ai_usage", "errors": "service_errors", "audit": "admin_audit"}

const (
	// UsageGroupVideo is the only grouping the usage log supports.
	UsageGroupVideo = "video"
	// UsageNoVideo is the sentinel the client sends for rows with no video.
	UsageNoVideo = "__none__"
)

var jobColumns = "j.id, j.video_id, j.owner, v.title AS video_title, j.kind, j.status, j.step, " +
	"j.progress, j.attempt, j.error, j.created_at, j.updated_at"

var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func (s *Service) filters(kind string, query map[string]string) ([]string, []any, error) {
	columns := map[string][]string{
		"usage":  {"owner", "kind", "status", "service_id", "operation"},
		"errors": {"owner", "source", "service_id", "operation"},
		"audit":  {},
		"jobs":   {"owner", "status"},
	}[kind]
	clauses := []string{}
	args := []any{}
	prefix := ""
	if kind == "jobs" {
		prefix = "j."
	}
	for _, name := range columns {
		if value := query[name]; value != "" {
			clauses = append(clauses, prefix+name+" = ?")
			args = append(args, truncateRunes(value, 254))
		}
	}
	if kind == "usage" || kind == "errors" {
		// The event code a user quotes ("EVT-1A2B3C4D") is the row id's
		// prefix; the same code finds a failure in either log.
		if value := query["event"]; value != "" {
			eventPrefix, ok := ParseEventPrefix(value)
			if !ok {
				return nil, nil, New(400, "事件編號格式不正確。")
			}
			clauses = append(clauses, "id LIKE ?")
			args = append(args, eventPrefix+"%")
		}
	}
	if kind == "errors" {
		if resolved, ok := query["resolved"]; ok && resolved != "" {
			switch resolved {
			case "0", "1", "true", "false":
			default:
				return nil, nil, New(400, "錯誤處理狀態不正確。")
			}
			value := 0
			if resolved == "1" || resolved == "true" {
				value = 1
			}
			clauses = append(clauses, "resolved = ?")
			args = append(args, value)
		}
	}
	var from, to time.Time
	for _, pair := range [][2]string{{"from", ">="}, {"to", "<"}} {
		name, comparator := pair[0], pair[1]
		value := query[name]
		if value == "" {
			continue
		}
		if !datePattern.MatchString(value) {
			return nil, nil, New(400, "日期請使用 YYYY-MM-DD（UTC）。")
		}
		stamp, err := time.ParseInLocation("2006-01-02", value, time.UTC)
		if err != nil {
			return nil, nil, New(400, "日期請使用 YYYY-MM-DD（UTC）。")
		}
		if name == "from" {
			from = stamp
		} else {
			to = stamp
			stamp = stamp.AddDate(0, 0, 1)
		}
		clauses = append(clauses, prefix+"created_at "+comparator+" ?")
		args = append(args, pythonISO(stamp))
	}
	if !from.IsZero() && !to.IsZero() && from.After(to) {
		return nil, nil, New(400, "開始日期不可晚於結束日期。")
	}
	if kind == "usage" {
		if value, ok := query["video_id"]; ok {
			if len(value) > 64 {
				return nil, nil, New(400, "影片 ID 不正確。")
			}
			if value == UsageNoVideo {
				value = ""
			}
			clauses = append(clauses, "video_id = ?")
			args = append(args, value)
		}
	}
	if needle := query["q"]; needle != "" {
		fields := map[string][]string{
			"usage":  {"owner", "model", "operation", "service_name", "id", "video_id"},
			"errors": {"message", "operation", "owner", "id"},
			"audit":  {"actor", "action", "target", "detail"},
			"jobs":   {"j.owner", "j.id", "v.title", "j.kind"},
		}[kind]
		parts := make([]string, 0, len(fields))
		for _, field := range fields {
			parts = append(parts, db.LikeText(s.Store.DB(), field))
			args = append(args, Like(needle))
		}
		clauses = append(clauses, "("+strings.Join(parts, " OR ")+")")
	}
	return clauses, args, nil
}

func pythonISO(value time.Time) string {
	text := value.UTC().Format("2006-01-02T15:04:05.000000")
	if text[len(text)-7:] == ".000000" {
		text = text[:len(text)-7]
	}
	return text + "+00:00"
}

// UsageGroups mirrors admin.usage_groups.
func (s *Service) UsageGroups(ctx context.Context, query map[string]string) (map[string]any, error) {
	clauses, args, err := s.filters("usage", query)
	if err != nil {
		return nil, err
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	limit, offset, err := Page(query, 100)
	if err != nil {
		return nil, err
	}
	var groups, events int
	if err := s.Store.DB().QueryRowContext(ctx,
		"SELECT COUNT(DISTINCT video_id) FROM (SELECT video_id FROM ai_usage"+where+" ORDER BY created_at DESC LIMIT 100000)", args...).Scan(&groups); err != nil {
		return nil, err
	}
	if err := s.Store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM (SELECT 1 FROM ai_usage"+where+" ORDER BY created_at DESC LIMIT 100000)", args...).Scan(&events); err != nil {
		return nil, err
	}
	rows, err := queryMaps(ctx, s.Store.DB(),
		"SELECT video_id, COUNT(*) AS events, SUM(CASE WHEN status = 'success' THEN 1 ELSE 0 END) AS successes, "+
			"SUM(CASE WHEN status = 'error' THEN 1 ELSE 0 END) AS errors, MIN(created_at) AS first_at, MAX(created_at) AS last_at, "+
			"(SELECT title FROM videos WHERE videos.id = ai_usage.video_id) AS video_title "+
			"FROM (SELECT * FROM ai_usage"+where+" ORDER BY created_at DESC LIMIT 100000) AS ai_usage GROUP BY video_id "+
			"ORDER BY last_at DESC, video_id DESC LIMIT ? OFFSET ?",
		append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": rows, "total": groups, "events": events,
		"limit": limit, "offset": offset, "grouped_by": UsageGroupVideo}, nil
}

// ListRecords pages one of the four operational logs.
func (s *Service) ListRecords(ctx context.Context, kind string, query map[string]string, maximum int) (map[string]any, error) {
	if kind == "usage" {
		if group, ok := query["group"]; ok {
			if group != UsageGroupVideo {
				return nil, New(400, "分組方式不正確。")
			}
			return s.UsageGroups(ctx, query)
		}
	}
	clauses, args, err := s.filters(kind, query)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	var total, limit, offset int
	if kind == "jobs" {
		rows, total, limit, offset, err = s.list(ctx, jobColumns, nil,
			"processing_jobs j JOIN videos v ON v.id = j.video_id", clauses, args, query,
			"j.created_at DESC, j.id DESC", maximum)
	} else {
		rows, total, limit, offset, err = s.list(ctx, "*", nil, LogTables[kind], clauses, args, query,
			"created_at DESC, id DESC", maximum)
	}
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		for _, field := range []string{"message", "error", "detail"} {
			if value, ok := row[field]; ok {
				row[field] = store.Redact(stringValue(value))
			}
		}
	}
	return map[string]any{"items": rows, "total": total, "limit": limit, "offset": offset}, nil
}

// ResolveError flips one service error's resolved flag.
func (s *Service) ResolveError(ctx context.Context, actor, errorID string, resolved any) (map[string]any, error) {
	value, err := Boolean(resolved, "處理狀態")
	if err != nil {
		return nil, err
	}
	err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		result, execErr := tx.ExecContext(ctx,
			"UPDATE service_errors SET resolved = ? WHERE id = ?", value, errorID)
		if execErr != nil {
			return execErr
		}
		affected, execErr := result.RowsAffected()
		if execErr != nil {
			return execErr
		}
		if affected == 0 {
			return New(404, "找不到錯誤紀錄。")
		}
		action := "error.reopen"
		if value == 1 {
			action = "error.resolve"
		}
		return Audit(ctx, tx, actor, action, errorID, "")
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"resolved": value == 1}, nil
}

// JobLogs returns one job's events, redacting every credential it can find.
func (s *Service) JobLogs(ctx context.Context, jobID string, query map[string]string) (map[string]any, error) {
	limit, offset, err := Page(query, 100)
	if err != nil {
		return nil, err
	}
	after := 0
	if raw, ok := query["after"]; ok {
		value, convErr := strconv.Atoi(raw)
		if convErr != nil {
			return nil, New(400, "日誌游標不正確。")
		}
		after = max(value, 0)
	}
	var exists int
	err = s.Store.DB().QueryRowContext(ctx, "SELECT 1 FROM processing_jobs WHERE id = ?", jobID).Scan(&exists)
	if err == sql.ErrNoRows {
		return nil, New(404, "找不到工作。")
	}
	if err != nil {
		return nil, err
	}
	rows, total, limitValue, offsetValue, err := s.list(ctx,
		"id, level, stage, message, created_at", nil, "job_events",
		[]string{"job_id = ?", "id > ?"}, []any{jobID, after},
		map[string]string{"limit": fmt.Sprint(limit), "offset": fmt.Sprint(offset)}, "id ASC", 100)
	if err != nil {
		return nil, err
	}
	redact := s.CredentialRedactor(ctx)
	for _, row := range rows {
		row["message"] = redact(stringValue(row["message"]))
	}
	return map[string]any{"items": rows, "total": total, "limit": limitValue, "offset": offsetValue}, nil
}

// ExportCSV renders one log as CSV, neutralising spreadsheet formulas.
func (s *Service) ExportCSV(ctx context.Context, actor, kind string, query map[string]string) ([]byte, int, error) {
	if _, ok := LogTables[kind]; !ok {
		return nil, 0, New(404, "不支援此匯出類型。")
	}
	copied := map[string]string{}
	for key, value := range query {
		if key != "group" {
			copied[key] = value
		}
	}
	copied["limit"] = "10000"
	copied["offset"] = "0"
	result, err := s.ListRecords(ctx, kind, copied, 10000)
	if err != nil {
		return nil, 0, err
	}
	fields := map[string][]string{
		"usage":  {"id", "owner", "service_name", "kind", "model", "operation", "status", "input_tokens", "output_tokens", "duration_ms", "video_id", "job_id", "generation_id", "segment_ref", "request_id", "provider_request_id", "upstream_status", "error_code", "reported_chars", "estimated_chars", "error", "created_at"},
		"errors": {"id", "owner", "source", "operation", "service_id", "job_id", "video_id", "message", "resolved", "created_at"},
		"audit":  {"id", "actor", "action", "target", "detail", "created_at"},
	}[kind]
	var builder strings.Builder
	builder.WriteString("\ufeff")
	builder.WriteString(CSVLine(fields))
	items, _ := result["items"].([]map[string]any)
	for _, row := range items {
		values := make([]string, 0, len(fields))
		for _, field := range fields {
			value := ""
			if raw, ok := row[field]; ok && raw != nil {
				value = stringValue(raw)
			}
			if value != "" && (strings.ContainsRune("=+-@", rune(value[0])) ||
				strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") || strings.HasPrefix(value, "\n")) {
				value = "'" + value
			}
			values = append(values, value)
		}
		builder.WriteString(CSVLine(values))
	}
	if err := Audit(ctx, s.Store.DB(), actor, "logs.export", kind,
		fmt.Sprintf("rows=%d; max=10000", len(items))); err != nil {
		return nil, 0, err
	}
	return []byte(builder.String()), int(numberValue(result["total"])), nil
}

// CSVLine renders one CRLF-terminated CSV record, quoting only when needed.
func CSVLine(values []string) string {
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		if strings.ContainsAny(value, ",\"\r\n") {
			value = `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
		}
		quoted = append(quoted, value)
	}
	return strings.Join(quoted, ",") + "\r\n"
}
