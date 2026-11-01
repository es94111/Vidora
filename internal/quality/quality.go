// Package quality reports bounded, request-weighted quality analytics over the
// retained ai_usage telemetry.
package quality

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/admin"
)

const (
	// MaxRecords caps the sampled rows so a wide range stays a small query.
	MaxRecords = 100000
	// MaxGroups caps the groups in one report; the rows beyond it are counted
	// in omitted_completed_attempts instead of being silently dropped.
	MaxGroups = 500
	// maxDays is the widest range the report accepts, end exclusive.
	maxDays = 93
)

const coverage = "Retained ai_usage only; deleted telemetry is unavailable. " +
	"Newest requests selected if sample limit is reached."

// Service runs reports against the telemetry table. Now is injectable so the
// default range is reproducible in tests.
type Service struct {
	DB  *sql.DB
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// date parses the exact YYYY-MM-DD form the UI sends. Python checks
// date.fromisoformat's round trip, which also rejects compact, week and
// ordinal spellings; only the calendar form survives.
func date(value any, label string) (time.Time, error) {
	text, ok := value.(string)
	if !ok || len(text) != 10 || text[4] != '-' || text[7] != '-' {
		return time.Time{}, admin.New(400, label+" must be YYYY-MM-DD")
	}
	result, err := time.Parse("2006-01-02", text)
	if err != nil || result.Format("2006-01-02") != text {
		return time.Time{}, admin.New(400, label+" must be YYYY-MM-DD")
	}
	return result, nil
}

// text is admin._text: a required, control-free, trimmed string of at most
// 160 runes.
func text(value any, label string) (string, error) {
	raw, ok := value.(string)
	if !ok || hasControl(raw) {
		return "", admin.New(400, label+"格式不正確。")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len([]rune(trimmed)) > 160 {
		return "", admin.New(400, label+"不可空白且最多 160 個字元。")
	}
	return trimmed, nil
}

func hasControl(value string) bool {
	for _, char := range value {
		if char < 32 {
			return true
		}
	}
	return false
}

// filter reads an optional string filter. Only the keys the Python report
// understands can reach text(), which rejects non-strings.
func filter(filters map[string]any, key string) (string, bool, error) {
	value, ok := filters[key]
	if !ok {
		return "", false, nil
	}
	parsed, err := text(value, key)
	if err != nil {
		return "", false, err
	}
	return parsed, true, nil
}

type group struct {
	serviceID   string
	serviceName string
	model       string
	kind        string
	successes   int
	failures    int
	durations   []int64
	invalid     int
}

// Report aggregates one UTC date range. Rates use every completed attempt,
// latency only nonnegative integer milliseconds, and a large range samples the
// newest MaxRecords requests.
func (s *Service) Report(ctx context.Context, filters map[string]any) (map[string]any, error) {
	if filters == nil {
		filters = map[string]any{}
	}
	endValue, ok := filters["end"]
	if !ok {
		endValue = s.now().AddDate(0, 0, 1).Format("2006-01-02")
	}
	end, err := date(endValue, "end")
	if err != nil {
		return nil, err
	}
	startValue, ok := filters["start"]
	if !ok {
		startValue = clampStart(end).Format("2006-01-02")
	}
	start, err := date(startValue, "start")
	if err != nil {
		return nil, err
	}
	if days := int(end.Sub(start).Hours() / 24); days <= 0 || days > maxDays {
		return nil, admin.New(400, "Date range must be 1–93 days")
	}
	where := []string{"created_at >= ?", "created_at < ?"}
	args := []any{
		start.Format("2006-01-02") + "T00:00:00",
		end.Format("2006-01-02") + "T00:00:00",
	}
	for _, key := range []string{"service_id", "model", "kind"} {
		value, present, err := filter(filters, key)
		if err != nil {
			return nil, err
		}
		if !present {
			continue
		}
		if key == "kind" && value != "chat" && value != "transcription" {
			return nil, admin.New(400, "Invalid kind")
		}
		where = append(where, key+"=?")
		args = append(args, value)
	}
	clause := strings.Join(where, " AND ")
	var matched int
	query := "SELECT COUNT(*) FROM ai_usage WHERE " + clause
	if err := s.DB.QueryRowContext(ctx, query, args...).Scan(&matched); err != nil {
		return nil, err
	}
	query = "SELECT service_id, service_name, model, kind, status, duration_ms FROM ai_usage WHERE " +
		clause + " ORDER BY created_at DESC, id DESC LIMIT ?"
	rows, err := s.DB.QueryContext(ctx, query, append(append([]any{}, args...), MaxRecords)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type record struct {
		serviceID   string
		serviceName string
		model       string
		kind        string
		status      string
		duration    any
	}
	records := []record{}
	for rows.Next() {
		var item record
		if err := rows.Scan(&item.serviceID, &item.serviceName, &item.model, &item.kind,
			&item.status, &item.duration); err != nil {
			return nil, err
		}
		records = append(records, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var oldest any
	if err := s.DB.QueryRowContext(ctx, "SELECT MIN(created_at) FROM ai_usage").Scan(&oldest); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		oldest = nil
	}
	groups := map[groupKey]*group{}
	order := []groupKey{}
	excluded := map[string]int{"running": 0, "blocked": 0, "other_status": 0, "invalid_duration": 0}
	omitted := 0
	for _, item := range records {
		if item.status != "success" && item.status != "error" {
			switch item.status {
			case "running", "blocked":
				excluded[item.status]++
			default:
				excluded["other_status"]++
			}
			continue
		}
		key := groupKey{item.serviceID, item.serviceName, item.model, item.kind}
		current, exists := groups[key]
		if !exists {
			if len(groups) >= MaxGroups {
				omitted++
				continue
			}
			current = &group{serviceID: key.serviceID, serviceName: key.serviceName,
				model: key.model, kind: key.kind}
			groups[key] = current
			order = append(order, key)
		}
		if item.status == "success" {
			current.successes++
		} else {
			current.failures++
		}
		if duration, ok := item.duration.(int64); ok && duration >= 0 {
			current.durations = append(current.durations, duration)
		} else {
			current.invalid++
			excluded["invalid_duration"]++
		}
	}
	sort.Slice(order, func(left, right int) bool { return order[left].less(order[right]) })
	items := make([]map[string]any, 0, len(order))
	for _, key := range order {
		current := groups[key]
		sort.Slice(current.durations, func(left, right int) bool {
			return current.durations[left] < current.durations[right]
		})
		sample := len(current.durations)
		var average, p95 any
		if sample != 0 {
			total := int64(0)
			for _, duration := range current.durations {
				total += duration
			}
			average = float64(total) / float64(sample)
			p95 = current.durations[int(math.Ceil(float64(sample)*.95))-1]
		}
		completed := current.successes + current.failures
		var rate any
		if completed != 0 {
			rate = float64(current.successes) / float64(completed)
		}
		items = append(items, map[string]any{
			"service_id":         current.serviceID,
			"service_name":       current.serviceName,
			"model":              current.model,
			"kind":               current.kind,
			"successes":          current.successes,
			"failures":           current.failures,
			"invalid_durations":  current.invalid,
			"completed_attempts": completed,
			"success_rate":       rate,
			"latency_samples":    sample,
			"average_ms":         average,
			"p95_ms":             p95,
		})
	}
	return map[string]any{
		"items":                      items,
		"start":                      start.Format("2006-01-02"),
		"end":                        end.Format("2006-01-02"),
		"timezone":                   "UTC",
		"matched_records":            matched,
		"sampled_records":            len(records),
		"sample_limit":               MaxRecords,
		"sampled":                    matched > len(records),
		"group_limit":                MaxGroups,
		"omitted_completed_attempts": omitted,
		"excluded":                   excluded,
		"oldest_retained_at":         oldest,
		"coverage":                   coverage,
		"p95_method":                 "nearest_rank",
		"success_rate_unit":          "fraction",
	}, nil
}

type groupKey struct {
	serviceID   string
	serviceName string
	model       string
	kind        string
}

func (k groupKey) less(other groupKey) bool {
	if k.serviceID != other.serviceID {
		return k.serviceID < other.serviceID
	}
	if k.serviceName != other.serviceName {
		return k.serviceName < other.serviceName
	}
	if k.model != other.model {
		return k.model < other.model
	}
	return k.kind < other.kind
}

// clampStart subtracts the 30 day default window, stopping at 0001-01-01 like
// date.fromordinal(max(1, ...)).
func clampStart(end time.Time) time.Time {
	first := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, -30)
	if start.Before(first) {
		return first
	}
	return start
}
