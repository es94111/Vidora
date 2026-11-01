package web

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/transport"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("home.html", "<!doctype html><title>home</title>")
	write("index.html", `<span>v__VIDORA_VERSION__</span><script src="/s.js" data-app-revision="__VIDORA_APP_REVISION__"></script>`)
	write("app.js", "console.log(1);")
	write("styles.css", "body{}")
	server, err := New(Options{
		StaticDir: root,
		Version:   "9.9.9",
		Revision:  "abc123",
		// The development policy only accepts loopback requests, which is what a
		// local browser sends.
		Policy: &transport.Policy{},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

func request(t *testing.T, server *Server, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, nil)
	req.Host = "localhost"
	req.RemoteAddr = "127.0.0.1:43210"
	server.Handler().ServeHTTP(recorder, req)
	return recorder
}

func decodeError(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response is not JSON: %q (%v)", recorder.Body.String(), err)
	}
	return payload
}

func TestHealthzMatchesPythonContract(t *testing.T) {
	server := newTestServer(t)
	recorder := request(t, server, http.MethodGet, "/healthz")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if body := recorder.Body.String(); body != `{"status":"ok"}` {
		t.Fatalf("body = %q", body)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("cache-control = %q", got)
	}
}

func TestPagesServeShells(t *testing.T) {
	server := newTestServer(t)
	cases := map[string]string{
		"/":          "<title>home</title>",
		"/workspace": "v9.9.9",
		"/history":   "找不到這個檔案。",
	}
	for target, expected := range cases {
		recorder := request(t, server, http.MethodGet, target)
		if strings.HasPrefix(expected, "找不到") {
			if recorder.Code != http.StatusNotFound {
				t.Fatalf("%s status = %d, want 404", target, recorder.Code)
			}
			continue
		}
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d", target, recorder.Code)
		}
		if !strings.Contains(recorder.Body.String(), expected) {
			t.Fatalf("%s body = %q, want %q", target, recorder.Body.String(), expected)
		}
	}
}

func TestIndexSubstitutesBothPlaceholders(t *testing.T) {
	server := newTestServer(t)
	recorder := request(t, server, http.MethodGet, "/workspace")
	body := recorder.Body.String()

	if strings.Contains(body, versionPlaceholder) || strings.Contains(body, revisionPlaceholder) {
		t.Fatalf("placeholders were not replaced: %q", body)
	}
	if !strings.Contains(body, "v9.9.9") || !strings.Contains(body, `data-app-revision="abc123"`) {
		t.Fatalf("unexpected body: %q", body)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("html cache-control = %q", got)
	}
}

func TestStaticAssetsSetCharsetAndCachePolicy(t *testing.T) {
	server := newTestServer(t)
	recorder := request(t, server, http.MethodGet, "/static/app.js")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("cache-control = %q", got)
	}
	if recorder.Body.String() != "console.log(1);" {
		t.Fatalf("body = %q", recorder.Body.String())
	}
}

func TestStaticRejectsTraversalOutsideRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "ok.html"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err := New(Options{StaticDir: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })

	for _, target := range []string{
		"/static/../secret.txt",
		"/static/%2e%2e/secret.txt",
		"/static/sub/../../secret.txt",
	} {
		recorder := request(t, server, http.MethodGet, target)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", target, recorder.Code)
		}
		if strings.Contains(recorder.Body.String(), "top-secret") {
			t.Fatalf("%s leaked file contents", target)
		}
	}
}

func TestStaticSymlinkEscapeIsRefused(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	server, err := New(Options{StaticDir: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })

	recorder := request(t, server, http.MethodGet, "/static/link.txt")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
}

func TestUnknownPathReturnsPythonEnvelope(t *testing.T) {
	server := newTestServer(t)
	recorder := request(t, server, http.MethodGet, "/api/does-not-exist")

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d", recorder.Code)
	}
	if got := decodeError(t, recorder)["error"]; got != MessageNotFound {
		t.Fatalf("error = %v", got)
	}
	if !strings.Contains(recorder.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("content-type = %q", recorder.Header().Get("Content-Type"))
	}
}

func TestMethodNotAllowedIsJSON(t *testing.T) {
	server := newTestServer(t)
	recorder := request(t, server, http.MethodPost, "/healthz")

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Allow"); !strings.Contains(got, "GET") {
		t.Fatalf("allow = %q", got)
	}
	if got := decodeError(t, recorder)["error"]; got != MessageMethodNotAllowed {
		t.Fatalf("error = %v", got)
	}
}

func TestHeadIsServedByGetRoutes(t *testing.T) {
	server := newTestServer(t)
	recorder := request(t, server, http.MethodHead, "/healthz")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Length"); got != "15" {
		t.Fatalf("content-length = %q", got)
	}
}

func TestPanicIsRecoveredIntoJSONError(t *testing.T) {
	server := newTestServer(t)
	handler := server.withMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/boom", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	payload := decodeError(t, recorder)
	if payload["error"] != MessageInternal {
		t.Fatalf("error = %v", payload["error"])
	}
	if id, _ := payload["error_id"].(string); len(id) != 16 {
		t.Fatalf("error_id = %v", payload["error_id"])
	}
}

func TestRequestLogOmitsQueryString(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buffer bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelInfo}))
	server, err := New(Options{StaticDir: root, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })

	request(t, server, http.MethodGet, "/static/app.js?token=super-secret-token")
	logs := buffer.String()
	if !strings.Contains(logs, "path=/static/app.js") {
		t.Fatalf("missing request log: %q", logs)
	}
	if strings.Contains(logs, "super-secret-token") {
		t.Fatalf("query string leaked into logs: %q", logs)
	}
}

func TestNewRejectsMissingStaticDir(t *testing.T) {
	if _, err := New(Options{StaticDir: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Fatal("expected an error for a missing static directory")
	}
}
