package admin

import (
	"context"
	"math"
	"time"
)

// Overview mirrors admin.overview: 30 calendar days ending today, request and
// error totals, and the service catalogue for the dashboard.
func (s *Service) Overview(ctx context.Context) (map[string]any, error) {
	if err := s.SyncUsers(ctx); err != nil {
		return nil, err
	}
	now := s.Now().UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).
		AddDate(0, 0, -29).Format("2006-01-02T15:04:05.000000+00:00")
	db := s.Store.DB()
	var users int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_users").Scan(&users); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, "SELECT email FROM admin_users")
	if err != nil {
		return nil, err
	}
	emails := []string{}
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			rows.Close()
			return nil, err
		}
		emails = append(emails, email)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	enabled := 0
	for _, email := range emails {
		allowed, err := s.AccountAllowed(ctx, email)
		if err != nil {
			return nil, err
		}
		if allowed {
			enabled++
		}
	}
	var requests, inputTokens, outputTokens int64
	var successes, finished *int64
	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) AS requests, SUM(CASE WHEN status = 'success' THEN 1 ELSE 0 END) AS successes, "+
			"SUM(CASE WHEN status IN ('success', 'error') THEN 1 ELSE 0 END) AS finished, COALESCE(SUM(input_tokens), 0) AS input_tokens, "+
			"COALESCE(SUM(output_tokens), 0) AS output_tokens FROM ai_usage WHERE created_at >= ?", start).
		Scan(&requests, &successes, &finished, &inputTokens, &outputTokens); err != nil {
		return nil, err
	}
	var errorsCount, active int
	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM service_errors WHERE created_at >= ?", start).Scan(&errorsCount); err != nil {
		return nil, err
	}
	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM processing_jobs WHERE status IN ('queued', 'running')").Scan(&active); err != nil {
		return nil, err
	}
	requestDays, err := s.dayCounts(ctx, "SELECT substr(created_at, 1, 10) AS day, COUNT(*) AS requests FROM ai_usage WHERE created_at >= ? GROUP BY day", start)
	if err != nil {
		return nil, err
	}
	failureDays, err := s.dayCounts(ctx, "SELECT substr(created_at, 1, 10) AS day, COUNT(*) AS errors FROM service_errors WHERE created_at >= ? GROUP BY day", start)
	if err != nil {
		return nil, err
	}
	trend := make([]map[string]any, 0, 30)
	for index := 29; index >= 0; index-- {
		day := now.AddDate(0, 0, -index).Format("2006-01-02")
		trend = append(trend, map[string]any{
			"day": day, "requests": requestDays[day], "errors": failureDays[day],
		})
	}
	var successRate any
	if finished != nil && *finished != 0 {
		value := float64(0)
		if successes != nil {
			value = float64(*successes)
		}
		successRate = math.RoundToEven(100*value/float64(*finished)*10) / 10
	}
	stats := map[string]any{
		"users": users, "enabled_users": enabled, "requests": requests, "errors": errorsCount,
		"success_rate": successRate, "input_tokens": inputTokens, "output_tokens": outputTokens,
		"active_jobs": active,
	}
	services, err := s.ListServices(ctx, map[string]string{"limit": "100"})
	if err != nil {
		return nil, err
	}
	items, _ := services["items"].([]map[string]any)
	if items == nil {
		items = []map[string]any{}
	}
	return map[string]any{
		"period_days": 30, "stats": stats, "trend": trend, "services": items,
	}, nil
}

func (s *Service) dayCounts(ctx context.Context, query, start string) (map[string]int, error) {
	rows, err := s.Store.DB().QueryContext(ctx, query, start)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]int{}
	for rows.Next() {
		var day string
		var count int
		if err := rows.Scan(&day, &count); err != nil {
			return nil, err
		}
		result[day] = count
	}
	return result, rows.Err()
}
