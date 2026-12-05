package web

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
)

// adminRequestWithHeaders is adminRequest plus extra request headers, which the
// upload routes need for Content-Type negotiation and audio extensions.
func adminRequestWithHeaders(t *testing.T, server *Server, method, target string,
	cookie *http.Cookie, headers map[string]string, body []byte, length int64) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	if length >= 0 {
		request.ContentLength = length
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestAdminWebSearchSettings(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/web-search", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	settings := decodeError(t, recorder)
	if settings["provider"] != "serpkite" {
		t.Fatalf("provider = %v", settings["provider"])
	}
	if settings["provider_saved"] != "" {
		t.Fatalf("provider_saved = %v", settings["provider_saved"])
	}
	if settings["encryption_ready"] != true {
		t.Fatalf("encryption_ready = %v", settings["encryption_ready"])
	}
	if providers, _ := settings["providers"].([]any); len(providers) != 2 {
		t.Fatalf("providers = %v", settings["providers"])
	}

	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/web-search", cookie,
		"application/json", map[string]any{"provider": "bing"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "請選擇 SerpKite 或 Exa 作為搜尋供應商。" {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/web-search", cookie,
		"application/json", map[string]any{
			"provider":         "exa",
			"exa_key":          "exa-secret-value",
			"fallback_enabled": false,
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if strings.Contains(recorder.Body.String(), "exa-secret-value") {
		t.Fatalf("response echoed the secret: %s", recorder.Body)
	}
	saved := decodeError(t, recorder)
	if saved["provider"] != "exa" || saved["provider_saved"] != "exa" {
		t.Fatalf("saved = %v / %v", saved["provider"], saved["provider_saved"])
	}
	if saved["fallback_enabled"] != false {
		t.Fatalf("fallback_enabled = %v", saved["fallback_enabled"])
	}
	found := false
	for _, entry := range saved["providers"].([]any) {
		provider := entry.(map[string]any)
		if provider["id"] != "exa" {
			continue
		}
		found = true
		if provider["configured"] != true || provider["stored"] != true {
			t.Fatalf("exa provider = %v", provider)
		}
		if length := len(provider["fingerprint"].(string)); length != 16 {
			t.Fatalf("fingerprint = %v", provider["fingerprint"])
		}
	}
	if !found {
		t.Fatalf("exa provider missing from %v", saved["providers"])
	}
}

func TestAdminReadingTTSSettings(t *testing.T) {
	server, manager, service := adminTestServer(t)
	const (
		path          = "/api/admin/reading-tts"
		envKey        = "tts-fixture-from-env"
		openAIKey     = "tts-fixture-openai"
		elevenLabsKey = "tts-fixture-elevenlabs"
	)
	server.readingSpeech = readingvoice.New(func(name string) string {
		if name == "VIDORA_OPENAI_TTS_API_KEY" {
			return envKey
		}
		return ""
	}, service)
	cookie := signedIn(t, manager, adminTestStaff)
	viewer := signedIn(t, manager, adminTestViewer)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		for _, auth := range []struct {
			cookie *http.Cookie
			status int
		}{{nil, http.StatusUnauthorized}, {viewer, http.StatusForbidden}} {
			resp := adminRequest(t, server, method, path, auth.cookie, "application/json", nil)
			if resp.Code != auth.status {
				t.Fatalf("%s status = %d, want %d", method, resp.Code, auth.status)
			}
		}
	}

	field := func(method string, body map[string]any, want int) map[string]map[string]any {
		t.Helper()
		resp := adminRequest(t, server, method, path, cookie, "application/json", body)
		if resp.Code != want || resp.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s status = %d, cache-control = %q, want %d with no-store", method, resp.Code,
				resp.Header().Get("Cache-Control"), want)
		}
		for _, secret := range []string{envKey, openAIKey, elevenLabsKey} {
			if strings.Contains(resp.Body.String(), secret) {
				t.Fatal("TTS settings exposed a key")
			}
		}
		if want != http.StatusOK {
			return nil
		}
		data := decodeJSON(t, resp)
		if data["encryption_ready"] != true {
			t.Fatal("test server did not advertise key encryption")
		}
		settings := map[string]map[string]any{}
		for _, entry := range mapsOf(data["providers"].([]any)) {
			settings[textOf(entry["id"])] = entry
		}
		return settings
	}

	settings := field(http.MethodGet, nil, http.StatusOK)
	if settings["openai"]["source"] != "environment" || settings["elevenlabs"]["configured"] != false {
		t.Fatalf("initial settings = %v", settings)
	}
	settings = field(http.MethodPut, map[string]any{"openai_key": openAIKey, "elevenlabs_key": elevenLabsKey}, http.StatusOK)
	ctx := context.Background()
	for provider, wantKey := range map[string]string{"openai": openAIKey, "elevenlabs": elevenLabsKey} {
		if status := settings[provider]; status["source"] != "database" || status["configured"] != true ||
			status["stored"] != true || len(textOf(status["fingerprint"])) != 16 {
			t.Fatalf("saved provider = %v", status)
		}
		var ciphertext string
		err := service.Store.DB().QueryRowContext(ctx,
			"SELECT ciphertext FROM reading_tts_keys WHERE provider = ?", provider).Scan(&ciphertext)
		if err != nil || ciphertext == "" || strings.Contains(ciphertext, wantKey) {
			t.Fatalf("unexpected stored key for %s, error = %v", provider, err)
		}
		key, err := service.DecryptSecret(ciphertext, "reading-tts:"+provider, "key")
		if err != nil || key != wantKey {
			t.Fatalf("could not decrypt saved %s key: %v", provider, err)
		}
	}
	if got := strings.Join(server.readingSpeech.Providers(ctx), ","); got != "openai,elevenlabs" {
		t.Fatalf("available services after saving = %s", got)
	}

	field(http.MethodPut, map[string]any{"clear_openai": true, "elevenlabs_key": 5}, http.StatusBadRequest)
	settings = field(http.MethodPut, map[string]any{"openai_key": "   "}, http.StatusOK)
	if settings["openai"]["source"] != "database" {
		t.Fatal("invalid or blank settings changed the stored OpenAI key")
	}
	settings = field(http.MethodPut, map[string]any{"clear_openai": true, "clear_elevenlabs": true}, http.StatusOK)
	if settings["openai"]["source"] != "environment" || settings["openai"]["stored"] != false ||
		settings["elevenlabs"]["configured"] != false {
		t.Fatalf("settings after clearing = %v", settings)
	}
	if got := strings.Join(server.readingSpeech.Providers(ctx), ","); got != "openai" {
		t.Fatalf("available services after clearing = %s", got)
	}
	var audit int
	if err := service.Store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_audit
		WHERE action = 'reading_tts.key_update' AND actor = ? AND detail IN ('replaced', 'cleared')`, adminTestStaff).
		Scan(&audit); err != nil || audit != 4 {
		t.Fatalf("TTS key updates in audit = %d, error = %v", audit, err)
	}
}

func TestAdminActivityRoutes(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/activity", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	records := decodeError(t, recorder)
	if records["retention_days"] != float64(90) {
		t.Fatalf("retention_days = %v", records["retention_days"])
	}
	if items, _ := records["items"].([]any); len(items) != 0 {
		t.Fatalf("items = %v", records["items"])
	}

	recorder = adminRequest(t, server, http.MethodGet,
		"/api/admin/activity/watch/missing/events", cookie, "", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "找不到有效的觀看紀錄。" {
		t.Fatalf("error = %v", got)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := server.db.ExecContext(context.Background(),
		"INSERT INTO video_watch_activity (id, session_key, scope_key, session_id, owner, video_id,"+
			" video_title, created_at, updated_at, event, status, position, duration)"+
			" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		"activity-1", "session-1", "scope-1", "visitor-1", adminTestStaff, "video-1",
		"測試影片", now, now, "start", "playing", 0, 30); err != nil {
		t.Fatalf("seed activity: %v", err)
	}

	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/activity", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	seeded := decodeError(t, recorder)
	if items, _ := seeded["items"].([]any); len(items) != 1 || seeded["total"] != float64(1) {
		t.Fatalf("items = %v, total = %v", seeded["items"], seeded["total"])
	}

	recorder = adminRequest(t, server, http.MethodGet,
		"/api/admin/activity/watch/activity-1/events", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	watch := decodeError(t, recorder)
	if items, _ := watch["items"].([]any); len(items) != 0 {
		t.Fatalf("items = %v", watch["items"])
	}
	if watch["retention_days"] != float64(90) || watch["history_complete"] != false {
		t.Fatalf("watch events = %v", watch)
	}

	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/export/activity", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	headers := recorder.Header()
	if got := headers.Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
	if got := headers.Get("Content-Disposition"); got != `attachment; filename="vidora-activity.csv"` {
		t.Fatalf("content-disposition = %q", got)
	}
	if headers.Get("X-Export-Limit") != "10000" || headers.Get("X-Total-Count") != "1" {
		t.Fatalf("export headers = %v", headers)
	}
	if got := headers.Get("Content-Length"); got != strconv.Itoa(recorder.Body.Len()) {
		t.Fatalf("content-length = %q, body = %d", got, recorder.Body.Len())
	}
	if !strings.HasPrefix(recorder.Body.String(), "\ufeff") {
		t.Fatalf("csv body = %q", recorder.Body.String())
	}

	viewer := signedIn(t, manager, adminTestViewer)
	for _, target := range []string{"/api/admin/activity", "/api/admin/export/activity",
		"/api/admin/activity/watch/activity-1/events"} {
		recorder := adminRequest(t, server, http.MethodGet, target, viewer, "", nil)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d, body = %s", target, recorder.Code, recorder.Body)
		}
		if got := decodeError(t, recorder)["error"]; got != adminActivityMessage {
			t.Fatalf("%s error = %v", target, got)
		}
	}
}

func TestAdminUserSharesRoutes(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodGet,
		"/api/admin/users/"+adminTestStaff+"/shares", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	shares, present := decodeError(t, recorder)["shares"]
	if !present {
		t.Fatalf("missing shares: %s", recorder.Body)
	}
	if entries, _ := shares.([]any); len(entries) != 0 {
		t.Fatalf("shares = %v", shares)
	}

	recorder = adminRequest(t, server, http.MethodPost,
		"/api/admin/users/"+adminTestStaff+"/shares/missing/revoke", cookie,
		"application/json", map[string]any{})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "找不到這個分享連結。" {
		t.Fatalf("error = %v", got)
	}

	viewer := signedIn(t, manager, adminTestViewer)
	recorder = adminRequest(t, server, http.MethodGet,
		"/api/admin/users/"+adminTestStaff+"/shares", viewer, "", nil)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("viewer status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestAdminJobActions(t *testing.T) {
	server, manager, service := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	ctx := context.Background()

	owner := adminTestStaff
	videoID := createAdminTestVideo(t, service.Store, owner)
	job, err := service.Store.CreateJob(ctx, store.JobOptions{VideoID: videoID, Owner: &owner})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	jobID, _ := job["id"].(string)

	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/jobs/"+jobID+"/cancel",
		cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	cancelled := decodeError(t, recorder)["job"].(map[string]any)
	if cancelled["status"] != "cancelled" || cancelled["id"] != jobID {
		t.Fatalf("job = %v", cancelled)
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/jobs/"+jobID+"/cancel",
		cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("second cancel status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "只有等待或執行中的工作可取消。" {
		t.Fatalf("error = %v", got)
	}

	failedVideo := createAdminTestVideo(t, service.Store, owner)
	failed, err := service.Store.CreateJob(ctx, store.JobOptions{VideoID: failedVideo, Owner: &owner})
	if err != nil {
		t.Fatalf("create failed job: %v", err)
	}
	failedID, _ := failed["id"].(string)
	if _, err := service.Store.UpdateJob(ctx, failedID, map[string]any{"status": "failed"}); err != nil {
		t.Fatalf("fail job: %v", err)
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/jobs/"+failedID+"/retry",
		cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	retried := decodeError(t, recorder)["job"].(map[string]any)
	if retried["status"] != "queued" {
		t.Fatalf("retried = %v", retried)
	}
	if retried["owner"] != owner {
		t.Fatalf("owner = %v", retried["owner"])
	}
	for key := range retried {
		switch key {
		case "id", "owner", "video_id", "kind", "status", "step", "progress", "attempt":
		default:
			t.Fatalf("unexpected key %q in %v", key, retried)
		}
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/jobs/missing/retry",
		cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "找不到工作。" {
		t.Fatalf("error = %v", got)
	}
}

func createAdminTestVideo(t *testing.T, handle *store.Store, owner string) string {
	t.Helper()
	video, err := handle.CreateVideo(context.Background(), "測試影片", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	id, _ := video["id"].(string)
	if id == "" {
		t.Fatalf("video = %v", video)
	}
	return id
}

func TestAdminBackupsWithoutService(t *testing.T) {
	t.Setenv("VIDORA_TEST_POSTGRES_URL", "") // .vdb and Drive backup workflows are SQLite-only.
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	for _, test := range []struct {
		method string
		target string
	}{
		{http.MethodGet, "/api/admin/backups/settings"},
		{http.MethodGet, "/api/admin/backups"},
		{http.MethodPost, "/api/admin/backups"},
		{http.MethodDelete, "/api/admin/backups/abc"},
	} {
		recorder := adminRequest(t, server, test.method, test.target, cookie, "application/json", nil)
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s status = %d, body = %s", test.method, test.target,
				recorder.Code, recorder.Body)
		}
		if got := decodeError(t, recorder)["error"]; got != adminNotReadyMessage {
			t.Fatalf("%s %s error = %v", test.method, test.target, got)
		}
	}
}

func TestAdminBackupRoutes(t *testing.T) {
	t.Setenv("VIDORA_TEST_POSTGRES_URL", "") // .vdb and Drive backup workflows are SQLite-only.
	key, err := hex.DecodeString(strings.Repeat("5a", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		backups, err := archive.Connect(context.Background(),
			config.Config{DataDir: t.TempDir()}, key)
		if err != nil {
			t.Fatalf("archive connect: %v", err)
		}
		t.Cleanup(func() { _ = backups.Close() })
		options.Backups = backups
	})
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/backups/settings", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	settings := decodeError(t, recorder)
	if settings["enabled"] != false || settings["storage_mode"] != "local" {
		t.Fatalf("settings = %v", settings)
	}

	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/backups", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if items, _ := decodeError(t, recorder)["items"].([]any); len(items) != 0 {
		t.Fatalf("items = %v", items)
	}

	// The admin UI always paginates, and query values reach the service as strings.
	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/backups?limit=25&offset=0", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("paginated status = %d, body = %s", recorder.Code, recorder.Body)
	}
	listing := decodeError(t, recorder)
	if items, _ := listing["items"].([]any); len(items) != 0 {
		t.Fatalf("items = %v", items)
	}
	if listing["limit"] != float64(25) || listing["offset"] != float64(0) || listing["page"] != float64(1) {
		t.Fatalf("listing = %v", listing)
	}

	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/backups?limit=x", cookie, "", nil)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "Invalid pagination" {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/backups/upload", cookie,
		"application/json", map[string]any{})
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != adminUploadMessage {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequestWithHeaders(t, server, http.MethodPost, "/api/admin/backups/upload",
		cookie, map[string]string{"Content-Type": "application/octet-stream"}, nil, 0)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "上傳備份檔案不可為空。" {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequest(t, server, http.MethodDelete,
		"/api/admin/backups/00000000-0000-4000-8000-000000000000", cookie, "application/json", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}

	recorder = adminRequest(t, server, http.MethodGet,
		"/api/admin/backups/00000000-0000-4000-8000-000000000000/download", cookie, "", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("download status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestAdminSecretsManifestRoutes(t *testing.T) {
	t.Setenv("VIDORA_TEST_POSTGRES_URL", "") // .vdb and Drive backup workflows are SQLite-only.
	server, manager, service := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	keKValue := service.Environment["VIDORA_KEY_ENCRYPTION_KEY"]

	// The typed EXPORT confirmation gates the download; anything else 400s.
	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/backups/secrets-manifest",
		cookie, "application/json", map[string]any{"confirm": "export"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != adminSecretsConfirmMessage {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/backups/secrets-manifest",
		cookie, "application/json", map[string]any{"confirm": "EXPORT"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if disposition := recorder.Header().Get("Content-Disposition"); !strings.Contains(disposition, "vidora-secrets.json") {
		t.Fatalf("content disposition = %q", disposition)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache control = %q", recorder.Header().Get("Cache-Control"))
	}
	body := recorder.Body.String()
	var manifest map[string]any
	if err := json.Unmarshal([]byte(body), &manifest); err != nil {
		t.Fatalf("manifest must be JSON: %v", err)
	}
	if manifest["format"] != "vidora-secrets" || manifest["format_version"] != float64(1) {
		t.Fatalf("manifest = %v", manifest)
	}
	if manifest["kek_check"] == "" || manifest["kek_check"] == nil {
		t.Fatalf("kek_check missing: %v", manifest["kek_check"])
	}
	env, _ := manifest["env"].(map[string]any)
	if env["VIDORA_KEY_ENCRYPTION_KEY"] != keKValue {
		t.Fatalf("manifest env must carry the deployment secrets")
	}

	// The audit records that an export happened, never its contents.
	var audits int
	if err := service.Store.DB().QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM admin_audit WHERE action = 'backup.secrets-export'").Scan(&audits); err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if audits != 1 {
		t.Fatalf("audit rows = %d", audits)
	}

	// The check round-trips the exported manifest: statuses only, no values.
	filesBefore := dataDirFiles(t, server.dataDir)
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/backups/secrets-manifest/check",
		cookie, "application/json", manifest)
	if recorder.Code != http.StatusOK {
		t.Fatalf("check status = %d, body = %s", recorder.Code, recorder.Body)
	}
	check := decodeError(t, recorder)
	if check["ok"] != true || check["kek_check"] != "match" {
		t.Fatalf("check = %v", check)
	}
	if strings.Contains(recorder.Body.String(), keKValue) {
		t.Fatalf("check response leaks the key-encryption key: %s", recorder.Body)
	}

	// Presence is all the check reports: a key this deployment lacks is flagged
	// "missing" with no value comparison, while a corrupted kek_check token
	// fails the key-equality gate — and neither path echoes the secret.
	const sentinel = "sentinel-value-must-not-persist"
	tampered := map[string]any{}
	for name, value := range manifest {
		tampered[name] = value
	}
	tamperedEnv := map[string]any{}
	for name, value := range env {
		tamperedEnv[name] = value
	}
	tamperedEnv["VIDORA_NOT_ON_THIS_DEPLOYMENT"] = sentinel
	tampered["env"] = tamperedEnv
	tampered["kek_check"] = "corrupted-token"
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/backups/secrets-manifest/check",
		cookie, "application/json", tampered)
	if recorder.Code != http.StatusOK {
		t.Fatalf("tampered status = %d, body = %s", recorder.Code, recorder.Body)
	}
	tamperedCheck := decodeError(t, recorder)
	if tamperedCheck["ok"] != false || tamperedCheck["kek_check"] != "mismatch" {
		t.Fatalf("tampered check = %v", tamperedCheck)
	}
	foundMissing := false
	if entries, _ := tamperedCheck["keys"].([]any); len(entries) > 0 {
		for _, entry := range entries {
			row, _ := entry.(map[string]any)
			if row["name"] == "VIDORA_NOT_ON_THIS_DEPLOYMENT" && row["status"] == "missing" {
				foundMissing = true
			}
		}
	}
	if !foundMissing {
		t.Fatalf("missing key not reported: %v", tamperedCheck["keys"])
	}
	if strings.Contains(recorder.Body.String(), sentinel) {
		t.Fatalf("check response echoes uploaded secret content: %s", recorder.Body)
	}

	// A foreign document is refused outright.
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/backups/secrets-manifest/check",
		cookie, "application/json", map[string]any{"format": "other"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("foreign status = %d, body = %s", recorder.Code, recorder.Body)
	}

	// The manifest is admin-only, like the rest of the backup surface.
	viewer := signedIn(t, manager, adminTestViewer)
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/backups/secrets-manifest",
		viewer, "application/json", map[string]any{"confirm": "EXPORT"})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("viewer status = %d, body = %s", recorder.Code, recorder.Body)
	}

	// Nothing the check received is stored anywhere: the data directory gains
	// no file, audit details stay empty, and the uploaded sentinel reaches no
	// audit row.
	if after := dataDirFiles(t, server.dataDir); len(after) != len(filesBefore) {
		t.Fatalf("data dir gained files: %v -> %v", filesBefore, after)
	}
	var leaked int
	if err := service.Store.DB().QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM admin_audit WHERE detail LIKE ? OR target LIKE ?",
		"%"+sentinel+"%", "%"+sentinel+"%").Scan(&leaked); err != nil {
		t.Fatalf("scan audit: %v", err)
	}
	if leaked != 0 {
		t.Fatal("uploaded manifest content leaked into the audit trail")
	}
	var withDetail int
	if err := service.Store.DB().QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM admin_audit WHERE action = 'backup.secrets-check' AND detail != ''").Scan(&withDetail); err != nil {
		t.Fatalf("scan check audit: %v", err)
	}
	if withDetail != 0 {
		t.Fatal("check audits must keep an empty detail")
	}
}

// dataDirFiles lists every regular file under the server's data directory so a
// test can prove a request left no new artifact behind.
func dataDirFiles(t *testing.T, root string) []string {
	t.Helper()
	names := []string{}
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			names = append(names, path)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk data dir: %v", err)
	}
	sort.Strings(names)
	return names
}

func TestAdminTranscriptionUploadValidation(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	target := "/api/admin/services/svc-1/test-transcription"

	recorder := adminRequest(t, server, http.MethodPost, target, cookie, "application/json",
		map[string]any{})
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != adminAudioMessage {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequestWithHeaders(t, server, http.MethodPost, target, cookie,
		map[string]string{"Content-Type": "application/octet-stream"}, []byte("abc"), 3)
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got !=
		"不支援此音訊格式；請選擇 WAV、MP3、AIFF、AAC、OGG、FLAC、M4A、OPUS 或 WEBM。" {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequestWithHeaders(t, server, http.MethodPost, target, cookie, map[string]string{
		"Content-Type":      "application/octet-stream",
		"X-Audio-Extension": ".WAV",
	}, nil, 0)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "音訊樣本不可為空。" {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequestWithHeaders(t, server, http.MethodPost, target, cookie, map[string]string{
		"Content-Type":      "application/octet-stream",
		"X-Audio-Extension": ".wav",
	}, []byte("abc"), 5)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "音訊上傳資料不完整。" {
		t.Fatalf("error = %v", got)
	}
}

func TestAdminUploadHelpers(t *testing.T) {
	t.Setenv("VIDORA_MAX_UPLOAD_BYTES", "")
	if limit, err := maxUploadBytes(); err != nil || limit != defaultMaxUploadBytes {
		t.Fatalf("default = %d, %v", limit, err)
	}
	t.Setenv("VIDORA_MAX_UPLOAD_BYTES", "1_000")
	if limit, err := maxUploadBytes(); err != nil || limit != 1000 {
		t.Fatalf("underscored = %d, %v", limit, err)
	}
	t.Setenv("VIDORA_MAX_UPLOAD_BYTES", "abc")
	if _, err := maxUploadBytes(); err == nil {
		t.Fatal("expected a parse refusal")
	} else if err.Error() != "VIDORA_MAX_UPLOAD_BYTES 設定無效，必須是整數字元數。" {
		t.Fatalf("error = %v", err)
	}
	t.Setenv("VIDORA_MAX_UPLOAD_BYTES", "0")
	if _, err := maxUploadBytes(); err == nil {
		t.Fatal("expected a range refusal")
	} else if err.Error() != "VIDORA_MAX_UPLOAD_BYTES 設定無效，必須大於 0。" {
		t.Fatalf("error = %v", err)
	}

	for size, want := range map[int64]string{
		2 * 1024 * 1024 * 1024: "2 GiB",
		3 * 1024 * 1024 / 2:    "1.5 MiB",
		512:                    "512 bytes",
	} {
		if got := sizeLabel(size); got != want {
			t.Fatalf("sizeLabel(%d) = %q, want %q", size, got, want)
		}
	}
}

func TestPostgresBackupsAreManagedInCoolify(t *testing.T) {
	if os.Getenv("VIDORA_TEST_POSTGRES_URL") == "" {
		t.Skip("requires the PostgreSQL parity database")
	}
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		backups := archive.New(config.Config{DataDir: t.TempDir()}, nil)
		backups.Handle = options.DB
		options.Backups = backups
	})
	cookie := signedIn(t, manager, adminTestStaff)
	list := adminRequest(t, server, http.MethodGet, "/api/admin/backups", cookie, "", nil)
	if list.Code != http.StatusOK || decodeError(t, list)["managed_by"] != "coolify" {
		t.Fatalf("backup list = %d %s", list.Code, list.Body.String())
	}
	create := adminRequest(t, server, http.MethodPost, "/api/admin/backups", cookie, "application/json", []byte("{}"))
	if create.Code != http.StatusConflict {
		t.Fatalf("SQLite archive creation = %d %s", create.Code, create.Body.String())
	}
}
