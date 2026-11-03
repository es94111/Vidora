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

	"github.com/es94111/vidora/internal/gdrive"
)

// googleStub is a minimal OAuth + Drive surface for the route tests.
type googleStub struct {
	server *httptest.Server
	mu     sync.Mutex
	codes  []string
}

func newGoogleStub(t *testing.T) *googleStub {
	t.Helper()
	stub := &googleStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		stub.mu.Lock()
		stub.codes = append(stub.codes, r.PostForm.Get("code"))
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access","refresh_token":"refresh","expires_in":3600}`))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"email":"owner@example.test"}`))
	})
	mux.HandleFunc("/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"files":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"folder-1"}`))
	})
	var expected int64
	mux.HandleFunc("/upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		expected = parseInt64(r.Header.Get("X-Upload-Content-Length"))
		w.Header().Set("Location", stub.server.URL+"/chunk")
	})
	mux.HandleFunc("/chunk", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if int64(len(body)) < expected {
			w.WriteHeader(http.StatusPermanentRedirect)
			return
		}
		_, _ = w.Write([]byte(`{"id":"file-1"}`))
	})
	stub.server = httptest.NewServer(mux)
	t.Cleanup(stub.server.Close)
	return stub
}

func parseInt64(value string) int64 {
	total := int64(0)
	for _, char := range value {
		if char >= '0' && char <= '9' {
			total = total*10 + int64(char-'0')
		}
	}
	return total
}

// gdriveOptions installs the service against the stub.
func gdriveOptions(stub *googleStub, now func() time.Time) func(*Options) {
	return func(options *Options) {
		seal := func(plain string) (string, error) {
			return "SEALED(" + base64.StdEncoding.EncodeToString([]byte(plain)) + ")", nil
		}
		open := func(ciphertext string) (string, error) {
			trimmed := strings.TrimSuffix(strings.TrimPrefix(ciphertext, "SEALED("), ")")
			decoded, err := base64.StdEncoding.DecodeString(trimmed)
			return string(decoded), err
		}
		service := gdrive.New(options.DB, "client-id", "client-secret", seal, open)
		service.HTTP = stub.server.Client()
		service.Endpoints = gdrive.Endpoints{
			Auth: stub.server.URL + "/auth", Token: stub.server.URL + "/token",
			API: stub.server.URL + "/drive/v3", Upload: stub.server.URL + "/upload/drive/v3",
			UserInfo: stub.server.URL + "/userinfo",
		}
		service.Now = now
		options.GDrive = service
	}
}

func TestGDriveRoutesRequireStaff(t *testing.T) {
	stub := newGoogleStub(t)
	server, manager, _ := adminTestServerWith(t, gdriveOptions(stub, time.Now))
	for _, target := range []string{"/api/admin/gdrive"} {
		recorder := adminRequest(t, server, http.MethodGet, target, nil, "", nil)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s = %d", target, recorder.Code)
		}
		member := signedIn(t, manager, "member@example.test")
		recorder = adminRequest(t, server, http.MethodGet, target, member, "", nil)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("member %s = %d", target, recorder.Code)
		}
	}
	member := signedIn(t, manager, "member@example.test")
	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/gdrive/sync", member, "application/json", map[string]any{})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("member sync = %d", recorder.Code)
	}
}

func TestGDriveConnectCallbackAndDisconnect(t *testing.T) {
	stub := newGoogleStub(t)
	server, manager, _ := adminTestServerWith(t, gdriveOptions(stub, time.Now))
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/gdrive", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var status map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status["connected"] != false {
		t.Fatalf("status = %v", status)
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/gdrive/connect", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("connect = %d, body = %s", recorder.Code, recorder.Body)
	}
	var connected map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &connected); err != nil {
		t.Fatalf("decode: %v", err)
	}
	authorize, _ := connected["authorize_url"].(string)
	state := ""
	for _, part := range strings.Split(strings.SplitN(authorize, "?", 2)[1], "&") {
		if value, found := strings.CutPrefix(part, "state="); found {
			state = value
		}
	}
	if state == "" || !strings.Contains(authorize, "redirect_uri=") {
		t.Fatalf("authorize url = %q", authorize)
	}

	recorder = adminRequest(t, server, http.MethodGet,
		"/api/admin/gdrive/callback?state="+state+"&code=auth-code", cookie, "", nil)
	if recorder.Code != http.StatusFound {
		t.Fatalf("callback = %d, body = %s", recorder.Code, recorder.Body)
	}
	if location := recorder.Header().Get("Location"); !strings.Contains(location, "/admin?gdrive=connected") {
		t.Fatalf("callback location = %q", location)
	}

	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/gdrive", cookie, "", nil)
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status["connected"] != true || status["email"] != "owner@example.test" || status["folder_id"] != "folder-1" {
		t.Fatalf("connected status = %v", status)
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/gdrive/disconnect", cookie, "application/json", map[string]any{})
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status["connected"] != false {
		t.Fatalf("after disconnect = %v", status)
	}
}

func TestGDriveSyncCopiesLocalOriginals(t *testing.T) {
	stub := newGoogleStub(t)
	server, manager, _ := adminTestServerWith(t, gdriveOptions(stub, time.Now))
	cookie := signedIn(t, manager, adminTestStaff)
	ctx := context.Background()

	// Two videos with local originals plus one whose file is missing: the run
	// backs up the two and skips the third without failing.
	media := filepath.Join(server.dataDir, "media")
	if err := os.MkdirAll(media, 0o700); err != nil {
		t.Fatalf("media dir: %v", err)
	}
	seedVideo := func(id, title, filename, key, body string) {
		if _, err := server.db.ExecContext(ctx,
			"INSERT INTO videos(id, title, translated_title, settings_json, created_at, owner) "+
				"VALUES (?, ?, '', '{}', '2026-01-01T00:00:00.000000+00:00', 'owner@example.test')",
			id, title); err != nil {
			t.Fatalf("seed video %s: %v", id, err)
		}
		if _, err := server.db.ExecContext(ctx,
			"UPDATE videos SET filename = ?, media_key = ?, media_size_bytes = ? WHERE id = ?",
			filename, key, int64(len(body)), id); err != nil {
			t.Fatalf("seed media %s: %v", id, err)
		}
		if body != "" {
			if err := os.WriteFile(filepath.Join(media, key), []byte(body), 0o600); err != nil {
				t.Fatalf("write media %s: %v", key, err)
			}
		}
	}
	seedVideo("v1", "第一部", "first.mp4", "first.mp4", "first-content")
	seedVideo("v2", "", "", "second.mp4", "second-content")
	seedVideo("v3", "遺失", "missing.mp4", "missing.mp4", "")

	// Connect first: the sync refuses to run against the air.
	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/gdrive/connect", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("connect = %d", recorder.Code)
	}
	var connected map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &connected)
	authorize, _ := connected["authorize_url"].(string)
	state := strings.SplitN(strings.SplitN(authorize, "state=", 2)[1], "&", 2)[0]
	if recorder = adminRequest(t, server, http.MethodGet,
		"/api/admin/gdrive/callback?state="+state+"&code=auth-code", cookie, "", nil); recorder.Code != http.StatusFound {
		t.Fatalf("callback = %d", recorder.Code)
	}

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/gdrive/sync", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("sync = %d, body = %s", recorder.Code, recorder.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		recorder = adminRequest(t, server, http.MethodGet, "/api/admin/gdrive", cookie, "", nil)
		var status map[string]any
		_ = json.Unmarshal(recorder.Body.Bytes(), &status)
		if status["syncing"] == false {
			if count, _ := status["file_count"].(float64); count != 2 {
				t.Fatalf("file_count = %v, want 2 (%v)", status["file_count"], status)
			}
			if summary, _ := status["last_sync"].(string); !strings.Contains(summary, "新增 2") {
				t.Fatalf("summary = %q", summary)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sync never finished: %v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
