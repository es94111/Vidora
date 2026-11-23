package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/downloader"
)

// importTestServer wires a guard that resolves every name to a public address
// so the importer's refusals can be reached without touching the network.
func importTestServer(t *testing.T) (*Server, *auth.Manager) {
	t.Helper()
	server, manager := videoTestServer(t)
	server.importGuardOverride = &downloader.Guard{
		Resolve: func(context.Context, string) ([]string, error) {
			return []string{"93.184.216.34"}, nil
		},
	}
	return server, manager
}

func TestImportURLRefusesBadInput(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	cases := []struct {
		name   string
		body   any
		status int
		error  string
	}{
		{"missing url", map[string]any{}, http.StatusBadRequest, "請貼上影片網址。"},
		{"blank url", map[string]any{"url": "   "}, http.StatusBadRequest, "請貼上影片網址。"},
		{
			"url too long",
			map[string]any{"url": "https://example.com/" + strings.Repeat("a", 2048)},
			http.StatusBadRequest, "影片網址不能超過 2048 個字元。",
		},
		{
			"unknown mode",
			map[string]any{"url": "https://example.com/v.mp4", "import_mode": "everything"},
			http.StatusBadRequest, "請選擇匯入目前影片或預覽播放清單。",
		},
		{
			"playlist mode on a single video",
			map[string]any{"url": "https://example.com/v.mp4", "import_mode": "playlist"},
			http.StatusBadRequest, "這個網址沒有 YouTube 播放清單。",
		},
	}
	for _, testCase := range cases {
		recorder := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie,
			"application/json", testCase.body)
		if recorder.Code != testCase.status {
			t.Fatalf("%s: status = %d, want %d (%s)", testCase.name, recorder.Code, testCase.status, recorder.Body)
		}
		if message := textValue(decodeJSON(t, recorder)["error"]); message != testCase.error {
			t.Fatalf("%s: error = %q, want %q", testCase.name, message, testCase.error)
		}
	}
}

func TestImportURLRejectsUnsupportedResolution(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie,
		"application/json", map[string]any{"url": "https://example.com/v.mp4", "download_resolution": "640p"})
	if recorder.Code != http.StatusBadRequest || decodeJSON(t, recorder)["error"] != messageImportResolution {
		t.Fatalf("unsupported resolution response = %d %s", recorder.Code, recorder.Body)
	}
}

func TestImportURLRefusesUnsupportedLanguage(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie,
		"application/json", map[string]any{"url": "https://example.com/v.mp4", "language": "klingon"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
	}
	if message := textValue(decodeJSON(t, recorder)["error"]); !strings.Contains(message, "klingon") {
		t.Fatalf("error = %q", message)
	}
}

func TestImportURLRefusesBlockedAddress(t *testing.T) {
	server, manager := importTestServer(t)
	server.importGuardOverride = &downloader.Guard{
		Resolve: func(context.Context, string) ([]string, error) {
			return []string{"127.0.0.1"}, nil
		},
	}
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie,
		"application/json", map[string]any{"url": "https://example.com/v.mp4"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
	}
	if message := textValue(decodeJSON(t, recorder)["error"]); message != downloader.BlockedMessage {
		t.Fatalf("error = %q, want %q", message, downloader.BlockedMessage)
	}
}

func TestConfirmPlaylistImportRefusals(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	missing := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie,
		"application/json", map[string]any{"selected_ids": []any{"aaaaaaaaaaa"}})
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing preview status = %d (%s)", missing.Code, missing.Body)
	}
	if message := textValue(decodeJSON(t, missing)["error"]); message != "缺少播放清單預覽識別碼。" {
		t.Fatalf("error = %q", message)
	}

	unknown := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie,
		"application/json", map[string]any{
			"preview_id":   "00000000-0000-4000-8000-000000000000",
			"selected_ids": []any{"aaaaaaaaaaa"},
		})
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown preview status = %d (%s)", unknown.Code, unknown.Body)
	}
	if message := textValue(decodeJSON(t, unknown)["error"]); message != "找不到這份播放清單預覽；它可能已過期。" {
		t.Fatalf("error = %q", message)
	}

	shape := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie,
		"application/json", map[string]any{
			"preview_id":         "00000000-0000-4000-8000-000000000000",
			"selected_ids":       []any{"aaaaaaaaaaa"},
			"language_selection": "zh-TW",
		})
	if shape.Code != http.StatusBadRequest {
		t.Fatalf("bad selection status = %d (%s)", shape.Code, shape.Body)
	}
	if message := textValue(decodeJSON(t, shape)["error"]); message != "語音語言設定不正確。" {
		t.Fatalf("error = %q", message)
	}
}

func TestConfirmPlaylistImportCreatesVideos(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	ctx := context.Background()
	preview, err := server.store.CreatePlaylistImportPreview(ctx, adminTestStaff,
		"https://www.youtube.com/playlist?list=PL1", map[string]any{
			"title": "匯入清單",
			"entries": []any{
				map[string]any{"id": "aaaaaaaaaaa", "title": "第一支", "position": int64(1)},
				map[string]any{"id": "bbbbbbbbbbb", "title": "第二支", "position": int64(2)},
			},
			"total_count": int64(2),
		}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	previewID := textValue(preview["preview_id"])

	body := map[string]any{
		"preview_id":          previewID,
		"selected_ids":        []any{"bbbbbbbbbbb"},
		"download_resolution": "720p",
	}
	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie,
		"application/json", body)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (%s)", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["replayed"] != false {
		t.Errorf("replayed = %v", payload["replayed"])
	}
	if got := numberOf(payload["imported_count"]); got != 1 {
		t.Errorf("imported_count = %d, want 1", got)
	}
	videos, _ := payload["videos"].([]any)
	if len(videos) != 1 {
		t.Fatalf("videos = %d, want 1", len(videos))
	}
	video, _ := videos[0].(map[string]any)
	if video["title"] != "第二支" {
		t.Errorf("title = %v", video["title"])
	}
	if video["source_url"] != "https://www.youtube.com/watch?v=bbbbbbbbbbb" {
		t.Errorf("source_url = %v", video["source_url"])
	}
	jobs, _ := payload["jobs"].([]any)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %d, want 1", len(jobs))
	}
	job, _ := jobs[0].(map[string]any)
	if job["kind"] != "pipeline" {
		t.Errorf("job kind = %v", job["kind"])
	}
	params, _ := job["params"].(map[string]any)
	if params["download_resolution"] != "720p" {
		t.Errorf("job params = %v", params)
	}

	replayed := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie, "application/json", body)
	if replayed.Code != http.StatusAccepted || decodeJSON(t, replayed)["replayed"] != true {
		t.Fatalf("same resolution did not replay: %d %s", replayed.Code, replayed.Body)
	}
	body["download_resolution"] = "highest"
	conflict := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie, "application/json", body)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("changed resolution did not conflict: %d %s", conflict.Code, conflict.Body)
	}
}

func TestCancelPlaylistImport(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	ctx := context.Background()

	missing := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/cancel", cookie,
		"application/json", map[string]any{})
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing id status = %d (%s)", missing.Code, missing.Body)
	}
	if message := textValue(decodeJSON(t, missing)["error"]); message != "缺少播放清單預覽識別碼。" {
		t.Fatalf("error = %q", message)
	}

	unknown := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/cancel", cookie,
		"application/json", map[string]any{"preview_id": "00000000-0000-4000-8000-000000000000"})
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown status = %d (%s)", unknown.Code, unknown.Body)
	}
	if message := textValue(decodeJSON(t, unknown)["error"]); message != "找不到這份播放清單預覽。" {
		t.Fatalf("error = %q", message)
	}

	preview, err := server.store.CreatePlaylistImportPreview(ctx, adminTestStaff,
		"https://www.youtube.com/playlist?list=PL1", map[string]any{
			"title":   "匯入清單",
			"entries": []any{map[string]any{"id": "aaaaaaaaaaa", "title": "第一支"}},
		}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	cancelled := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/cancel", cookie,
		"application/json", map[string]any{"preview_id": textValue(preview["preview_id"])})
	if cancelled.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", cancelled.Code, cancelled.Body)
	}
	payload := decodeJSON(t, cancelled)
	if payload["cancelled"] != true || payload["state"] != "cancelled" {
		t.Fatalf("payload = %v", payload)
	}

	// Cancelling twice is idempotent; consuming after cancelling is a conflict.
	again := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/cancel", cookie,
		"application/json", map[string]any{"preview_id": textValue(preview["preview_id"])})
	if again.Code != http.StatusOK {
		t.Fatalf("second cancel status = %d (%s)", again.Code, again.Body)
	}
	consume := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie,
		"application/json", map[string]any{
			"preview_id":   textValue(preview["preview_id"]),
			"selected_ids": []any{"aaaaaaaaaaa"},
		})
	if consume.Code != http.StatusConflict {
		t.Fatalf("consume cancelled status = %d (%s)", consume.Code, consume.Body)
	}
}

func TestImportPreviewExpires(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	ctx := context.Background()

	preview, err := server.store.CreatePlaylistImportPreview(ctx, adminTestStaff,
		"https://www.youtube.com/playlist?list=PL1", map[string]any{
			"title":   "匯入清單",
			"entries": []any{map[string]any{"id": "aaaaaaaaaaa", "title": "第一支"}},
		}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create preview: %v", err)
	}
	previewID := textValue(preview["preview_id"])
	if _, err := server.db.ExecContext(ctx,
		"UPDATE playlist_import_previews SET expires_at = ? WHERE id = ?",
		"2000-01-01T00:00:00.000000+00:00", previewID); err != nil {
		t.Fatalf("expire preview: %v", err)
	}

	consume := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie,
		"application/json", map[string]any{
			"preview_id":   previewID,
			"selected_ids": []any{"aaaaaaaaaaa"},
		})
	if consume.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", consume.Code, consume.Body)
	}
	if message := textValue(decodeJSON(t, consume)["error"]); message != "這份播放清單預覽已過期，請重新貼上網址。" {
		t.Fatalf("error = %q", message)
	}

	cancel := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/cancel", cookie,
		"application/json", map[string]any{"preview_id": previewID})
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel status = %d (%s)", cancel.Code, cancel.Body)
	}
	if payload := decodeJSON(t, cancel); payload["cancelled"] != false || payload["state"] != "expired" {
		t.Fatalf("payload = %v", payload)
	}
}

// The confirmation body carries the whole playlist back when a client replays
// a large request, so the handler accepts up to 16 MB like Python does.
func TestConfirmPlaylistImportAcceptsALargeBody(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	ids := make([]any, 0, 400)
	for index := 0; index < 400; index++ {
		ids = append(ids, "aaaaaaaaaaa")
	}
	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie,
		"application/json", map[string]any{
			"preview_id":   "00000000-0000-4000-8000-000000000000",
			"selected_ids": ids,
			"padding":      strings.Repeat("x", 200000),
		})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", recorder.Code, recorder.Body)
	}
}
