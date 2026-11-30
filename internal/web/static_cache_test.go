package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/transport"
)

// newAssetServer serves a static directory with one asset large enough to be
// worth compressing.
func newAssetServer(t *testing.T, body string) *Server {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.css"), []byte(body), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}
	server, err := New(Options{
		StaticDir: root,
		Version:   "9.9.9",
		Revision:  "abc123",
		Policy:    &transport.Policy{},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

func assetRequest(t *testing.T, server *Server, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = "localhost"
	req.RemoteAddr = "127.0.0.1:43210"
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	server.Handler().ServeHTTP(recorder, req)
	return recorder
}

func gunzip(t *testing.T, body []byte) string {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer reader.Close()
	plain, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("gzip read: %v", err)
	}
	return string(plain)
}

func TestStaticAssetRevalidatesWithETag(t *testing.T) {
	css := "body { color: red; }" + strings.Repeat("/* padding */", 64)
	server := newAssetServer(t, css)

	first := assetRequest(t, server, "/static/app.css", nil)
	if first.Code != http.StatusOK || first.Body.String() != css {
		t.Fatalf("status = %d body = %q", first.Code, first.Body.String())
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("static asset has no ETag")
	}

	second := assetRequest(t, server, "/static/app.css", map[string]string{"If-None-Match": etag})
	if second.Code != http.StatusNotModified {
		t.Fatalf("revalidation status = %d", second.Code)
	}
	if second.Body.Len() != 0 {
		t.Fatalf("304 carried a body: %q", second.Body.String())
	}

	stale := assetRequest(t, server, "/static/app.css", map[string]string{"If-None-Match": `"deadbeefdeadbeef"`})
	if stale.Code != http.StatusOK {
		t.Fatalf("stale validator status = %d", stale.Code)
	}
}

func TestStaticAssetGzipNegotiation(t *testing.T) {
	css := "body { color: red; }" + strings.Repeat("/* padding */", 64)
	server := newAssetServer(t, css)

	compressed := assetRequest(t, server, "/static/app.css", map[string]string{"Accept-Encoding": "gzip"})
	if compressed.Code != http.StatusOK {
		t.Fatalf("status = %d", compressed.Code)
	}
	if compressed.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("content-encoding = %q", compressed.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(compressed.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("vary = %q", compressed.Header().Get("Vary"))
	}
	if body := gunzip(t, compressed.Body.Bytes()); body != css {
		t.Fatalf("gunzipped body = %q", body)
	}
	gzipETag := compressed.Header().Get("ETag")

	plain := assetRequest(t, server, "/static/app.css", map[string]string{"Accept-Encoding": "identity"})
	if plain.Header().Get("Content-Encoding") != "" {
		t.Fatalf("unexpected content-encoding %q", plain.Header().Get("Content-Encoding"))
	}
	if plain.Body.String() != css {
		t.Fatalf("identity body = %q", plain.Body.String())
	}
	// Each representation must carry its own validator.
	plainETag := plain.Header().Get("ETag")
	if plainETag == gzipETag {
		t.Fatal("gzip and identity representations share one ETag")
	}

	// A gzip-capable client revalidating with the gzip validator gets a 304.
	revalidate := assetRequest(t, server, "/static/app.css", map[string]string{
		"Accept-Encoding": "gzip",
		"If-None-Match":   gzipETag,
	})
	if revalidate.Code != http.StatusNotModified {
		t.Fatalf("revalidation status = %d", revalidate.Code)
	}
	for _, tc := range []struct{ encoding, otherETag string }{
		{"gzip", plainETag},
		{"identity", gzipETag},
	} {
		changedEncoding := assetRequest(t, server, "/static/app.css", map[string]string{
			"Accept-Encoding": tc.encoding,
			"If-None-Match":   tc.otherETag,
		})
		if changedEncoding.Code != http.StatusOK || changedEncoding.Body.Len() == 0 {
			t.Errorf("%s request with the other ETag = %d, want 200 with a body", tc.encoding, changedEncoding.Code)
		}
	}

	rejected := assetRequest(t, server, "/static/app.css", map[string]string{"Accept-Encoding": "gzip;q=0"})
	if rejected.Header().Get("Content-Encoding") != "" {
		t.Fatalf("q=0 client received content-encoding %q", rejected.Header().Get("Content-Encoding"))
	}
}

func TestJSONResponsesCompressWhenAccepted(t *testing.T) {
	server := newAssetServer(t, "body{}")

	compressed := assetRequest(t, server, "/healthz", map[string]string{"Accept-Encoding": "gzip, deflate, br"})
	if compressed.Code != http.StatusOK {
		t.Fatalf("status = %d", compressed.Code)
	}
	if compressed.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("content-encoding = %q", compressed.Header().Get("Content-Encoding"))
	}
	if body := gunzip(t, compressed.Body.Bytes()); body != `{"status":"ok"}` {
		t.Fatalf("gunzipped body = %q", body)
	}
	if !strings.Contains(compressed.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("vary = %q", compressed.Header().Get("Vary"))
	}
}
