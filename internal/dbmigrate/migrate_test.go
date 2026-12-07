package dbmigrate

import (
	"context"
	"path/filepath"
	"reflect"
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
		"INSERT INTO ai_usage(id,owner,kind,model,status,created_at) VALUES ('usage','owner','chat','model','success','2026')",
	}
	for _, seed := range seeds {
		if _, err := source.Exec(seed); err != nil {
			t.Fatal(err)
		}
	}
	const oldNoteText = "原始\x00筆記"
	const reportText = "原始\x00回報"
	const folderName = "資料\x00夾"
	const videoTitle = "影片\x01\x00乙"
	const chatText = "聊天\x00內容"
	const controlTag = "反斜線\\\x00\x01"
	const literalTag = `literal\u0000`
	legacy := store.New(source)
	if _, err := legacy.UpdateFolder(ctx, "folder", map[string]any{"name": folderName}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.UpdateVideo(ctx, "a", map[string]any{
		"title": videoTitle,
		"tags":  []any{controlTag, literalTag},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec("INSERT INTO chat_messages(id,video_id,owner,role,content,created_at) VALUES ('chat','a','owner','user',?,'2026')", chatText); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.CreateStudyNote(ctx, "a", "owner", 100, oldNoteText); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.CreateProblemReport(ctx, "owner", "a", reportText); err != nil {
		t.Fatal(err)
	}
	// SQLite remembers IDs even when the corresponding row has been purged.
	if _, err := source.Exec("INSERT INTO video_notes(id,video_id,owner,timestamp_ms,text,created_at,updated_at) VALUES (100,'a','owner',100,'筆記','2026','2026')"); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec("DELETE FROM video_notes WHERE id=100"); err != nil {
		t.Fatal(err)
	}
	speech, err := legacy.StartReadingSpeech(ctx, store.StartReadingSpeech{
		Document:  store.ReadingSpeechDocument{Owner: "owner", VideoID: "a", Kind: "intro_zh"},
		RequestID: "migration-speaking", Total: 1, Part: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	work, err := legacy.ClaimReadingSpeechPart(ctx, speech.ID, 0)
	if err != nil || work == nil {
		t.Fatalf("claim reading speech: %v %v", work, err)
	}
	if err := legacy.MarkReadingSpeechDispatched(ctx, work); err != nil {
		t.Fatal(err)
	}
	if err := legacy.FinishReadingSpeechPart(ctx, speech, work, 4096, "fixture-sha256"); err != nil {
		t.Fatal(err)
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

	if _, err := target.Exec(ctx, "SELECT setval(pg_get_serial_sequence('video_notes','id'), 1, false)"); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(ctx, snapshot, target); err == nil || !strings.Contains(err.Error(), "video_notes.id") {
		t.Fatalf("verification missed a sequence that can reuse IDs: %v", err)
	}
	if _, err := target.Exec(ctx, "SELECT setval(pg_get_serial_sequence('video_notes','id'), 100, true)"); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(ctx, snapshot, target); err != nil {
		t.Fatal(err)
	}

	for _, check := range []struct {
		name, change, restore, message string
	}{
		{
			name:    "missing foreign key",
			change:  "ALTER TABLE transcript_segments DROP CONSTRAINT transcript_segments_video_id_fkey",
			restore: "ALTER TABLE transcript_segments ADD CONSTRAINT transcript_segments_video_id_fkey FOREIGN KEY (video_id) REFERENCES videos(id) ON DELETE CASCADE DEFERRABLE",
			message: "foreign key differs for transcript_segments",
		},
		{
			name:    "unvalidated foreign key",
			change:  "ALTER TABLE transcript_segments DROP CONSTRAINT transcript_segments_video_id_fkey; ALTER TABLE transcript_segments ADD CONSTRAINT transcript_segments_video_id_fkey FOREIGN KEY (video_id) REFERENCES videos(id) ON DELETE CASCADE DEFERRABLE NOT VALID",
			restore: "ALTER TABLE transcript_segments VALIDATE CONSTRAINT transcript_segments_video_id_fkey",
			message: "foreign key for transcript_segments referencing videos is invalid",
		},
		{
			name:    "missing identity",
			change:  "ALTER TABLE video_notes ALTER COLUMN id DROP IDENTITY",
			restore: "ALTER TABLE video_notes ALTER COLUMN id ADD GENERATED BY DEFAULT AS IDENTITY (START WITH 101)",
			message: "identity differs for video_notes.id",
		},
		{
			name:    "identity rejects explicit IDs",
			change:  "ALTER TABLE transcript_segments ALTER COLUMN id SET GENERATED ALWAYS",
			restore: "ALTER TABLE transcript_segments ALTER COLUMN id SET GENERATED BY DEFAULT",
			message: "identity differs for transcript_segments.id",
		},
		{
			name:    "missing primary key",
			change:  "ALTER TABLE caption_defaults DROP CONSTRAINT caption_defaults_pkey",
			restore: "ALTER TABLE caption_defaults ADD CONSTRAINT caption_defaults_pkey PRIMARY KEY (owner)",
			message: "primary key differs for caption_defaults.owner",
		},
	} {
		t.Run(check.name, func(t *testing.T) {
			if _, err := target.Exec(ctx, check.change); err != nil {
				t.Fatal(err)
			}
			_, verifyErr := Verify(ctx, snapshot, target)
			if _, err := target.Exec(ctx, check.restore); err != nil {
				t.Fatal(err)
			}
			if verifyErr == nil || !strings.Contains(verifyErr.Error(), check.message) {
				t.Fatalf("verification accepted an incomplete restore: %v", verifyErr)
			}
		})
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
	updated := store.New(app)
	folders, err := updated.ListFolders(ctx, nil, nil)
	if err != nil || len(folders) != 1 || folders[0]["name"] != folderName {
		t.Fatalf("restored folder did not match: %v", err)
	}
	wantTags := []any{controlTag, literalTag}
	for _, tag := range []string{"反斜線\\", literalTag} {
		videos, err := updated.ListVideos(ctx, store.LibraryQuery{Tags: []string{tag}})
		if err != nil || len(videos) != 1 || videos[0]["title"] != videoTitle ||
			!reflect.DeepEqual(videos[0]["tags"], wantTags) {
			t.Fatalf("restored video or tag filter did not match: %v", err)
		}
	}
	chats, err := updated.ListChatMessages(ctx, "a", nil, 10)
	if err != nil || len(chats) != 1 || chats[0]["content"] != chatText {
		t.Fatalf("restored chat did not match: %v", err)
	}

	const newTitle = "重新\x00命名"
	video, err := updated.UpdateVideo(ctx, "a", map[string]any{"title": newTitle}, nil)
	if err != nil || video["title"] != newTitle {
		t.Fatalf("PostgreSQL update did not preserve the title: %v", err)
	}
	prepared, err := app.PrepareContext(ctx, "SELECT CAST(? AS TEXT)")
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	var text string
	if err := prepared.QueryRowContext(ctx, videoTitle).Scan(&text); err != nil || text != videoTitle {
		t.Fatalf("prepared PostgreSQL parameter did not round-trip: %v", err)
	}

	notes, err := updated.ListStudyNotes(ctx, "a", "owner")
	if err != nil || len(notes) != 1 || notes[0].Text != oldNoteText {
		t.Fatalf("restored note content did not match: %v", err)
	}
	reports, total, err := updated.ListProblemReports(ctx, 1, 0)
	if err != nil || total != 1 || len(reports) != 1 || reports[0].Description != reportText {
		t.Fatalf("restored report content did not match: %v", err)
	}
	note, err := updated.CreateStudyNote(ctx, "a", "owner", 500, "新\x00筆記")
	if err != nil || note.ID != 101 {
		t.Fatalf("new note = %#v, %v", note, err)
	}
	const changedNote = "改\x00過"
	if _, err := updated.UpdateStudyNote(ctx, "a", "owner", note.ID, 500, changedNote); err != nil {
		t.Fatal(err)
	}
	notes, err = updated.ListStudyNotes(ctx, "a", "owner")
	if err != nil || len(notes) != 2 || notes[1].Text != changedNote {
		t.Fatalf("updated note content did not match: %v", err)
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
	if _, err := source.Exec("INSERT INTO videos(id,title,settings_json,created_at) VALUES ('id', '{}', '{}', ?) ", string([]byte{0xff})); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(ctx, source, target); err == nil || !strings.Contains(err.Error(), "videos.created_at") {
		t.Fatalf("invalid PostgreSQL text error did not identify its column: %v", err)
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
