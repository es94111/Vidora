package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/compat"
	"github.com/es94111/vidora/internal/store"
)

// TestProbesIgnoreProxyHeaders pins the probe exemption: liveness and
// readiness must answer even when the request arrives through the proxy chain
// carrying forwarded headers the browser policy would reject (plan §3.4).
func TestProbesIgnoreProxyHeaders(t *testing.T) {
	server := newStaticServer(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		probe := httptest.NewRequest(http.MethodGet, path, nil)
		probe.Header.Set("X-Forwarded-Proto", "https")
		probe.Header.Set("X-Forwarded-Host", "vidora.test")
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, probe)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s with forwarded headers = %d, want 200", path, recorder.Code)
		}
	}
}

// TestReadyzVerifiesDatabaseAndSchema pins the liveness/readiness split
// (plan §3.4): a broken database or schema fails /readyz while /healthz keeps
// answering, so a deploy gate can refuse a candidate the orchestrator still
// considers alive.
func TestReadyzVerifiesDatabaseAndSchema(t *testing.T) {
	var handle *sql.DB
	server, _, _ := adminTestServerWith(t, func(options *Options) { handle = options.DB })

	recorder := request(t, server, http.MethodGet, "/readyz")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"status":"ok"`) {
		t.Fatalf("readyz = %d %q", recorder.Code, recorder.Body.String())
	}

	if _, err := handle.Exec("UPDATE schema_migrations SET version = version - 1000"); err != nil {
		t.Fatalf("break schema version: %v", err)
	}
	recorder = request(t, server, http.MethodGet, "/readyz")
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"status":"unavailable"`) {
		t.Fatalf("broken-schema readyz = %d %q", recorder.Code, recorder.Body.String())
	}
	if live := request(t, server, http.MethodGet, "/healthz"); live.Code != http.StatusOK {
		t.Fatalf("healthz must stay a liveness probe, got %d", live.Code)
	}
}

func TestReadyzFailsWhenTheDatabaseIsGone(t *testing.T) {
	var handle *sql.DB
	server, _, _ := adminTestServerWith(t, func(options *Options) { handle = options.DB })
	handle.Close()

	recorder := request(t, server, http.MethodGet, "/readyz")
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz after close = %d, want 503", recorder.Code)
	}
}

func TestCompatManifestMatchesTheBuild(t *testing.T) {
	server := newStaticServer(t)
	recorder := request(t, server, http.MethodGet, "/api/compat")
	if recorder.Code != http.StatusOK {
		t.Fatalf("compat = %d", recorder.Code)
	}
	var manifest compat.Manifest
	if err := json.Unmarshal(recorder.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("decode manifest: %v (%s)", err, recorder.Body.String())
	}
	if manifest.AppVersion != "9.9.9" {
		t.Fatalf("app version = %q, want 9.9.9", manifest.AppVersion)
	}
	if manifest.Schema.Max != store.LatestVersion() {
		t.Fatalf("schema window = %+v, want latest %d", manifest.Schema, store.LatestVersion())
	}
	if manifest.Deploy != nil {
		t.Fatalf("build-only server must not announce deployment state: %+v", manifest.Deploy)
	}

	deployServer, _, _ := adminTestServerWith(t, func(options *Options) {
		options.DeployMode = "bluegreen"
		options.DeployRole = "candidate"
	})
	recorder = request(t, deployServer, http.MethodGet, "/api/compat")
	if err := json.Unmarshal(recorder.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("decode deployed manifest: %v (%s)", err, recorder.Body.String())
	}
	if manifest.Deploy == nil || manifest.Deploy.Mode != "bluegreen" || manifest.Deploy.Role != "candidate" {
		t.Fatalf("deploy block = %+v, want bluegreen/candidate", manifest.Deploy)
	}
}
