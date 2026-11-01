package store_test

import (
	"context"
	"database/sql"
	"encoding/hex"
	"os"
	"os/exec"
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

// TestSchemaMatchesPythonBaseline compares the schema this build creates with
// the schema vidora/migrations.py creates, statement by statement. This is the
// PR-06 acceptance criterion for "已部署資料庫的 Schema 意義不變".
func TestSchemaMatchesPythonBaseline(t *testing.T) {
	root := repoRoot(t)
	python := filepath.Join(root, ".venv", "bin", "python")
	if _, err := os.Stat(python); err != nil {
		t.Skip("no .venv python; run .venv/bin/python -m pip install -r requirements.txt")
	}
	ctx := context.Background()
	handle, _ := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	goSchema, err := store.SchemaFingerprint(ctx, handle)
	if err != nil {
		t.Fatalf("read Go schema: %v", err)
	}

	// Build the same database with the Python implementation.
	directory := t.TempDir()
	script := filepath.Join(directory, "build.py")
	if err := os.WriteFile(script, []byte(pythonSchemaScript), 0o600); err != nil {
		t.Fatalf("write helper: %v", err)
	}
	command := exec.Command(python, script, filepath.Join(directory, "python.sqlite3"))
	command.Dir = root
	command.Env = append(os.Environ(),
		"VIDORA_DATABASE_KEY="+hex.EncodeToString(testKey),
		"VIDORA_DATA_DIR="+directory,
		"PYTHONPATH="+root,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("python schema build failed: %v\n%s", err, output)
	}
	pythonSchema := splitFingerprint(string(output))

	if len(goSchema) != len(pythonSchema) {
		t.Fatalf("schema object count: Go %d, Python %d", len(goSchema), len(pythonSchema))
	}
	for index, line := range pythonSchema {
		if goSchema[index] != line {
			t.Fatalf("schema mismatch at %d:\n Python: %s\n Go:     %s", index, line, goSchema[index])
		}
	}
}

// pythonSchemaScript prints the same fingerprint SchemaFingerprint produces.
const pythonSchemaScript = `
import os, sys
from vidora import database, migrations

path = sys.argv[1]
connection = database.connect(path, isolation_level=None)
try:
    connection.execute("PRAGMA foreign_keys = ON")
    migrations.upgrade(connection, os.path.join(os.path.dirname(path), "backups"), "local")
    rows = connection.execute(
        "SELECT type || ' ' || name || ' ' || COALESCE(sql, '') FROM sqlite_master "
        "WHERE name NOT LIKE 'sqlite_%' AND name != 'schema_migrations' ORDER BY type, name"
    ).fetchall()
    for row in rows:
        sys.stdout.write(row[0].replace("\n", " ") + "\n")
finally:
    connection.close()
`

func splitFingerprint(output string) []string {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	for index, line := range lines {
		lines[index] = strings.TrimSpace(strings.ReplaceAll(line, "\n", " "))
	}
	return lines
}

func repoRoot(t *testing.T) string {
	t.Helper()
	directory, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatalf("cannot find go.mod above %s", directory)
		}
		directory = parent
	}
}
