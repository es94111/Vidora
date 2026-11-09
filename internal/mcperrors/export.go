package mcperrors

import (
	"context"
	"database/sql"
	"fmt"
)

// ExportFileName is the dedicated sidecar database hosting the redacted
// service-error copy the MCP tools read. Deployments set
// VIDORA_MCP_DATABASE_KEY for it so the MCP process never holds the full
// database key: a leaked MCP credential then exposes only these rows
// (審查 C3-2).
const ExportFileName = "mcp-service-errors.sqlite3"

// ExportRows bounds the sidecar: the newest rows win.
const ExportRows = 5000

// ExportServiceErrors refreshes the sidecar's service_errors table with the
// redacted newest rows of the source database. The sidecar is derived data, so
// one transaction replaces it wholesale and a reader never sees a partial
// copy. Rows pass through the same redaction and truncation Search applies.
func ExportServiceErrors(ctx context.Context, source, target *sql.DB) error {
	rows, err := source.QueryContext(ctx,
		"SELECT "+columns+" FROM service_errors ORDER BY created_at DESC, id DESC LIMIT ?", ExportRows)
	if err != nil {
		return err
	}
	records := []ErrorRecord{}
	for rows.Next() {
		item, recordErr := record(rows)
		if recordErr != nil {
			_ = rows.Close()
			return recordErr
		}
		records = append(records, item)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	tx, err := target.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS service_errors (
        id TEXT PRIMARY KEY,
        source TEXT NOT NULL,
        operation TEXT NOT NULL,
        service_id TEXT NOT NULL,
        job_id TEXT NOT NULL,
        video_id TEXT NOT NULL,
        message TEXT NOT NULL,
        resolved INTEGER NOT NULL,
        created_at TEXT NOT NULL
    )`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"CREATE INDEX IF NOT EXISTS idx_service_errors_time ON service_errors(created_at)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM service_errors"); err != nil {
		return err
	}
	for _, item := range records {
		resolved := 0
		if item.Resolved {
			resolved = 1
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO service_errors (id, source, operation, service_id, job_id, video_id, message, resolved, created_at) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			item.ID, item.Source, item.Operation, item.ServiceID, item.JobID, item.VideoID,
			item.Message, resolved, item.CreatedAt); err != nil {
			return fmt.Errorf("MCP 錯誤副本寫入失敗：%w", err)
		}
	}
	return tx.Commit()
}
