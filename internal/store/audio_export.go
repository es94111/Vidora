package store

import (
	"context"
	"database/sql"
)

// DeleteAudioExportAsset removes an audio export row when a job is cancelled or
// otherwise cannot publish its output. The storage object is deleted separately
// by the job runner.
func (s *Store) DeleteAudioExportAsset(ctx context.Context, videoID, assetID string, owner *string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil || state == nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			"DELETE FROM media_assets WHERE video_id = ? AND id = ? AND purpose = 'export' AND mime_type IN (?, ?)",
			videoID, assetID, "audio/mpeg", "audio/mp4")
		return err
	})
}
