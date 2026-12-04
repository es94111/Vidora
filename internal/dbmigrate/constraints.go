package dbmigrate

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/es94111/vidora/internal/db"
	"github.com/jackc/pgx/v5"
)

type foreignKey struct {
	table, parent      string
	onUpdate, onDelete string
	columnPairs        string
}

func verifyForeignKeys(ctx context.Context, source *sql.Tx, target pgx.Tx) error {
	sourceRows, err := source.QueryContext(ctx, `
		SELECT child.name, fk."table", fk.on_update, fk.on_delete,
			fk.seq + 1, fk."from", fk."to", fk.match = 'NONE'
		FROM sqlite_master child JOIN pragma_foreign_key_list(child.name) fk
		WHERE child.type = 'table' ORDER BY child.name, fk.id, fk.seq`)
	if err != nil {
		return fmt.Errorf("could not inspect SQLite foreign keys")
	}
	defer sourceRows.Close()
	expected, err := readForeignKeys(sourceRows, false)
	if err != nil {
		return err
	}

	targetRows, err := target.Query(ctx, `
		SELECT child.relname, parent.relname, fk.confupdtype::text, fk.confdeltype::text,
			pair.pos, local_column.attname, parent_column.attname,
			parent_ns.nspname = 'public' AND fk.confmatchtype = 's'
				AND fk.convalidated AND COALESCE((to_jsonb(fk)->>'conenforced')::boolean, true) AND NOT fk.condeferred
				AND NOT EXISTS (
					SELECT 1 FROM pg_catalog.pg_trigger trig
					WHERE trig.tgconstraint = fk.oid AND trig.tgenabled NOT IN ('O', 'A'))
		FROM pg_catalog.pg_constraint fk
		JOIN pg_catalog.pg_class child ON child.oid = fk.conrelid
		JOIN pg_catalog.pg_namespace child_ns ON child_ns.oid = child.relnamespace
		JOIN pg_catalog.pg_class parent ON parent.oid = fk.confrelid
		JOIN pg_catalog.pg_namespace parent_ns ON parent_ns.oid = parent.relnamespace
		CROSS JOIN LATERAL unnest(fk.conkey, fk.confkey) WITH ORDINALITY AS pair(local_id, parent_id, pos)
		JOIN pg_catalog.pg_attribute local_column ON local_column.attrelid = child.oid AND local_column.attnum = pair.local_id
		JOIN pg_catalog.pg_attribute parent_column ON parent_column.attrelid = parent.oid AND parent_column.attnum = pair.parent_id
		WHERE fk.contype = 'f' AND child_ns.nspname = 'public'
		ORDER BY child.relname, fk.oid, pair.pos`)
	if err != nil {
		return db.PostgresError(err)
	}
	defer targetRows.Close()
	actual, err := readForeignKeys(targetRows, true)
	if err != nil {
		return err
	}
	for key, count := range expected {
		if actual[key] != count {
			return fmt.Errorf("PostgreSQL foreign key differs for %s referencing %s", key.table, key.parent)
		}
		delete(actual, key)
	}
	for key := range actual {
		return fmt.Errorf("unexpected PostgreSQL foreign key for %s referencing %s", key.table, key.parent)
	}
	return nil
}

type foreignKeyRows interface {
	Next() bool
	Scan(...any) error
	Err() error
}

var postgresForeignKeyActions = map[string]string{
	"a": "NO ACTION", "r": "RESTRICT", "c": "CASCADE", "n": "SET NULL", "d": "SET DEFAULT",
}

func readForeignKeys(rows foreignKeyRows, postgres bool) (map[foreignKey]int, error) {
	keys := map[foreignKey]int{}
	var key foreignKey
	for rows.Next() {
		var row foreignKey
		var pos int
		var local, parent string
		var valid bool
		if err := rows.Scan(&row.table, &row.parent, &row.onUpdate, &row.onDelete, &pos, &local, &parent, &valid); err != nil {
			return nil, fmt.Errorf("could not read foreign key definitions")
		}
		if !valid {
			return nil, fmt.Errorf("foreign key for %s referencing %s is invalid", row.table, row.parent)
		}
		if pos == 1 {
			if key.table != "" {
				keys[key]++
			}
			key = row
			if postgres {
				key.onUpdate = postgresForeignKeyActions[row.onUpdate]
				key.onDelete = postgresForeignKeyActions[row.onDelete]
			}
		}
		key.columnPairs += local + "\x00" + parent + "\x00"
	}
	if key.table != "" {
		keys[key]++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("could not read foreign key definitions")
	}
	return keys, nil
}
