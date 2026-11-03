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
	if manifest.LatestVersion != 46 {
		t.Fatalf("latest version = %d, want 46", manifest.LatestVersion)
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
	if version != 46 {
		t.Fatalf("current version = %d, want 46", version)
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
		!strings.Contains(err.Error(), "v1.45.0") {
		t.Fatalf("populated v0 database must be refused, got %v", err)
	}
}

// TestApplyUpgradesPopulatedDatabaseThroughInPlaceSteps covers the path every
// existing deployment takes on upgrade: a populated database at v45 (the schema
// the frozen Python upgrader last produced) must reach v46 through the pending
// step flagged safe for existing rows, and the upgraded schema must be
// identical to what a fresh build produces.
func TestApplyUpgradesPopulatedDatabaseThroughInPlaceSteps(t *testing.T) {
	ctx := context.Background()
	handle, _ := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	// Roll the schema back to v45: drop the v46 indexes and its version row so
	// the database looks exactly like one v1.45.0 last upgraded.
	for _, name := range []string{"idx_segments_video_ordinal", "idx_translation_cues_video_ordinal",
		"idx_version_translation_cues", "idx_processing_jobs_queued", "idx_processing_jobs_running"} {
		if _, err := handle.ExecContext(ctx, "DROP INDEX "+name); err != nil {
			t.Fatalf("drop %s: %v", name, err)
		}
	}
	if _, err := handle.ExecContext(ctx, "DELETE FROM schema_migrations WHERE version = 46"); err != nil {
		t.Fatalf("roll back version row: %v", err)
	}
	version, err := store.CurrentVersion(ctx, handle)
	if err != nil || version != 45 {
		t.Fatalf("rolled-back version = %d (%v), want 45", version, err)
	}

	applied, err := store.Apply(ctx, handle)
	if err != nil {
		t.Fatalf("in-place upgrade must apply the step flagged safe: %v", err)
	}
	if len(applied) != 1 || applied[0] != 46 {
		t.Fatalf("applied %v, want exactly [46]", applied)
	}
	version, err = store.CurrentVersion(ctx, handle)
	if err != nil || version != 46 {
		t.Fatalf("upgraded version = %d (%v), want 46", version, err)
	}

	upgraded, err := store.SchemaFingerprint(ctx, handle)
	if err != nil {
		t.Fatalf("read upgraded schema: %v", err)
	}
	freshHandle, _ := openStore(t)
	if _, err := store.Apply(ctx, freshHandle); err != nil {
		t.Fatalf("build fresh schema: %v", err)
	}
	fresh, err := store.SchemaFingerprint(ctx, freshHandle)
	if err != nil {
		t.Fatalf("read fresh schema: %v", err)
	}
	if len(upgraded) != len(fresh) {
		t.Fatalf("schema object count: upgraded %d, fresh %d", len(upgraded), len(fresh))
	}
	for index := range fresh {
		if upgraded[index] != fresh[index] {
			t.Fatalf("upgraded schema differs from fresh build at %d:\n fresh:    %s\n upgraded: %s",
				index, fresh[index], upgraded[index])
		}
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
