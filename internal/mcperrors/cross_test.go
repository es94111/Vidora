package mcperrors

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// TestCrossLanguageSearch is driven by tests/test_go_mcp_errors.py: Python
// seeds one database, snapshots it, and compares its own mcp_errors answers
// with the Go ones on the same rows.
func TestCrossLanguageSearch(t *testing.T) {
	output := os.Getenv("VIDORA_MCP_OUT")
	if output == "" {
		t.Skip("VIDORA_MCP_OUT is not set")
	}
	path := os.Getenv("VIDORA_MCP_DB")
	key, err := hex.DecodeString(os.Getenv("VIDORA_MCP_KEY"))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ctx := context.Background()
	blank, err := Search(ctx, path, key, "", nil, nil, DefaultResults)
	if err != nil {
		t.Fatalf("search blank: %v", err)
	}
	unresolved := false
	narrowed, err := Search(ctx, path, key, "failure", nil, &unresolved, 1)
	if err != nil {
		t.Fatalf("search narrowed: %v", err)
	}
	found, err := Get(ctx, path, key, "err-2")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	missing, err := Get(ctx, path, key, "nope")
	if err != nil {
		t.Fatalf("get missing: %v", err)
	}
	body, err := json.Marshal(map[string]any{
		"blank": blank, "narrowed": narrowed, "found": found, "missing": missing,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(output, body, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}
