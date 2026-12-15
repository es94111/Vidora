package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func countActivity(t *testing.T, server *Server, where string, args ...any) int {
	t.Helper()
	var count int
	if err := server.store.DB().QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM user_activity_log WHERE "+where, args...).Scan(&count); err != nil {
		t.Fatalf("count activity: %v", err)
	}
	return count
}

func TestActivityRouteHelpers(t *testing.T) {
	if got := activityPath("/api/admin/users/a%40b.com/123/a@b.com", false); got != "/api/admin/users/{id}/123/{id}" {
		t.Fatal(got)
	}
	for path, want := range map[string]string{
		"/api/videos/9f1c2d3e4b5a/notes/12": "/api/videos/{id}/notes/{id}",
		"/api/folders/abc12345def":          "/api/folders/{id}",
		"/api/videos/import-url/confirm":    "/api/videos/import-url/confirm",
		"/api/user/reading-voice-presets":   "/api/user/reading-voice-presets",
		"/api/shares/a@b.co/members":        "/api/shares/{id}/members",
		"/api/shares/a%40b.co/members":      "/api/shares/{id}/members",
	} {
		if got := activityRoute(path); got != want {
			t.Errorf("activityRoute(%q) = %q, want %q", path, got, want)
		}
	}
	if got := activityVideoID("/api/videos/9f1c2d3e4b5a/notes/12"); got != "9f1c2d3e4b5a" {
		t.Errorf("video id = %q", got)
	}
	if got := activityVideoID("/api/videos/move"); got != "" {
		t.Errorf("video id for a collection route = %q", got)
	}
	for _, line := range [][2]string{
		{http.MethodGet, "/api/videos"},
		{http.MethodPost, "/api/videos/abc12345/watch"},
		{http.MethodPost, "/api/videos/abc12345/ask"},
		{http.MethodPut, "/api/videos/abc12345/uploads/up12345678"},
		{http.MethodPost, "/api/v1/videos"},
		{http.MethodPost, "/auth/logout"},
	} {
		if webActivityRecorded(line[0], line[1]) {
			t.Errorf("%s %s must not be recorded", line[0], line[1])
		}
	}
	for _, line := range [][2]string{
		{http.MethodPost, "/api/admin/users"},
		{http.MethodPost, "/api/folders"},
		{http.MethodDelete, "/api/videos/abc12345"},
		{http.MethodPut, "/api/videos/abc12345/notes/3"},
		{http.MethodPost, "/api/videos/abc12345/uploads/up12345678/complete"},
		{http.MethodPost, "/api/user/api-tokens"},
	} {
		if !webActivityRecorded(line[0], line[1]) {
			t.Errorf("%s %s must be recorded", line[0], line[1])
		}
	}
}

func TestUserActivityRecordsWritesNotBrowsing(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)

	if got := apiCall(t, server, http.MethodGet, "/api/folders", nil, cookie, ""); got.Code != http.StatusOK {
		t.Fatalf("list folders = %d %s", got.Code, got.Body)
	}
	if n := countActivity(t, server, "owner = ?", apiTestUser); n != 0 {
		t.Fatalf("browsing must not be recorded, rows = %d", n)
	}

	secretName := "私人資料夾名稱-不應寫入紀錄"
	created := apiCall(t, server, http.MethodPost, "/api/folders",
		map[string]string{"Content-Type": "application/json"}, cookie, `{"name":"`+secretName+`"}`)
	if created.Code >= 400 {
		t.Fatalf("create folder = %d %s", created.Code, created.Body)
	}
	if n := countActivity(t, server,
		"owner = ? AND source = 'web' AND action = 'POST /api/folders' AND method = 'POST' "+
			"AND target = '/api/folders' AND status_code = ? AND ip_address <> ''",
		apiTestUser, created.Code); n != 1 {
		t.Fatalf("folder creation rows = %d", n)
	}
	if n := countActivity(t, server, "action LIKE ? OR target LIKE ?", "%"+secretName+"%", "%"+secretName+"%"); n != 0 {
		t.Fatal("request bodies must never be stored")
	}

	// Anonymous writes have no owner and are not recorded.
	apiCall(t, server, http.MethodPost, "/api/folders", map[string]string{"Content-Type": "application/json"}, nil, `{"name":"x"}`)
	if n := countActivity(t, server, "owner = ''"); n != 0 {
		t.Fatalf("anonymous rows = %d", n)
	}
}

func TestUserActivityRecordsAIToolCalls(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	secret, tokenID := createPAT(t, server, cookie, `{"name":"activity"}`)
	video, err := server.store.CreateVideo(ctx, "工具讀取的影片", nil, nil, apiTestUser, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID := video["id"].(string)

	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos/"+videoID, bearer(secret), nil, ""); got.Code != http.StatusOK {
		t.Fatalf("v1 read = %d %s", got.Code, got.Body)
	}
	if n := countActivity(t, server,
		"owner = ? AND source = 'api' AND action = 'GET /api/v1/videos/{videoId}' AND target = ? "+
			"AND video_id = ? AND token_id = ? AND status_code = 200",
		apiTestUser, "/api/v1/videos/"+videoID, videoID, tokenID); n != 1 {
		t.Fatalf("v1 read rows = %d", n)
	}

	mcpCall(t, server, secret, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_video","arguments":{"video_id":"`+videoID+`"}}}`)
	if n := countActivity(t, server,
		"owner = ? AND source = 'mcp' AND action = 'tool get_video' AND target = ? AND token_id = ?",
		apiTestUser, "/api/videos/"+videoID, tokenID); n != 1 {
		t.Fatalf("mcp rows = %d", n)
	}
	apiCall(t, server, http.MethodGet, "/api/v1/admin/overview", bearer(secret), nil, "")
	if n := countActivity(t, server, "token_id = ? AND source = 'api' AND status_code = 403", tokenID); n != 1 {
		t.Fatalf("denied rows = %d", n)
	}
	mcpCall(t, server, secret, `{"jsonrpc":"2.0","id":4,"method":"ping"}`)
	if n := countActivity(t, server, "token_id = ? AND source = 'mcp' AND action = 'ping'", tokenID); n != 1 {
		t.Fatalf("ping rows = %d", n)
	}
	mcpCall(t, server, secret, `{"jsonrpc":`)
	if n := countActivity(t, server, "token_id = ? AND source = 'mcp' AND action = 'invalid request' AND status_code = 400", tokenID); n != 1 {
		t.Fatalf("malformed rows = %d", n)
	}
	// A read-only key asking for the admin tool is refused and still recorded.
	mcpCall(t, server, secret, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"admin_api_request","arguments":{"method":"GET","path":"/api/admin/users"}}}`)
	if n := countActivity(t, server,
		"owner = ? AND source = 'mcp' AND action = 'tool admin_api_request' AND method = 'POST' AND target = '/mcp' AND status_code = 403", apiTestUser); n != 1 {
		t.Fatalf("refused mcp rows = %d", n)
	}
}

func TestUserActivitySelfViewAndAdminView(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	member := signedIn(t, manager, apiTestUser)
	staff := signedIn(t, manager, adminTestStaff)

	apiCall(t, server, http.MethodPost, "/api/folders", map[string]string{"Content-Type": "application/json"}, member, `{"name":"mine"}`)
	apiCall(t, server, http.MethodPost, "/api/folders", map[string]string{"Content-Type": "application/json"}, staff, `{"name":"staff"}`)
	video, err := server.store.CreateVideo(ctx, "提問影片", nil, nil, apiTestUser, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	ask := server.store.BeginAskActivity(ctx, apiTestUser, video["id"].(string), "這部影片在講什麼？", 0, "req-1", "")
	ask.Answer = "它在介紹操作日誌。"
	ask.Finish(ctx, "success")

	own := apiCall(t, server, http.MethodGet, "/api/user/activity", nil, member, "")
	if own.Code != http.StatusOK || own.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("own activity = %d %q %s", own.Code, own.Header().Get("Cache-Control"), own.Body)
	}
	body := own.Body.String()
	if !strings.Contains(body, "POST /api/folders") || !strings.Contains(body, "它在介紹操作日誌。") ||
		!strings.Contains(body, "這部影片在講什麼？") {
		t.Fatalf("own activity misses records: %s", body)
	}
	payload := decodeObject(t, own)
	if payload["total"] != float64(2) {
		t.Fatalf("own total = %v (another account's rows must not show)", payload["total"])
	}
	if typed := apiCall(t, server, http.MethodGet, "/api/user/activity?type=ai", nil, member, ""); decodeObject(t, typed)["total"] != float64(1) {
		t.Fatalf("type filter = %s", typed.Body)
	}
	if bad := apiCall(t, server, http.MethodGet, "/api/user/activity?type=login", nil, member, ""); bad.Code != http.StatusBadRequest {
		t.Fatalf("unknown type = %d", bad.Code)
	}
	if anon := apiCall(t, server, http.MethodGet, "/api/user/activity", nil, nil, ""); anon.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous self view = %d", anon.Code)
	}
	secret, _ := createPAT(t, server, member, `{"name":"no self view"}`)
	if viaKey := apiCall(t, server, http.MethodGet, "/api/user/activity", bearer(secret), nil, ""); viaKey.Code != http.StatusForbidden {
		t.Fatalf("bearer self view = %d", viaKey.Code)
	}

	listed := adminRequest(t, server, http.MethodGet, "/api/admin/activity?type=web&owner="+apiTestUser, staff, "", nil)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), "POST /api/folders") {
		t.Fatalf("admin web activity = %d %s", listed.Code, listed.Body)
	}
	answers := adminRequest(t, server, http.MethodGet, "/api/admin/activity?type=ai", staff, "", nil)
	if !strings.Contains(answers.Body.String(), "它在介紹操作日誌。") {
		t.Fatalf("admin view misses the stored answer: %s", answers.Body)
	}
	exported := adminRequest(t, server, http.MethodGet, "/api/admin/export/activity", staff, "", nil)
	if exported.Code != http.StatusOK || !strings.Contains(exported.Body.String(), "answer") {
		t.Fatalf("export = %d", exported.Code)
	}
	var audits int
	if err := server.store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM admin_audit WHERE action = 'logs.export'").Scan(&audits); err != nil || audits != 0 {
		t.Fatalf("exports must not be audited: rows = %d, %v", audits, err)
	}
	viewer := signedIn(t, manager, adminTestViewer)
	if denied := adminRequest(t, server, http.MethodGet, "/api/admin/activity", viewer, "", nil); denied.Code != http.StatusForbidden {
		t.Fatalf("non-full admin = %d", denied.Code)
	}
}
