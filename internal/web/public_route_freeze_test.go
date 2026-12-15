package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/transport"
)

// frozenPublicRoutes is the PR-00 contract: routes that answer without a
// session. The JSON fixture stays authoritative for the migration documents and
// for this test, so a route can only change visibility together with an
// explicit expectation below.
const frozenPublicRoutes = "../../tests/fixtures/public_routes.json"

type routeExpectation struct {
	status int
	// body is optional; when set the response must contain it.
	body string
}

func publicRouteExpectations() map[string]routeExpectation {
	page := routeExpectation{status: http.StatusOK, body: "<!doctype html"}
	return map[string]routeExpectation{
		"GET /":                  page,
		"GET /admin":             page,
		"GET /admin/":            page,
		"GET /history":           page,
		"GET /history/":          page,
		"GET /workspace":         page,
		"GET /workspace/":        page,
		"GET /static/index.html": page,
		// The login shell redirects to the challenge page once Google is configured.
		"GET /login":                     {status: http.StatusFound},
		"GET /login/":                    {status: http.StatusFound},
		"GET /openapi.yaml":              {status: http.StatusOK, body: `openapi: "3.2.1"`},
		"GET /healthz":                   {status: http.StatusOK, body: `"status":"ok"`},
		"GET /api/user/history":          {status: http.StatusUnauthorized},
		"POST /auth/logout":              {status: http.StatusOK},
		"GET /static/login.html":         {status: http.StatusFound},
		"GET /readyz":                    {status: http.StatusOK, body: `"status":"ok"`},
		"GET /static/":                   {status: http.StatusNotFound},
		"GET /api/app-version":           {status: http.StatusOK, body: `"version":`},
		"GET /api/auth/config":           {status: http.StatusOK, body: `"action":"login"`},
		"GET /api/session":               {status: http.StatusOK, body: `"auth_enabled":false`},
		"GET /api/admin/restic":          {status: http.StatusUnauthorized},
		"PUT /api/admin/restic/schedule": {status: http.StatusUnauthorized},
		"POST /api/admin/restic/run":     {status: http.StatusUnauthorized},
		// These handlers read the caller's own session, so 401 means "no session
		// yet", not "hidden behind the access gate".
		"GET /api/user/login-activity": {status: http.StatusUnauthorized},
		"GET /api/user/sessions":       {status: http.StatusUnauthorized},
		// Auth routes stay reachable without a session even when unconfigured.
		"GET /auth/callback": {status: http.StatusNotFound, body: "登入未設定"},
		"GET /auth/google":   {status: http.StatusNotFound, body: "登入尚未設定"},
		"POST /auth/google":  {status: http.StatusNotFound, body: "登入尚未設定"},
		// iPhone app sign-in (v1.87.0): same "not configured" answer.
		"GET /auth/mobile/start":  {status: http.StatusNotFound, body: "登入尚未設定"},
		"POST /auth/mobile/token": {status: http.StatusNotFound, body: "登入尚未設定"},
		// OAuth 2.1 for AI tools: public by protocol, but only offered once
		// Google sign-in is on (single-user mode has no accounts to grant).
		"GET /.well-known/oauth-authorization-server":   {status: http.StatusNotFound, body: messageAPIDisabled},
		"GET /.well-known/oauth-protected-resource":     {status: http.StatusNotFound, body: messageAPIDisabled},
		"GET /.well-known/oauth-protected-resource/mcp": {status: http.StatusNotFound, body: messageAPIDisabled},
		"POST /oauth/register":                          {status: http.StatusNotFound, body: messageAPIDisabled},
		"GET /oauth/authorize":                          {status: http.StatusNotFound, body: messageAPIDisabled},
		"POST /oauth/authorize":                         {status: http.StatusNotFound, body: messageAPIDisabled},
		"POST /oauth/token":                             {status: http.StatusNotFound, body: messageAPIDisabled},
		"POST /oauth/revoke":                            {status: http.StatusNotFound, body: messageAPIDisabled},
	}
}

func newStaticServer(t *testing.T) *Server {
	t.Helper()
	server, err := New(Options{StaticDir: "../../static", Version: "9.9.9", Policy: &transport.Policy{}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

func TestPublicRoutesStayPublic(t *testing.T) {
	raw, err := os.ReadFile(filepath.Clean(frozenPublicRoutes))
	if err != nil {
		t.Fatalf("read frozen public routes: %v", err)
	}
	var routes [][2]string
	if err := json.Unmarshal(raw, &routes); err != nil {
		t.Fatalf("decode frozen public routes: %v", err)
	}
	if len(routes) == 0 {
		t.Fatal("the frozen public route list is empty")
	}
	expectations := publicRouteExpectations()
	server := newStaticServer(t)
	seen := make(map[string]bool, len(routes))
	for _, route := range routes {
		key := route[0] + " " + route[1]
		seen[key] = true
		want, ok := expectations[key]
		if !ok {
			t.Errorf("%s is frozen as public but has no expectation; add one before shipping", key)
			continue
		}
		recorder := request(t, server, route[0], route[1])
		if recorder.Code != want.status {
			t.Errorf("%s status = %d, want %d", key, recorder.Code, want.status)
		}
		if want.body != "" && !strings.Contains(recorder.Body.String(), want.body) {
			t.Errorf("%s body = %q, want it to contain %q", key, recorder.Body.String(), want.body)
		}
	}
	for key := range expectations {
		if !seen[key] {
			t.Errorf("%s has an expectation but is no longer in %s", key, frozenPublicRoutes)
		}
	}
}

func TestUnknownAPIPathsAreNotFound(t *testing.T) {
	server := newStaticServer(t)
	for _, target := range []string{"/api/does-not-exist", "/api/videos/1/unknown-action"} {
		recorder := request(t, server, http.MethodGet, target)
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s must be 404, got %d", target, recorder.Code)
		}
	}
}

func TestAudioBackgroundRouteAuthorization(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	video, err := fixture.store.GetVideo(t.Context(), videoID, nil)
	if err != nil || video == nil {
		t.Fatalf("read seeded media: %v", err)
	}
	solo := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	folder := fixture.shareLink(share.FolderScope(textOf(video["folder_id"])), map[string]any{"video_ids": []any{videoID}})
	for _, target := range []string{
		"/api/audio-backgrounds", "/api/audio-backgrounds/private/image",
		"/s/" + solo + "/background", "/s/" + folder + "/videos/" + videoID + "/background",
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if response := fixture.do(method, target, "", nil); response.Code != http.StatusUnauthorized {
				t.Errorf("%s %s without authorization = %d, want 401", method, target, response.Code)
			}
		}
	}
}

func TestPrivateSavedReadingRoutesRequireSession(t *testing.T) {
	server, manager := videoTestServer(t)
	base := "/api/videos/00000000-0000-0000-0000-000000000001/reading/speech/generations"
	for _, route := range []struct{ method, path string }{
		{"GET", base}, {"HEAD", base}, {"POST", base}, {"DELETE", base},
		{"GET", base + "/version-01"}, {"HEAD", base + "/version-01"},
		{"GET", base + "/version-01/parts/0"}, {"HEAD", base + "/version-01/parts/0"}, {"POST", base + "/version-01/retry"},
	} {
		resp := adminRequest(t, server, route.method, route.path, nil, "application/json", nil)
		if resp.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s = %d, want 401", route.method, route.path, resp.Code)
		}
	}
	adminPath := "/api/admin/users/owner@example.com/reading-speech"
	if resp := adminRequest(t, server, http.MethodDelete, adminPath, nil, "application/json", nil); resp.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous admin clear = %d, want 401", resp.Code)
	}
	viewer := signedIn(t, manager, adminTestViewer)
	if resp := adminRequest(t, server, http.MethodDelete, adminPath, viewer, "application/json", nil); resp.Code != http.StatusForbidden {
		t.Fatalf("non-manager admin clear = %d, want 403", resp.Code)
	}

	cookie := signedIn(t, manager, adminTestStaff)
	if resp := adminRequest(t, server, http.MethodPut, base, cookie, "application/json", nil); resp.Code != http.StatusNotFound {
		t.Fatalf("unsupported PUT = %d, want 404", resp.Code)
	}
}
