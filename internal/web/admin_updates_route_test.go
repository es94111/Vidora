package web

import (
	"net/http"
	"strings"
	"testing"
)

// TestUpdatesAutoRouteIsWired pins review issue 3: the schedule toggle posts
// to /api/admin/updates/auto and must reach the update service — the harness
// mocked this path, which masked a 404 in the real dispatch.
func TestUpdatesAutoRouteIsWired(t *testing.T) {
	server, manager, _ := adminTestServerWith(t, nil)
	cookie := signedIn(t, manager, adminTestStaff)
	body := []byte(`{"confirm":"AUTO","enabled":true}`)
	recorder := adminRequestWithHeaders(t, server, http.MethodPost, "/api/admin/updates/auto", cookie,
		map[string]string{"Content-Type": "application/json"}, body, int64(len(body)))
	// Routing proof: the dispatch fall-through answers 找不到管理介面路徑,
	// while the reached update service answers its own operation error in
	// single mode (the schedule switch is bluegreen-only).
	if strings.Contains(recorder.Body.String(), "找不到管理介面路徑") {
		t.Fatalf("updates/auto is not routed: %s", recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "找不到更新操作") {
		t.Fatalf("updates/auto did not reach the update service: %d %s",
			recorder.Code, recorder.Body.String())
	}
}
