package web

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/transport"
)

// The deployment policy terminates TLS at a proxy the operator named, so these
// tests exercise both halves: the trusted path is accepted and the same request
// from anywhere else is refused before a handler runs.

func proxyPolicy(t *testing.T) transport.Policy {
	t.Helper()
	_, network, err := net.ParseCIDR("192.0.2.0/24")
	if err != nil {
		t.Fatalf("parse cidr: %v", err)
	}
	return transport.Policy{
		Origin:        "https://app.example.com",
		Proxies:       []net.IPNet{*network},
		TrustClientIP: true,
	}
}

func policyServer(t *testing.T, policy transport.Policy) *Server {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{
		"home.html":  "<!doctype html><title>home</title>",
		"login.html": "<!doctype html><title>login</title>",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	server, err := New(Options{StaticDir: root, Policy: &policy})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

func proxyRequest(t *testing.T, server *Server, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, nil)
	request.Host = "app.example.com"
	request.RemoteAddr = "192.0.2.10:5555"
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestTrustedProxyRequestIsAccepted(t *testing.T) {
	server := policyServer(t, proxyPolicy(t))
	server.mux.HandleFunc("GET /test-info", func(w http.ResponseWriter, r *http.Request) {
		origin, loginIP, activityIP, secure := RequestInfo(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"origin": origin, "login_ip": loginIP, "activity_ip": activityIP, "secure": secure,
		})
	})
	recorder := proxyRequest(t, server, http.MethodGet, "/test-info")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Fatalf("hsts = %q", got)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["origin"] != "https://app.example.com" {
		t.Errorf("origin = %v", payload["origin"])
	}
	if payload["login_ip"] != "203.0.113.9" || payload["activity_ip"] != "203.0.113.9" {
		t.Errorf("ips = %v / %v", payload["login_ip"], payload["activity_ip"])
	}
	if payload["secure"] != true {
		t.Errorf("secure = %v", payload["secure"])
	}
}

// TestActivityIPIgnoresUnusableForwarding mirrors Python: metadata falls back to
// the peer address, while strict rate-limit keying still resolves it.
func TestActivityIPIgnoresUnusableForwarding(t *testing.T) {
	policy := proxyPolicy(t)
	policy.TrustClientIP = false
	server := policyServer(t, policy)
	server.mux.HandleFunc("GET /test-info", func(w http.ResponseWriter, r *http.Request) {
		origin, loginIP, activityIP, _ := RequestInfo(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"origin": origin, "login_ip": loginIP, "activity_ip": activityIP,
		})
	})
	recorder := proxyRequest(t, server, http.MethodGet, "/test-info")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["login_ip"] != "192.0.2.10" {
		t.Errorf("login_ip = %v, want the peer address", payload["login_ip"])
	}
	if payload["activity_ip"] != "203.0.113.9" {
		t.Errorf("activity_ip = %v, want the forwarded address", payload["activity_ip"])
	}
}

func TestUntrustedPeerIsRefused(t *testing.T) {
	server := policyServer(t, proxyPolicy(t))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Host = "app.example.com"
	request.RemoteAddr = "198.51.100.5:5555"
	request.Header.Set("X-Forwarded-Proto", "https")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["error"] != MessageInvalidTransport {
		t.Fatalf("error = %v", payload["error"])
	}
}

func TestForwardedHeadersFromUntrustedPeerAreForbidden(t *testing.T) {
	server := newTestServer(t)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:5555"
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
}

func TestCrossOriginMutationIsRefused(t *testing.T) {
	server := newTestServer(t)
	cases := []struct {
		name    string
		method  string
		origin  string
		fetchS  string
		allowed bool
	}{
		{"same origin post", http.MethodPost, "http://localhost", "", true},
		{"foreign origin post", http.MethodPost, "https://evil.example", "", false},
		{"same-site mismatch", http.MethodPut, "", "cross-site", false},
		{"same-origin fetch metadata", http.MethodDelete, "", "same-origin", true},
		{"non-browser mutation", http.MethodPost, "", "", true},
	}
	for _, item := range cases {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(item.method, "/workspace", nil)
		request.Host = "localhost"
		request.RemoteAddr = "127.0.0.1:43210"
		if item.origin != "" {
			request.Header.Set("Origin", item.origin)
		}
		if item.fetchS != "" {
			request.Header.Set("Sec-Fetch-Site", item.fetchS)
		}
		server.Handler().ServeHTTP(recorder, request)
		refused := recorder.Code == http.StatusForbidden &&
			strings.Contains(recorder.Body.String(), MessageCrossOrigin)
		if item.allowed && refused {
			t.Errorf("%s: mutation refused, want allowed", item.name)
		}
		if !item.allowed && !refused {
			t.Errorf("%s: status = %d body = %q, want cross-origin 403",
				item.name, recorder.Code, recorder.Body.String())
		}
	}
}

func TestSecurityHeadersMatchPython(t *testing.T) {
	server := newTestServer(t)
	recorder := request(t, server, http.MethodGet, "/")
	want := map[string]string{
		"X-Content-Type-Options":            "nosniff",
		"Referrer-Policy":                   "no-referrer",
		"X-Frame-Options":                   "DENY",
		"Cross-Origin-Opener-Policy":        "same-origin",
		"Cross-Origin-Resource-Policy":      "same-origin",
		"X-Permitted-Cross-Domain-Policies": "none",
		"Content-Security-Policy":           cspDefault,
		"Strict-Transport-Security":         "",
	}
	for name, value := range want {
		if got := recorder.Header().Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	permissions := recorder.Header().Get("Permissions-Policy")
	if !strings.Contains(permissions, "camera=()") || !strings.Contains(permissions, "interest-cohort=()") {
		t.Errorf("permissions-policy = %q", permissions)
	}
}

func TestLoginPageUsesTurnstilePolicy(t *testing.T) {
	server := newTestServer(t)
	recorder := request(t, server, http.MethodGet, "/login")
	if got := recorder.Header().Get("Content-Security-Policy"); got != cspLogin {
		t.Fatalf("csp = %q", got)
	}
}

func TestSharePathsKeepTheirOwnPolicy(t *testing.T) {
	// The middleware drops the generic Referrer-Policy and nosniff so the guest
	// routes can install their own stricter set; this mirrors
	// tests/test_security_headers.py::test_guest_share_routes_keep_their_own_policy.
	fixture := newShareServer(t)
	recorder := fixture.do(http.MethodGet, "/s/not-a-real-token", "", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Errorf("cross-origin-resource-policy = %q", got)
	}
	if got := recorder.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'none'") {
		t.Errorf("csp = %q", got)
	}
	if got := recorder.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("referrer-policy = %q", got)
	}
	if got := recorder.Header().Get("X-Robots-Tag"); got == "" {
		t.Error("x-robots-tag is unset")
	}
	if got := recorder.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("x-frame-options = %q", got)
	}
}

// openTestStore returns a migrated database so the limit tables exist.
func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(context.Background(),
		filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return store.New(handle)
}

// TestLoginThrottleMatchesPython drives the callback phase, whose 429 is an HTML
// page rather than the JSON envelope the other phases answer with.
func TestLoginThrottleMatchesPython(t *testing.T) {
	handle := openTestStore(t)
	now := time.Unix(1_700_000_000, 0)
	limits := auth.NewLoginLimits(handle, func() time.Time { return now })
	server, err := New(Options{
		StaticDir:   t.TempDir(),
		Policy:      &transport.Policy{},
		LoginLimits: limits,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	server.mux.HandleFunc("POST /test-login/{phase}",
		func(w http.ResponseWriter, r *http.Request) {
			phase := r.PathValue("phase")
			if !server.admitLogin(w, r, phase) {
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		})

	post := func(phase string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/test-login/"+phase, nil)
		request.Host = "localhost"
		request.RemoteAddr = "127.0.0.1:43210"
		server.Handler().ServeHTTP(recorder, request)
		return recorder
	}

	for attempt := 1; attempt <= 10; attempt++ {
		if recorder := post("start"); recorder.Code != http.StatusOK {
			t.Fatalf("attempt %d status = %d", attempt, recorder.Code)
		}
	}
	recorder := post("start")
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("eleventh attempt status = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Retry-After"); got != "600" {
		t.Fatalf("retry-after = %q", got)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["error"] != MessageLoginThrottled {
		t.Fatalf("error = %v", payload["error"])
	}
	if value, ok := payload["retry_after"].(float64); !ok || int(value) != 600 {
		t.Fatalf("retry_after = %v", payload["retry_after"])
	}

	// Phases are separate buckets, so the callback phase has to spend its own
	// attempts before the HTML answer appears.
	for attempt := 1; attempt <= 10; attempt++ {
		if recorder := post("callback"); recorder.Code != http.StatusOK {
			t.Fatalf("callback attempt %d status = %d", attempt, recorder.Code)
		}
	}
	callback := post("callback")
	if callback.Code != http.StatusTooManyRequests {
		t.Fatalf("callback status = %d", callback.Code)
	}
	if got := callback.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("callback content-type = %q", got)
	}
	if body := callback.Body.String(); !strings.Contains(body, "登入冷卻中") ||
		!strings.Contains(body, `href="/login?retry_after=600"`) {
		t.Fatalf("callback body = %q", body)
	}
}

// TestAPIRateLimitMatchesPython covers the ask policy defaults: 30 attempts per
// 300 seconds, after which the answer is 429 with a retry window.
func TestAPIRateLimitMatchesPython(t *testing.T) {
	handle := openTestStore(t)
	now := time.Unix(1_700_000_000, 0)
	limits := auth.NewRateLimits(handle, func() time.Time { return now })
	server, err := New(Options{
		StaticDir:  t.TempDir(),
		Policy:     &transport.Policy{},
		RateLimits: limits,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	server.mux.HandleFunc("POST /api/ask", func(w http.ResponseWriter, r *http.Request) {
		decision, ok := server.admitRequest(w, r, "ask", "owner@example.com")
		if !ok {
			return
		}
		defer decision.Release()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	post := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/ask", nil)
		request.Host = "localhost"
		request.RemoteAddr = "127.0.0.1:43210"
		server.Handler().ServeHTTP(recorder, request)
		return recorder
	}
	for attempt := 1; attempt <= 30; attempt++ {
		if recorder := post(); recorder.Code != http.StatusOK {
			t.Fatalf("attempt %d status = %d", attempt, recorder.Code)
		}
	}
	recorder := post()
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("thirty-first attempt status = %d", recorder.Code)
	}
	retry, err := strconv.Atoi(recorder.Header().Get("Retry-After"))
	if err != nil || retry < 1 || retry > 60 {
		t.Fatalf("retry-after = %q", recorder.Header().Get("Retry-After"))
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["error"] != MessageRequestThrottled {
		t.Fatalf("error = %v", payload["error"])
	}
}
