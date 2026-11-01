package pricing

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// TestCrossLanguageDump is driven by tests/test_go_pricing.py. It reads a
// catalog written by vidora.pricing_catalog and dumps what the Go service
// reports for the same cases, so the two implementations can be compared on
// one database instead of on separately generated fixtures.
func TestCrossLanguageDump(t *testing.T) {
	path := os.Getenv("VIDORA_PRICING_DB")
	if path == "" {
		t.Skip("VIDORA_PRICING_DB is not set")
	}
	key, err := hex.DecodeString(os.Getenv("VIDORA_PRICING_DB_KEY"))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	rawCases, err := os.ReadFile(os.Getenv("VIDORA_PRICING_CASES"))
	if err != nil {
		t.Fatalf("read cases: %v", err)
	}
	var cases struct {
		Lookups []string         `json:"lookups"`
		Filters []map[string]any `json:"filters"`
	}
	decoder := json.NewDecoder(bytes.NewReader(rawCases))
	decoder.UseNumber()
	if err := decoder.Decode(&cases); err != nil {
		t.Fatalf("decode cases: %v", err)
	}
	handle, err := db.Open(context.Background(), path, key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer handle.Close()
	service := &Service{DB: handle, Store: store.New(handle)}
	ctx := context.Background()

	url, err := SourceURL(service.Getenv)
	if err != nil {
		url = DefaultSourceURL
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	lookups := []map[string]any{}
	for _, model := range cases.Lookups {
		price, err := Lookup(ctx, handle, model)
		if err != nil {
			t.Fatalf("lookup %q: %v", model, err)
		}
		lookups = append(lookups, map[string]any{"model": model, "result": price})
	}
	lists := []map[string]any{}
	for _, filters := range cases.Filters {
		result, err := service.ListCatalog(ctx, filters)
		entry := map[string]any{"filters": filters}
		if err != nil {
			entry["error"] = err.Error()
		} else {
			entry["result"] = result
		}
		lists = append(lists, entry)
	}
	document := map[string]any{
		"source_url": url,
		"hours":      SyncHours(service.Getenv),
		"status":     status,
		"lookups":    lookups,
		"lists":      lists,
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode dump: %v", err)
	}
	if err := os.WriteFile(os.Getenv("VIDORA_PRICING_OUT"), encoded, 0o600); err != nil {
		t.Fatalf("write dump: %v", err)
	}
}
