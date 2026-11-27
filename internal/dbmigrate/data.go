package dbmigrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"math"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/db"
	"github.com/jackc/pgx/v5"
)

// TableCheck describes the verified data without exposing the contents of rows.
type TableCheck struct {
	Table  string `json:"table"`
	Rows   int64  `json:"rows"`
	SHA256 string `json:"sha256"`
}

type fingerprint struct {
	digest hash.Hash
	count  int64
}

func newFingerprint() *fingerprint { return &fingerprint{digest: sha256.New()} }

func (f *fingerprint) write(values []any) error {
	f.count++
	var buf [8]byte
	for _, value := range values {
		switch value := value.(type) {
		case nil:
			f.digest.Write([]byte{0})
		case int64:
			f.digest.Write([]byte{1})
			binary.BigEndian.PutUint64(buf[:], uint64(value))
			f.digest.Write(buf[:])
		case float64:
			f.digest.Write([]byte{2})
			binary.BigEndian.PutUint64(buf[:], math.Float64bits(value))
			f.digest.Write(buf[:])
		case string:
			f.digest.Write([]byte{3})
			binary.BigEndian.PutUint64(buf[:], uint64(len(value)))
			f.digest.Write(buf[:])
			f.digest.Write([]byte(value))
		case []byte:
			f.digest.Write([]byte{4})
			binary.BigEndian.PutUint64(buf[:], uint64(len(value)))
			f.digest.Write(buf[:])
			f.digest.Write(value)
		default:
			return fmt.Errorf("unsupported row value type %T", value)
		}
	}
	return nil
}

func (f *fingerprint) table(name string) TableCheck {
	return TableCheck{Table: name, Rows: f.count, SHA256: hex.EncodeToString(f.digest.Sum(nil))}
}

type sqliteCopy struct {
	rows        *sql.Rows
	table       table
	values      []any
	pointers    []any
	fingerprint *fingerprint
	err         error
}

func openSQLiteCopy(ctx context.Context, source *sql.Tx, table table) (*sqliteCopy, error) {
	rows, err := source.QueryContext(ctx, table.selectSQL(true))
	if err != nil {
		return nil, fmt.Errorf("could not read SQLite table %s", table.name)
	}
	copy := &sqliteCopy{
		rows: rows, table: table, values: make([]any, len(table.columns)),
		pointers: make([]any, len(table.columns)), fingerprint: newFingerprint(),
	}
	for i := range copy.values {
		copy.pointers[i] = &copy.values[i]
	}
	return copy, nil
}

func (s *sqliteCopy) Next() bool { return s.rows.Next() }
func (s *sqliteCopy) Err() error {
	if s.err != nil {
		return s.err
	}
	return s.rows.Err()
}

func (s *sqliteCopy) Values() (values []any, err error) {
	// COPY may report the server's cancellation instead of the source error.
	defer func() { s.err = err }()
	if err := s.rows.Scan(s.pointers...); err != nil {
		return nil, fmt.Errorf("failed to read row in %s", s.table.name)
	}
	for i, col := range s.table.columns {
		value, ok := normalizeValue(col.kind, s.values[i])
		if !ok {
			return nil, fmt.Errorf("incompatible SQLite value in %s.%s (expected %s)", s.table.name, col.name, col.kind)
		}
		s.values[i] = value
	}
	if err := s.fingerprint.write(s.values); err != nil {
		return nil, err
	}
	for i, value := range s.values {
		if text, ok := value.(string); ok {
			s.values[i] = db.EncodePostgresText(text)
		}
	}
	return s.values, nil
}

func normalizeValue(kind string, value any) (any, bool) {
	if value == nil {
		return nil, true
	}
	switch kind {
	case "bigint", "integer":
		value, ok := value.(int64)
		return value, ok
	case "double precision":
		switch value := value.(type) {
		case float64:
			return value, true
		case int64:
			converted := float64(value)
			return converted, int64(converted) == value
		}
	case "text":
		value, ok := value.(string)
		return value, ok && utf8.ValidString(value)
	case "bytea":
		value, ok := value.([]byte)
		return value, ok
	}
	return nil, false
}

func verifyPostgresTable(ctx context.Context, target pgx.Tx, table table, want TableCheck) error {
	rows, err := target.Query(ctx, table.selectSQL(false))
	if err != nil {
		return db.PostgresError(err)
	}
	defer rows.Close()
	got := newFingerprint()
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return db.PostgresError(err)
		}
		for i, value := range values {
			if text, ok := value.(string); ok {
				values[i] = db.DecodePostgresText(text)
			}
		}
		if err := got.write(values); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return db.PostgresError(err)
	}
	if check := got.table(table.name); check != want {
		return fmt.Errorf("table %s verification differs (SQLite %d rows, PostgreSQL %d rows)", table.name, want.Rows, check.Rows)
	}
	return nil
}

func minimumNextIdentity(ctx context.Context, source *sql.Tx, target pgx.Tx, table table, col column) (int64, error) {
	var value int64
	query := "SELECT COALESCE(MAX(" + identifier(col.name) + "), 0) FROM " + identifier(table.name)
	if err := target.QueryRow(ctx, query).Scan(&value); err != nil {
		return 0, db.PostgresError(err)
	}
	var historic int64
	if col.name != ordinal {
		query := "SELECT seq FROM sqlite_sequence WHERE name = ?"
		err := source.QueryRowContext(ctx, query, table.name).Scan(&historic)
		if err != nil && err != sql.ErrNoRows {
			return 0, fmt.Errorf("could not read SQLite sequence for %s", table.name)
		}
	}
	value = max(value, historic, 0)
	if value == math.MaxInt64 {
		return 0, fmt.Errorf("sequence exhausted for %s.%s", table.name, col.name)
	}
	return value + 1, nil
}

func verifyIdentity(ctx context.Context, target pgx.Tx, table table, col column, minimum int64) error {
	var schema, name string
	var increment, maximum int64
	var cycle bool
	err := target.QueryRow(ctx, `
		SELECT n.nspname, c.relname, s.seqincrement, s.seqmax, s.seqcycle
		FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_catalog.pg_sequence s ON s.seqrelid = c.oid
		WHERE c.oid = pg_get_serial_sequence($1, $2)::regclass`, table.name, col.name).
		Scan(&schema, &name, &increment, &maximum, &cycle)
	if err != nil {
		return fmt.Errorf("could not inspect PostgreSQL identity sequence")
	}
	if increment != 1 || maximum < minimum || cycle {
		return fmt.Errorf("invalid PostgreSQL identity sequence settings")
	}

	var last int64
	var called bool
	query := "SELECT last_value, is_called FROM " + pgx.Identifier{schema, name}.Sanitize()
	if err := target.QueryRow(ctx, query).Scan(&last, &called); err != nil {
		return db.PostgresError(err)
	}
	// setval(..., false) returns the stored number on the next call.
	// A larger next value is valid because nextval can advance outside a commit.
	if called {
		if last == maximum {
			return fmt.Errorf("PostgreSQL identity sequence exhausted")
		}
		last++
	}
	if last < minimum {
		return fmt.Errorf("PostgreSQL identity next value %d is below the required %d", last, minimum)
	}
	return nil
}
