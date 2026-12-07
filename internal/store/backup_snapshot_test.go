package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/testpg"
)

func TestBackupSnapshotSharesMediaViewWithDumpConnection(t *testing.T) {
	ctx := context.Background()
	dsn := testpg.URL(t)
	source, err := db.OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	other, err := db.OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := Apply(ctx, source); err != nil {
		t.Fatal(err)
	}
	owner := "restic@example.test"
	data := New(source)
	video, err := data.CreateVideo(ctx, "備份測試", nil, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	id := video["id"].(string)
	if _, _, err := data.ReplaceMedia(ctx, id, "test.m4a", "media/original.m4a", "audio/mp4"); err != nil {
		t.Fatal(err)
	}
	if err := data.SaveAudioBackground(ctx, owner, AudioBackgroundImage{
		ID: "backup-bg", Name: "原圖", ImageKey: "image/full.webp", ThumbnailKey: "image/thumb.webp",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.AddMediaAsset(ctx, MediaAssetInput{VideoID: id, Owner: &owner, StorageKey: "export/pending.mp4"}); err != nil {
		t.Fatal(err)
	}
	published, err := data.AddMediaAsset(ctx, MediaAssetInput{VideoID: id, Owner: &owner, StorageKey: "export/published.mp4"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.ExecContext(ctx, `INSERT INTO processing_jobs
		(id, video_id, status, step, created_at, updated_at, result_asset_id)
		VALUES (?, ?, 'completed', 'done', ?, ?, ?)`, "published-export", id, Now(), Now(), published["id"]); err != nil {
		t.Fatal(err)
	}
	err = data.ExportBackupSnapshot(ctx, func(snapshot BackupSnapshot) error {
		want := []string{"export/published.mp4", "image/full.webp", "image/thumb.webp", "media/original.m4a"}
		if !slices.Equal(snapshot.RequiredMediaKeys, want) {
			t.Fatalf("snapshot keys = %v, want %v", snapshot.RequiredMediaKeys, want)
		}
		if !slices.Equal(snapshot.OptionalMediaKeys, []string{"export/pending.mp4"}) {
			t.Fatalf("optional keys = %v, want unpublished export", snapshot.OptionalMediaKeys)
		}
		if _, _, err := New(other).ReplaceMedia(ctx, id, "new.m4a", "media/new.m4a", "audio/mp4"); err != nil {
			return err
		}
		importer, err := other.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return err
		}
		defer importer.Rollback()
		if _, err := importer.ExecContext(ctx, fmt.Sprintf("SET TRANSACTION SNAPSHOT '%s'", snapshot.ID)); err != nil {
			return err
		}
		var key string
		if err := importer.QueryRowContext(ctx, "SELECT media_key FROM videos WHERE id=?", id).Scan(&key); err != nil {
			return err
		}
		if key != "media/original.m4a" {
			t.Fatalf("imported snapshot media_key = %q", key)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
