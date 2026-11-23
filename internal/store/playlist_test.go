package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/es94111/vidora/internal/store"
)

// playlistSample mirrors the shape downloader.BuildPlaylist produces so the
// preview store sees exactly what the real call path hands it.
func playlistSample() map[string]any {
	return map[string]any{
		"title":         "  測試  播放清單 ",
		"total_count":   int64(4),
		"truncated":     false,
		"skipped_count": int64(0),
		"entries": []any{
			map[string]any{
				"id": "aaaaaaaaaaa", "title": "第一支影片", "position": int64(1),
				"duration_ms": int64(125000), "thumbnail_url": "",
			},
			map[string]any{"id": "bad id!", "title": "壞掉", "position": int64(2)},
			map[string]any{"id": "aaaaaaaaaaa", "title": "重複", "position": int64(3)},
			map[string]any{
				"id": "bbbbbbbbbbb", "title": "  第二支  影片 ", "position": int64(4),
				"duration_ms": nil,
			},
		},
		"skipped_entries": []any{
			map[string]any{"position": int64(9), "title": "私密影片", "reason": "無法觀看。"},
			"not a map",
		},
	}
}

func openMigratedStore(t *testing.T) *store.Store {
	t.Helper()
	handle, reads := openStore(t)
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return reads
}

func TestCreatePlaylistImportPreviewFiltersEntries(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()

	preview, err := reads.CreatePlaylistImportPreview(ctx, "owner-a", "https://youtu.be/list",
		playlistSample(), nil, nil, nil)
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	if got := requireText(t, preview["playlist_title"]); got != "測試 播放清單" {
		t.Errorf("playlist_title = %q", got)
	}
	if id := requireText(t, preview["preview_id"]); len(id) != 36 {
		t.Errorf("preview_id = %q, want a UUID", id)
	}
	entries, _ := preview["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	first, _ := entries[0].(map[string]any)
	if first["url"] != "https://www.youtube.com/watch?v=aaaaaaaaaaa" {
		t.Errorf("url = %v", first["url"])
	}
	if first["duration_ms"] != int64(125000) {
		t.Errorf("duration_ms = %v", first["duration_ms"])
	}
	second, _ := entries[1].(map[string]any)
	if second["title"] != "第二支 影片" {
		t.Errorf("title = %q", second["title"])
	}
	if second["duration_ms"] != nil {
		t.Errorf("duration_ms = %v, want nil", second["duration_ms"])
	}
	// Two malformed/duplicate entries plus the one supplied skip reason.
	if got := requireNumber(t, preview["skipped_count"]); got != 3 {
		t.Errorf("skipped_count = %d, want 3", got)
	}
	if preview["truncated"] != false {
		t.Errorf("truncated = %v, want false", preview["truncated"])
	}
	if got := requireNumber(t, preview["total_count"]); got != 4 {
		t.Errorf("total_count = %d, want 4", got)
	}
	if preview["folder_id"] != nil {
		t.Errorf("folder_id = %v, want nil", preview["folder_id"])
	}
	selection, _ := preview["language_selection"].(map[string]any)
	if selection == nil || selection["mode"] == "" {
		t.Errorf("language_selection = %v, want the default selection", preview["language_selection"])
	}
}

func TestCreatePlaylistImportPreviewRejectsEmptyPlaylist(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()

	_, err := reads.CreatePlaylistImportPreview(ctx, "owner-a", "u", map[string]any{"entries": []any{}}, nil, nil, nil)
	if err == nil || err.Error() != "播放清單中沒有可選取的影片。" {
		t.Fatalf("err = %v", err)
	}
	_, err = reads.CreatePlaylistImportPreview(ctx, "", "u", playlistSample(), nil, nil, nil)
	if err == nil || err.Error() != "播放清單預覽資料不正確。" {
		t.Fatalf("err = %v", err)
	}
	_, err = reads.CreatePlaylistImportPreview(ctx, "owner-a", "u", nil, nil, nil, nil)
	if err == nil || err.Error() != "播放清單預覽資料不正確。" {
		t.Fatalf("err = %v", err)
	}
}

func TestCreatePlaylistImportPreviewChecksFolder(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()

	missing := "no-such-folder"
	if _, err := reads.CreatePlaylistImportPreview(ctx, "owner-a", "u", playlistSample(),
		&missing, nil, nil); err == nil || err.Error() != "找不到使用中的資料夾。" {
		t.Fatalf("err = %v", err)
	}

	folder, err := reads.CreateFolder(ctx, "清單", "owner-a")
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	folderID := requireText(t, folder["id"])
	preview, err := reads.CreatePlaylistImportPreview(ctx, "owner-a", "u", playlistSample(),
		&folderID, nil, nil)
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	if preview["folder_id"] != folderID {
		t.Errorf("folder_id = %v, want %q", preview["folder_id"], folderID)
	}
}

func TestConsumePlaylistImportPreviewImportsSelection(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()

	preview, err := reads.CreatePlaylistImportPreview(ctx, "owner-a", "https://youtu.be/list",
		playlistSample(), nil, nil, map[string]any{"revision": 2, "rules": []any{}})
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	previewID := requireText(t, preview["preview_id"])

	outcome, replayed, err := reads.ConsumePlaylistImportPreview(ctx, previewID,
		[]string{"aaaaaaaaaaa"}, "owner-a", false, store.PlaylistImportOptions{})
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if got := requireNumber(t, outcome["imported_count"]); got != 1 {
		t.Errorf("imported_count = %d, want 1", got)
	}
	// The preview's own skips carry over to the outcome, as in Python.
	if got := requireNumber(t, outcome["skipped_count"]); got != 3 {
		t.Errorf("skipped_count = %d, want 3", got)
	}
	videos, _ := outcome["videos"].([]any)
	if len(videos) != 1 {
		t.Fatalf("videos = %d, want 1", len(videos))
	}
	if replayed {
		t.Errorf("replayed = true, want false")
	}

	// The identical request replays the durable outcome instead of importing twice.
	again, replayed, err := reads.ConsumePlaylistImportPreview(ctx, previewID,
		[]string{"aaaaaaaaaaa"}, "owner-a", false, store.PlaylistImportOptions{})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !replayed {
		t.Error("replayed = false, want true")
	}
	if requireNumber(t, again["imported_count"]) != 1 {
		t.Errorf("replayed imported_count = %v", again["imported_count"])
	}
	// A different selection cannot reuse the consumed preview.
	if _, _, err := reads.ConsumePlaylistImportPreview(ctx, previewID,
		[]string{"bbbbbbbbbbb"}, "owner-a", false, store.PlaylistImportOptions{}); err == nil {
		t.Fatal("expected a conflict for a different selection")
	}
}

func TestConsumePlaylistImportPreviewRefusals(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()

	preview, err := reads.CreatePlaylistImportPreview(ctx, "owner-a", "u", playlistSample(),
		nil, nil, nil)
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	previewID := requireText(t, preview["preview_id"])

	cases := []struct {
		name     string
		preview  string
		ids      []string
		owner    string
		expected string
	}{
		{"no selection", previewID, nil, "owner-a", "請至少選取一部影片。"},
		{"unknown preview", "missing", []string{"aaaaaaaaaaa"}, "owner-a", "找不到這份播放清單預覽；它可能已過期。"},
		{"other owner", previewID, []string{"aaaaaaaaaaa"}, "owner-b", "找不到這份播放清單預覽；它可能已過期。"},
		{"not in preview", previewID, []string{"ccccccccccc"}, "owner-a", "選取的影片不在這份播放清單預覽中。"},
	}
	for _, test := range cases {
		_, _, err := reads.ConsumePlaylistImportPreview(ctx, test.preview, test.ids,
			test.owner, false, store.PlaylistImportOptions{})
		if err == nil || err.Error() != test.expected {
			t.Errorf("%s: err = %v, want %q", test.name, err, test.expected)
		}
	}
}

func TestCancelPlaylistImportPreview(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()

	unknown, err := reads.CancelPlaylistImportPreview(ctx, "missing", "owner-a")
	if err != nil {
		t.Fatalf("cancel unknown: %v", err)
	}
	if unknown != nil {
		t.Fatalf("unknown preview = %v, want nil", unknown)
	}

	preview, err := reads.CreatePlaylistImportPreview(ctx, "owner-a", "u", playlistSample(),
		nil, nil, nil)
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	previewID := requireText(t, preview["preview_id"])

	cancelled, err := reads.CancelPlaylistImportPreview(ctx, previewID, "owner-a")
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if cancelled["cancelled"] != true || cancelled["state"] != "cancelled" {
		t.Errorf("cancel = %v", cancelled)
	}

	// A cancelled preview can no longer be consumed.
	_, _, err = reads.ConsumePlaylistImportPreview(ctx, previewID, []string{"aaaaaaaaaaa"},
		"owner-a", false, store.PlaylistImportOptions{})
	if err == nil || err.Error() != "這份播放清單預覽已取消或失效。" {
		t.Fatalf("consume cancelled: %v", err)
	}
}

func TestCancelPlaylistImportPreviewRejectsConsumed(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()

	preview, err := reads.CreatePlaylistImportPreview(ctx, "owner-a", "u", playlistSample(),
		nil, nil, nil)
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	previewID := requireText(t, preview["preview_id"])
	if _, _, err := reads.ConsumePlaylistImportPreview(ctx, previewID, []string{"aaaaaaaaaaa"},
		"owner-a", false, store.PlaylistImportOptions{}); err != nil {
		t.Fatalf("consume: %v", err)
	}
	_, err = reads.CancelPlaylistImportPreview(ctx, previewID, "owner-a")
	var conflict *store.PlaylistPreviewConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a conflict", err)
	}
	if conflict.Error() != "這份播放清單已匯入，不能取消。" {
		t.Errorf("message = %q", conflict.Error())
	}
}

func TestCreateURLImportJobCreatesPipelineJob(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()

	video, job, err := reads.CreateURLImportJob(ctx, "owner-a",
		"https://www.youtube.com/watch?v=aaaaaaaaaaa", "匯入影片", nil, nil, false, nil, store.URLImportQuality{Resolution: "720p"})
	if err != nil {
		t.Fatalf("create url import job: %v", err)
	}
	if requireText(t, video["source_url"]) != "https://www.youtube.com/watch?v=aaaaaaaaaaa" {
		t.Errorf("source_url = %v", video["source_url"])
	}
	if job["kind"] != "pipeline" {
		t.Errorf("kind = %v, want pipeline", job["kind"])
	}
	if job["owner"] != "owner-a" {
		t.Errorf("owner = %v, want owner-a", job["owner"])
	}
	params, _ := job["params"].(map[string]any)
	if requireText(t, params["source_url"]) != "https://www.youtube.com/watch?v=aaaaaaaaaaa" {
		t.Errorf("params = %v", params)
	}
	if params["download_resolution"] != "720p" {
		t.Errorf("resolution = %v, want 720p", params["download_resolution"])
	}
	if _, ok := params["language"]; ok {
		t.Errorf("params should omit language without a selection: %v", params)
	}

	jobID := requireText(t, job["id"])
	owner := "owner-a"
	if _, err := reads.RequestJobCancel(ctx, jobID, &owner); err != nil {
		t.Fatalf("cancel import: %v", err)
	}
	retry, err := reads.RetryJob(ctx, jobID, &owner)
	if err != nil {
		t.Fatalf("retry import: %v", err)
	}
	retryParams, _ := retry["params"].(map[string]any)
	if retryParams["download_resolution"] != "720p" {
		t.Errorf("retry did not preserve resolution: %v", retryParams)
	}
}

func requireText(t *testing.T, value any) string {
	t.Helper()
	text, ok := value.(string)
	if !ok {
		t.Fatalf("value %v is not a string", value)
	}
	return text
}

func requireNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	}
	t.Fatalf("value %v is not a number", value)
	return 0
}
