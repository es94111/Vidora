package dbmigrate

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

func TestImportPreservesRowsAndOrdinals(t *testing.T) {
	ctx := context.Background()
	dsn := testpg.URL(t)
	target, err := db.ConnectPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close(ctx)
	key, err := db.KeyBytes(strings.Repeat("a1", 32))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	livePath := filepath.Join(root, "live.sqlite3")
	source, err := db.Open(ctx, livePath, key, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err := store.Apply(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec("PRAGMA journal_mode=WAL"); err != nil {
		t.Fatal(err)
	}
	seeds := []string{
		"INSERT INTO folders(id,name,created_at) VALUES ('folder','目錄','2026')",
		"INSERT INTO videos(id,title,settings_json,created_at,folder_id,owner) VALUES ('z','原片甲','{}','2026','folder','owner')",
		"INSERT INTO videos(id,title,settings_json,created_at,folder_id,owner) VALUES ('a','原片乙','{}','2026','folder','owner')",
		"INSERT INTO video_notes(id,video_id,owner,timestamp_ms,text,created_at,updated_at) VALUES (100,'a','owner',100,'筆記','2026','2026')",
		"DELETE FROM video_notes WHERE id=100",
		"INSERT INTO ai_usage(id,owner,kind,model,status,created_at) VALUES ('usage','owner','chat','model','success','2026')",
	}
	for _, seed := range seeds {
		if _, err := source.Exec(seed); err != nil {
			t.Fatal(err)
		}
	}
	snapshotPath := filepath.Join(root, "snapshot.sqlite3")
	if err := db.Snapshot(ctx, livePath, snapshotPath, key); err != nil {
		t.Fatal(err)
	}
	snapshot, err := db.Open(ctx, snapshotPath, key, db.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if mode, err := db.JournalMode(ctx, snapshot); err != nil || mode != "delete" {
		t.Fatalf("snapshot depends on WAL sidecars: %q, %v", mode, err)
	}

	got, err := Import(ctx, snapshot, target)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tables) < 40 || got.Schema != store.LatestVersion() {
		t.Fatalf("incomplete report: schema %d, tables %d", got.Schema, len(got.Tables))
	}
	if _, err := Import(ctx, snapshot, target); err == nil {
		t.Fatal("accepted a populated target")
	}
	if _, err := Verify(ctx, snapshot, target); err != nil {
		t.Fatal(err)
	}

	app, err := db.OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	var videoID string
	if err := app.QueryRow("SELECT id FROM videos ORDER BY " + db.Ordinal(app) + " DESC LIMIT 1").Scan(&videoID); err != nil || videoID != "a" {
		t.Fatalf("latest video = %q, %v", videoID, err)
	}
	note, err := store.New(app).CreateStudyNote(ctx, "a", "owner", 500, "新筆記")
	if err != nil || note.ID != 101 {
		t.Fatalf("new note = %#v, %v", note, err)
	}
	if _, err := app.Exec("INSERT INTO videos(id,title,settings_json,created_at,folder_id,owner) VALUES (?,?,?,?,?,?)", "new", "新片", "{}", "2026", "folder", "owner"); err != nil {
		t.Fatal(err)
	}
	var folderRevision int64
	if err := app.QueryRow("SELECT library_revision FROM folders WHERE id='folder'").Scan(&folderRevision); err != nil || folderRevision != 3 {
		t.Fatalf("folder revision = %d, %v", folderRevision, err)
	}
	if _, err := Verify(ctx, snapshot, target); err == nil {
		t.Fatal("verification missed writes after snapshot")
	}
}

func TestImportRollsBackInvalidRows(t *testing.T) {
	ctx := context.Background()
	dsn := testpg.URL(t)
	target, err := db.ConnectPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close(ctx)
	key, err := db.KeyBytes(strings.Repeat("a2", 32))
	if err != nil {
		t.Fatal(err)
	}
	source, err := db.Open(ctx, filepath.Join(t.TempDir(), "live.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err := store.Apply(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec("INSERT INTO videos(id,title,settings_json,created_at) VALUES ('id', '{}', '{}', ?) ", "embedded\x00NUL"); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(ctx, source, target); err == nil {
		t.Fatal("invalid PostgreSQL text was accepted")
	}
	var count int
	if err := target.QueryRow(ctx, "SELECT COUNT(*) FROM pg_tables WHERE schemaname='public'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed import left %d tables: %v", count, err)
	}
	if _, err := source.Exec("UPDATE videos SET created_at='2026'"); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(ctx, source, target); err != nil {
		t.Fatal(err)
	}
}
