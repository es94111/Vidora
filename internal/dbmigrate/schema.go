package dbmigrate

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/es94111/vidora/internal/db"
	"github.com/jackc/pgx/v5"
)

const ordinal = "vidora_ordinal"

var schemaName = regexp.MustCompile("^[a-z_][a-z0-9_]*$")

type column struct {
	name, kind string
	identity   bool
}

type table struct {
	name    string
	columns []column
	order   []string
}

func identifier(name string) string { return pgx.Identifier{name}.Sanitize() }

// schemaPlan pairs all source and target tables and columns. An unexpected
// column or table is a failed migration, never an implicit drop.
func schemaPlan(ctx context.Context, source *sql.Tx, target pgx.Tx) ([]table, error) {
	rows, err := target.Query(ctx, `
		SELECT c.relname, a.attname, pg_catalog.format_type(a.atttypid, a.atttypmod),
			a.attidentity <> ''
		FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid
		WHERE n.nspname = 'public' AND c.relkind = 'r' AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY c.relname COLLATE "C", a.attnum`)
	if err != nil {
		return nil, db.PostgresError(err)
	}
	defer rows.Close()
	var tables []table
	for rows.Next() {
		var name string
		var col column
		if err := rows.Scan(&name, &col.name, &col.kind, &col.identity); err != nil {
			return nil, db.PostgresError(err)
		}
		if len(tables) == 0 || tables[len(tables)-1].name != name {
			tables = append(tables, table{name: name})
		}
		entry := &tables[len(tables)-1]
		entry.columns = append(entry.columns, col)
	}
	if err := rows.Err(); err != nil {
		return nil, db.PostgresError(err)
	}

	sourceTables, err := sqliteTables(ctx, source)
	if err != nil {
		return nil, err
	}
	if len(tables) != len(sourceTables) {
		return nil, fmt.Errorf("schema table count differs (SQLite %d, PostgreSQL %d)", len(sourceTables), len(tables))
	}
	for i := range tables {
		entry := &tables[i]
		if entry.name != sourceTables[i] {
			return nil, fmt.Errorf("schema tables differ at %s and %s", sourceTables[i], entry.name)
		}
		if err := entry.matchColumns(ctx, source); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

func sqliteTables(ctx context.Context, source *sql.Tx) ([]string, error) {
	rows, err := source.QueryContext(ctx, `
		SELECT name FROM sqlite_master
		WHERE type = 'table' AND substr(name, 1, 7) <> 'sqlite_' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("could not read SQLite table inventory")
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil || !schemaName.MatchString(name) {
			return nil, fmt.Errorf("invalid SQLite table inventory")
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (t *table) matchColumns(ctx context.Context, source *sql.Tx) error {
	rows, err := source.QueryContext(ctx, "SELECT name, pk FROM pragma_table_info(?)", t.name)
	if err != nil {
		return fmt.Errorf("inspect SQLite columns for %s", t.name)
	}
	defer rows.Close()
	names := map[string]bool{}
	order := map[int]string{}
	for rows.Next() {
		var name string
		var pk int
		if err := rows.Scan(&name, &pk); err != nil || !schemaName.MatchString(name) {
			return fmt.Errorf("invalid SQLite column in %s", t.name)
		}
		names[name] = true
		if pk > 0 {
			order[pk] = name
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, column := range t.columns {
		if column.name != ordinal && !names[column.name] {
			return fmt.Errorf("missing SQLite column %s.%s", t.name, column.name)
		}
		delete(names, column.name)
	}
	if len(names) != 0 {
		return fmt.Errorf("unrecognized SQLite columns in %s", t.name)
	}
	for key := 1; key <= len(order); key++ {
		t.order = append(t.order, order[key])
	}
	if len(t.order) == 0 {
		for _, col := range t.columns {
			t.order = append(t.order, col.name)
		}
	}
	return nil
}

func (t table) columnNames() []string {
	names := make([]string, len(t.columns))
	for i, col := range t.columns {
		names[i] = col.name
	}
	return names
}

func (t table) selectSQL(sqlite bool) string {
	fields := t.columnNames()
	for i, field := range fields {
		fields[i] = identifier(field)
		if sqlite && field == ordinal {
			fields[i] = "rowid AS " + fields[i]
		}
	}
	order := make([]string, len(t.order))
	for i, key := range t.order {
		order[i] = identifier(key) + " NULLS FIRST"
	}
	return "SELECT " + strings.Join(fields, ", ") + " FROM " + identifier(t.name) +
		" ORDER BY " + strings.Join(order, ", ")
}
