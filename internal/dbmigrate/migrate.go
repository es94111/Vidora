// Package dbmigrate transfers a verified SQLCipher snapshot to PostgreSQL.
package dbmigrate

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
	"github.com/jackc/pgx/v5"
)

type Result struct {
	Schema int          `json:"schema"`
	Tables []TableCheck `json:"tables"`
}

// Import moves all rows into a fresh schema and commits only after constraints
// and fingerprints match. A failed import leaves the target empty.
func Import(ctx context.Context, snapshot *sql.DB, conn *pgx.Conn) (Result, error) {
	return transfer(ctx, snapshot, conn, true)
}

// Verify compares a restored or imported database to its original snapshot.
func Verify(ctx context.Context, snapshot *sql.DB, conn *pgx.Conn) (Result, error) {
	return transfer(ctx, snapshot, conn, false)
}

func transfer(ctx context.Context, snapshot *sql.DB, conn *pgx.Conn, inserting bool) (Result, error) {
	version, err := store.CurrentVersion(ctx, snapshot)
	if err != nil || version != store.LatestVersion() {
		return Result{}, fmt.Errorf("SQLite snapshot must have Vidora schema v%d (found v%d)", store.LatestVersion(), version)
	}
	source, err := snapshot.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Result{}, err
	}
	defer source.Rollback()
	if err := checkSQLiteForeignKeys(ctx, source); err != nil {
		return Result{}, err
	}

	options := pgx.TxOptions{}
	if !inserting {
		options = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	}
	target, err := conn.BeginTx(ctx, options)
	if err != nil {
		return Result{}, db.PostgresError(err)
	}
	defer target.Rollback(context.WithoutCancel(ctx))
	if inserting {
		if err := store.CreatePostgresSchema(ctx, target); err != nil {
			return Result{}, err
		}
	}
	tables, err := schemaPlan(ctx, source, target)
	if err != nil {
		return Result{}, err
	}
	if inserting {
		if err := prepareCopy(ctx, target, tables); err != nil {
			return Result{}, err
		}
	}

	result := Result{Schema: version}
	for _, table := range tables {
		check, err := transferTable(ctx, source, target, table, inserting)
		if err != nil {
			return Result{}, fmt.Errorf("%s: %w", table.name, err)
		}
		result.Tables = append(result.Tables, check)
	}
	if inserting {
		if err := finishCopy(ctx, source, target, tables); err != nil {
			return Result{}, err
		}
	} else if err := verifyIdentities(ctx, source, target, tables); err != nil {
		return Result{}, err
	}
	if err := target.Commit(ctx); err != nil {
		return Result{}, db.PostgresError(err)
	}
	return result, nil
}

func checkSQLiteForeignKeys(ctx context.Context, source *sql.Tx) error {
	rows, err := source.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return fmt.Errorf("could not check SQLite foreign keys")
	}
	defer rows.Close()
	if rows.Next() {
		var table, parent string
		var row sql.NullInt64
		var key int
		if err := rows.Scan(&table, &row, &parent, &key); err != nil {
			return fmt.Errorf("SQLite foreign key violation")
		}
		return fmt.Errorf("SQLite foreign key violation in %s referencing %s", table, parent)
	}
	return rows.Err()
}

func prepareCopy(ctx context.Context, target pgx.Tx, tables []table) error {
	names := make([]string, len(tables))
	for i, table := range tables {
		names[i] = identifier(table.name)
		// Side-effect triggers would recreate history that already exists in
		// SQLite. Foreign-key triggers stay enabled and are checked before commit.
		if _, err := target.Exec(ctx, "ALTER TABLE "+names[i]+" DISABLE TRIGGER USER"); err != nil {
			return db.PostgresError(err)
		}
	}
	// Remove only seed rows created earlier in this same transaction, including
	// the migration timestamps that we preserve verbatim from SQLite.
	if _, err := target.Exec(ctx, "TRUNCATE "+strings.Join(names, ", ")); err != nil {
		return db.PostgresError(err)
	}
	_, err := target.Exec(ctx, "SET CONSTRAINTS ALL DEFERRED")
	return db.PostgresError(err)
}

func transferTable(ctx context.Context, source *sql.Tx, target pgx.Tx, table table, inserting bool) (TableCheck, error) {
	rows, err := openSQLiteCopy(ctx, source, table)
	if err != nil {
		return TableCheck{}, err
	}
	defer rows.rows.Close()
	if inserting {
		if _, err := target.CopyFrom(ctx, pgx.Identifier{table.name}, table.columnNames(), rows); err != nil {
			if sourceErr := rows.Err(); sourceErr != nil {
				return TableCheck{}, sourceErr
			}
			return TableCheck{}, db.PostgresError(err)
		}
	} else {
		for rows.Next() {
			if _, err := rows.Values(); err != nil {
				return TableCheck{}, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return TableCheck{}, err
	}
	check := rows.fingerprint.table(table.name)
	return check, verifyPostgresTable(ctx, target, table, check)
}

func finishCopy(ctx context.Context, source *sql.Tx, target pgx.Tx, tables []table) error {
	if _, err := target.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
		return db.PostgresError(err)
	}
	if err := visitIdentities(ctx, source, target, tables, func(table table, col column, minimum int64) error {
		// The first nextval after setval(..., false) returns minimum itself.
		_, err := target.Exec(ctx, "SELECT setval(pg_get_serial_sequence($1, $2), $3, false)",
			table.name, col.name, minimum)
		return db.PostgresError(err)
	}); err != nil {
		return err
	}
	for _, table := range tables {
		if _, err := target.Exec(ctx, "ALTER TABLE "+identifier(table.name)+" ENABLE TRIGGER USER"); err != nil {
			return db.PostgresError(err)
		}
	}
	return nil
}

func verifyIdentities(ctx context.Context, source *sql.Tx, target pgx.Tx, tables []table) error {
	return visitIdentities(ctx, source, target, tables, func(table table, col column, minimum int64) error {
		return verifyIdentity(ctx, target, table, col, minimum)
	})
}

func visitIdentities(ctx context.Context, source *sql.Tx, target pgx.Tx, tables []table,
	visit func(table, column, int64) error,
) error {
	for _, table := range tables {
		for _, col := range table.columns {
			if col.identity == "" {
				continue
			}
			minimum, err := minimumNextIdentity(ctx, source, target, table, col)
			if err != nil {
				return err
			}
			if err := visit(table, col, minimum); err != nil {
				return fmt.Errorf("%s.%s: %w", table.name, col.name, err)
			}
		}
	}
	return nil
}
