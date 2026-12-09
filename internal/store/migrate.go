package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/es94111/vidora/internal/db"
)

//go:embed migrations.json
var migrationsJSON []byte

// Manifest is the generated statement list for every migration step.
//
// It was recorded by replaying vidora/migrations.py against a fresh database
// during the port and is frozen from v1.46.0 on. TestSchemaMatchesFrozenBaseline
// pins the schema those statements create, so the manifest cannot drift
// unnoticed.
type Manifest struct {
	GeneratedBy   string            `json:"generated_by"`
	LatestVersion int               `json:"latest_version"`
	Placeholders  map[string]string `json:"placeholders"`
	Steps         []MigrationStep   `json:"steps"`
}

// MigrationStep is one versioned step: a name and the statements it applies.
//
// InPlace marks a step that is safe to apply to a populated database. Only the
// hand-written steps appended after the recorded manifest (44 onward) carry
// it: their statements are exactly what an existing database needs — a
// constant-default ADD COLUMN or CREATE ... IF NOT EXISTS — applied once under
// the schema_migrations guard. The recorded steps 1..43 only contain statements
// a fresh replay reached, so they cannot reproduce Python's data-dependent
// backfill branches on existing rows.
type MigrationStep struct {
	Version    int         `json:"version"`
	Name       string      `json:"name"`
	InPlace    bool        `json:"in_place"`
	Statements []Statement `json:"statements"`
}

// Statement is one recorded SQL statement and its bound parameters.
//
// Parameters carry a placeholder when the Python step interpolated a timestamp
// or a UUID; Substitutions replaces them at apply time.
type Statement struct {
	SQL    string `json:"sql"`
	Params []any  `json:"params"`
}

// LoadManifest parses the embedded manifest.
func LoadManifest() (*Manifest, error) {
	manifest := &Manifest{}
	if err := json.Unmarshal(migrationsJSON, manifest); err != nil {
		return nil, fmt.Errorf("migration manifest is unreadable: %w", err)
	}
	if len(manifest.Steps) == 0 {
		return nil, errors.New("migration manifest is empty")
	}
	if manifest.Placeholders["now"] == "" || manifest.Placeholders["uuid"] == "" {
		return nil, errors.New("migration manifest is missing placeholders")
	}
	if last := manifest.Steps[len(manifest.Steps)-1].Version; last != manifest.LatestVersion {
		return nil, fmt.Errorf("migration manifest latest_version %d does not match its last step %d",
			manifest.LatestVersion, last)
	}
	return manifest, nil
}

// LatestVersion is the schema version this build creates.
func LatestVersion() int {
	manifest, err := LoadManifest()
	if err != nil {
		return 0
	}
	return manifest.LatestVersion
}

// CurrentVersion reads the applied schema version, or 0 when the database has
// never been migrated. It mirrors vidora.migrations.current_version.
func CurrentVersion(ctx context.Context, handle *sql.DB) (int, error) {
	if db.IsPostgres(handle) {
		return CurrentPostgresVersion(ctx, handle)
	}
	var present int
	err := handle.QueryRowContext(ctx,
		"SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'").Scan(&present)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var version int
	if err := handle.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

// CurrentPostgresVersion reads the PostgreSQL schema version through a DB
// or a transaction. The caller controls the transaction's access mode.
func CurrentPostgresVersion(ctx context.Context, reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (int, error) {
	return postgresCurrentVersion(func(query string, fields ...any) error {
		return reader.QueryRowContext(ctx, query).Scan(fields...)
	})
}

// Populated reports whether the database already contains user tables, which
// decides between creating a fresh schema and refusing to touch an existing
// one that is not already at LatestVersion.
func Populated(ctx context.Context, handle *sql.DB) (bool, error) {
	return hasUserTables(ctx, handle)
}

func hasUserTables(ctx context.Context, handle *sql.DB) (bool, error) {
	if db.IsPostgres(handle) {
		var populated bool
		err := handle.QueryRowContext(ctx, postgresHasTables).Scan(&populated)
		return populated, err
	}
	var marker int
	err := handle.QueryRowContext(ctx,
		"SELECT 1 FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' LIMIT 1").Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Apply brings a database up to LatestVersion and returns the versions it
// applied, mirroring vidora.migrations.upgrade.
//
// A fresh database is created step by step so the resulting schema is byte-for-
// byte the schema Python produces, including any backfill Python performs while
// migrating. On a populated database only steps flagged InPlace may run — the
// hand-written steps (44 onward) whose statements are exactly right for
// existing rows. The recorded steps 1..43 only contain statements a fresh
// replay reached, so they cannot reproduce branches that trigger on existing
// rows and stay refused there: such a database must first be started once under
// v1.45.0, the last release that carried the Python upgrader (which reaches
// v43). This refusal keeps a database from being silently left half-migrated.
func Apply(ctx context.Context, handle *sql.DB) ([]int, error) {
	if db.IsPostgres(handle) {
		return applyPostgres(ctx, handle)
	}
	manifest, err := LoadManifest()
	if err != nil {
		return nil, err
	}
	current, err := CurrentVersion(ctx, handle)
	if err != nil {
		return nil, err
	}
	if current > manifest.LatestVersion {
		return nil, fmt.Errorf(
			"資料庫版本 v%d 比程式支援的 v%d 新，請先升級 Vidora", current, manifest.LatestVersion)
	}
	if current == manifest.LatestVersion {
		return nil, nil
	}
	populated, err := hasUserTables(ctx, handle)
	if err != nil {
		return nil, err
	}
	pending := make([]MigrationStep, 0, len(manifest.Steps))
	for _, step := range manifest.Steps {
		if step.Version > current {
			pending = append(pending, step)
		}
	}
	if populated {
		for _, step := range pending {
			if !step.InPlace {
				return nil, fmt.Errorf(
					"資料庫在 v%d，升級步驟 v%d（%s）無法在既有資料上安全重放：凍結的既有資料庫升級請先以 es94111/vidora:v1.45.0 啟動一次，完成後再改用此版本",
					current, step.Version, step.Name)
			}
		}
	}
	applied := make([]int, 0, len(pending))
	for _, step := range pending {
		if err := applyStep(ctx, handle, manifest, step); err != nil {
			return applied, err
		}
		applied = append(applied, step.Version)
	}
	return applied, nil
}

// applyStep runs one version in its own transaction, so a failure leaves the
// database at the previous version instead of half-upgraded.
func applyStep(ctx context.Context, handle *sql.DB, manifest *Manifest, step MigrationStep) error {
	transaction, err := handle.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	rollback := func(cause error) error {
		_ = transaction.Rollback()
		return fmt.Errorf("資料庫升級到 v%d（%s）失敗：%v", step.Version, step.Name, cause)
	}
	const createVersions = "CREATE TABLE IF NOT EXISTS schema_migrations (" +
		"version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)"
	if _, err := transaction.ExecContext(ctx, createVersions); err != nil {
		return rollback(err)
	}
	substitution := newSubstitution()
	for _, statement := range step.Statements {
		sqlText, params := substitution.prepare(statement)
		if _, err := transaction.ExecContext(ctx, sqlText, params...); err != nil {
			return rollback(err)
		}
	}
	if _, err := transaction.ExecContext(ctx,
		"INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)",
		step.Version, step.Name, Now()); err != nil {
		return rollback(err)
	}
	if err := transaction.Commit(); err != nil {
		return rollback(err)
	}
	return nil
}

// substitution replaces the manifest's placeholders with concrete values.
//
// A step can mention the same placeholder many times and they must agree: the
// interrupted-job backfill in step 2 stamps “updated_at“ and “finished_at“
// with one timestamp, and step 33/42 stamp their singleton row once.
type substitution struct {
	now  string
	uuid string
}

func newSubstitution() *substitution {
	return &substitution{
		now:  Now(),
		uuid: newUUID(),
	}
}

func (s *substitution) prepare(statement Statement) (string, []any) {
	nowPlaceholder := "{{now}}"
	uuidPlaceholder := "{{uuid}}"
	text := strings.ReplaceAll(statement.SQL, nowPlaceholder, s.now)
	text = strings.ReplaceAll(text, uuidPlaceholder, s.uuid)
	params := make([]any, len(statement.Params))
	for index, param := range statement.Params {
		value, ok := param.(string)
		if !ok {
			params[index] = param
			continue
		}
		switch value {
		case nowPlaceholder:
			params[index] = s.now
		case uuidPlaceholder:
			params[index] = s.uuid
		default:
			params[index] = param
		}
	}
	return text, params
}

// NewUUID returns a version 4 UUID rendered exactly like Python's
// uuid.uuid4(), so identifiers stay comparable across the two implementations.
func NewUUID() string { return newUUID() }

// newUUID returns a random version 4 UUID in the canonical form Python's
// uuid.uuid4() renders.
func newUUID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		// A failure here cannot be recovered from and must not silently produce a
		// duplicate key, so panic rather than write a predictable identifier.
		panic("store: cannot read random bytes for a UUID: " + err.Error())
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	return strings.Join([]string{
		hexOf(raw[0:4]), hexOf(raw[4:6]), hexOf(raw[6:8]), hexOf(raw[8:10]), hexOf(raw[10:16]),
	}, "-")
}

func hexOf(value []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(value)*2)
	for _, each := range value {
		out = append(out, digits[each>>4], digits[each&0x0f])
	}
	return string(out)
}

// SchemaFingerprint renders the schema as the sorted CREATE statements SQLite
// recorded, so a test can compare a Go-built database with a Python-built one
// without depending on page layout or timestamps.
func SchemaFingerprint(ctx context.Context, handle *sql.DB) ([]string, error) {
	var fingerprint []string
	err := func() error {
		rows, err := handle.QueryContext(ctx,
			"SELECT type || ' ' || name || ' ' || COALESCE(sql, '') FROM sqlite_master "+
				"WHERE name NOT LIKE 'sqlite_%' AND name != 'schema_migrations' ORDER BY type, name")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				return err
			}
			fingerprint = append(fingerprint, strings.TrimSpace(strings.ReplaceAll(line, "\n", " ")))
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, err
	}
	return fingerprint, nil
}

// MigrationCount reports how many steps the embedded manifest contains.
func MigrationCount() (int, error) {
	manifest, err := LoadManifest()
	if err != nil {
		return 0, err
	}
	return len(manifest.Steps), nil
}

// StatementCount reports how many statements the manifest applies in total.
func StatementCount() (int, error) {
	manifest, err := LoadManifest()
	if err != nil {
		return 0, err
	}
	total := 0
	for _, step := range manifest.Steps {
		total += len(step.Statements)
	}
	return total, nil
}
