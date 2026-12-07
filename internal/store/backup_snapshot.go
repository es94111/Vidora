package store

import (
	"context"
	"database/sql"
	"time"
)

// BackupSnapshot describes a PostgreSQL view and the media referenced by it.
// ID is usable by pg_dump while the export callback is running.
type BackupSnapshot struct {
	ID                string
	At                time.Time
	SchemaVersion     int
	PostgresVersion   int
	RequiredMediaKeys []string
	OptionalMediaKeys []string
}

func (s *Store) ExportBackupSnapshot(ctx context.Context, export func(BackupSnapshot) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return err
	}
	var snapshot BackupSnapshot
	err = tx.QueryRowContext(ctx, `SELECT pg_export_snapshot(), transaction_timestamp(),
		current_setting('server_version_num')::integer, (SELECT MAX(version) FROM public.schema_migrations)`).
		Scan(&snapshot.ID, &snapshot.At, &snapshot.PostgresVersion, &snapshot.SchemaVersion)
	if err != nil {
		return err
	}
	query := `SELECT media_key FROM videos WHERE media_key IS NOT NULL AND media_key <> ''
		UNION SELECT storage_key FROM media_assets WHERE retired_at IS NULL AND storage_key <> ''`
	if snapshot.SchemaVersion >= ReadingSpeechSchemaVersion {
		query += " UNION " + requiredReadingSpeechKeys
		snapshot.OptionalMediaKeys, err = backupMediaKeys(ctx, tx, stagedReadingSpeechKeys)
		if err != nil {
			return err
		}
	}
	if snapshot.SchemaVersion >= AudioBackgroundSchemaVersion {
		query += " UNION " + audioBackgroundMediaKeys
	}
	snapshot.RequiredMediaKeys, err = backupMediaKeys(ctx, tx, query+" ORDER BY 1")
	if err != nil {
		return err
	}
	if err := export(snapshot); err != nil {
		return err
	}
	return tx.Commit()
}

func backupMediaKeys(ctx context.Context, tx *sql.Tx, query string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}
