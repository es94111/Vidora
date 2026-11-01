package mcperrors

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

var testKey = func() []byte {
	key, err := hex.DecodeString(strings.Repeat("5a", 32))
	if err != nil {
		panic(err)
	}
	return key
}()

func testDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vidora.sqlite3")
	handle, err := db.Open(context.Background(), path, testKey, db.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply: %v", err)
	}
	rows := [][]any{
		{"err-1", "owner@example.test", "ask", "complete", "svc", "", "video", "plain failure", 0, "2026-05-04T10:00:00.000000+00:00"},
		{"err-2", "owner@example.test", "summary", "complete", "svc", "", "video", "api_key=sk-test-0123456789", 1, "2026-05-04T11:00:00.000000+00:00"},
		{"err-3", "owner@example.test", "ask", "complete", "svc", "", "video", "100%_literal", 0, "2026-05-04T12:00:00.000000+00:00"},
	}
	for _, row := range rows {
		if _, err := handle.ExecContext(context.Background(),
			"INSERT INTO service_errors(id,owner,source,operation,service_id,job_id,video_id,message,resolved,created_at) "+
				"VALUES (?,?,?,?,?,?,?,?,?,?)", row...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	if err := handle.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return path
}

func TestSearchOrdersAndPages(t *testing.T) {
	path := testDatabase(t)
	result, err := Search(context.Background(), path, testKey, "", nil, nil, 2)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(result.Items) != 2 || !result.HasMore || result.Limit != 2 || result.ReturnedCount != 2 {
		t.Fatalf("unexpected page: %+v", result)
	}
	if result.Items[0].ID != "err-3" || result.Items[1].ID != "err-2" {
		t.Fatalf("unexpected order: %+v", result.Items)
	}
}

func TestSearchEscapesLikeAndSource(t *testing.T) {
	path := testDatabase(t)
	literal, err := Search(context.Background(), path, testKey, "100%_", nil, nil, 20)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(literal.Items) != 1 || literal.Items[0].ID != "err-3" {
		t.Fatalf("wildcards were not escaped: %+v", literal.Items)
	}
	source := "  summary  "
	filtered, err := Search(context.Background(), path, testKey, "", &source, nil, 20)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(filtered.Items) != 1 || filtered.Items[0].ID != "err-2" {
		t.Fatalf("source filter: %+v", filtered.Items)
	}
}

func TestSearchResolvedAndRedaction(t *testing.T) {
	path := testDatabase(t)
	resolved := true
	done, err := Search(context.Background(), path, testKey, "", nil, &resolved, 20)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(done.Items) != 1 || done.Items[0].ID != "err-2" {
		t.Fatalf("resolved filter: %+v", done.Items)
	}
	if strings.Contains(done.Items[0].Message, "sk-test") || !strings.Contains(done.Items[0].Message, "已隱藏") {
		t.Fatalf("message was not redacted: %q", done.Items[0].Message)
	}
}

func TestSearchValidatesArguments(t *testing.T) {
	path := testDatabase(t)
	if _, err := Search(context.Background(), path, testKey, strings.Repeat("a", MaxQueryLength+1), nil, nil, 20); err == nil {
		t.Fatal("long query must fail")
	}
	long := strings.Repeat("a", MaxSourceLength+1)
	if _, err := Search(context.Background(), path, testKey, "", &long, nil, 20); err == nil {
		t.Fatal("long source must fail")
	}
	for _, limit := range []int{0, MaxResults + 1} {
		if _, err := Search(context.Background(), path, testKey, "", nil, nil, limit); err == nil {
			t.Fatalf("limit %d must fail", limit)
		}
	}
}

func TestGetAndMissing(t *testing.T) {
	path := testDatabase(t)
	got, err := Get(context.Background(), path, testKey, " err-1 ")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Error == nil || got.Error.ID != "err-1" || got.Error.Resolved {
		t.Fatalf("unexpected record: %+v", got.Error)
	}
	missing, err := Get(context.Background(), path, testKey, "nope")
	if err != nil {
		t.Fatalf("get missing: %v", err)
	}
	if missing.Error != nil {
		t.Fatalf("missing record: %+v", missing.Error)
	}
	if _, err := Get(context.Background(), path, testKey, "  "); err == nil {
		t.Fatal("blank id must fail")
	}
	if _, err := Get(context.Background(), path, testKey, strings.Repeat("a", MaxErrorIDLen+1)); err == nil {
		t.Fatal("long id must fail")
	}
}

func TestUnavailableDatabaseIsSafe(t *testing.T) {
	_, err := Search(context.Background(), filepath.Join(t.TempDir(), "missing.sqlite3"), testKey, "", nil, nil, 20)
	var dataErr *DataError
	if !errors.As(err, &dataErr) {
		t.Fatalf("expected DataError, got %v", err)
	}
	if strings.Contains(err.Error(), "SELECT") || strings.Contains(err.Error(), "sqlite") {
		t.Fatalf("error leaks internals: %v", err)
	}
}
