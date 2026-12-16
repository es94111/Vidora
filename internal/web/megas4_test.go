package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/megas4"
)

// megaS4Stub is the path-style S3 surface the route tests point the
// settings at: bucket listings for the probe, PUT for backup uploads
// and migration, HEAD for the migration's size checks. gate, when set,
// holds every PUT until the test closes it (the migrate-conflict test
// keeps a run in flight with it).
type megaS4Stub struct {
	server  *httptest.Server
	mu      sync.Mutex
	objects map[string][]byte
	gate    chan struct{}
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
		if len(parts) == 2 && r.Method == http.MethodHead {
			stub.mu.Lock()
			content, ok := stub.objects[parts[1]]
			stub.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(content)))
			w.WriteHeader(http.StatusOK)
			return
		}
		if len(parts) == 2 && r.Method == http.MethodPut {
			if stub.gate != nil {
				select {
				case <-stub.gate:
				case <-r.Context().Done():
					return
				}
			}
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
func megaS4TestServer(t *testing.T) (*Server, *auth.Manager, *megas4.Service, string) {
	t.Helper()
	dataDir := t.TempDir()
	var mega *megas4.Service
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		mega = megas4.New(options.DB, megaS4Seal, megaS4Open)
		options.MegaS4 = mega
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

// seedMegaS4Media registers one local video (row + file) for the
// migration route tests and points the service at the media root. The
// migration gate also needs the backend flagged active, as a restarted
// process with the override applied would report it, and the boot
// destination recorded the way the main.go startup path records it
// (Storage() built from the seeded settings), so the gate sees the
// stored destination as this process's own.
func seedMegaS4Media(t *testing.T, server *Server, mega *megas4.Service, dataDir, videoID, key, content string) string {
	t.Helper()
	root := filepath.Join(dataDir, "media")
	mega.MediaRoot = root
	mega.BackendActive = true
	if _, wanted, err := mega.Storage(context.Background()); err != nil || !wanted {
		t.Fatalf("boot storage: wanted=%v err=%v", wanted, err)
	}
	path := filepath.Join(root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir media: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write media: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := server.db.ExecContext(context.Background(),
		"INSERT INTO videos(id, title, media_key, settings_json, created_at) VALUES(?, ?, ?, '{}', ?)",
		videoID, "video "+videoID, key, now); err != nil {
		t.Fatalf("insert video: %v", err)
	}
	if _, err := server.db.ExecContext(context.Background(),
		"INSERT INTO media_assets(id, video_id, owner, storage_key, created_at) VALUES(?, ?, 'owner', ?, ?)",
		videoID+"-asset", videoID, key, now); err != nil {
		t.Fatalf("insert media asset: %v", err)
	}
	return path
}

// waitMegaS4Migrate polls GET until the background run lands.
func waitMegaS4Migrate(t *testing.T, server *Server, cookie *http.Cookie) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		recorder := adminRequest(t, server, http.MethodGet, "/api/admin/megas4", cookie, "", nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET status = %d, body = %s", recorder.Code, recorder.Body)
		}
		var status map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
			t.Fatalf("decode GET: %v", err)
		}
		if state, _ := status["migrate_status"].(string); state != "" && state != "running" {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("migration did not finish; status = %v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAdminMegaS4MigrateRoute(t *testing.T) {
	server, manager, mega, dataDir := megaS4TestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	stub := newMegaS4Stub(t)
	seedMegaS4Settings(t, server, stub)
	path := seedMegaS4Media(t, server, mega, dataDir, "v-mig", "v-mig/original.mp4", "migration-bytes")

	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/megas4/migrate", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("migrate status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var started map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &started); err != nil {
		t.Fatalf("decode migrate response: %v", err)
	}
	if started["migrate_status"] != "running" {
		t.Fatalf("migrate response = %v, want a running run", started)
	}

	status := waitMegaS4Migrate(t, server, cookie)
	if status["migrate_status"] != "completed" || status["migrate_done"] != float64(1) || status["migrate_failed"] != float64(0) {
		t.Fatalf("status after migrate = %v", status)
	}
	stub.mu.Lock()
	uploaded := string(stub.objects["v-mig/original.mp4"])
	stub.mu.Unlock()
	if uploaded != "migration-bytes" {
		t.Fatalf("uploaded object = %q", uploaded)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("local copy still exists after migrate (err=%v)", err)
	}
}

func TestAdminMegaS4MigrateConflictWhileRunning(t *testing.T) {
	server, manager, mega, dataDir := megaS4TestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	stub := newMegaS4Stub(t)
	stub.gate = make(chan struct{})
	seedMegaS4Settings(t, server, stub)
	seedMegaS4Media(t, server, mega, dataDir, "v-slow", "v-slow/original.mp4", "slow-bytes")

	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/megas4/migrate", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("first migrate status = %d, body = %s", recorder.Code, recorder.Body)
	}
	// The gated PUT keeps the run in flight, so a second start conflicts.
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/megas4/migrate", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("second migrate status = %d, body = %s", recorder.Code, recorder.Body)
	}
	close(stub.gate)
	status := waitMegaS4Migrate(t, server, cookie)
	if status["migrate_status"] != "completed" {
		t.Fatalf("status after gated migrate = %v", status)
	}
}

func TestAdminMegaS4TestRoute(t *testing.T) {
	server, manager, _, _ := megaS4TestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	stub := newMegaS4Stub(t)
	seedMegaS4Settings(t, server, stub)

	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/megas4/test", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("test status = %d, body = %s", recorder.Code, recorder.Body)
	}
}
