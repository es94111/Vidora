package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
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
	// The hash was re-frozen once, deliberately, when the v44-v59 steps gained
	// the in_place flags migrations.json always had: that alignment touched
	// metadata only — no released statement changed — and without it the two
	// manifests cannot satisfy the InPlace parity guard.
	const frozen = "52f046af0e796b01d9ebd473f4a36ac74bfce4bba3b8fbff2c73da013ff7893f"
	if got := fmt.Sprintf("%x", sha256.Sum256(encoded)); got != frozen {
		t.Fatalf("the v59 PostgreSQL migration baseline changed (got %s)", got)
	}
}

// TestPostgresManifestInPlaceParity is the database-free guard against the
// two hand-maintained manifests drifting apart on InPlace: v60 shipped with
// in_place in migrations.json but not in migrations.postgres.json, and every
// populated PostgreSQL database at v59 then refused to start.
func TestPostgresManifestInPlaceParity(t *testing.T) {
	sqlite, err := LoadManifest()
	if err != nil {
		t.Fatal(err)
	}
	postgres, err := loadPostgresManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(postgres.Steps) != len(sqlite.Steps) {
		t.Fatalf("step counts differ: PostgreSQL %d, SQLite %d", len(postgres.Steps), len(sqlite.Steps))
	}
	for i, step := range postgres.Steps {
		if step.InPlace != sqlite.Steps[i].InPlace {
			t.Fatalf("step v%d (%s) in_place differs: PostgreSQL %v, SQLite %v",
				step.Version, step.Name, step.InPlace, sqlite.Steps[i].InPlace)
		}
	}
	last := postgres.Steps[len(postgres.Steps)-1]
	if !last.InPlace {
		t.Fatalf("latest step v%d (%s) must stay replay-safe for populated databases", last.Version, last.Name)
	}
}

// TestPostgresInPlaceUpgradeFromV59 replays the production failure: a
// populated database released at v59 (the first PostgreSQL schema) starts on
// a build whose latest step is v60 and must upgrade in place, keep its rows,
// and land on exactly the fresh-build schema.
func TestPostgresInPlaceUpgradeFromV59(t *testing.T) {
	ctx := context.Background()
	handle, err := db.OpenPostgres(ctx, testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	// Build the database exactly as the v59 release left it: replay the
	// PostgreSQL manifest prefix through the normal fresh-build path.
	manifest, err := loadPostgresManifest()
	if err != nil {
		t.Fatal(err)
	}
	released := *manifest
	released.LatestVersion = firstPostgresSchemaVersion
	released.Steps = manifest.Steps[:firstPostgresSchemaVersion]
	for {
		applied, err := applyNextPostgresSteps(ctx, handle, &released)
		if err != nil {
			t.Fatalf("build v59 database: %v", err)
		}
		if len(applied) == 0 {
			break
		}
	}
	if current, err := CurrentVersion(ctx, handle); err != nil || current != firstPostgresSchemaVersion {
		t.Fatalf("built version = %d (%v), want %d", current, err, firstPostgresSchemaVersion)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO folders(id, name, archived, created_at) VALUES ('existing-folder', '既有資料夾', 0, 'now')"); err != nil {
		t.Fatalf("seed v59 row: %v", err)
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("in-place upgrade from v59 must not refuse: %v", err)
	}
	if !slices.Equal(applied, []int{60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [60 61 62 63 64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	var name string
	if err := handle.QueryRowContext(ctx,
		"SELECT name FROM folders WHERE id = 'existing-folder'").Scan(&name); err != nil || name != "既有資料夾" {
		t.Fatalf("existing row = %q (%v), want it preserved", name, err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO megas4_settings(id, payload, updated_at) VALUES (1, '{}', 'now')"); err != nil {
		t.Fatalf("megas4_settings must exist after the upgrade: %v", err)
	}
	if again, err := Apply(ctx, handle); err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}

	fresh, err := db.OpenPostgres(ctx, testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if _, err := Apply(ctx, fresh); err != nil {
		t.Fatalf("fresh build: %v", err)
	}
	upgradedSchema, err := postgresSchemaCatalog(ctx, handle)
	if err != nil {
		t.Fatalf("read upgraded schema: %v", err)
	}
	freshSchema, err := postgresSchemaCatalog(ctx, fresh)
	if err != nil {
		t.Fatalf("read fresh schema: %v", err)
	}
	if !slices.Equal(upgradedSchema, freshSchema) {
		for i := 0; i < len(upgradedSchema) && i < len(freshSchema); i++ {
			if upgradedSchema[i] != freshSchema[i] {
				t.Fatalf("upgraded schema differs from fresh build:\n upgraded: %s\n fresh:    %s", upgradedSchema[i], freshSchema[i])
			}
		}
		t.Fatalf("schema object count: upgraded %d, fresh %d", len(upgradedSchema), len(freshSchema))
	}
}

// postgresSchemaCatalog renders the live schema (tables, columns, indexes)
// as sorted lines so an upgraded database can be compared with a fresh build
// the same way SchemaFingerprint compares SQLite schemas.
func postgresSchemaCatalog(ctx context.Context, handle *sql.DB) ([]string, error) {
	queries := []string{
		"SELECT 'table ' || tablename FROM pg_catalog.pg_tables WHERE schemaname = 'public'",
		`SELECT 'column ' || table_name || '.' || column_name || ' ' || data_type ||
			' nullable=' || is_nullable || ' default=' || COALESCE(column_default, '')
			FROM information_schema.columns WHERE table_schema = 'public'`,
		"SELECT 'index ' || indexname || ' ' || indexdef FROM pg_catalog.pg_indexes WHERE schemaname = 'public'",
	}
	var catalog []string
	for _, query := range queries {
		rows, err := handle.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				rows.Close()
				return nil, err
			}
			catalog = append(catalog, line)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	slices.Sort(catalog)
	return catalog, nil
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

// TestPostgresInPlaceUpgradeFromV60 replays the Cloudflare Tunnel
// release step: a populated database at v60 (the MEGA S4 release) must
// gain tunnel_settings in place via v61 — the step whose in_place flag
// both manifests must carry (see TestPostgresManifestInPlaceParity) —
// keep its rows, and land on exactly the fresh-build schema.
func TestPostgresInPlaceUpgradeFromV60(t *testing.T) {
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
	released := *manifest
	released.LatestVersion = 60
	released.Steps = manifest.Steps[:60]
	for {
		applied, err := applyNextPostgresSteps(ctx, handle, &released)
		if err != nil {
			t.Fatalf("build v60 database: %v", err)
		}
		if len(applied) == 0 {
			break
		}
	}
	if current, err := CurrentVersion(ctx, handle); err != nil || current != 60 {
		t.Fatalf("built version = %d (%v), want 60", current, err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO megas4_settings(id, payload, updated_at) VALUES (1, '{}', 'now')"); err != nil {
		t.Fatalf("seed v60 row: %v", err)
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("in-place upgrade from v60 must not refuse: %v", err)
	}
	if !slices.Equal(applied, []int{61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [61 62 63 64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO tunnel_settings(id, payload, updated_at) VALUES (1, '{}', 'now')"); err != nil {
		t.Fatalf("tunnel_settings must exist after the upgrade: %v", err)
	}
	var kept int
	if err := handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM megas4_settings").Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("existing rows = %d (%v), want 1", kept, err)
	}
	if again, err := Apply(ctx, handle); err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}

	fresh, err := db.OpenPostgres(ctx, testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if _, err := Apply(ctx, fresh); err != nil {
		t.Fatalf("fresh build: %v", err)
	}
	upgradedSchema, err := postgresSchemaCatalog(ctx, handle)
	if err != nil {
		t.Fatalf("read upgraded schema: %v", err)
	}
	freshSchema, err := postgresSchemaCatalog(ctx, fresh)
	if err != nil {
		t.Fatalf("read fresh schema: %v", err)
	}
	if !slices.Equal(upgradedSchema, freshSchema) {
		t.Fatalf("upgraded schema differs from fresh build (%d vs %d objects)", len(upgradedSchema), len(freshSchema))
	}
}

// TestPostgresReadingTTSGeminiProviderUpgradeFromV63 mirrors the SQLite
// upgrade: v63's CHECK rejected the gemini provider the admin settings
// save, v64 swaps the constraint in place, stored keys survive, and
// unknown providers stay rejected.
func TestPostgresReadingTTSGeminiProviderUpgradeFromV63(t *testing.T) {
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
	released := *manifest
	released.LatestVersion = 63
	released.Steps = manifest.Steps[:63]
	for {
		applied, err := applyNextPostgresSteps(ctx, handle, &released)
		if err != nil {
			t.Fatalf("build v63 database: %v", err)
		}
		if len(applied) == 0 {
			break
		}
	}
	if current, err := CurrentVersion(ctx, handle); err != nil || current != 63 {
		t.Fatalf("built version = %d (%v), want 63", current, err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint) VALUES ('openai', 'ciphertext', 'fingerprint')"); err != nil {
		t.Fatalf("seed v63 key: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint) VALUES ('gemini', 'ciphertext', 'fingerprint')"); err == nil {
		t.Fatal("v63 schema must still reject the gemini provider")
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("in-place upgrade from v63 must not refuse: %v", err)
	}
	if !slices.Equal(applied, []int{64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint) VALUES ('gemini', 'ciphertext', 'fingerprint')"); err != nil {
		t.Fatalf("gemini key must be storable after the upgrade: %v", err)
	}
	var kept int
	if err := handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM reading_tts_keys").Scan(&kept); err != nil || kept != 2 {
		t.Fatalf("stored keys = %d (%v), want 2", kept, err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint) VALUES ('unknown', 'ciphertext', 'fingerprint')"); err == nil {
		t.Fatal("reading_tts_keys must still reject an unknown provider")
	}
	if again, err := Apply(ctx, handle); err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}

// TestPostgresAIUsageTrackingFieldsUpgradeFromV64 mirrors the SQLite
// upgrade: v65 adds the ai_usage tracking columns with empty/NULL defaults
// on PostgreSQL as well.
func TestPostgresAIUsageTrackingFieldsUpgradeFromV64(t *testing.T) {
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
	released := *manifest
	released.LatestVersion = 64
	released.Steps = manifest.Steps[:64]
	for {
		applied, err := applyNextPostgresSteps(ctx, handle, &released)
		if err != nil {
			t.Fatalf("build v64 database: %v", err)
		}
		if len(applied) == 0 {
			break
		}
	}
	if current, err := CurrentVersion(ctx, handle); err != nil || current != 64 {
		t.Fatalf("built version = %d (%v), want 64", current, err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO ai_usage(id, owner, kind, model, status, created_at) "+
			"VALUES ('usage-1', 'owner@example.test', 'chat', 'model-1', 'success', '2026-01-01T00:00:00+00:00')"); err != nil {
		t.Fatalf("seed v64 usage row: %v", err)
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("in-place upgrade from v64 must not refuse: %v", err)
	}
	if !slices.Equal(applied, []int{65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	var requestID string
	var upstreamStatus sql.NullInt64
	if err := handle.QueryRowContext(ctx,
		"SELECT request_id, upstream_status FROM ai_usage WHERE id = 'usage-1'").Scan(&requestID, &upstreamStatus); err != nil {
		t.Fatalf("read upgraded row: %v", err)
	}
	if requestID != "" || upstreamStatus.Valid {
		t.Fatalf("old row defaults = %q %v, want empty string and NULL", requestID, upstreamStatus)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO ai_usage(id, owner, kind, model, status, created_at, request_id, provider_request_id, "+
			"upstream_status, error_code, reported_chars, estimated_chars) VALUES "+
			"('usage-2', 'owner@example.test', 'tts', 'eleven_multilingual_v2', 'error', '2026-01-02T00:00:00+00:00', "+
			"'req-1', 'provider-req-1', 404, 'voice_unavailable', 120, 118)"); err != nil {
		t.Fatalf("tracked row must be storable after the upgrade: %v", err)
	}
	if again, err := Apply(ctx, handle); err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}

// TestPostgresReadingClientEventClaimsUpgradeFromV65 mirrors the SQLite
// upgrade: v66 adds the reading_client_event_claims table whose
// (owner, event_key) primary key arbitrates concurrent client-event
// reports on PostgreSQL as well.
func TestPostgresReadingClientEventClaimsUpgradeFromV65(t *testing.T) {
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
	released := *manifest
	released.LatestVersion = 65
	released.Steps = manifest.Steps[:65]
	for {
		applied, err := applyNextPostgresSteps(ctx, handle, &released)
		if err != nil {
			t.Fatalf("build v65 database: %v", err)
		}
		if len(applied) == 0 {
			break
		}
	}
	if current, err := CurrentVersion(ctx, handle); err != nil || current != 65 {
		t.Fatalf("built version = %d (%v), want 65", current, err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_client_event_claims(owner, event_key, error_id, created_at) "+
			"VALUES ('owner@example.test', 'key-1', 'err-1', '2026-01-01T00:00:00.000000+00:00')"); err == nil {
		t.Fatal("v65 schema must not have the claims table yet")
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("in-place upgrade from v65 must not refuse: %v", err)
	}
	if !slices.Equal(applied, []int{66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_client_event_claims(owner, event_key, error_id, created_at) "+
			"VALUES ('owner@example.test', 'key-1', 'err-1', '2026-01-01T00:00:00.000000+00:00')"); err != nil {
		t.Fatalf("claim must be storable after the upgrade: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_client_event_claims(owner, event_key, error_id, created_at) "+
			"VALUES ('owner@example.test', 'key-1', 'err-2', '2026-01-01T00:00:01.000000+00:00')"); err == nil {
		t.Fatal("the claims primary key must reject a second claim for the same owner and key")
	}
	if again, err := Apply(ctx, handle); err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}
