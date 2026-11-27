package store

import (
	"context"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/testpg"
)

func TestPostgresMigrations(t *testing.T) {
	ctx := context.Background()
	dsn := testpg.URL(t)
	handle, err := db.OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	if current, err := CurrentVersion(ctx, handle); err != nil || current != 0 {
		t.Fatalf("empty version = %d, %v", current, err)
	}
	versions, err := Apply(ctx, handle)
	if err != nil || len(versions) != LatestVersion() {
		t.Fatalf("applied %v, err=%v", versions, err)
	}
	if versions, err := Apply(ctx, handle); err != nil || len(versions) != 0 {
		t.Fatalf("reapplied %v, err=%v", versions, err)
	}
	if _, err := handle.ExecContext(ctx, "INSERT INTO schema_migrations VALUES (?, ?, ?)", LatestVersion()+1, "future", Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ctx, handle); err == nil {
		t.Fatal("newer schema was accepted")
	}
}
