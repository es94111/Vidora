package captions

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The Node caption harness receives the schema the server serves; the fixture
// keeps that contract testable now that the Python schema module is gone.
func TestStyleSchemaFixture(t *testing.T) {
	path := filepath.Join("..", "..", "tests", "frontend", "fixtures", "captions-schema.json")
	want, err := json.MarshalIndent(StyleSchemaPayload(), "", "  ")
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	want = append(want, '\n')
	if os.Getenv("UPDATE_FIXTURES") != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create fixture directory: %v", err)
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatalf("write fixture: %v", err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; rerun with UPDATE_FIXTURES=1", path)
	}
	payload := StyleSchemaPayload()
	if groups := len(payload["groups"].([]any)); groups != 14 {
		t.Fatalf("groups = %d, want 14", groups)
	}
	if fields := len(payload["fields"].([]any)); fields != 52 {
		t.Fatalf("fields = %d, want 52", fields)
	}
}
