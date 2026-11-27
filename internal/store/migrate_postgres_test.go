package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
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

func TestPostgresManifestMatchesFrozenBaseline(t *testing.T) {
	manifest, err := loadPostgresManifest()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(manifest.Steps[:firstPostgresSchemaVersion])
	if err != nil {
		t.Fatal(err)
	}
	// Preserve V1-V59 once released. Future changes append an InPlace step.
	const frozen = "354061456ecc162f768716b8d5e419e1d80beadd936583363077392df9c20831"
	if got := fmt.Sprintf("%x", sha256.Sum256(encoded)); got != frozen {
		t.Fatalf("the v59 PostgreSQL migration baseline changed (got %s)", got)
	}
}

func TestPostgresBootstrapRollsBackOnFailure(t *testing.T) {
	ctx := context.Background()
	handle, err := db.OpenPostgres(ctx, testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	manifest, err := loadPostgresManifest()
	if err != nil {
		t.Fatal(err)
	}
	last := &manifest.Steps[len(manifest.Steps)-1]
	last.Statements = append(last.Statements, Statement{SQL: "SELECT no_such_bootstrap_column"})
	if applied, err := applyNextPostgresSteps(ctx, handle, manifest); err == nil || len(applied) != 0 {
		t.Fatalf("applied %v despite failing bootstrap: %v", applied, err)
	}
	if populated, err := Populated(ctx, handle); err != nil || populated {
		t.Fatalf("bootstrap left database partially initialized: %v %v", populated, err)
	}
	if _, err := Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresRejectsUnreleasedSchema(t *testing.T) {
	ctx := context.Background()
	handle, err := db.OpenPostgres(ctx, testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	if _, err := handle.ExecContext(ctx, createPostgresVersions); err != nil {
		t.Fatal(err)
	}
	const version = 35
	if _, err := handle.ExecContext(ctx, "INSERT INTO schema_migrations VALUES (?, ?, ?)", version, "legacy", Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ctx, handle); err == nil || !strings.Contains(err.Error(), "早於 Vidora") {
		t.Fatalf("published migration accepted a pre-release database: %v", err)
	}
	if actual, err := CurrentVersion(ctx, handle); err != nil || actual != version {
		t.Fatalf("refusal did not preserve old schema version: %d %v", actual, err)
	}
}

func TestPostgresRequiresInPlaceUpgrades(t *testing.T) {
	ctx := context.Background()
	handle, err := db.OpenPostgres(ctx, testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if _, err := Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}

	manifest, err := loadPostgresManifest()
	if err != nil {
		t.Fatal(err)
	}
	manifest.LatestVersion++
	manifest.Steps = append(manifest.Steps, MigrationStep{
		Version: manifest.LatestVersion,
		Name:    "future",
		Statements: []Statement{
			{SQL: "CREATE TABLE review_fixture (id BIGINT PRIMARY KEY)"},
		},
	})
	if _, err := applyNextPostgresSteps(ctx, handle, manifest); err == nil || !strings.Contains(err.Error(), "安全重放") {
		t.Fatalf("accepted a populated-database migration without InPlace: %v", err)
	}
	last := &manifest.Steps[len(manifest.Steps)-1]
	last.InPlace = true
	applied, err := applyNextPostgresSteps(ctx, handle, manifest)
	if err != nil || len(applied) != 1 || applied[0] != manifest.LatestVersion {
		t.Fatalf("did not apply the replay-safe migration: %v %v", applied, err)
	}
}
