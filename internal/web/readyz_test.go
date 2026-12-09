package web

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
	"github.com/es94111/vidora/internal/transport"
)

// TestProbesIgnoreProxyHeaders pins the probe exemption: liveness and
// readiness answer even when forwarded headers would fail browser policy.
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

// TestReadyzVerifiesDatabaseAndSchema pins the liveness/readiness split: a
// broken database schema fails /readyz while /healthz keeps answering.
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

func TestCompatManifestRouteIsRemoved(t *testing.T) {
	server := newStaticServer(t)
	recorder := request(t, server, http.MethodGet, "/api/compat")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("compat route = %d, want 404", recorder.Code)
	}
}

func TestReadyzUsesIndependentPool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "readiness.sqlite3")
	open := func() (*sql.DB, error) {
		return db.Open(ctx, path, make([]byte, 32), db.Options{})
	}
	openProbe := open
	var disconnect func()
	if os.Getenv("VIDORA_TEST_POSTGRES_URL") != "" {
		dsn, stop := testpg.URLWithDisconnect(t)
		disconnect = stop
		open = func() (*sql.DB, error) { return db.OpenPostgres(ctx, dsn) }
		openProbe = func() (*sql.DB, error) { return db.OpenPostgresProbe(dsn) }
	}
	mainDB, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer mainDB.Close()
	if _, err := store.Apply(ctx, mainDB); err != nil {
		t.Fatal(err)
	}
	probeDB, err := openProbe()
	if err != nil {
		t.Fatal(err)
	}
	defer probeDB.Close()
	mainDB.SetMaxOpenConns(1)
	server, err := New(Options{
		StaticDir: "../../static", Version: "9.9.9", DB: mainDB,
		ReadinessDB: probeDB, Policy: &transport.Policy{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	busy, err := mainDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if got := request(t, server, http.MethodGet, "/readyz"); got.Code != http.StatusOK {
		t.Fatalf("readyz with main connection held = %d, want 200", got.Code)
	}
	if disconnect != nil {
		disconnect()
	} else if err := probeDB.Close(); err != nil {
		t.Fatal(err)
	}
	if got := request(t, server, http.MethodGet, "/readyz"); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with probe database unavailable = %d, want 503", got.Code)
	}
}
