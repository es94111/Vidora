package costs

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/store"
)

// TestCrossLanguageReport is driven by tests/test_go_costs.py. It reads a
// database whose ledger vidora.costs wrote and dumps what the Go service
// reports for the same months, so the two implementations are compared on one
// set of ledger rows instead of on separately generated fixtures.
func TestCrossLanguageReport(t *testing.T) {
	path := os.Getenv("VIDORA_COSTS_DB")
	if path == "" {
		t.Skip("VIDORA_COSTS_DB is not set")
	}
	key, err := hex.DecodeString(os.Getenv("VIDORA_COSTS_DB_KEY"))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	var months []string
	if err := json.Unmarshal([]byte(os.Getenv("VIDORA_COSTS_MONTHS")), &months); err != nil {
		t.Fatalf("decode months: %v", err)
	}
	ctx := context.Background()
	handle, err := db.Open(ctx, path, key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer handle.Close()
	service := New(handle, &pricing.Service{DB: handle, Store: store.New(handle), Getenv: func(string) string { return "" }})

	reports := map[string]any{}
	for _, month := range months {
		report, err := service.Report(ctx, map[string]any{"month": month})
		if err != nil {
			t.Fatalf("report %q: %v", month, err)
		}
		reports[month] = report
	}
	// Alerts have no month argument in Python: they cover the current month, so
	// freeze the clock the service reads.
	service.Month = func() string { return os.Getenv("VIDORA_COSTS_CURRENT") }
	alerts, err := service.BudgetAlerts(ctx)
	if err != nil {
		t.Fatalf("alerts: %v", err)
	}
	budgets, err := service.GetBudgets(ctx)
	if err != nil {
		t.Fatalf("budgets: %v", err)
	}
	badMonth, err := service.Report(ctx, map[string]any{"month": "2024-13"})
	failure := map[string]any{}
	if err != nil {
		var target *admin.Error
		if errors.As(err, &target) {
			failure = map[string]any{"status": target.Status, "message": target.Message, "report": badMonth}
		}
	}
	payload := map[string]any{
		"reports": reports,
		"alerts":  alerts,
		"budgets": budgets,
		"failure": failure,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if err := os.WriteFile(os.Getenv("VIDORA_COSTS_OUT"), encoded, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
}
