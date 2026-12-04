package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/es94111/vidora/internal/db"
	"github.com/jackc/pgx/v5"
)

//go:embed migrations.postgres.json
var postgresMigrationsJSON []byte

// PostgreSQL was first released with schema v59. The preceding steps only
// build a fresh schema and include operations that can discard existing data.
const firstPostgresSchemaVersion = 59

func loadPostgresManifest() (*Manifest, error) {
	var manifest Manifest
	if err := json.Unmarshal(postgresMigrationsJSON, &manifest); err != nil {
		return nil, fmt.Errorf("invalid PostgreSQL migration manifest: %w", err)
	}
	sqlite, err := LoadManifest()
	if err != nil {
		return nil, err
	}
	if manifest.LatestVersion != sqlite.LatestVersion || len(manifest.Steps) != len(sqlite.Steps) {
		return nil, fmt.Errorf("PostgreSQL and SQLite migration versions differ")
	}
	for i, step := range manifest.Steps {
		if step.Version != i+1 || step.Version != sqlite.Steps[i].Version || step.Name != sqlite.Steps[i].Name {
			return nil, fmt.Errorf("PostgreSQL migration step %d differs from SQLite", i+1)
		}
		// InPlace is load-bearing metadata, not decoration: a step missing it
		// in one manifest makes populated databases refuse to start. The two
		// manifests are maintained by hand, so fail loudly on any drift.
		if step.InPlace != sqlite.Steps[i].InPlace {
			return nil, fmt.Errorf("PostgreSQL migration step %d (%s) in_place differs from SQLite", step.Version, step.Name)
		}
	}
	return &manifest, nil
}

const postgresHasVersions = "SELECT to_regclass('public.schema_migrations') IS NOT NULL"
const postgresHasTables = "SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_tables WHERE schemaname = 'public')"
const maxSchemaVersion = "SELECT COALESCE(MAX(version), 0) FROM schema_migrations"
const createPostgresVersions = "CREATE TABLE schema_migrations (version BIGINT PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)"

type schemaScan func(string, ...any) error

// Use the same version check while holding the migration lock in a transaction.
func postgresCurrentVersion(scan schemaScan) (int, error) {
	var present bool
	if err := scan(postgresHasVersions, &present); err != nil || !present {
		return 0, err
	}
	var version int
	err := scan(maxSchemaVersion, &version)
	return version, err
}

func applyPostgres(ctx context.Context, handle *sql.DB) ([]int, error) {
	manifest, err := loadPostgresManifest()
	if err != nil {
		return nil, err
	}
	var applied []int
	for {
		versions, err := applyNextPostgresSteps(ctx, handle, manifest)
		if err != nil || len(versions) == 0 {
			return applied, err
		}
		applied = append(applied, versions...)
	}
}

func applyNextPostgresSteps(ctx context.Context, handle *sql.DB, manifest *Manifest) ([]int, error) {
	// BeginTx holds db.TxLock for the transaction. Check the stored version
	// after acquiring it so simultaneous starts never replay a step.
	tx, err := handle.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := postgresCurrentVersion(func(query string, fields ...any) error {
		return tx.QueryRowContext(ctx, query).Scan(fields...)
	})
	if err != nil {
		return nil, err
	}
	if current < 0 || current > manifest.LatestVersion {
		return nil, fmt.Errorf("不支援 PostgreSQL 資料庫版本 v%d（程式版本 v%d），請檢查 Vidora 版本", current, manifest.LatestVersion)
	}
	if current == manifest.LatestVersion {
		return nil, nil
	}
	exec := func(query string, args ...any) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	}

	var applied []int
	if current == 0 {
		var populated bool
		if err := tx.QueryRowContext(ctx, postgresHasTables).Scan(&populated); err != nil {
			return nil, err
		}
		if populated {
			return nil, fmt.Errorf("PostgreSQL 資料庫已有資料表且缺少 Vidora schema 版本")
		}
		applied, err = createFreshPostgresSchema(exec, manifest)
	} else {
		if current < firstPostgresSchemaVersion {
			return nil, fmt.Errorf("PostgreSQL v%d 早於 Vidora 首個支援的 v%d，請使用完整備份復原", current, firstPostgresSchemaVersion)
		}
		pending := manifest.Steps[current:]
		for _, step := range pending {
			if !step.InPlace {
				return nil, fmt.Errorf("PostgreSQL 升級步驟 v%d（%s）無法在既有資料上安全重放", step.Version, step.Name)
			}
		}
		err = execPostgresStep(exec, pending[0])
		applied = []int{pending[0].Version}
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return applied, nil
}

// CreatePostgresSchema creates the same versioned schema inside an offline
// import transaction, which can roll back the schema and imported rows together.
func CreatePostgresSchema(ctx context.Context, tx pgx.Tx) error {
	manifest, err := loadPostgresManifest()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, db.TxLock); err != nil {
		return db.PostgresError(err)
	}
	var populated bool
	if err := tx.QueryRow(ctx, postgresHasTables).Scan(&populated); err != nil {
		return db.PostgresError(err)
	}
	if populated {
		return fmt.Errorf("PostgreSQL import requires an empty application database")
	}
	exec := func(query string, args ...any) error {
		_, err := tx.Exec(ctx, query, args...)
		return db.PostgresError(err)
	}
	_, err = createFreshPostgresSchema(exec, manifest)
	return err
}

func createFreshPostgresSchema(exec func(string, ...any) error, manifest *Manifest) ([]int, error) {
	if err := exec(createPostgresVersions); err != nil {
		return nil, err
	}
	applied := make([]int, 0, len(manifest.Steps))
	for _, step := range manifest.Steps {
		if err := execPostgresStep(exec, step); err != nil {
			return nil, err
		}
		applied = append(applied, step.Version)
	}
	return applied, nil
}

func execPostgresStep(exec func(string, ...any) error, step MigrationStep) error {
	substitution := newSubstitution()
	for index, statement := range step.Statements {
		query, args := substitution.prepare(statement)
		if err := exec(query, args...); err != nil {
			return fmt.Errorf("PostgreSQL schema v%d (%s), statement %d: %w", step.Version, step.Name, index+1, err)
		}
	}
	return exec("INSERT INTO schema_migrations(version, name, applied_at) VALUES ($1, $2, $3)", step.Version, step.Name, Now())
}
