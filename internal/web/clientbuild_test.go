package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/transport"
)

func buildFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"a.html":        "<p>",
		"b.js":          "x",
		"c.css":         "y{}",
		"ignore.txt":    "no",
		"nested/d.html": "<p>nested</p>",
	}
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestComputeClientBuildMatchesPython(t *testing.T) {
	build, err := ComputeClientBuild(buildFixture(t), "1.2.3", "abc")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	// Expected digest produced by updates.client_build() with the same fixture.
	const expected = "145010421400edab3f7328ec75bc2f60f644bce21b9f5f99b8129615c26f7c51"
	if build.Revision != expected {
		t.Fatalf("revision = %q, want %q", build.Revision, expected)
	}
	if build.Version != "1.2.3" || build.BuildCommit != "abc" {
		t.Fatalf("build = %+v", build)
	}
}

func TestAppVersionIsPublicAndProcessStable(t *testing.T) {
	root := buildFixture(t)
	server, err := New(Options{
		StaticDir:   root,
		Version:     "1.2.3",
		BuildCommit: "abc",
		Policy:      &transport.Policy{},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })

	for attempt := 0; attempt < 2; attempt++ {
		recorder := request(t, server, http.MethodGet, "/api/app-version")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d", recorder.Code)
		}
		if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("cache-control = %q", got)
		}
		if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("content-type = %q", got)
		}
		var payload map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(payload) != 3 {
			t.Fatalf("payload = %v", payload)
		}
		if payload["version"] != "1.2.3" || payload["build_commit"] != "abc" {
			t.Fatalf("payload = %v", payload)
		}
		if payload["revision"] != "145010421400edab3f7328ec75bc2f60f644bce21b9f5f99b8129615c26f7c51" {
			t.Fatalf("revision = %v", payload["revision"])
		}
	}
}

func TestPagesUseTheDerivedRevision(t *testing.T) {
	root := buildFixture(t)
	if err := os.WriteFile(filepath.Join(root, "index.html"),
		[]byte(`<script data-app-revision="__VIDORA_APP_REVISION__"></script>`), 0o644); err != nil {
		t.Fatal(err)
	}
	// index.html participates in the hash, so recompute after writing it.
	build, err := ComputeClientBuild(root, "1.2.3", "abc")
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(Options{StaticDir: root, Version: "1.2.3", BuildCommit: "abc", Policy: &transport.Policy{}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })

	recorder := request(t, server, http.MethodGet, "/workspace")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), `data-app-revision="`+build.Revision+`"`) {
		t.Fatalf("body = %q", recorder.Body.String())
	}
}
