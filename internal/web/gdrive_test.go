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
	"github.com/es94111/vidora/internal/store"
)

// googleStub is a minimal OAuth + Drive surface for the route tests.
type googleStub struct {
	server   *httptest.Server
	mu       sync.Mutex
	codes    []string
	uploads  []googleUpload
	folders  []googleFolder
	expected int64
	received int64
	// tokenRejectStatus makes the token endpoint reject with this status and OAuth error code.
	tokenRejectStatus int
	tokenRejectCode   string
	// unauthorizedLeft makes this many Drive calls answer 401 before succeeding.
	unauthorizedLeft int
}

type googleFolder struct {
	ID      string
	Name    string
	Parents []string
}

type googleUpload struct {
	Name     string
	MimeType string
	Parents  []string
	Content  []byte
}

func newGoogleStub(t *testing.T) *googleStub {
	t.Helper()
	stub := &googleStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		stub.mu.Lock()
		stub.codes = append(stub.codes, r.PostForm.Get("code"))
		status, code := stub.tokenRejectStatus, stub.tokenRejectCode
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"access","refresh_token":"refresh","expires_in":3600}`))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"email":"owner@example.test"}`))
	})
	mux.HandleFunc("/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if stub.rejectUnauthorized(w) {
			return
		}
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"files":[]}`))
			return
		}
		var metadata struct {
			Name    string   `json:"name"`
			Parents []string `json:"parents"`
		}
		if err := json.NewDecoder(r.Body).Decode(&metadata); err != nil {
			http.Error(w, "invalid folder metadata", http.StatusBadRequest)
			return
		}
		id := "folder-1"
		if len(metadata.Parents) > 0 {
			switch {
			case strings.Contains(metadata.Name, "v1"):
				id = "folder-v1"
			case strings.Contains(metadata.Name, "v2"):
				id = "folder-v2"
			default:
				id = "folder-child"
			}
		}
		stub.mu.Lock()
		stub.folders = append(stub.folders, googleFolder{ID: id, Name: metadata.Name, Parents: metadata.Parents})
		stub.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
	})
	mux.HandleFunc("/upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		if stub.rejectUnauthorized(w) {
			return
		}
		var metadata struct {
			Name    string   `json:"name"`
			Parents []string `json:"parents"`
		}
		if err := json.NewDecoder(r.Body).Decode(&metadata); err != nil {
			http.Error(w, "invalid metadata", http.StatusBadRequest)
			return
		}
		stub.mu.Lock()
		stub.expected = parseInt64(r.Header.Get("X-Upload-Content-Length"))
		stub.received = 0
		stub.uploads = append(stub.uploads, googleUpload{
			Name: metadata.Name, MimeType: r.Header.Get("X-Upload-Content-Type"), Parents: metadata.Parents,
		})
		stub.mu.Unlock()
		w.Header().Set("Location", stub.server.URL+"/chunk")
	})
	mux.HandleFunc("/chunk", func(w http.ResponseWriter, r *http.Request) {
		if stub.rejectUnauthorized(w) {
			return
		}
		body, _ := io.ReadAll(r.Body)
		stub.mu.Lock()
		index := len(stub.uploads) - 1
		stub.uploads[index].Content = append(stub.uploads[index].Content, body...)
		stub.received += int64(len(body))
		done := stub.received >= stub.expected
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if !done {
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
// rejectUnauthorized answers 401 for the next unauthorizedLeft Drive calls.
func (s *googleStub) rejectUnauthorized(w http.ResponseWriter) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unauthorizedLeft <= 0 {
		return false
	}
	s.unauthorizedLeft--
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":{"code":401,"message":"Request had invalid authentication credentials."}}`))
	return true
}

func gdriveOptions(stub *googleStub, now func() time.Time) func(*Options) {
	return func(options *Options) {
		options.Store = store.New(options.DB)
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

func TestGDriveSyncCopiesLocalOriginalsAndSubtitles(t *testing.T) {
	stub := newGoogleStub(t)
	server, manager, _ := adminTestServerWith(t, gdriveOptions(stub, time.Now))
	cookie := signedIn(t, manager, adminTestStaff)
	ctx := context.Background()

	// Two videos with local originals plus one whose file is missing: the run
	// backs up both originals and the first video's subtitle, then skips the
	// missing original without failing.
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
	if _, err := server.db.ExecContext(ctx,
		"INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, translated_text) VALUES "+
			"('v1', 0, 0, 2000, '第一句原文在這裡。第二句原文在這裡。', '第一句翻譯在這裡。第二句翻譯在這裡。')"); err != nil {
		t.Fatalf("seed subtitle: %v", err)
	}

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
			progress, ok := status["progress"].(map[string]any)
			if !ok || progress["total"] != float64(3) || progress["completed"] != float64(3) || progress["uploaded"] != float64(3) {
				t.Fatalf("final progress = %v, want 3 completed uploads", status["progress"])
			}
			if count, _ := status["file_count"].(float64); count != 3 {
				t.Fatalf("file_count = %v, want 3 (%v)", status["file_count"], status)
			}
			if summary, _ := status["last_sync"].(string); !strings.Contains(summary, "新增 3") {
				t.Fatalf("summary = %q", summary)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sync never finished: %v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}

	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.uploads) != 3 {
		t.Fatalf("uploads = %+v, want original files and one subtitle", stub.uploads)
	}
	byName := make(map[string]googleUpload, len(stub.uploads))
	for _, upload := range stub.uploads {
		byName[upload.Name] = upload
		wantParent := "folder-v1"
		if upload.Name == "video.mp4" {
			wantParent = "folder-v2"
		}
		if len(upload.Parents) != 1 || upload.Parents[0] != wantParent {
			t.Errorf("%s parents = %v, want [%s]", upload.Name, upload.Parents, wantParent)
		}
	}
	if len(stub.folders) != 3 {
		t.Fatalf("created folders = %+v, want root plus one folder per video", stub.folders)
	}
	for _, folder := range stub.folders[1:] {
		if len(folder.Parents) != 1 || folder.Parents[0] != "folder-1" {
			t.Errorf("video folder %q parents = %v, want [folder-1]", folder.Name, folder.Parents)
		}
	}
	if got := string(byName["first.mp4"].Content); got != "first-content" {
		t.Errorf("first.mp4 content = %q", got)
	}
	if got := string(byName["video.mp4"].Content); got != "second-content" {
		t.Errorf("video.mp4 content = %q", got)
	}
	subtitle, ok := byName["first.vtt"]
	if !ok {
		t.Fatalf("subtitle upload missing: %v", byName)
	}
	// The backed-up subtitle obeys one sentence per cue (一句一段) like every
	// other download: the seeded paragraph becomes two cues.
	backup := string(subtitle.Content)
	if subtitle.MimeType != "text/vtt; charset=utf-8" {
		t.Errorf("subtitle upload = %+v", subtitle)
	}
	if got := strings.Count(backup, " --> "); got != 2 {
		t.Errorf("subtitle cues = %d, want 2:\n%s", got, backup)
	}
	for _, want := range []string{"第一句原文在這裡。", "第二句原文在這裡。"} {
		if !strings.Contains(backup, want) {
			t.Errorf("subtitle misses %q:\n%s", want, backup)
		}
	}
	if _, ok := byName["second.vtt"]; ok {
		t.Errorf("video without transcript got an empty subtitle: %+v", byName["second.vtt"])
	}
}


// The reported failure: a dead OAuth grant used to fail every queued file with
// 「Google 授權失敗（HTTP 400）」 and the panel kept offering only 備份／中斷連接.
// Now the run stops once with one clear error, the status asks for 重新授權 and
// another sync is refused with one message until the grant is refreshed.
func TestGDriveGrantDeathStopsSyncOnceAndRequestsReauth(t *testing.T) {
	stub := newGoogleStub(t)
	server, manager, _ := adminTestServerWith(t, gdriveOptions(stub, time.Now))
	cookie := signedIn(t, manager, adminTestStaff)
	ctx := context.Background()

	media := filepath.Join(server.dataDir, "media")
	if err := os.MkdirAll(media, 0o700); err != nil {
		t.Fatalf("media dir: %v", err)
	}
	if _, err := server.db.ExecContext(ctx,
		"INSERT INTO videos(id, title, translated_title, settings_json, created_at, owner, filename, media_key, media_size_bytes) "+
			"VALUES ('v1', '第一部', '', '{}', '2026-01-01T00:00:00.000000+00:00', 'owner@example.test', 'first.mp4', 'first.mp4', 12)"); err != nil {
		t.Fatalf("seed video: %v", err)
	}
	if err := os.WriteFile(filepath.Join(media, "first.mp4"), []byte("first-content"), 0o600); err != nil {
		t.Fatalf("write media: %v", err)
	}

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

	// Google revokes the grant mid-deployment: every Drive call answers 401 and
	// the forced refresh is rejected with invalid_grant.
	stub.mu.Lock()
	stub.unauthorizedLeft = 8
	stub.tokenRejectStatus = http.StatusBadRequest
	stub.tokenRejectCode = "invalid_grant"
	stub.mu.Unlock()

	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/gdrive/sync", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("sync = %d, body = %s", recorder.Code, recorder.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	var status map[string]any
	for {
		recorder = adminRequest(t, server, http.MethodGet, "/api/admin/gdrive", cookie, "", nil)
		status = map[string]any{}
		_ = json.Unmarshal(recorder.Body.Bytes(), &status)
		if status["syncing"] == false {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sync never finished: %v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if status["reauth_required"] != true || status["email"] != "owner@example.test" {
		t.Fatalf("status = %v, want reauth required with the account kept", status)
	}
	if summary, _ := status["last_sync"].(string); !strings.Contains(summary, "備份失敗：Google 授權已失效") {
		t.Fatalf("summary = %q, want one clear failure", summary)
	}
	if progress, _ := status["progress"].(map[string]any); progress["failed"] != float64(0) {
		t.Fatalf("progress = %v, want no per-file failures", progress)
	}

	// Another backup must be refused with the same single instruction.
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/gdrive/sync", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "重新授權") {
		t.Fatalf("second sync = %d, body = %s", recorder.Code, recorder.Body)
	}

	// Re-authorization through the same connect flow clears the flag.
	stub.mu.Lock()
	stub.tokenRejectStatus = 0
	stub.unauthorizedLeft = 0
	stub.mu.Unlock()
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/gdrive/connect", cookie, "application/json", map[string]any{})
	_ = json.Unmarshal(recorder.Body.Bytes(), &connected)
	authorize, _ = connected["authorize_url"].(string)
	state = strings.SplitN(strings.SplitN(authorize, "state=", 2)[1], "&", 2)[0]
	if recorder = adminRequest(t, server, http.MethodGet,
		"/api/admin/gdrive/callback?state="+state+"&code=auth-code-2", cookie, "", nil); recorder.Code != http.StatusFound {
		t.Fatalf("re-connect callback = %d", recorder.Code)
	}
	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/gdrive", cookie, "", nil)
	status = map[string]any{}
	_ = json.Unmarshal(recorder.Body.Bytes(), &status)
	if status["reauth_required"] != false || status["connected"] != true {
		t.Fatalf("after re-authorization = %v", status)
	}
}
