package mcperrors

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
)

// TestExportServiceErrorsRefreshesRedactedSidecar pins the least-privilege
// contract (審查 C3-2): the sidecar holds only redacted rows, replaces itself
// wholesale on every export, and never stores raw credential text.
func TestExportServiceErrorsRefreshesRedactedSidecar(t *testing.T) {
	ctx := context.Background()
	sourcePath := testDatabase(t)
	source, err := db.Open(ctx, sourcePath, testKey, db.Options{})
	if err != nil {
		t.Fatalf("open source: %v", err)
	}
	defer source.Close()
	sidePath := filepath.Join(t.TempDir(), ExportFileName)
	side, err := db.Open(ctx, sidePath, testKey, db.Options{})
	if err != nil {
		t.Fatalf("open sidecar: %v", err)
	}
	defer side.Close()

	if err := ExportServiceErrors(ctx, source, side); err != nil {
		t.Fatalf("export: %v", err)
	}
	result, err := Search(ctx, sidePath, testKey, "", nil, nil, MaxResults)
	if err != nil {
		t.Fatalf("search sidecar: %v", err)
	}
	if result.ReturnedCount != 3 {
		t.Fatalf("sidecar rows = %d, want 3", result.ReturnedCount)
	}
	for _, item := range result.Items {
		if strings.Contains(item.Message, "sk-test-0123456789") {
			t.Fatalf("sidecar leaked raw credential text: %q", item.Message)
		}
	}

	// The export is a refresh: rows the source no longer has must vanish.
	if _, err := source.ExecContext(ctx,
		"DELETE FROM service_errors WHERE id = 'err-1'"); err != nil {
		t.Fatalf("delete source row: %v", err)
	}
	if err := ExportServiceErrors(ctx, source, side); err != nil {
		t.Fatalf("re-export: %v", err)
	}
	result, err = Search(ctx, sidePath, testKey, "", nil, nil, MaxResults)
	if err != nil {
		t.Fatalf("search refreshed sidecar: %v", err)
	}
	if result.ReturnedCount != 2 {
		t.Fatalf("refreshed sidecar rows = %d, want 2", result.ReturnedCount)
	}
}
