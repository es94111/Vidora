package store

import (
	"context"
	"database/sql"
)

// purgeBatchRows bounds one delete transaction so a retention sweep never
// holds the process's single serialized connection for long (審查 B1).
const purgeBatchRows = 2000

// purgeRoundsPerTick bounds one caller's sweep (審查 B): the rest of the
// backlog waits for the next maintenance tick.
const purgeRoundsPerTick = 25

// PurgeBatched deletes matching rows in bounded batches, each its own small
// statement, and stops after purgeRoundRows so one maintenance tick can never
// hold the connection for the whole backlog. where is a plain boolean SQL
// fragment over the table's own columns.
func PurgeBatched(ctx context.Context, exec *sql.DB, table, where string, args ...any) (int, error) {
	total := 0
	for round := 0; round < purgeRoundsPerTick; round++ {
		callArgs := append(append([]any{}, args...), purgeBatchRows)
		result, err := exec.ExecContext(ctx,
			"DELETE FROM "+table+" WHERE rowid IN (SELECT rowid FROM "+table+" WHERE "+where+" LIMIT ?)",
			callArgs...)
		if err != nil {
			return total, err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return total, err
		}
		total += int(affected)
		if int(affected) < purgeBatchRows {
			return total, nil
		}
	}
	return total, nil
}
