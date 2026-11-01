package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/costs"
)

var scenarioNow = time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)

func scenarioSettings(t *testing.T, overrides map[string]any) Settings {
	t.Helper()
	settings := Settings(Defaults())
	for key, value := range overrides {
		settings[key] = value
	}
	return settings
}

func clearAlerts(t *testing.T, ctx context.Context, handle *sql.DB) {
	t.Helper()
	for _, statement := range []string{
		"DELETE FROM ai_usage", "DELETE FROM processing_jobs", "DELETE FROM videos",
		"DELETE FROM admin_users", "DELETE FROM ai_monthly_usage",
		"DELETE FROM api_rate_limit_events", "DELETE FROM user_login_activity",
		"DELETE FROM admin_alerts",
	} {
		if _, err := handle.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func seedFailure(t *testing.T, ctx context.Context, handle *sql.DB, statuses []string, minutes int) {
	t.Helper()
	created := pythonISO(scenarioNow.Add(-time.Duration(minutes) * time.Minute))
	for index, status := range statuses {
		if _, err := handle.ExecContext(ctx, `INSERT INTO ai_usage
            (id,owner,service_id,service_name,kind,model,operation,status,created_at,finished_at)
            VALUES (?,?,?,?,?,?,?,?,?,?)`,
			fmt.Sprintf("usage-%d", index), "owner@example.com", "svc", "Service", "summary",
			"m", "summary", status, created, created); err != nil {
			t.Fatalf("seed usage: %v", err)
		}
	}
}

func seedJobs(t *testing.T, ctx context.Context, handle *sql.DB, rows [][2]any) {
	t.Helper()
	for index, row := range rows {
		updated := pythonISO(scenarioNow.Add(-time.Duration(row[1].(int)) * time.Minute))
		if _, err := handle.ExecContext(ctx,
			"INSERT INTO videos (id,title,settings_json,created_at) VALUES (?,?,?,?)",
			fmt.Sprintf("video-%d", index), "Video", "{}", updated); err != nil {
			t.Fatalf("seed video: %v", err)
		}
		if _, err := handle.ExecContext(ctx, `INSERT INTO processing_jobs
            (id,video_id,status,step,created_at,updated_at) VALUES (?,?,?,?,?,?)`,
			fmt.Sprintf("job-%d", index), fmt.Sprintf("video-%d", index), row[0], "download",
			updated, updated); err != nil {
			t.Fatalf("seed job: %v", err)
		}
	}
}

type account struct {
	email    string
	enabled  int
	limit    any
	requests any
}

func seedAccounts(t *testing.T, ctx context.Context, handle *sql.DB, rows []account) {
	t.Helper()
	stamp := pythonISO(scenarioNow)
	for _, row := range rows {
		if _, err := handle.ExecContext(ctx, `INSERT INTO admin_users
            (email,display_name,enabled,source,monthly_limit,created_at,updated_at)
            VALUES (?,?,?,'database',?,?,?)`,
			row.email, "", row.enabled, row.limit, stamp, stamp); err != nil {
			t.Fatalf("seed account: %v", err)
		}
		if row.requests != nil {
			if _, err := handle.ExecContext(ctx,
				"INSERT INTO ai_monthly_usage (owner,month,requests) VALUES (?,?,?)",
				row.email, scenarioNow.Format("2006-01"), row.requests); err != nil {
				t.Fatalf("seed usage month: %v", err)
			}
		}
	}
}

func seedRateLimit(t *testing.T, ctx context.Context, handle *sql.DB, rows [][3]any) {
	t.Helper()
	for index, row := range rows {
		created := pythonISO(scenarioNow.Add(-time.Duration(row[2].(int)) * time.Minute))
		if _, err := handle.ExecContext(ctx, `INSERT INTO api_rate_limit_events
            (id,category,actor,peer,path,outcome,created_at) VALUES (?,?,?,?,?,?,?)`,
			fmt.Sprintf("event-%d", index), "download", row[1], "", "/api", row[0], created); err != nil {
			t.Fatalf("seed rate limit: %v", err)
		}
	}
}

func seedLogin(t *testing.T, ctx context.Context, handle *sql.DB, rows [][3]any) {
	t.Helper()
	for index, row := range rows {
		created := pythonISO(scenarioNow.Add(-time.Duration(row[2].(int)) * time.Minute))
		flags, err := json.Marshal(row[1])
		if err != nil {
			t.Fatalf("marshal flags: %v", err)
		}
		if _, err := handle.ExecContext(ctx, `INSERT INTO user_login_activity
            (id,email,created_at,status,risk,flags) VALUES (?,?,?,'success',?,?)`,
			fmt.Sprintf("login-%d", index), "owner@example.com", created, row[0],
			string(flags)); err != nil {
			t.Fatalf("seed login: %v", err)
		}
	}
}

func repeated[T any](value T, count int) []T {
	result := make([]T, count)
	for index := range result {
		result[index] = value
	}
	return result
}

// TestCollectMatchesPython replays every fixture case with the same seed and
// compares the candidate tuples and evaluated set.
func TestCollectMatchesPython(t *testing.T) {
	fixture := loadGolden(t)
	type expectation struct {
		candidates []candidate
		evaluated  []string
	}
	expected := map[string]expectation{}
	for _, item := range fixture.Collect {
		candidates := make([]candidate, 0, len(item.Candidates))
		for _, raw := range item.Candidates {
			candidates = append(candidates, candidate{key: raw.Key, kind: raw.Kind,
				title: raw.Title, message: raw.Message, severity: raw.Severity,
				metadata: raw.Metadata})
		}
		expected[item.Name] = expectation{candidates: candidates, evaluated: item.Evaluated}
	}
	ctx := context.Background()
	handle := goldenDB(t)
	service := New(handle)
	cases := []struct {
		name      string
		overrides map[string]any
		seed      func()
		before    func()
	}{
		{"failure-under-min", nil, func() {
			seedFailure(t, ctx, handle, append(repeated("success", 8), "error"), 5)
		}, nil},
		{"failure-at-threshold", nil, func() {
			seedFailure(t, ctx, handle, append(repeated("success", 8), repeated("error", 2)...), 5)
		}, nil},
		{"failure-below-threshold", nil, func() {
			seedFailure(t, ctx, handle, append(repeated("success", 9), "error"), 5)
		}, nil},
		{"failure-disabled", map[string]any{"failure_enabled": false}, func() {
			seedFailure(t, ctx, handle, repeated("error", 10), 5)
		}, nil},
		{"failure-old-samples", nil, func() {
			seedFailure(t, ctx, handle, repeated("error", 10), 120)
		}, nil},
		{"stuck-none", nil, func() {
			seedJobs(t, ctx, handle, [][2]any{{"succeeded", 90}, {"queued", 5}})
		}, nil},
		{"stuck-two", nil, func() {
			seedJobs(t, ctx, handle, [][2]any{{"queued", 45}, {"running", 90}, {"running", 5}})
		}, nil},
		{"stuck-disabled", map[string]any{"stuck_enabled": false}, func() {
			seedJobs(t, ctx, handle, [][2]any{{"queued", 90}})
		}, nil},
		{"quota-under", nil, func() {
			seedAccounts(t, ctx, handle, []account{
				{"a@example.com", 1, 100, 50}, {"b@example.com", 1, nil, 5},
				{"c@example.com", 0, 100, 100}})
		}, nil},
		{"quota-warning", nil, func() {
			seedAccounts(t, ctx, handle, []account{
				{"a@example.com", 1, 100, 80}, {"b@example.com", 1, 100, 10}})
		}, nil},
		{"quota-exceeded", nil, func() {
			seedAccounts(t, ctx, handle, []account{{"a@example.com", 1, 100, 120}})
		}, nil},
		{"quota-zero-limit", nil, func() {
			seedAccounts(t, ctx, handle, []account{{"a@example.com", 1, 0, nil}})
		}, nil},
		{"quota-disabled", map[string]any{"quota_enabled": false}, func() {
			seedAccounts(t, ctx, handle, []account{{"a@example.com", 1, 100, 100}})
		}, nil},
		{"rate-limit-below", nil, func() {
			seedRateLimit(t, ctx, handle, repeated([3]any{"blocked", "a", 1}, 9))
		}, nil},
		{"rate-limit-hit", nil, func() {
			rows := append(repeated([3]any{"blocked", "a", 1}, 6), repeated([3]any{"blocked", "b", 14}, 4)...)
			rows = append(rows, [3]any{"blocked", "c", 20}, [3]any{"allowed", "a", 1})
			seedRateLimit(t, ctx, handle, rows)
		}, nil},
		{"rate-limit-disabled", map[string]any{"rate_limit_enabled": false}, func() {
			seedRateLimit(t, ctx, handle, repeated([3]any{"blocked", "a", 1}, 20))
		}, nil},
		{"login-risk-none", nil, func() {
			seedLogin(t, ctx, handle, [][3]any{{"normal", []any{}, 1}})
		}, nil},
		{"login-risk-travel", nil, func() {
			seedLogin(t, ctx, handle, [][3]any{
				{"high", []any{"impossible_travel", "new_device"}, 2},
				{"high", []any{"new_network"}, 3}, {"warning", []any{}, 4}})
		}, nil},
		{"login-risk-flag", nil, func() {
			seedLogin(t, ctx, handle, [][3]any{{"high", []any{"new_device"}, 5}})
		}, nil},
		{"login-risk-disabled", map[string]any{"login_risk_enabled": false}, func() {
			seedLogin(t, ctx, handle, [][3]any{{"high", []any{"impossible_travel"}, 1}})
		}, nil},
		{"diagnostic-rate-limit", nil, nil, func() {
			if _, err := handle.ExecContext(ctx,
				"ALTER TABLE api_rate_limit_events RENAME TO tmp_rate_limit_events"); err != nil {
				t.Fatalf("rename rate limit: %v", err)
			}
		}},
	}
	for _, item := range cases {
		clearAlerts(t, ctx, handle)
		if item.seed != nil {
			item.seed()
		}
		if item.before != nil {
			item.before()
		}
		settings := scenarioSettings(t, item.overrides)
		candidates, evaluated := service.collect(ctx, handle, settings, scenarioNow)
		if item.before != nil {
			if _, err := handle.ExecContext(ctx,
				"ALTER TABLE tmp_rate_limit_events RENAME TO api_rate_limit_events"); err != nil {
				t.Fatalf("restore rate limit: %v", err)
			}
		}
		want, ok := expected[item.name]
		if !ok {
			t.Fatalf("%s: fixture case missing", item.name)
		}
		equalJSON(t, item.name+" candidates", want.candidates, candidates)
		evaluatedNames := make([]string, 0, len(evaluated))
		for name := range evaluated {
			evaluatedNames = append(evaluatedNames, name)
		}
		sort.Strings(evaluatedNames)
		if strings.Join(evaluatedNames, ",") != strings.Join(want.evaluated, ",") {
			t.Fatalf("%s: evaluated want %v got %v", item.name, want.evaluated, evaluatedNames)
		}
	}
}

// recordingSender captures attempts instead of opening a socket.
type recordingSender struct {
	mu       sync.Mutex
	payloads [][]byte
	headers  []map[string]string
	targets  []string
	fails    bool
}

func (s *recordingSender) Send(_ context.Context, target string, body []byte, headers map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.payloads = append(s.payloads, append([]byte(nil), body...))
	s.headers = append(s.headers, headers)
	s.targets = append(s.targets, target)
	if s.fails {
		return errors.New("boom")
	}
	return nil
}

func (s *recordingSender) attempts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.payloads)
}

func enabledService(t *testing.T) (*Service, *recordingSender) {
	t.Helper()
	handle := goldenDB(t)
	ctx := context.Background()
	sender := &recordingSender{}
	service := New(handle)
	service.Sender = sender
	service.Getenv = func(name string) string {
		if name == "VIDORA_ALERT_WEBHOOK_SECRET" {
			return fixtureSecret
		}
		return ""
	}
	patch := map[string]any{"webhook_enabled": true, "webhook_url": "https://example.com/hook",
		"failure_lookback_minutes": 10080}
	if _, err := Save(ctx, handle, "tester", patch); err != nil {
		t.Fatalf("enable webhook: %v", err)
	}
	return service, sender
}

func alertRow(t *testing.T, ctx context.Context, handle *sql.DB, key string) Item {
	t.Helper()
	item, err := scanItem(handle.QueryRowContext(ctx,
		"SELECT "+itemColumns+" FROM admin_alerts WHERE dedup_key=?", key))
	if err != nil {
		t.Fatalf("load alert %s: %v", key, err)
	}
	return item
}

func TestEvaluateDeduplicatesWithinCooldown(t *testing.T) {
	service, _ := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	first, err := service.Evaluate(ctx, scenarioNow)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if first["evaluated"] != 1 {
		t.Fatalf("expected one candidate, got %v", first)
	}
	item := alertRow(t, ctx, service.DB, "failure")
	if item.Occurrences != 1 || item.WebhookState != "pending" {
		t.Fatalf("unexpected first row: %+v", item)
	}
	if _, err := service.Evaluate(ctx, scenarioNow.Add(time.Minute)); err != nil {
		t.Fatalf("evaluate again: %v", err)
	}
	if second := alertRow(t, ctx, service.DB, "failure"); second.Occurrences != 1 {
		t.Fatalf("cooldown should not add an occurrence: %+v", second)
	}
	if _, err := service.Evaluate(ctx, scenarioNow.Add(2*time.Hour)); err != nil {
		t.Fatalf("evaluate after cooldown: %v", err)
	}
	if third := alertRow(t, ctx, service.DB, "failure"); third.Occurrences != 2 {
		t.Fatalf("cooldown should add an occurrence: %+v", third)
	}
}

func TestEvaluateResetsAcknowledgement(t *testing.T) {
	service, _ := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	item := alertRow(t, ctx, service.DB, "failure")
	if _, err := Acknowledge(ctx, service.DB, "tester", item.ID, map[string]any{}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if _, err := service.Evaluate(ctx, scenarioNow.Add(2*time.Hour)); err != nil {
		t.Fatalf("evaluate after cooldown: %v", err)
	}
	if updated := alertRow(t, ctx, service.DB, "failure"); updated.AcknowledgedAt != nil {
		t.Fatalf("new occurrence should clear the acknowledgement: %+v", updated)
	}
}

func TestEvaluateResolvesClearedCondition(t *testing.T) {
	service, _ := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if _, err := service.DB.ExecContext(ctx, "DELETE FROM ai_usage"); err != nil {
		t.Fatalf("clear usage: %v", err)
	}
	if _, err := service.Evaluate(ctx, scenarioNow.Add(time.Minute)); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	item := alertRow(t, ctx, service.DB, "failure")
	if item.Active || item.ResolvedAt == nil {
		t.Fatalf("cleared condition should resolve: %+v", item)
	}
}

func TestEvaluateKeepsAlertsWhenSourceFails(t *testing.T) {
	service, _ := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if _, err := service.DB.ExecContext(ctx,
		"ALTER TABLE ai_usage RENAME TO tmp_ai_usage"); err != nil {
		t.Fatalf("rename table: %v", err)
	}
	if _, err := service.Evaluate(ctx, scenarioNow.Add(time.Minute)); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	item := alertRow(t, ctx, service.DB, "failure")
	if !item.Active {
		t.Fatalf("a failing source must not resolve its alert: %+v", item)
	}
	diagnostic := alertRow(t, ctx, service.DB, "diagnostic:failure")
	if diagnostic.Kind != "diagnostic" || diagnostic.Severity != "warning" {
		t.Fatalf("unexpected diagnostic row: %+v", diagnostic)
	}
	equalJSON(t, "diagnostic metadata", map[string]any{"source": "failure"}, diagnostic.Metadata)
}

func TestEvaluateDisabledResolvesEverything(t *testing.T) {
	service, _ := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if _, err := Save(ctx, service.DB, "tester", map[string]any{"enabled": false}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	result, err := service.Evaluate(ctx, scenarioNow.Add(time.Minute))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if result["evaluated"] != 0 {
		t.Fatalf("disabled evaluation should collect nothing: %v", result)
	}
	if item := alertRow(t, ctx, service.DB, "failure"); item.Active || item.ResolvedAt == nil {
		t.Fatalf("disabled evaluation should resolve: %+v", item)
	}
}

func TestEvaluateSkipsStaleSettings(t *testing.T) {
	service, _ := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	service.Budgets = func(ctx context.Context) ([]costs.Alert, error) {
		if _, err := Save(ctx, service.DB, "tester", map[string]any{"cooldown_minutes": 90}); err != nil {
			return nil, err
		}
		return nil, nil
	}
	result, err := service.Evaluate(ctx, scenarioNow)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if result["evaluated"] != 0 {
		t.Fatalf("a racing settings edit must defer to the next tick: %v", result)
	}
	var count int
	if err := service.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_alerts").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("stale settings must persist nothing, found %d rows", count)
	}
}

func TestDeliverDueSendsSignedPayload(t *testing.T) {
	service, sender := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	result, err := service.DeliverDue(ctx, scenarioNow)
	if err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if result["delivered"] != 1 || sender.attempts() != 1 {
		t.Fatalf("want one delivery, got %v attempts=%d", result, sender.attempts())
	}
	if sender.targets[0] != "https://example.com/hook" {
		t.Fatalf("unexpected target %q", sender.targets[0])
	}
	item := alertRow(t, ctx, service.DB, "failure")
	var body payload
	if err := json.Unmarshal(sender.payloads[0], &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.ID != item.ID || body.Kind != "failure" || body.Occurrence != item.Occurrences {
		t.Fatalf("unexpected body: %s", sender.payloads[0])
	}
	if body.OccurredAt != item.LastNotifiedAt {
		t.Fatalf("occurred_at must be the notification time")
	}
	headers := sender.headers[0]
	if headers["Idempotency-Key"] != fmt.Sprintf("%s:%d", item.ID, item.Occurrences) {
		t.Fatalf("unexpected idempotency key %q", headers["Idempotency-Key"])
	}
	if headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected content type %q", headers["Content-Type"])
	}
	stamp := fmt.Sprintf("%d", scenarioNow.Unix())
	if headers["X-Vidora-Timestamp"] != stamp {
		t.Fatalf("unexpected timestamp %q", headers["X-Vidora-Timestamp"])
	}
	if !strings.HasPrefix(headers["X-Vidora-Signature"], "sha256=") {
		t.Fatalf("missing signature")
	}
	if item.WebhookState != "delivered" || item.Attempts != 1 || item.DeliveredAt == nil {
		t.Fatalf("unexpected delivery state: %+v", item)
	}
}

func TestDeliverDueBacksOffAndGivesUp(t *testing.T) {
	service, sender := enabledService(t)
	sender.fails = true
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	moment := scenarioNow
	for attempt := 1; attempt <= 5; attempt++ {
		result, err := service.DeliverDue(ctx, moment)
		if err != nil {
			t.Fatalf("deliver: %v", err)
		}
		if result["delivered"] != 0 {
			t.Fatalf("failed send must not count as delivered")
		}
		item := alertRow(t, ctx, service.DB, "failure")
		if item.Attempts != int64(attempt) {
			t.Fatalf("attempt %d: stored %d", attempt, item.Attempts)
		}
		wantState := "pending"
		if attempt == 5 {
			wantState = "failed"
		}
		if item.WebhookState != wantState {
			t.Fatalf("attempt %d: state %q", attempt, item.WebhookState)
		}
		if item.NextAttemptAt == nil {
			t.Fatalf("attempt %d: next_attempt_at missing", attempt)
		}
		next, err := parseTimestamp(*item.NextAttemptAt)
		if err != nil {
			t.Fatalf("parse next: %v", err)
		}
		if delay := next.Sub(moment); delay != time.Duration(backoffSeconds(int64(attempt)))*time.Second {
			t.Fatalf("attempt %d: backoff %v", attempt, delay)
		}
		moment = next
	}
	if sender.attempts() != 5 {
		t.Fatalf("want five attempts, got %d", sender.attempts())
	}
	if _, err := service.DeliverDue(ctx, moment.Add(time.Hour)); err != nil {
		t.Fatalf("deliver after giving up: %v", err)
	}
	if sender.attempts() != 5 {
		t.Fatalf("exhausted alert must not be retried, got %d", sender.attempts())
	}
}

func TestDeliverDueRespectsLiveClaim(t *testing.T) {
	service, sender := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	item := alertRow(t, ctx, service.DB, "failure")
	if _, err := service.DB.ExecContext(ctx,
		"UPDATE admin_alerts SET claim_token='other',claim_until=? WHERE id=?",
		pythonISO(scenarioNow.Add(30*time.Second)), item.ID); err != nil {
		t.Fatalf("claim: %v", err)
	}
	result, err := service.DeliverDue(ctx, scenarioNow)
	if err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if result["delivered"] != 0 || sender.attempts() != 0 {
		t.Fatalf("a live claim must block delivery")
	}
	result, err = service.DeliverDue(ctx, scenarioNow.Add(31*time.Second))
	if err != nil {
		t.Fatalf("deliver after lease: %v", err)
	}
	if result["delivered"] != 1 {
		t.Fatalf("an expired claim must be recoverable, got %v", result)
	}
}

func TestDeliverDueSweepsExhaustedClaims(t *testing.T) {
	service, sender := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	item := alertRow(t, ctx, service.DB, "failure")
	if _, err := service.DB.ExecContext(ctx,
		"UPDATE admin_alerts SET webhook_state='sending',attempts=5,claim_token='gone',claim_until=? WHERE id=?",
		pythonISO(scenarioNow.Add(-time.Minute)), item.ID); err != nil {
		t.Fatalf("strand claim: %v", err)
	}
	if _, err := service.DeliverDue(ctx, scenarioNow); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	swept := alertRow(t, ctx, service.DB, "failure")
	if swept.WebhookState != "failed" {
		t.Fatalf("sweeper should fail the row: %+v", swept)
	}
	var claim sql.NullString
	if err := service.DB.QueryRowContext(ctx,
		"SELECT claim_token FROM admin_alerts WHERE id=?", item.ID).Scan(&claim); err != nil {
		t.Fatalf("read claim: %v", err)
	}
	if claim.Valid {
		t.Fatalf("sweeper should clear the claim, found %q", claim.String)
	}
	if swept.DeliveryError == nil || *swept.DeliveryError != "Webhook delivery attempts exhausted." {
		t.Fatalf("unexpected delivery error: %v", swept.DeliveryError)
	}
	if sender.attempts() != 0 {
		t.Fatalf("swept row must not be sent")
	}
}

func TestDeliverDueStopsWhenDisabled(t *testing.T) {
	service, sender := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	if _, err := service.Evaluate(ctx, scenarioNow); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if _, err := Save(ctx, service.DB, "tester", map[string]any{"webhook_enabled": false}); err != nil {
		t.Fatalf("disable webhook: %v", err)
	}
	result, err := service.DeliverDue(ctx, scenarioNow)
	if err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if result["delivered"] != 0 || sender.attempts() != 0 {
		t.Fatalf("disabled webhook must not send")
	}
}

func TestTickCombinesBothPhases(t *testing.T) {
	service, sender := enabledService(t)
	ctx := context.Background()
	seedFailure(t, ctx, service.DB, repeated("error", 10), 5)
	service.Now = func() time.Time { return scenarioNow }
	result, err := service.Tick(ctx)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if result["evaluated"] != 1 || result["delivered"] != 1 || sender.attempts() != 1 {
		t.Fatalf("unexpected tick result %v", result)
	}
}

func TestHTTPSenderRefusesNonGlobalTargets(t *testing.T) {
	for _, target := range []string{
		"https://127.0.0.1/hook",
		"https://[::1]/hook",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.1/hook",
	} {
		if err := (HTTPSender{}).Send(context.Background(), target, []byte("{}"), nil); !errors.Is(err, ErrUnsafeDestination) {
			t.Fatalf("%s: want unsafe destination, got %v", target, err)
		}
	}
}
