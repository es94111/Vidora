package admin

import (
	"context"
	"database/sql"
	"errors"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

func TestOverviewCountsWindowAndTrend(t *testing.T) {
	t.Setenv("VIDORA_AUTH_ALLOWED_EMAILS", adminOwner)
	service := adminStore(t, map[string]string{"VIDORA_AUTH_ALLOWED_EMAILS": adminOwner})
	ctx := context.Background()
	mustExec(t, service, "INSERT INTO videos(id, title, owner, settings_json, created_at) VALUES (?, ?, ?, '{}', ?)",
		"video-1", "First", adminOwner, pythonISO(adminNow))
	usage := func(id, status, created string, input, output any) {
		mustExec(t, service,
			"INSERT INTO ai_usage(id, owner, kind, model, status, input_tokens, output_tokens, created_at) "+
				"VALUES (?, ?, 'chat', 'gpt-4o-mini', ?, ?, ?, ?)",
			id, adminOwner, status, input, output, created)
	}
	usage("u1", "success", pythonISO(adminNow.AddDate(0, 0, -1)), 10, 5)
	usage("u2", "error", pythonISO(adminNow), 3, nil)
	usage("u3", "success", pythonISO(adminNow.AddDate(0, 0, -40)), 99, 99)
	mustExec(t, service,
		"INSERT INTO service_errors(id, owner, source, message, created_at) VALUES (?, ?, 'ask', 'boom', ?)",
		"e1", adminOwner, pythonISO(adminNow))
	mustExec(t, service,
		"INSERT INTO processing_jobs(id, video_id, status, step, created_at, updated_at) VALUES (?, ?, 'queued', 'download', ?, ?)",
		"j1", "video-1", pythonISO(adminNow), pythonISO(adminNow))

	result, err := service.Overview(ctx)
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if result["period_days"] != 30 {
		t.Fatalf("period_days = %v", result["period_days"])
	}
	stats := result["stats"].(map[string]any)
	if stats["users"] != 1 || stats["enabled_users"] != 1 {
		t.Fatalf("user stats = %v", stats)
	}
	if stats["requests"] != int64(2) || stats["errors"] != 1 || stats["active_jobs"] != 1 {
		t.Fatalf("counts = %v", stats)
	}
	if stats["input_tokens"] != int64(13) || stats["output_tokens"] != int64(5) {
		t.Fatalf("tokens = %v", stats)
	}
	if stats["success_rate"] != 50.0 {
		t.Fatalf("success_rate = %v", stats["success_rate"])
	}
	trend := result["trend"].([]map[string]any)
	if len(trend) != 30 || trend[29]["day"] != "2026-05-04" || trend[29]["requests"] != 1 || trend[29]["errors"] != 1 {
		t.Fatalf("trend tail = %v", trend[28:])
	}
	if trend[28]["requests"] != 1 || trend[28]["errors"] != 0 {
		t.Fatalf("trend yesterday = %v", trend[28])
	}
	services, ok := result["services"].([]map[string]any)
	if !ok || len(services) != 2 {
		t.Fatalf("services = %#v", result["services"])
	}
	if services[0]["source"] != "environment" || services[0]["id"] != "env-chat" {
		t.Fatalf("environment services = %v", services)
	}
}

func TestOverviewRoundsRateToEven(t *testing.T) {
	service := adminStore(t, map[string]string{})
	ctx := context.Background()
	for index := 0; index < 16; index++ {
		status := "error"
		if index == 0 {
			status = "success"
		}
		mustExec(t, service,
			"INSERT INTO ai_usage(id, owner, kind, model, status, created_at) VALUES (?, ?, 'chat', 'm', ?, ?)",
			"u"+string(rune('a'+index)), adminOwner, status, pythonISO(adminNow))
	}
	result, err := service.Overview(ctx)
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if rate := result["stats"].(map[string]any)["success_rate"]; rate != 6.2 {
		t.Fatalf("success_rate = %v, want 6.2", rate)
	}
}

func TestHealthReportsInjectedChecks(t *testing.T) {
	service := adminStore(t, map[string]string{
		"VIDORA_GOOGLE_CLIENT_ID":      "client",
		"VIDORA_ADMIN_EMAILS":          adminStaff,
		"VIDORA_CHAT_API_KEY":          "chat-key",
		"VIDORA_TRANSCRIPTION_API_KEY": "speech-key",
		"VIDORA_S3_BUCKET":             "bucket",
	})
	service.Environment["VIDORA_AUTH_ALLOWED_EMAILS"] = ""
	t.Setenv("VIDORA_ADMIN_EMAILS", adminStaff)
	options := HealthOptions{
		DatabaseCheck: func(context.Context) store.DatabaseHealth {
			return store.DatabaseHealth{Connected: true, SizeBytes: sql.NullInt64{Int64: 4096, Valid: true}}
		},
		LookPath: func(string) (string, error) {
			return "/usr/bin/tool", nil
		},
		DiskUsage: func(string) (uint64, uint64, error) {
			return 10 << 30, 5 << 30, nil
		},
	}
	result, err := service.Health(context.Background(), options)
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if result["status"] != "ok" {
		t.Fatalf("status = %v, checks = %v", result["status"], result["checks"])
	}
	checks := result["checks"].([]map[string]any)
	if len(checks) != 9 || checks[0]["status"] != "ok" || checks[8]["detail"] != "S3（僅設定，未測試連線）" {
		t.Fatalf("checks = %v", checks)
	}
	storage := result["storage"].(map[string]any)
	if storage["total_bytes"] != uint64(10<<30) || storage["free_bytes"] != uint64(5<<30) || storage["database_bytes"] != int64(4096) || storage["database_size_available"] != true {
		t.Fatalf("storage = %v", storage)
	}
	if !strings.HasPrefix(result["checked_at"].(string), "2026-05-04T12:00:00") {
		t.Fatalf("checked_at = %v", result["checked_at"])
	}
}

func TestHealthWarnsAndFailsSoftly(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_KEY_ENCRYPTION_KEY": ""})
	service.Environment["VIDORA_DATA_DIR"] = t.TempDir()
	options := HealthOptions{
		DatabaseCheck: func(context.Context) store.DatabaseHealth { return store.DatabaseHealth{} },
		LookPath:      func(string) (string, error) { return "", exec.ErrNotFound },
		DiskUsage:     func(string) (uint64, uint64, error) { return 1 << 30, 1 << 20, nil },
	}
	result, err := service.Health(context.Background(), options)
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if result["status"] != "error" {
		t.Fatalf("status = %v", result["status"])
	}
	for _, check := range result["checks"].([]map[string]any) {
		if check["name"] == "儲存空間" && check["status"] != "warning" {
			t.Fatalf("disk check = %v", check)
		}
		if check["name"] == "AI 金鑰加密" && check["status"] != "warning" {
			t.Fatalf("cipher check = %v", check)
		}
		if check["name"] == "對話服務" && check["status"] != "warning" {
			t.Fatalf("chat check = %v", check)
		}
	}
	storage := result["storage"].(map[string]any)
	if storage["database_bytes"] != int64(0) || storage["database_size_available"] != false {
		t.Fatalf("missing database bytes = %v", storage)
	}
}

func TestHealthReportsPostgresConnectionAndSize(t *testing.T) {
	ctx := context.Background()
	dsn, disconnect := testpg.URLWithDisconnect(t)
	handle, err := db.OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}
	service := NewService(store.New(handle), map[string]string{})

	result, err := service.Health(ctx, HealthOptions{})
	if err != nil {
		t.Fatal(err)
	}
	check := result["checks"].([]map[string]any)[0]
	if check["name"] != "PostgreSQL" || check["status"] != "ok" {
		t.Fatalf("connected PostgreSQL health check = %v", check)
	}
	storage := result["storage"].(map[string]any)
	size, ok := storage["database_bytes"].(int64)
	if !ok || size <= 0 || storage["database_size_available"] != true {
		t.Fatalf("connected PostgreSQL size = %v", result["storage"])
	}

	disconnect()
	result, err = service.Health(ctx, HealthOptions{})
	if err != nil {
		t.Fatal(err)
	}
	check = result["checks"].([]map[string]any)[0]
	if result["status"] != "error" || check["status"] != "error" {
		t.Fatalf("disconnected PostgreSQL health: status = %v, check = %v", result["status"], check)
	}
	storage = result["storage"].(map[string]any)
	if storage["database_bytes"] != int64(0) || storage["database_size_available"] != false {
		t.Fatalf("disconnected PostgreSQL size = %v", result["storage"])
	}
}

func TestMaintenanceTickIsolatesFailures(t *testing.T) {
	service := adminStore(t, map[string]string{})
	order := []string{}
	named := func(name string, err error) func(context.Context) error {
		return func(context.Context) error {
			order = append(order, name)
			return err
		}
	}
	failed := service.MaintenanceTick(context.Background(), MaintenanceSteps{
		Retention:  named("retention", nil),
		Activity:   named("activity", errors.New("nope")),
		Alerts:     named("alerts", nil),
		Backups:    named("backups", errors.New("nope")),
		RateLimits: named("rate_limits", nil),
	})
	if strings.Join(order, ",") != "retention,activity,alerts,rate_limits,backups" {
		t.Fatalf("order = %v", order)
	}
	if strings.Join(failed, ",") != "activity,backups" {
		t.Fatalf("failed = %v", failed)
	}
}

func TestMaintenanceDefaultRetentionRuns(t *testing.T) {
	service := adminStore(t, map[string]string{})
	failed := service.MaintenanceTick(context.Background(), MaintenanceSteps{})
	if len(failed) != 0 {
		t.Fatalf("failed = %v", failed)
	}
	var stamp string
	if err := service.Store.DB().QueryRowContext(context.Background(),
		"SELECT last_cleanup_at FROM admin_settings WHERE id = 1").Scan(&stamp); err != nil {
		t.Fatalf("read cleanup stamp: %v", err)
	}
	if stamp == "" {
		t.Fatal("retention did not stamp last_cleanup_at")
	}
}

func TestStartMaintenanceRunsAndStops(t *testing.T) {
	service := adminStore(t, map[string]string{})
	var ticks, uploads, pricing atomic.Int64
	stop := service.StartMaintenance(context.Background(), MaintenanceSteps{
		Retention: func(context.Context) error {
			ticks.Add(1)
			return nil
		},
		Uploads: func(context.Context) error {
			uploads.Add(1)
			return errors.New("s3 down")
		},
		Pricing: func(context.Context) error {
			pricing.Add(1)
			return nil
		},
	}, 5*time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for ticks.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	stop()
	stop()
	if ticks.Load() < 2 || uploads.Load() < 2 || pricing.Load() < 2 {
		t.Fatalf("ticks=%d uploads=%d pricing=%d", ticks.Load(), uploads.Load(), pricing.Load())
	}
}
