package store_test

import (
	"context"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// testKey is a throwaway 256-bit key; it never protects real data.
var testKey = mustKey()

func mustKey() []byte {
	raw := strings.Repeat("2f", 32)
	key, err := hex.DecodeString(raw)
	if err != nil {
		panic(err)
	}
	return key
}

func openStore(t *testing.T) (*sql.DB, *store.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vidora.sqlite3")
	handle, err := db.Open(context.Background(), path, testKey, db.Options{})
	if err != nil {
		t.Fatalf("open encrypted database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	return handle, store.New(handle)
}

func TestManifestCoversEveryVersion(t *testing.T) {
	manifest, err := store.LoadManifest()
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	if manifest.LatestVersion != 43 {
		t.Fatalf("latest version = %d, want 43", manifest.LatestVersion)
	}
	if manifest.Placeholders["now"] != "{{now}}" || manifest.Placeholders["uuid"] != "{{uuid}}" {
		t.Fatalf("unexpected placeholders: %v", manifest.Placeholders)
	}
	for index, step := range manifest.Steps {
		if step.Version != index+1 {
			t.Fatalf("step %d has version %d; versions must be contiguous from 1", index, step.Version)
		}
		if step.Name == "" {
			t.Fatalf("step %d has no name", step.Version)
		}
		if len(step.Statements) == 0 {
			t.Fatalf("step %d (%s) recorded no statements", step.Version, step.Name)
		}
		for _, statement := range step.Statements {
			if strings.TrimSpace(statement.SQL) == "" {
				t.Fatalf("step %d contains an empty statement", step.Version)
			}
		}
	}
}

func TestApplyCreatesSchemaAtLatestVersion(t *testing.T) {
	ctx := context.Background()
	handle, _ := openStore(t)

	applied, err := store.Apply(ctx, handle)
	if err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	count, err := store.MigrationCount()
	if err != nil {
		t.Fatalf("migration count: %v", err)
	}
	if len(applied) != count || applied[0] != 1 || applied[len(applied)-1] != count {
		t.Fatalf("applied %v, want every version 1..%d", applied, count)
	}

	version, err := store.CurrentVersion(ctx, handle)
	if err != nil {
		t.Fatalf("current version: %v", err)
	}
	if version != 43 {
		t.Fatalf("current version = %d, want 43", version)
	}

	again, err := store.Apply(ctx, handle)
	if err != nil {
		t.Fatalf("second apply must be a no-op: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second apply applied %v, want nothing", again)
	}
}

func TestApplyRefusesNewerAndOlderDatabases(t *testing.T) {
	ctx := context.Background()
	handle, _ := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	// Pretend the database was written by a newer build.
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO schema_migrations(version, name, applied_at) VALUES (99, 'future', 'now')"); err != nil {
		t.Fatalf("seed future version: %v", err)
	}
	if _, err := store.Apply(ctx, handle); err == nil ||
		!strings.Contains(err.Error(), "請先升級 Vidora") {
		t.Fatalf("newer database must be refused, got %v", err)
	}
}

func TestApplyRefusesPopulatedVersionZero(t *testing.T) {
	ctx := context.Background()
	handle, _ := openStore(t)
	// A table without schema_migrations is a pre-versioning database, not a
	// fresh one: the recorded manifest cannot replay its upgrade branches.
	if _, err := handle.ExecContext(ctx, "CREATE TABLE folders (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("seed legacy table: %v", err)
	}
	if _, err := store.Apply(ctx, handle); err == nil ||
		!strings.Contains(err.Error(), "Python 版 Vidora") {
		t.Fatalf("populated v0 database must be refused, got %v", err)
	}
}

func TestPlaceholdersBecomeConcreteValues(t *testing.T) {
	ctx := context.Background()
	handle, _ := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	// Step 42 seeds web_search_settings with a timestamp placeholder; step 33
	// seeds membership_settings the same way.
	var updatedAt string
	if err := handle.QueryRowContext(ctx,
		"SELECT updated_at FROM web_search_settings WHERE id = 1").Scan(&updatedAt); err != nil {
		t.Fatalf("read seeded settings: %v", err)
	}
	if strings.Contains(updatedAt, "{{") || !strings.HasSuffix(updatedAt, "+00:00") {
		t.Fatalf("timestamp placeholder was not substituted: %q", updatedAt)
	}
}

// TestSchemaMatchesFrozenBaseline pins the schema this build creates to
// testdata/schema_fingerprint.txt, statement by statement. The file was
// captured from the Python implementation during the port (PR-06, "已部署資料庫
// 的 Schema 意義不變") and is the authority from v1.46.0 on: a migration that
// changes the deployed schema without saying so now fails here.
//
// Run the test with UPDATE_FIXTURES=1 to re-record it after an intentional
// schema change.
func TestSchemaMatchesFrozenBaseline(t *testing.T) {
	ctx := context.Background()
	handle, _ := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	current, err := store.SchemaFingerprint(ctx, handle)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}

	const baselinePath = "testdata/schema_fingerprint.txt"
	rendered := strings.Join(current, "\n") + "\n"
	if os.Getenv("UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(baselinePath, []byte(rendered), 0o644); err != nil {
			t.Fatalf("write baseline: %v", err)
		}
	}
	raw, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatalf("read baseline (run UPDATE_FIXTURES=1 go test ./internal/store): %v", err)
	}
	want := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")

	if len(current) != len(want) {
		t.Fatalf("schema object count: got %d, baseline %d", len(current), len(want))
	}
	for index, line := range want {
		if current[index] != strings.TrimSpace(line) {
			t.Fatalf("schema mismatch at %d:\n baseline: %s\n current:  %s", index, line, current[index])
		}
	}
}
