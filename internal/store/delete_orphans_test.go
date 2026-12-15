package store

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// seedOrphanRows attaches the no-foreign-key rows a video accumulates:
// share watch history, a problem report, and Drive backup registry rows.
func seedOrphanRows(t *testing.T, data *Store, videoID string) {
	t.Helper()
	ctx := context.Background()
	statements := []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO video_shares (id, video_id, owner, token_hash, source_version, created_at) " +
			"VALUES ('share-1', ?, 'owner@example.com', 'hash-1', 1, 1)", []any{videoID}},
		{"INSERT INTO shared_video_history (viewer_email, share_id, video_id, position_ms, updated_at) " +
			"VALUES ('viewer@example.com', 'share-1', ?, 42000, 'now')", []any{videoID}},
		{"INSERT INTO problem_reports (owner, video_id, video_title, description, created_at) " +
			"VALUES ('owner@example.com', ?, '標題', '回報內容', 'now')", []any{videoID}},
		{"INSERT INTO problem_reports (owner, video_id, video_title, description, created_at) " +
			"VALUES ('owner@example.com', '', '', '一般回報', 'now')", nil},
		{"INSERT INTO gdrive_media (media_key, video_id, drive_file_id, name, status) " +
			"VALUES ('original.mp4', ?, 'drive-original', 'original.mp4', 'synced')", []any{videoID}},
		{"INSERT INTO gdrive_media (media_key, video_id, drive_file_id, name, status) " +
			"VALUES ('caption:' || ?, ?, 'drive-caption', 'caption.vtt', 'synced')", []any{videoID, videoID}},
	}
	for _, statement := range statements {
		if _, err := data.db.ExecContext(ctx, statement.sql, statement.args...); err != nil {
			t.Fatalf("seed %q: %v", statement.sql, err)
		}
	}
}

func countRows(t *testing.T, data *Store, query string, args ...any) int {
	t.Helper()
	var count int
	if err := data.db.QueryRowContext(context.Background(), query, args...).Scan(&count); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return count
}

func TestDeleteVideoPurgesOrphansAndWritesOutbox(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 70)
	data := New(handle)
	owner := "owner@example.com"
	video, err := data.CreateVideo(ctx, "待刪影片", nil, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	videoID, _ := video["id"].(string)
	if _, err := handle.ExecContext(ctx,
		"UPDATE videos SET media_key = 'original.mp4' WHERE id = ?", videoID); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO media_assets (id, video_id, owner, storage_key, created_at) "+
			"VALUES ('asset-1', ?, ?, 'retired.mp4', 'now')", videoID, owner); err != nil {
		t.Fatal(err)
	}
	seedOrphanRows(t, data, videoID)

	keys, driveIDs, err := data.DeleteVideo(ctx, videoID, &owner)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(keys, "original.mp4") || !slices.Contains(keys, "retired.mp4") {
		t.Fatalf("media keys = %v", keys)
	}
	if !slices.Contains(driveIDs, "drive-original") || !slices.Contains(driveIDs, "drive-caption") {
		t.Fatalf("drive ids = %v", driveIDs)
	}
	for table, want := range map[string]int{
		"shared_video_history": 0,
		"gdrive_media":         0,
		// The general report (video_id = '') is not the video's to delete.
		"problem_reports": 1,
	} {
		if got := countRows(t, data, "SELECT COUNT(*) FROM "+table); got != want {
			t.Fatalf("%s rows = %d, want %d", table, got, want)
		}
	}
	// Write-ahead: every object is owed in the outbox before the caller
	// attempts any deletion, so a crash here cannot orphan the bytes.
	pending, err := data.ListPendingDeletions(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	owed := map[string]bool{}
	for _, item := range pending {
		owed[item.Kind+"/"+item.ObjectKey] = true
	}
	for _, want := range []string{
		"storage/original.mp4", "storage/retired.mp4",
		"gdrive/drive-original", "gdrive/drive-caption",
	} {
		if !owed[want] {
			t.Fatalf("outbox missing %s (has %v)", want, owed)
		}
	}
}

func TestDeleteFolderPurgesOrphansAndWritesOutbox(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 70)
	data := New(handle)
	owner := "owner@example.com"
	folder, err := data.CreateFolder(ctx, "待刪資料夾", owner)
	if err != nil {
		t.Fatal(err)
	}
	folderID, _ := folder["id"].(string)
	video, err := data.CreateVideo(ctx, "資料夾影片", &folderID, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	videoID, _ := video["id"].(string)
	if _, err := handle.ExecContext(ctx,
		"UPDATE videos SET media_key = 'folder-original.mp4' WHERE id = ?", videoID); err != nil {
		t.Fatal(err)
	}
	seedOrphanRows(t, data, videoID)
	if _, err := handle.ExecContext(ctx,
		"UPDATE folders SET archived = 1 WHERE id = ?", folderID); err != nil {
		t.Fatal(err)
	}

	summary, err := data.DeleteFolder(ctx, folderID, &owner, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ids, _ := summary["drive_file_ids"].([]any); len(ids) != 2 {
		t.Fatalf("drive_file_ids = %v", summary["drive_file_ids"])
	}
	for _, table := range []string{"shared_video_history", "gdrive_media"} {
		if got := countRows(t, data, "SELECT COUNT(*) FROM "+table); got != 0 {
			t.Fatalf("%s rows = %d, want 0", table, got)
		}
	}
	if got := countRows(t, data, "SELECT COUNT(*) FROM problem_reports"); got != 1 {
		t.Fatalf("problem_reports rows = %d, want 1 (general report kept)", got)
	}
	pending, err := data.ListPendingDeletions(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	owed := map[string]bool{}
	for _, item := range pending {
		owed[item.Kind+"/"+item.ObjectKey] = true
	}
	for _, want := range []string{
		"storage/folder-original.mp4", "gdrive/drive-original", "gdrive/drive-caption",
	} {
		if !owed[want] {
			t.Fatalf("outbox missing %s (has %v)", want, owed)
		}
	}
}

func TestUpgradeV70CleansExistingOrphans(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 69)
	data := New(handle)
	owner := "owner@example.com"
	video, err := data.CreateVideo(ctx, "還在的影片", nil, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	videoID, _ := video["id"].(string)
	seedOrphanRows(t, data, videoID)
	// Orphans left by videos deleted before v70.
	orphans := []string{
		"INSERT INTO shared_video_history (viewer_email, share_id, video_id, position_ms, updated_at) " +
			"VALUES ('gone@example.com', 'share-gone', 'video-gone', 1, 'now')",
		"INSERT INTO shared_video_history (viewer_email, share_id, video_id, position_ms, updated_at) " +
			"VALUES ('gone2@example.com', 'share-gone', '" + videoID + "', 1, 'now')",
		"INSERT INTO problem_reports (owner, video_id, video_title, description, created_at) " +
			"VALUES ('owner@example.com', 'video-gone', '已刪標題', '舊回報', 'now')",
		"INSERT INTO gdrive_media (media_key, video_id, drive_file_id, name, status) " +
			"VALUES ('gone.mp4', 'video-gone', 'drive-gone', 'gone.mp4', 'synced')",
	}
	for _, statement := range orphans {
		if _, err := handle.ExecContext(ctx, statement); err != nil {
			t.Fatalf("seed orphan %q: %v", statement, err)
		}
	}

	applied, err := Apply(ctx, handle)
	if err != nil || !slices.Equal(applied, []int{70, 71, 72}) {
		t.Fatalf("v69 upgrade = %v (%v), want [70 71 72]", applied, err)
	}
	// Valid rows survive; orphans are gone.
	if got := countRows(t, data, "SELECT COUNT(*) FROM shared_video_history"); got != 1 {
		t.Fatalf("shared_video_history rows = %d, want 1", got)
	}
	if got := countRows(t, data, "SELECT COUNT(*) FROM problem_reports"); got != 2 {
		t.Fatalf("problem_reports rows = %d, want 2 (video report + general)", got)
	}
	if got := countRows(t, data, "SELECT COUNT(*) FROM gdrive_media"); got != 2 {
		t.Fatalf("gdrive_media rows = %d, want 2", got)
	}
	// The orphaned Drive copy is owed in the outbox, not silently dropped
	// with its registry row.
	pending, err := data.ListPendingDeletions(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Kind != PendingDeletionGDrive ||
		pending[0].ObjectKey != "drive-gone" {
		t.Fatalf("pending = %#v, want the orphaned Drive file", pending)
	}
}

func TestPendingDeletionOutboxLifecycle(t *testing.T) {
	ctx := context.Background()
	data := New(buildAtVersion(t, 70))
	if err := data.EnqueuePendingDeletions(ctx, PendingDeletionStorage,
		[]string{"a.mp4", "a.mp4", "b.mp4", ""}); err != nil {
		t.Fatal(err)
	}
	pending, err := data.ListPendingDeletions(ctx, 100)
	if err != nil || len(pending) != 2 {
		t.Fatalf("pending = %#v (%v), want 2 deduplicated rows", pending, err)
	}
	if err := data.FailPendingDeletion(ctx, PendingDeletionStorage, "a.mp4",
		errors.New("bucket unavailable")); err != nil {
		t.Fatal(err)
	}
	if err := data.CompletePendingDeletion(ctx, PendingDeletionStorage, "b.mp4"); err != nil {
		t.Fatal(err)
	}
	pending, err = data.ListPendingDeletions(ctx, 100)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending after settle = %#v (%v)", pending, err)
	}
	if pending[0].ObjectKey != "a.mp4" || pending[0].Attempts != 1 ||
		pending[0].LastError != "bucket unavailable" {
		t.Fatalf("failed row = %#v", pending[0])
	}
}

func TestDeleteVideoIncludesSupersededDriveCopies(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 70)
	data := New(handle)
	owner := "owner@example.com"
	video, err := data.CreateVideo(ctx, "字幕改版影片", nil, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	videoID, _ := video["id"].(string)
	seedOrphanRows(t, data, videoID)
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO gdrive_superseded_files (drive_file_id, media_key, video_id, created_at) "+
			"VALUES ('drive-caption-old', 'caption:' || ?, ?, 'now')", videoID, videoID); err != nil {
		t.Fatal(err)
	}

	_, driveIDs, err := data.DeleteVideo(ctx, videoID, &owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"drive-original", "drive-caption", "drive-caption-old"} {
		if !slices.Contains(driveIDs, want) {
			t.Fatalf("drive ids = %v, missing superseded %s", driveIDs, want)
		}
	}
	if got := countRows(t, data, "SELECT COUNT(*) FROM gdrive_superseded_files"); got != 0 {
		t.Fatalf("gdrive_superseded_files rows = %d, want 0", got)
	}
}

func TestReconcileDeletedVideoOrphans(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 70)
	data := New(handle)
	owner := "owner@example.com"
	video, err := data.CreateVideo(ctx, "還在的影片", nil, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	videoID, _ := video["id"].(string)
	seedOrphanRows(t, data, videoID)
	// Rows recreated by writes that raced a deletion (e.g. a Drive sync
	// uploading a just-deleted video's subtitle after the delete commit).
	raced := []string{
		"INSERT INTO gdrive_media (media_key, video_id, drive_file_id, name, status) " +
			"VALUES ('caption:video-gone', 'video-gone', 'drive-raced', 'caption.vtt', 'synced')",
		"INSERT INTO gdrive_superseded_files (drive_file_id, media_key, video_id, created_at) " +
			"VALUES ('drive-raced-old', 'caption:video-gone', 'video-gone', 'now')",
		"INSERT INTO shared_video_history (viewer_email, share_id, video_id, position_ms, updated_at) " +
			"VALUES ('viewer@example.com', 'share-gone', 'video-gone', 1, 'now')",
		"INSERT INTO problem_reports (owner, video_id, video_title, description, created_at) " +
			"VALUES ('owner@example.com', 'video-gone', '標題', '內容', 'now')",
	}
	for _, statement := range raced {
		if _, err := handle.ExecContext(ctx, statement); err != nil {
			t.Fatalf("seed raced orphan: %v", err)
		}
	}

	driveIDs, err := data.ReconcileDeletedVideoOrphans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"drive-raced", "drive-raced-old"} {
		if !slices.Contains(driveIDs, want) {
			t.Fatalf("reconciled drive ids = %v, missing %s", driveIDs, want)
		}
	}
	if got := countRows(t, data, "SELECT COUNT(*) FROM gdrive_media"); got != 2 {
		t.Fatalf("gdrive_media rows = %d, want the live video's 2", got)
	}
	if got := countRows(t, data, "SELECT COUNT(*) FROM gdrive_superseded_files"); got != 0 {
		t.Fatalf("gdrive_superseded_files rows = %d, want 0", got)
	}
	if got := countRows(t, data, "SELECT COUNT(*) FROM shared_video_history"); got != 1 {
		t.Fatalf("shared_video_history rows = %d, want 1", got)
	}
	if got := countRows(t, data, "SELECT COUNT(*) FROM problem_reports"); got != 2 {
		t.Fatalf("problem_reports rows = %d, want 2", got)
	}
	pending, err := data.ListPendingDeletions(ctx, 100)
	if err != nil || len(pending) != 2 {
		t.Fatalf("pending = %#v (%v), want both raced Drive files owed", pending, err)
	}
}
