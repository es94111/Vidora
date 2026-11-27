package alerts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// candidate is one deduplicated condition before it is persisted.
type candidate struct {
	key      string
	kind     string
	title    string
	message  string
	severity string
	metadata map[string]any
}

// collect runs every enabled source. A source that fails produces a
// diagnostic row instead of failing the tick, and is left out of the
// evaluated set so an existing alert for it is not resolved.
func (s *Service) collect(ctx context.Context, q querier, settings Settings,
	now time.Time) ([]candidate, map[string]bool) {
	candidates := []candidate{}
	evaluated := map[string]bool{}

	sources := []struct {
		kind string
		run  func() ([]candidate, error)
	}{
		{"failure", func() ([]candidate, error) {
			if !settings.Bool("failure_enabled") {
				return nil, nil
			}
			return failureCandidates(ctx, q, settings, now)
		}},
		{"stuck", func() ([]candidate, error) {
			if !settings.Bool("stuck_enabled") {
				return nil, nil
			}
			return stuckCandidates(ctx, q, settings, now)
		}},
		{"quota", func() ([]candidate, error) {
			if !settings.Bool("quota_enabled") {
				return nil, nil
			}
			return quotaCandidates(ctx, q, settings, now)
		}},
		{"rate_limit", func() ([]candidate, error) {
			if !settings.Bool("rate_limit_enabled") {
				return nil, nil
			}
			return rateLimitCandidates(ctx, q, settings, now)
		}},
		{"login_risk", func() ([]candidate, error) {
			if !settings.Bool("login_risk_enabled") {
				return nil, nil
			}
			return loginRiskCandidates(ctx, q, settings, now)
		}},
	}
	for _, source := range sources {
		items, err := collectSource(ctx, q, source.run)
		if err != nil {
			s.logf("Alert source unavailable: %s", source.kind)
			candidates = append(candidates, candidate{
				key: "diagnostic:" + source.kind, kind: "diagnostic",
				title:    "Alert evaluation unavailable",
				message:  "An operational alert source could not be evaluated.",
				severity: "warning",
				metadata: map[string]any{"source": source.kind},
			})
			continue
		}
		candidates = append(candidates, items...)
		evaluated[source.kind] = true
		evaluated["diagnostic:"+source.kind] = true
	}
	return candidates, evaluated
}

// Savepoints keep an independent source failure from poisoning the write
// transaction on PostgreSQL. The diagnostic row still uses the original tx.
func collectSource(ctx context.Context, q querier, run func() ([]candidate, error)) ([]candidate, error) {
	tx, transactional := q.(*sql.Tx)
	if !transactional {
		return run()
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT alert_source"); err != nil {
		return nil, err
	}
	items, sourceErr := run()
	if sourceErr != nil {
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT alert_source"); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT alert_source"); err != nil {
		return nil, err
	}
	return items, sourceErr
}

func (s *Service) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func failureCandidates(ctx context.Context, q querier, settings Settings, now time.Time) ([]candidate, error) {
	rows, err := q.QueryContext(ctx,
		"SELECT status,COUNT(*) n FROM ai_usage "+
			"WHERE julianday(COALESCE(finished_at,created_at)) >= julianday(?) "+
			"AND status IN ('success','error','failed') GROUP BY status",
		pythonISO(now.Add(-time.Duration(settings.Int("failure_lookback_minutes"))*time.Minute)))
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	for rows.Next() {
		var status string
		var count int64
		if err := rows.Scan(&status, &count); err != nil {
			rows.Close()
			return nil, err
		}
		counts[status] = count
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	var samples, failures int64
	for status, count := range counts {
		samples += count
		if status == "error" || status == "failed" {
			failures += count
		}
	}
	if samples < settings.Int("failure_min_samples") ||
		failures*100 < samples*settings.Int("failure_threshold_percent") {
		return nil, nil
	}
	return []candidate{{
		key: "failure", kind: "failure", title: "AI failure rate elevated",
		message:  "Completed AI requests exceed the failure threshold.",
		severity: "warning",
		metadata: map[string]any{
			"samples":  samples,
			"failures": failures,
			"percent":  round(float64(failures*100)/float64(samples), 2),
		},
	}}, nil
}

func stuckCandidates(ctx context.Context, q querier, settings Settings, now time.Time) ([]candidate, error) {
	var count int64
	err := q.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM processing_jobs WHERE status IN ('queued','running') "+
			"AND julianday(updated_at) <= julianday(?)",
		pythonISO(now.Add(-time.Duration(settings.Int("stuck_minutes"))*time.Minute))).Scan(&count)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, nil
	}
	return []candidate{{
		key: "stuck", kind: "stuck", title: "Jobs require attention",
		message:  "Active jobs have not progressed within the configured interval.",
		severity: "warning",
		metadata: map[string]any{"count": count},
	}}, nil
}

func quotaCandidates(ctx context.Context, q querier, settings Settings, now time.Time) ([]candidate, error) {
	var count int64
	var exceeded sql.NullInt64
	err := q.QueryRowContext(ctx,
		"SELECT COUNT(*) n,MAX(CASE WHEN COALESCE(m.requests,0)>=u.monthly_limit THEN 1 ELSE 0 END) exceeded "+
			"FROM admin_users u LEFT JOIN ai_monthly_usage m ON m.owner=u.email AND m.month=? "+
			"WHERE u.enabled=1 AND u.monthly_limit IS NOT NULL AND "+
			"COALESCE(m.requests,0)*100 >= u.monthly_limit*?",
		now.Format("2006-01"), settings.Int("quota_percent")).Scan(&count, &exceeded)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, nil
	}
	severity := "warning"
	if exceeded.Int64 == 1 {
		severity = "critical"
	}
	return []candidate{{
		key: "quota", kind: "quota", title: "Request quota warning",
		message:  "Accounts are nearing or have reached their monthly request quota.",
		severity: severity,
		metadata: map[string]any{"count": count},
	}}, nil
}

func rateLimitCandidates(ctx context.Context, q querier, settings Settings, now time.Time) ([]candidate, error) {
	var blocked, actors int64
	err := q.QueryRowContext(ctx,
		"SELECT COUNT(*) AS blocked, COUNT(DISTINCT actor) AS actors "+
			"FROM api_rate_limit_events WHERE outcome = 'blocked' "+
			"AND julianday(created_at) >= julianday(?)",
		pythonISO(now.Add(-15*time.Minute))).Scan(&blocked, &actors)
	if err != nil {
		return nil, err
	}
	if blocked < settings.Int("rate_limit_min_samples") {
		return nil, nil
	}
	return []candidate{{
		key: "rate_limit", kind: "rate_limit", title: "API rate limits triggered",
		message:  "Expensive or sensitive endpoints rejected repeated requests within the last 15 minutes.",
		severity: "warning",
		metadata: map[string]any{"blocked": blocked, "actors": actors},
	}}, nil
}

func loginRiskCandidates(ctx context.Context, q querier, settings Settings, now time.Time) ([]candidate, error) {
	var hits, accounts int64
	var travel sql.NullInt64
	err := q.QueryRowContext(ctx,
		"SELECT COUNT(*) AS hits, COUNT(DISTINCT email) AS accounts, "+
			"MAX(CASE WHEN flags LIKE '%impossible_travel%' THEN 1 ELSE 0 END) AS travel "+
			"FROM user_login_activity WHERE risk = 'high' "+
			"AND julianday(created_at) >= julianday(?)",
		pythonISO(now.Add(-15*time.Minute))).Scan(&hits, &accounts, &travel)
	if err != nil {
		return nil, err
	}
	if hits < settings.Int("login_risk_min_events") {
		return nil, nil
	}
	severity := "warning"
	if travel.Int64 == 1 {
		severity = "critical"
	}
	return []candidate{{
		key: "login_risk", kind: "login_risk", title: "Suspicious sign-in activity detected",
		message:  "Recent sign-ins matched a high-risk device, location or rate pattern.",
		severity: severity,
		metadata: map[string]any{"events": hits, "accounts": accounts},
	}}, nil
}

// round matches Python's round(): half-to-even, so a tie at the second decimal
// rounds to the even digit instead of away from zero.
func round(value float64, places int) float64 {
	scale := 1.0
	for index := 0; index < places; index++ {
		scale *= 10
	}
	return math.RoundToEven(value*scale) / scale
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// budgetCandidates turns the cost module's warnings into alert candidates.
func (s *Service) budgetCandidates(ctx context.Context) ([]candidate, bool) {
	if s.Budgets == nil {
		return nil, true
	}
	items, err := s.Budgets(ctx)
	if err != nil {
		s.logf("Alert source unavailable: budget")
		return []candidate{{
			key: "diagnostic:budget", kind: "diagnostic",
			title:    "Budget evaluation unavailable",
			message:  "Budget warnings could not be evaluated.",
			severity: "warning",
			metadata: map[string]any{"source": "budget"},
		}}, false
	}
	if len(items) > 20 {
		items = items[:20]
	}
	candidates := make([]candidate, 0, len(items))
	for _, item := range items {
		sum := sha256.Sum256([]byte(item.Key))
		severity := item.Severity
		if severity != "info" && severity != "warning" && severity != "critical" {
			severity = "warning"
		}
		candidates = append(candidates, candidate{
			key:      "budget:" + hex.EncodeToString(sum[:]),
			kind:     "budget",
			title:    truncateRunes(store.Redact(item.Title), 160),
			message:  truncateRunes(store.Redact(item.Message), 1000),
			severity: severity,
			metadata: map[string]any{},
		})
	}
	return candidates, true
}

// Evaluate refreshes the alert table and returns how many candidates it
// considered. A settings edit that races collection is evaluated on the next
// tick, never delivered under stale configuration.
func (s *Service) Evaluate(ctx context.Context, now time.Time) (map[string]int, error) {
	now = now.UTC()
	settings, err := Load(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	budgets := []candidate{}
	budgetOK := true
	if settings.Bool("enabled") && settings.Bool("budget_enabled") {
		budgets, budgetOK = s.budgetCandidates(ctx)
	}
	transaction, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = transaction.Rollback() }()
	current, err := Load(ctx, transaction)
	if err != nil {
		return nil, err
	}
	if !Equal(settings, current) {
		if err := transaction.Commit(); err != nil {
			return nil, err
		}
		return map[string]int{"evaluated": 0}, nil
	}
	candidates := []candidate{}
	evaluated := map[string]bool{}
	if settings.Bool("enabled") {
		candidates, evaluated = s.collect(ctx, transaction, settings, now)
	}
	candidates = append(candidates, budgets...)
	if budgetOK {
		evaluated["budget"] = true
		evaluated["diagnostic:budget"] = true
	}
	present := map[string]bool{}
	for _, item := range candidates {
		present[item.key] = true
	}
	timestamp := pythonISO(now)
	type activeAlert struct {
		id       string
		dedupKey string
		kind     string
	}
	stale := []activeAlert{}
	rows, err := transaction.QueryContext(ctx,
		"SELECT id,dedup_key,kind FROM admin_alerts WHERE active=1")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item activeAlert
		if err := rows.Scan(&item.id, &item.dedupKey, &item.kind); err != nil {
			rows.Close()
			return nil, err
		}
		stale = append(stale, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, item := range stale {
		source := item.kind
		if item.kind == "diagnostic" {
			source = item.dedupKey
		}
		if (!settings.Bool("enabled") || evaluated[source]) && !present[item.dedupKey] {
			if _, err := transaction.ExecContext(ctx,
				"UPDATE admin_alerts SET active=0,resolved_at=?,updated_at=? WHERE id=?",
				timestamp, timestamp, item.id); err != nil {
				return nil, err
			}
		}
	}
	for _, item := range candidates {
		if err := s.upsert(ctx, transaction, settings, item, now, timestamp); err != nil {
			return nil, err
		}
	}
	if err := transaction.Commit(); err != nil {
		return nil, err
	}
	return map[string]int{"evaluated": len(candidates)}, nil
}

// upsert inserts a new occurrence or reactivates a cooling-down one.
func (s *Service) upsert(ctx context.Context, transaction *sql.Tx, settings Settings,
	item candidate, now time.Time, timestamp string) error {
	var id string
	var lastNotified, claimUntil *string
	err := transaction.QueryRowContext(ctx,
		"SELECT id,last_notified_at,claim_until FROM admin_alerts WHERE dedup_key=?",
		item.key).Scan(&id, &lastNotified, &claimUntil)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	}
	if err == nil {
		leased := false
		if claimUntil != nil {
			if until, parseErr := parseTimestamp(*claimUntil); parseErr == nil && until.After(now) {
				leased = true
			}
		}
		notifiedAt := time.Time{}
		if lastNotified != nil {
			if parsed, parseErr := parseTimestamp(*lastNotified); parseErr == nil {
				notifiedAt = parsed
			}
		}
		cooldown := time.Duration(settings.Int("cooldown_minutes")) * time.Minute
		if !leased && notifiedAt.Add(cooldown).After(now) {
			metadata, err := json.Marshal(item.metadata)
			if err != nil {
				return err
			}
			_, err = transaction.ExecContext(ctx,
				"UPDATE admin_alerts SET active=1,resolved_at=NULL,updated_at=?,metadata=?,severity=? WHERE id=?",
				timestamp, string(metadata), item.severity, id)
			return err
		}
	}
	state := "disabled"
	if settings.Bool("webhook_enabled") {
		state = "pending"
	}
	metadata, err := json.Marshal(item.metadata)
	if err != nil {
		return err
	}
	_, err = transaction.ExecContext(ctx, `INSERT INTO admin_alerts
        (id,dedup_key,kind,title,message,severity,metadata,created_at,updated_at,last_notified_at,
         webhook_state,next_attempt_at)
        VALUES (?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(dedup_key) DO UPDATE SET
        title=excluded.title,message=excluded.message,severity=excluded.severity,
        metadata=excluded.metadata,active=1,resolved_at=NULL,updated_at=excluded.updated_at,
        last_notified_at=excluded.last_notified_at,occurrences=admin_alerts.occurrences+1,
        acknowledged_at=NULL,acknowledged_by=NULL,webhook_state=excluded.webhook_state,
        next_attempt_at=excluded.next_attempt_at,attempts=0,claim_token=NULL,claim_until=NULL,
        delivery_error=NULL,delivered_at=NULL`,
		store.NewUUID(), item.key, item.kind, item.title, item.message, item.severity,
		string(metadata), timestamp, timestamp, timestamp, state, timestamp)
	return err
}
