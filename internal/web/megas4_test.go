package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/config"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/megas4"
)

// megaS4Stub is the path-style S3 surface the route tests point the
// settings at: bucket listings for the probe, PUT for backup uploads.
type megaS4Stub struct {
	server  *httptest.Server
	mu      sync.Mutex
	objects map[string][]byte
}

func newMegaS4Stub(t *testing.T) *megaS4Stub {
	t.Helper()
	stub := &megaS4Stub{objects: map[string][]byte{}}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
		if len(parts) == 1 && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></ListBucketResult>`))
			return
		}
		if len(parts) == 2 && r.Method == http.MethodPut {
			body, _ := io.ReadAll(r.Body)
			stub.mu.Lock()
			stub.objects[parts[1]] = body
			stub.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

func megaS4Seal(plain string) (string, error) {
	return "sealed:" + base64.StdEncoding.EncodeToString([]byte(plain)), nil
}

func megaS4Open(ciphertext string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, "sealed:"))
	return string(raw), err
}

// megaS4TestServer wires a megas4 service (with test seal functions) and
// an archive service over a throwaway data directory.
func megaS4TestServer(t *testing.T) (*Server, *auth.Manager, *megas4.Service, string) {
	t.Helper()
	dataDir := t.TempDir()
	var mega *megas4.Service
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		mega = megas4.New(options.DB, megaS4Seal, megaS4Open)
		options.MegaS4 = mega
		backups := archive.New(config.Config{DataDir: dataDir}, nil)
		backups.Handle = options.DB
		backups.Store = options.Admin.Store
		if err := backups.InstallSchema(context.Background()); err != nil {
			t.Fatalf("install backup schema: %v", err)
		}
		options.Backups = backups
		options.DataDir = dataDir
	})
	return server, manager, mega, dataDir
}

// seedMegaS4Settings writes a complete settings row pointing at the stub,
// bypassing the https rule the stub cannot satisfy.
func seedMegaS4Settings(t *testing.T, server *Server, stub *megaS4Stub) {
	t.Helper()
	sealed, err := megaS4Seal("route-test-secret")
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	payload, err := json.Marshal(map[string]any{
		"enabled": true, "endpoint": stub.server.URL, "bucket": "vidora-media",
		"access_key_id": "AKIA-TEST", "secret_key": sealed,
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if _, err := server.db.ExecContext(context.Background(),
		"INSERT INTO megas4_settings(id, payload, updated_at) VALUES(1, ?, ?) "+
			"ON CONFLICT(id) DO UPDATE SET payload = excluded.payload",
		string(payload), time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
}

func TestAdminMegaS4SettingsRoutes(t *testing.T) {
	server, manager, _, _ := megaS4TestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/megas4", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var status map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if status["enabled"] != false || status["has_secret"] != false {
		t.Fatalf("initial status = %v", status)
	}

	// A plain-http endpoint is refused.
	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/megas4", cookie, "application/json",
		map[string]any{"endpoint": "http://ap-tokyo-1.megas4.com", "bucket": "vidora-media"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("PUT http endpoint status = %d, body = %s", recorder.Code, recorder.Body)
	}

	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/megas4", cookie, "application/json",
		map[string]any{
			"enabled": true, "endpoint": "https://ap-tokyo-1.megas4.com", "bucket": "vidora-media",
			"access_key_id": "AKIA-TEST", "secret_key": "route-secret-value",
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if strings.Contains(recorder.Body.String(), "route-secret-value") || strings.Contains(recorder.Body.String(), "sealed:") {
		t.Fatalf("PUT response leaks the secret: %s", recorder.Body)
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode PUT: %v", err)
	}
	if status["has_secret"] != true || status["configured"] != true || status["region"] != "us-east-1" {
		t.Fatalf("status after PUT = %v", status)
	}
}

// The GET status advertises whether an in-app backup source can exist:
// true on SQLite, false on PostgreSQL (Coolify manages backups there).
func TestAdminMegaS4BackupAvailabilityMatchesDialect(t *testing.T) {
	server, manager, _, _ := megaS4TestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/megas4", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var status map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	want := !db.IsPostgres(server.db)
	if status["backup_available"] != want {
		t.Fatalf("backup_available = %v, want %v", status["backup_available"], want)
	}
}

// On PostgreSQL the backup upload is refused with a conflict that points
// at the Coolify backup path, and GET says the source is unavailable.
func TestPostgresMegaS4BackupIsRefused(t *testing.T) {
	if len(os.Getenv("VIDORA_TEST_POSTGRES_URL")) == 0 {
		t.Skip("requires the PostgreSQL parity database")
	}
	server, manager, _, _ := megaS4TestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/megas4", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var status map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if status["backup_available"] != false {
		t.Fatalf("backup_available = %v, want false on PostgreSQL", status["backup_available"])
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/megas4/backup", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("backup status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "Coolify") {
		t.Fatalf("backup refusal does not name the Coolify backup path: %s", recorder.Body)
	}
}

func TestAdminMegaS4TestAndBackupRoutes(t *testing.T) {
	server, manager, _, dataDir := megaS4TestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	stub := newMegaS4Stub(t)
	seedMegaS4Settings(t, server, stub)

	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/megas4/test", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("test status = %d, body = %s", recorder.Code, recorder.Body)
	}

	// On PostgreSQL the in-app backup writer is disabled (Coolify owns
	// pg_dump and volume backups), so the upload refuses with a conflict
	// instead of reading the .vdb registry; the flow below is SQLite-only.
	if db.IsPostgres(server.db) {
		recorder = adminRequest(t, server, http.MethodPost, "/api/admin/megas4/backup", cookie, "application/json", map[string]any{})
		if recorder.Code != http.StatusConflict {
			t.Fatalf("backup on PostgreSQL status = %d, body = %s", recorder.Code, recorder.Body)
		}
		return
	}

	// Without any completed backup the upload route says so.
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/megas4/backup", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("backup without archives status = %d, body = %s", recorder.Code, recorder.Body)
	}

	// Register one completed backup and drop its archive file in place.
	backupID := "123e4567-e89b-42d3-a456-426614174000"
	if _, err := server.db.ExecContext(context.Background(),
		"INSERT INTO admin_backups(id, status, created_at, finished_at, size_bytes, sha256, storage_mode) "+
			"VALUES(?, 'complete', ?, ?, ?, '', 'local')",
		backupID, float64(time.Now().Unix()), float64(time.Now().Unix()), 7); err != nil {
		t.Fatalf("insert backup row: %v", err)
	}
	root := filepath.Join(dataDir, "admin-backups")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir backups: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, backupID+".vdb"), []byte("archive"), 0o600); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/megas4/backup", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("backup status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var result map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode backup result: %v", err)
	}
	if result["key"] != "backups/"+backupID+".vdb" || result["backup_id"] != backupID {
		t.Fatalf("backup result = %v", result)
	}
	stub.mu.Lock()
	uploaded := string(stub.objects["backups/"+backupID+".vdb"])
	stub.mu.Unlock()
	if uploaded != "archive" {
		t.Fatalf("uploaded object = %q", uploaded)
	}
	// The outcome is recorded on the settings row.
	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/megas4", cookie, "", nil)
	var status map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if status["last_backup_key"] != "backups/"+backupID+".vdb" || status["last_backup_at"] == "" {
		t.Fatalf("status after backup = %v", status)
	}
}
