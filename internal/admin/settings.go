package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Retention returns the log retention window plus the floor the audit log must
// keep.
func (s *Service) Retention(ctx context.Context) (map[string]any, error) {
	row, err := queryMaps(ctx, s.Store.DB(),
		"SELECT usage_days, error_days, audit_days, last_cleanup_at FROM admin_settings WHERE id = 1")
	if err != nil {
		return nil, err
	}
	result := map[string]any{"minimum_audit_days": 30}
	if len(row) > 0 {
		for key, value := range row[0] {
			result[key] = value
		}
	}
	return result, nil
}

// SaveRetention validates and stores the three retention windows.
func (s *Service) SaveRetention(ctx context.Context, actor string, payload map[string]any) (map[string]any, error) {
	old, err := s.Retention(ctx)
	if err != nil {
		return nil, err
	}
	names := []string{"usage_days", "error_days", "audit_days"}
	values := make([]int, 0, len(names))
	detail := map[string]int{}
	for _, name := range names {
		minimum := 7
		if name == "audit_days" {
			minimum = 30
		}
		value, convErr := Integer(valueOr(payload, name, old[name]), name, minimum, 3650)
		if convErr != nil {
			return nil, convErr
		}
		values = append(values, value)
		detail[name] = value
	}
	err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, execErr := tx.ExecContext(ctx,
			"UPDATE admin_settings SET usage_days = ?, error_days = ?, audit_days = ? WHERE id = 1",
			values[0], values[1], values[2]); execErr != nil {
			return execErr
		}
		encoded, _ := json.Marshal(detail)
		return Audit(ctx, tx, actor, "retention.update", "settings", string(encoded))
	})
	if err != nil {
		return nil, err
	}
	return s.Retention(ctx)
}

// TranscriptionRetrySettings returns the two transcription retry knobs.
func (s *Service) TranscriptionRetrySettings(ctx context.Context) (map[string]any, error) {
	row, err := queryMaps(ctx, s.Store.DB(),
		"SELECT transcription_retry_count, transcription_retry_delay_seconds "+
			"FROM admin_settings WHERE id = 1")
	if err != nil || len(row) == 0 {
		return map[string]any{}, err
	}
	return row[0], nil
}

// SaveTranscriptionRetrySettings replaces both knobs; the payload must carry
// exactly the two fields so a typo cannot silently keep a stale value.
func (s *Service) SaveTranscriptionRetrySettings(ctx context.Context, actor string, payload map[string]any) (map[string]any, error) {
	if len(payload) != 2 {
		return nil, New(400, "轉錄重試設定欄位不正確。")
	}
	for _, name := range []string{"transcription_retry_count", "transcription_retry_delay_seconds"} {
		if _, ok := payload[name]; !ok {
			return nil, New(400, "轉錄重試設定欄位不正確。")
		}
	}
	retryCount, err := Integer(payload["transcription_retry_count"], "失敗重試次數", 0, 10)
	if err != nil {
		return nil, err
	}
	delaySeconds, err := Integer(payload["transcription_retry_delay_seconds"], "重試等待秒數", 1, 3600)
	if err != nil {
		return nil, err
	}
	err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, execErr := tx.ExecContext(ctx,
			"UPDATE admin_settings SET transcription_retry_count = ?, "+
				"transcription_retry_delay_seconds = ? WHERE id = 1", retryCount, delaySeconds); execErr != nil {
			return execErr
		}
		encoded, _ := json.Marshal(map[string]int{"retry_count": retryCount, "delay_seconds": delaySeconds})
		return Audit(ctx, tx, actor, "transcription_retries.update", "settings", string(encoded))
	})
	if err != nil {
		return nil, err
	}
	return s.TranscriptionRetrySettings(ctx)
}

// Cleanup prunes expired usage, error and audit rows. The periodic caller
// passes force=false so a run within 24 hours of the previous one is skipped.
func (s *Service) Cleanup(ctx context.Context, actor string, force bool) (map[string]any, error) {
	now := s.Now().UTC()
	result := map[string]any{}
	type purge struct {
		table  string
		cutoff string
		count  int
	}
	plans := map[string]purge{}
	order := []string{}
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		policy, err := queryMaps(ctx, tx, "SELECT * FROM admin_settings WHERE id = 1")
		if err != nil {
			return err
		}
		settings := map[string]any{}
		if len(policy) > 0 {
			settings = policy[0]
		}
		if !force {
			if last := stringValue(settings["last_cleanup_at"]); last != "" {
				if stamp, parseErr := time.Parse(time.RFC3339Nano, last); parseErr == nil &&
					stamp.After(now.Add(-24*time.Hour)) {
					result = map[string]any{"deleted": map[string]int{"usage": 0, "errors": 0, "audit": 0},
						"skipped": true}
					return nil
				}
			}
		}
		deleted := map[string]int{"usage": 0, "errors": 0, "audit": 0}
		if len(policy) == 0 {
			// No settings row means no policy. Never read "days missing" as
			// "days = 0 → cutoff = now": that would wipe every log table —
			// including the audit trail itself (review 中風險 #3).
			result = map[string]any{"deleted": deleted, "skipped": true}
			return nil
		}
		for _, pair := range [][2]string{{"usage", "usage_days"}, {"errors", "error_days"}, {"audit", "audit_days"}} {
			kind, column := pair[0], pair[1]
			days := numberValue(settings[column])
			if days <= 0 {
				// A missing or corrupt value skips this table instead of
				// deleting everything older than "now".
				continue
			}
			minimum := 7
			if kind == "audit" {
				minimum = 30
			}
			if days < minimum {
				// Mirror SaveRetention's floor so the read side can never be
				// stricter than what the editor allows.
				days = minimum
			}
			table := LogTables[kind]
			cutoff := pythonISO(now.AddDate(0, 0, -days))
			count := 0
			if err := tx.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM "+table+" WHERE created_at < ?", cutoff).Scan(&count); err != nil {
				return err
			}
			plans[kind] = purge{table: table, cutoff: cutoff, count: count}
			order = append(order, kind)
		}
		// Audit the planned purge before deleting, so the record of it always
		// survives even if a future change loosens the cutoffs (審計需求).
		planned := map[string]int{}
		for _, kind := range order {
			planned[kind] = plans[kind].count
		}
		encoded, _ := json.Marshal(planned)
		if err := Audit(ctx, tx, actor, "retention.cleanup", "logs", string(encoded)); err != nil {
			return err
		}
		stamp := pythonISO(now)
		result = map[string]any{"deleted": deleted, "last_cleanup_at": stamp}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// The deletes run in short per-batch transactions after the audit lands:
	// one long transaction would hold the process's single database
	// connection for the whole purge and stall every API request (審查 B4).
	totals := result["deleted"].(map[string]int)
	finalStamp, _ := result["last_cleanup_at"].(string)
	for _, kind := range order {
		for {
			affected, batchErr := purgeBatch(ctx, s, plans[kind].table, plans[kind].cutoff)
			if batchErr != nil {
				delete(result, "last_cleanup_at")
				return result, batchErr
			}
			totals[kind] += affected
			if affected < cleanupBatchRows {
				break
			}
		}
	}
	// 只有全部批次成功後才推進節流時鐘（審查 L-4）：失敗留下可重試的窗口。
	if finalStamp != "" {
		_ = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx,
				"UPDATE admin_settings SET last_cleanup_at = ? WHERE id = 1", finalStamp)
			return err
		})
	}
	return result, nil
}

// cleanupBatchRows bounds one delete transaction (審查 B4).
const cleanupBatchRows = 2000

func purgeBatch(ctx context.Context, s *Service, table, cutoff string) (int, error) {
	affected := 0
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		outcome, err := tx.ExecContext(ctx,
			"DELETE FROM "+table+" WHERE rowid IN (SELECT rowid FROM "+table+" WHERE created_at < ? LIMIT ?)",
			cutoff, cleanupBatchRows)
		if err != nil {
			return err
		}
		count, err := outcome.RowsAffected()
		if err != nil {
			return err
		}
		affected = int(count)
		return nil
	})
	return affected, err
}
