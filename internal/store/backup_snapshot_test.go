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
	const owner = "restic@example.test"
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
	err = data.ExportBackupSnapshot(ctx, func(snapshot BackupSnapshot) error {
		want := []string{"image/full.webp", "image/thumb.webp", "media/original.m4a"}
		if !slices.Equal(snapshot.RequiredMediaKeys, want) {
			t.Fatalf("snapshot keys = %v, want %v", snapshot.RequiredMediaKeys, want)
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
