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
	ReadyReadingMedia map[string]ReadingMediaIntegrity
}

// ReadingMediaIntegrity is the integrity information recorded on publication.
type ReadingMediaIntegrity struct {
	Size   int64
	SHA256 string
}

const backupAssetKeys = `SELECT a.storage_key FROM media_assets a
	WHERE a.retired_at IS NULL AND a.storage_key <> ''`

const publishedExport = `EXISTS (SELECT 1 FROM processing_jobs j WHERE j.result_asset_id = a.id)`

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
	required := `SELECT media_key FROM videos WHERE media_key IS NOT NULL AND media_key <> '' UNION ` +
		backupAssetKeys + ` AND (a.purpose <> 'export' OR ` + publishedExport + `)`
	// Export jobs register an asset before uploading it. Keep an unpublished
	// asset when its bytes exist and allow a failed upload to have no object.
	optional := backupAssetKeys + ` AND a.purpose = 'export' AND NOT ` + publishedExport
	if snapshot.SchemaVersion >= ReadingSpeechSchemaVersion {
		required += " UNION " + requiredReadingSpeechKeys
		optional += " UNION " + stagedReadingSpeechKeys
		snapshot.ReadyReadingMedia, err = readingBackupIntegrity(ctx, tx)
		if err != nil {
			return err
		}
	}
	if snapshot.SchemaVersion >= AudioBackgroundSchemaVersion {
		required += " UNION " + audioBackgroundMediaKeys
	}
	snapshot.RequiredMediaKeys, err = mediaKeys(ctx, tx, required+" ORDER BY 1")
	if err != nil {
		return err
	}
	snapshot.OptionalMediaKeys, err = mediaKeys(ctx, tx, optional+" ORDER BY 1")
	if err != nil {
		return err
	}
	if err := export(snapshot); err != nil {
		return err
	}
	return tx.Commit()
}

func readingBackupIntegrity(ctx context.Context, tx *sql.Tx) (map[string]ReadingMediaIntegrity, error) {
	rows, err := tx.QueryContext(ctx, `SELECT p.object_key, p.object_size, p.sha256`+readyReadingSpeech)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	integrity := map[string]ReadingMediaIntegrity{}
	for rows.Next() {
		var key string
		var object ReadingMediaIntegrity
		if err := rows.Scan(&key, &object.Size, &object.SHA256); err != nil {
			return nil, err
		}
		integrity[key] = object
	}
	return integrity, rows.Err()
}
