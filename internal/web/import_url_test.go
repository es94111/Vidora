package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/downloader"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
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

func TestImportRateLimitIsPerAccount(t *testing.T) {
	server, manager := importTestServer(t)
	owner := signedIn(t, manager, adminTestStaff)
	other := signedIn(t, manager, adminTestViewer)
	const importPath = "/api/videos/import-url"
	actions := []string{importPath, importPath + "/confirm", importPath + "/cancel"}
	post := func(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		return adminRequest(t, server, http.MethodPost, path, cookie, "application/json", `{}`)
	}
	policies, err := server.rateLimits.Policies(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The missing fields yield 400 after admission without fetching a URL.
	for i := range policies["import"].Attempts {
		path := actions[i%len(actions)]
		if response := post(path, owner); response.Code != http.StatusBadRequest {
			t.Fatalf("admitted %s returned %d: %s", path, response.Code, response.Body)
		}
	}
	for _, path := range actions {
		if response := post(path, owner); response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") == "" {
			t.Fatalf("%s must honor the account's shared cooldown: %d %s", path, response.Code, response.Body)
		}
		if response := post(path, other); response.Code != http.StatusBadRequest {
			t.Fatalf("second account's %s returned %d: %s", path, response.Code, response.Body)
		}
	}
	if response := post(importPath+"/resolutions", owner); response.Code != http.StatusBadRequest {
		t.Fatalf("resolution lookup must have its own allowance: %d %s", response.Code, response.Body)
	}
}

func TestImportConcurrencyIsPerAccountAndReleased(t *testing.T) {
	server, manager := importTestServer(t)
	owner := signedIn(t, manager, adminTestStaff)
	other := signedIn(t, manager, adminTestViewer)
	const importPath = "/api/videos/import-url"
	now := time.Unix(1_700_000_000, 0)
	server.rateLimits = auth.NewRateLimits(server.store, func() time.Time { return now })
	started, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	server.importGuardOverride.Resolve = func(ctx context.Context, _ string) ([]string, error) {
		close(started)
		select {
		case <-finish:
			return []string{"93.184.216.34"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, importPath,
		strings.NewReader(`{"url":"https://source.example.test/video.mp4"}`))
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	request.AddCookie(owner)
	inFlight := httptest.NewRecorder()
	go func() {
		defer close(done)
		server.Handler().ServeHTTP(inFlight, request)
	}()
	t.Cleanup(func() { <-done })
	select {
	case <-started:
	case <-done:
		t.Fatalf("import did not reach the fake resolver: %d %s", inFlight.Code, inFlight.Body)
	case <-ctx.Done():
		t.Fatal("import did not reach the fake resolver in time")
	}

	if response := adminRequest(t, server, http.MethodPost, importPath+"/cancel", other, "application/json", `{}`); response.Code != http.StatusBadRequest {
		t.Fatalf("second account could not use its own slot: %d %s", response.Code, response.Body)
	}
	blocked := adminRequest(t, server, http.MethodPost, importPath+"/confirm", owner, "application/json", `{}`)
	wait, err := strconv.Atoi(blocked.Header().Get("Retry-After"))
	if blocked.Code != http.StatusTooManyRequests || err != nil || wait <= 0 {
		t.Fatalf("same account must wait for its slot: %d %s", blocked.Code, blocked.Body)
	}
	close(finish)
	<-done
	if inFlight.Code != http.StatusAccepted {
		t.Fatalf("first import did not finish: %d %s", inFlight.Code, inFlight.Body)
	}
	now = now.Add(time.Duration(wait) * time.Second)
	if response := adminRequest(t, server, http.MethodPost, importPath+"/confirm", owner, "application/json", `{}`); response.Code != http.StatusBadRequest {
		t.Fatalf("completed import did not release its slot: %d %s", response.Code, response.Body)
	}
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

func TestImportReviewRoundsValidation(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	for _, tc := range []struct{ route, key, value string }{
		{"", "url", "https://www.youtube.com/watch?v=aaaaaaaaaaa"},
		{"", "url", "https://www.youtube.com/playlist?list=PL1"},
		{"/confirm", "preview_id", "00000000-0000-4000-8000-000000000000"},
	} {
		response := adminRequest(t, server, http.MethodPost, "/api/videos/import-url"+tc.route, cookie, "application/json", map[string]any{tc.key: tc.value, "review_rounds": 3})
		if response.Code != http.StatusBadRequest || textValue(decodeJSON(t, response)["error"]) != errReviewRounds.Error() {
			t.Fatalf("bad rounds for %s: %d %s", tc.value, response.Code, response.Body)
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

func TestImportURLRejectsInvalidShortEdge(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	for _, fields := range []string{
		`"download_short_edge":0`, `"download_short_edge":-1`, `"download_short_edge":"720"`,
		`"download_short_edge":720.0`, `"download_short_edge":720,"download_resolution":"highest"`,
	} {
		body := `{"url":"https://example.com/v.mp4",` + fields + `}`
		recorder := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie, "application/json", body)
		if recorder.Code != http.StatusBadRequest || decodeJSON(t, recorder)["error"] != messageImportShortEdge {
			t.Fatalf("invalid short edge %s: %d %s", fields, recorder.Code, recorder.Body)
		}
	}
}

func TestImportSourceResolutionsAndStoreChosenVideo(t *testing.T) {
	if !speech.HasFFmpeg() || !speech.HasFFprobe() {
		t.Skip("this import requires ffmpeg and ffprobe")
	}
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	server.importGuardOverride = &downloader.Guard{Public: func(string) bool { return true }}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer origin.Close()
	directory := t.TempDir()
	clip := filepath.Join(directory, "clip.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=black:s=1280x720:d=0.2",
		"-pix_fmt", "yuv420p", "-c:v", "libx264", clip).CombinedOutput(); err != nil {
		t.Fatalf("create 720p fixture: %v (%s)", err, out)
	}
	script := `#!/bin/sh
set -eu
case "$*" in
  *'bv*[format_id="medium"]'*)
    case "$*" in
      *' --skip-download '*) echo '{"width":1280,"height":720,"title":"影片"}' ;;
      *)
        while [ "$1" != '--output' ]; do shift; done
        cp "$(dirname "$0")/clip.mp4" "$(dirname "$2")/download.mp4"
        ;;
    esac
    ;;
  *' --skip-download '*) echo '{"formats":[{"format_id":"medium","width":1280,"height":720,"vcodec":"h264","acodec":"aac"},{"format_id":"large","width":1920,"height":1080,"vcodec":"h264","acodec":"aac"}]}' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(directory, "yt-dlp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	lookup := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/resolutions", cookie, "application/json",
		map[string]any{"url": origin.URL + "/video"})
	if lookup.Code != http.StatusOK || !reflect.DeepEqual(decodeJSON(t, lookup)["resolutions"], []any{float64(1080), float64(720)}) {
		t.Fatalf("resolution lookup: %d %s", lookup.Code, lookup.Body)
	}
	if count, err := server.store.CountVideos(ctx, store.LibraryQuery{}); err != nil || count != 0 {
		t.Fatalf("lookup created videos: count=%d err=%v", count, err)
	}
	if work, err := server.store.ListJobs(ctx, false, nil); err != nil || len(work) != 0 {
		t.Fatalf("lookup created jobs: count=%d err=%v", len(work), err)
	}
	response := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie, "application/json",
		map[string]any{"url": origin.URL + "/video", "download_short_edge": 720})
	if response.Code != http.StatusAccepted {
		t.Fatalf("import: %d %s", response.Code, response.Body)
	}
	payload := decodeJSON(t, response)
	worker := jobs.NewService(server.store, 1, 30, 1, nil)
	worker.Register("pipeline", server.runVideoJob)
	job := payload["job"].(map[string]any)
	if got := numberOf(job["params"].(map[string]any)["review_rounds"]); got != 2 {
		t.Fatalf("new URL job review rounds = %d", got)
	}
	jobID := textOf(job["id"])
	finished, err := worker.RunJob(ctx, jobID)
	if err != nil || finished["status"] != "completed" {
		t.Fatalf("import job failed: %v (%v)", err, finished)
	}
	videoID := textOf(payload["video"].(map[string]any)["id"])
	video, err := server.store.GetVideo(ctx, videoID, nil)
	if err != nil || video == nil {
		t.Fatalf("get imported video: %v %v", video, err)
	}
	stored := filepath.Join(t.TempDir(), "stored.mp4")
	if err := server.storage.DownloadTo(textOf(video["media_key"]), stored); err != nil {
		t.Fatal(err)
	}
	info, err := media.ProbeSource(ctx, stored)
	if err != nil || min(info.Width, info.Height) != 720 {
		t.Fatalf("stored video dimensions: %+v (%v)", info, err)
	}
}

func TestImportURLDownloadFailuresExposeSafeReasons(t *testing.T) {
	for _, tt := range []struct {
		name, phase, stderr, want string
		resolution                map[string]any
	}{
		{"lookup", "lookup", "ERROR: unable to download webpage: HTTP Error 429: Too Many Requests", "查詢影片格式失敗：HTTP 429", nil},
		{"exact lookup", "lookup", "ERROR: The read operation timed out", "查詢影片格式失敗：來源連線逾時",
			map[string]any{"download_short_edge": 720}},
		{"exact transfer", "transfer", "ERROR: unable to download video data: HTTP Error 403: Forbidden; no video formats found", "下載影片失敗：HTTP 403",
			map[string]any{"download_short_edge": 720}},
		{"capped merge", "transfer", "ERROR: Postprocessing: ffmpeg exited with code 1", "下載影片失敗：FFmpeg 合併或轉檔失敗",
			map[string]any{"download_resolution": "720p"}},
		{"automatic unknown", "transfer", "ERROR: arbitrary extractor failure", "下載影片失敗。",
			map[string]any{"download_resolution": "highest"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server, manager := uploadTestServer(t)
			cookie := signedIn(t, manager, adminTestStaff)
			server.importGuardOverride = &downloader.Guard{Public: func(string) bool { return true }}
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			defer origin.Close()

			directory := t.TempDir()
			script := `#!/bin/sh
case " $* " in
  *" --skip-download "*) phase=lookup ;;
  *) phase=transfer ;;
esac
if [ "$phase" = '` + tt.phase + `' ]; then
  printf '%s\n' '` + tt.stderr + ` https://cdn.example.test/path-private-marker?signature=query-secret-marker' 'Authorization: Bearer header-secret-marker' 'raw-secret-marker' >&2
  exit 1
fi
printf '%s\n' '{"width":1280,"height":720,"title":"影片"}'
`
			if err := os.WriteFile(filepath.Join(directory, "yt-dlp"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
			body := map[string]any{"url": origin.URL + "/" + strings.ReplaceAll(tt.name, " ", "-")}
			for key, value := range tt.resolution {
				body[key] = value
			}
			start := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie, "application/json", body)
			if start.Code != http.StatusAccepted {
				t.Fatalf("import: %d %s", start.Code, start.Body)
			}
			jobID := textOf(decodeJSON(t, start)["job"].(map[string]any)["id"])
			worker := jobs.NewService(server.store, 1, 30, 1, nil)
			worker.Register("pipeline", server.runVideoJob)
			finished, err := worker.RunJob(t.Context(), jobID)
			if err != nil || finished["status"] != "failed" || !strings.Contains(textOf(finished["error"]), tt.want) {
				t.Fatalf("job status = %v, message = %q, worker error = %v", finished["status"], finished["error"], err)
			}
			for _, suffix := range []string{"", "?download=1"} {
				path := "/api/jobs/" + jobID + "/logs" + suffix
				log := adminRequest(t, server, http.MethodGet, path, cookie, "", nil)
				content := log.Body.String()
				if log.Code != http.StatusOK || !strings.Contains(content, tt.want) || !strings.Contains(content, "yt-dlp 結束碼：1") {
					t.Fatalf("%s missing failure details (%d): %s", path, log.Code, content)
				}
				for _, marker := range []string{"cdn.example.test", "path-private-marker", "query-secret-marker", "header-secret-marker", "raw-secret-marker"} {
					if strings.Contains(content, marker) {
						t.Errorf("%s exposed the extractor marker %q", path, marker)
					}
				}
			}
		})
	}
}

func TestImportSourceResolutionsReportsTimeout(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	server.importGuardOverride = &downloader.Guard{Resolve: func(ctx context.Context, _ string) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/videos/import-url/resolutions",
		strings.NewReader(`{"url":"https://example.com/video"}`))
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusGatewayTimeout || !strings.Contains(recorder.Body.String(), "逾時") {
		t.Fatalf("resolution timeout: %d %s", recorder.Code, recorder.Body)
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
		"review_rounds":       1,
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
	if params["download_resolution"] != "720p" || numberOf(params["review_rounds"]) != 1 {
		t.Errorf("job params = %v", params)
	}

	delete(body, "review_rounds")
	replayed := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie, "application/json", body)
	if replayed.Code != http.StatusAccepted || decodeJSON(t, replayed)["replayed"] != true {
		t.Fatalf("same resolution did not replay: %d %s", replayed.Code, replayed.Body)
	}
	body["review_rounds"] = 0
	changed := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/confirm", cookie, "application/json", body)
	if changed.Code != http.StatusConflict {
		t.Fatalf("changed rounds did not conflict: %d %s", changed.Code, changed.Body)
	}
	delete(body, "review_rounds")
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

func TestImportSourceResolutionsYouTubeVerification(t *testing.T) {
	server, manager := uploadTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	server.importGuardOverride = &downloader.Guard{Public: func(string) bool { return true }}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer origin.Close()
	dir := t.TempDir()
	script := `#!/bin/sh
echo "ERROR: [youtube] private-id: Sign in to confirm you’re not a bot. Use --cookies. https://example.invalid/?signature=secret-marker" >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	lookup := adminRequest(t, server, http.MethodPost, "/api/videos/import-url/resolutions", cookie, "application/json", map[string]any{"url": origin.URL + "/video"})
	body := decodeJSON(t, lookup)
	if lookup.Code != 422 || body["code"] != "youtube_verification_required" || !strings.Contains(textOf(body["error"]), "YouTube 要求人機驗證") || !strings.Contains(textOf(body["error"]), "上傳") {
		t.Errorf("lookup: %d %s", lookup.Code, lookup.Body)
	}
	for _, hidden := range []string{"private-id", "secret-marker", "--cookies", "example.invalid"} {
		if strings.Contains(lookup.Body.String(), hidden) {
			t.Error("extractor details leaked")
		}
	}
	if count, err := server.store.CountVideos(t.Context(), store.LibraryQuery{}); err != nil || count != 0 {
		t.Errorf("videos=%d err=%v", count, err)
	}
	if jobs, err := server.store.ListJobs(t.Context(), false, nil); err != nil || len(jobs) != 0 {
		t.Errorf("jobs=%d err=%v", len(jobs), err)
	}
}
