package gdrive

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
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

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// stubGoogle is the fake OAuth + Drive surface: token exchange, userinfo,
// folder lookup/create and resumable uploads with a 308/200 dance.
type stubGoogle struct {
	server *httptest.Server

	mu             sync.Mutex
	folderLookups  int
	folderCreated  int
	tokenGrants    []string
	authorizations []string
	chunks         []int
	deleteCalls    int
	failUpload     bool
	// tokenRejectStatus makes the token endpoint reject with this status and OAuth error code.
	tokenRejectStatus int
	tokenRejectCode   string
	// unauthorizedLeft makes this many Drive calls answer 401 before succeeding.
	unauthorizedLeft int
	expectedSize     int64
	received         int64
	uploadParents    [][]string
	uploadNames      []string
	uploadIDs        []string
	uploadStarts     int
	fileParents      map[string][]string
	deadParents      map[string]bool
}

func newStubGoogle(t *testing.T) *stubGoogle {
	t.Helper()
	stub := &stubGoogle{fileParents: make(map[string][]string), deadParents: make(map[string]bool)}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		stub.mu.Lock()
		stub.tokenGrants = append(stub.tokenGrants, r.PostForm.Get("grant_type"))
		status, code := stub.tokenRejectStatus, stub.tokenRejectCode
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600}`))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		stub.recordAuth(r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"email":"owner@example.test"}`))
	})
	mux.HandleFunc("/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		stub.recordAuth(r)
		if stub.rejectUnauthorized(w) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			if strings.Contains(r.URL.Query().Get("q"), " in parents") {
				_, _ = w.Write([]byte(`{"files":[]}`))
				return
			}
			stub.mu.Lock()
			stub.folderLookups++
			first := stub.folderLookups == 1
			stub.mu.Unlock()
			if first {
				_, _ = w.Write([]byte(`{"files":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"files":[{"id":"folder-1"}]}`))
		case http.MethodPost:
			var metadata struct {
				Parents []string `json:"parents"`
			}
			if err := json.NewDecoder(r.Body).Decode(&metadata); err != nil {
				http.Error(w, "invalid folder metadata", http.StatusBadRequest)
				return
			}
			stub.mu.Lock()
			deadParent := len(metadata.Parents) > 0 && stub.deadParents[metadata.Parents[0]]
			if !deadParent {
				stub.folderCreated++
			}
			stub.mu.Unlock()
			if deadParent {
				w.WriteHeader(http.StatusNotFound)
				_, _ = fmt.Fprintf(w, `{"error":{"code":404,"message":"File not found: %s"}}`, metadata.Parents[0])
				return
			}
			id := "folder-1"
			if len(metadata.Parents) > 0 {
				id = "folder-child"
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
		case http.MethodDelete:
			stub.mu.Lock()
			stub.deleteCalls++
			stub.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("/upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		stub.recordAuth(r)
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
		stub.expectedSize = parseInt(r.Header.Get("X-Upload-Content-Length"))
		stub.received = 0
		stub.uploadParents = append(stub.uploadParents, metadata.Parents)
		stub.uploadNames = append(stub.uploadNames, metadata.Name)
		stub.uploadStarts++
		uploadID := fmt.Sprintf("file-%d", stub.uploadStarts)
		stub.uploadIDs = append(stub.uploadIDs, uploadID)
		stub.fileParents[uploadID] = append([]string(nil), metadata.Parents...)
		stub.mu.Unlock()
		w.Header().Set("Location", stub.server.URL+"/chunk")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/drive/v3/files/", func(w http.ResponseWriter, r *http.Request) {
		stub.recordAuth(r)
		fileID := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
		stub.mu.Lock()
		defer stub.mu.Unlock()
		if _, known := stub.fileParents[fileID]; !known {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"error":{"code":404,"message":"File not found: %s"}}`, fileID)
			return
		}
		switch r.Method {
		case http.MethodDelete:
			delete(stub.fileParents, fileID)
			stub.deleteCalls++
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string][]string{"parents": stub.fileParents[fileID]})
		case http.MethodPatch:
			parents := stub.fileParents[fileID]
			for _, parent := range strings.Split(r.URL.Query().Get("removeParents"), ",") {
				if parent == "" {
					continue
				}
				for i, existing := range parents {
					if existing == parent {
						parents = append(parents[:i], parents[i+1:]...)
						break
					}
				}
			}
			if added := r.URL.Query().Get("addParents"); added != "" {
				parents = append(parents, added)
			}
			stub.fileParents[fileID] = parents
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/chunk", func(w http.ResponseWriter, r *http.Request) {
		stub.recordAuth(r)
		if stub.rejectUnauthorized(w) {
			return
		}
		body, _ := io.ReadAll(r.Body)
		stub.mu.Lock()
		stub.chunks = append(stub.chunks, len(body))
		stub.received += int64(len(body))
		failed := stub.failUpload
		done := stub.received >= stub.expectedSize
		uploadID := stub.uploadIDs[len(stub.uploadIDs)-1]
		stub.mu.Unlock()
		if failed {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !done {
			w.WriteHeader(http.StatusPermanentRedirect)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": uploadID})
	})
	stub.server = httptest.NewServer(mux)
	t.Cleanup(stub.server.Close)
	return stub
}

func parseInt(value string) int64 {
	total := int64(0)
	for _, char := range value {
		if char < '0' || char > '9' {
			continue
		}
		total = total*10 + int64(char-'0')
	}
	return total
}

func (s *stubGoogle) recordAuth(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authorizations = append(s.authorizations, r.Header.Get("Authorization"))
}

// rejectUnauthorized answers 401 for the next unauthorizedLeft Drive calls.
func (s *stubGoogle) rejectUnauthorized(w http.ResponseWriter) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unauthorizedLeft <= 0 {
		return false
	}
	s.unauthorizedLeft--
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":{"code":401,"message":"Request had invalid authentication credentials.","status":"UNAUTHORIZED"}}`))
	return true
}

// testService wires a Service against the stub with a transforming cipher so
// tests can prove the tokens are sealed, not stored in the clear.
func testService(t *testing.T, stub *stubGoogle) (*Service, func() time.Time) {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("5a", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	seal := func(plain string) (string, error) {
		return "SEALED(" + base64.StdEncoding.EncodeToString([]byte(plain)) + ")", nil
	}
	open := func(ciphertext string) (string, error) {
		trimmed := strings.TrimSuffix(strings.TrimPrefix(ciphertext, "SEALED("), ")")
		decoded, err := base64.StdEncoding.DecodeString(trimmed)
		return string(decoded), err
	}
	clock := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	service := New(handle, "client-id", "client-secret", seal, open)
	service.HTTP = stub.server.Client()
	service.Endpoints = Endpoints{
		Auth: stub.server.URL + "/auth", Token: stub.server.URL + "/token",
		API: stub.server.URL + "/drive/v3", Upload: stub.server.URL + "/upload/drive/v3",
		UserInfo: stub.server.URL + "/userinfo",
	}
	service.Now = func() time.Time { return clock }
	return service, func() time.Time { return clock }
}

func TestBeginConnectBuildsConsentURL(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	target, err := service.BeginConnect(context.Background(), "https://vidora.test/api/admin/gdrive/callback")
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	for _, want := range []string{stub.server.URL + "/auth?", "client_id=client-id", "scope=", "state=",
		"redirect_uri=https%3A%2F%2Fvidora.test%2Fapi%2Fadmin%2Fgdrive%2Fcallback", "access_type=offline", "prompt=consent"} {
		if !strings.Contains(target, want) {
			t.Fatalf("authorize url %q misses %q", target, want)
		}
	}
	if !strings.Contains(target, "drive.file") {
		t.Fatalf("authorize url %q misses the drive.file scope", target)
	}
}

func TestConnectSealsTokensAndCreatesFolder(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	authorize, err := service.BeginConnect(ctx, "https://vidora.test/api/admin/gdrive/callback")
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	state := authorize[strings.Index(authorize, "state=")+6:]
	if index := strings.Index(state, "&"); index >= 0 {
		state = state[:index]
	}
	status, err := service.Connect(ctx, state, "auth-code", "https://vidora.test/api/admin/gdrive/callback")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if !status.Connected || status.Email != "owner@example.test" || status.FolderID != "folder-1" {
		t.Fatalf("status = %+v", status)
	}
	if stub.folderCreated != 1 {
		t.Fatalf("folder created = %d, want 1", stub.folderCreated)
	}
	var payload string
	if err := handleOf(service).QueryRowContext(ctx,
		"SELECT payload FROM gdrive_settings WHERE id = 1").Scan(&payload); err != nil {
		t.Fatalf("read payload: %v", err)
	}
	if !strings.Contains(payload, "SEALED(") || strings.Contains(payload, "refresh-token") {
		t.Fatalf("tokens must be stored sealed: %s", payload)
	}
	// The state is single-use.
	if _, err := service.Connect(ctx, state, "auth-code", "https://vidora.test/api/admin/gdrive/callback"); err == nil {
		t.Fatal("a consumed state must not connect twice")
	}
}

func TestConnectRejectsUnknownState(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	if _, err := service.Connect(context.Background(), "forged", "auth-code", "https://x/"); err == nil {
		t.Fatal("an unknown state must be refused")
	}
	if len(stub.tokenGrants) != 0 {
		t.Fatalf("no token exchange may happen for a forged state: %v", stub.tokenGrants)
	}
}

func TestExpiredTokensRefreshBeforeUse(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	if _, err := service.BeginConnect(ctx, "https://x/callback"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "stale", RefreshToken: "refresh-token", ExpiresAt: clock().Add(-time.Hour),
	}))}
	mustSeed(t, ctx, service, stored)
	folderID, err := service.FindOrCreateFolder(ctx, DefaultFolderName)
	if err != nil || folderID != "folder-1" {
		t.Fatalf("folder = %q, %v", folderID, err)
	}
	if len(stub.tokenGrants) != 1 || stub.tokenGrants[0] != "refresh_token" {
		t.Fatalf("grants = %v, want one refresh_token", stub.tokenGrants)
	}
	if got := stub.authorizations[len(stub.authorizations)-1]; got != "Bearer access-token" {
		t.Fatalf("authorization = %q", got)
	}
}

func TestResumableUploadChunksAndFinishes(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	service.ChunkBytes = 4
	if _, err := service.ConnectSeeded(context.Background()); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	blob := strings.Repeat("a", 10)
	id, err := service.UploadFile(context.Background(), "folder-1", "clip.mp4", "video/mp4", int64(len(blob)),
		func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(blob)), nil })
	if err != nil || id != "file-1" {
		t.Fatalf("upload = %q, %v", id, err)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.chunks) != 3 || stub.chunks[0] != 4 || stub.chunks[1] != 4 || stub.chunks[2] != 2 {
		t.Fatalf("chunks = %v, want [4 4 2]", stub.chunks)
	}
	if len(stub.uploadParents) != 1 || len(stub.uploadParents[0]) != 1 || stub.uploadParents[0][0] != "folder-1" {
		t.Fatalf("upload parents = %v, want [folder-1]", stub.uploadParents)
	}
	if len(stub.uploadNames) != 1 || stub.uploadNames[0] != "clip.mp4" {
		t.Fatalf("upload names = %v, want [clip.mp4]", stub.uploadNames)
	}
}

func TestSyncSkipsUnchangedUploadsAndRecordsFailures(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	if _, err := service.ConnectSeeded(ctx); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	root := t.TempDir()
	writeFile := func(name, body string) SyncFile {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return SyncFile{MediaKey: name, VideoID: "video-" + name, Name: name, Path: path, Size: int64(len(body))}
	}
	first := writeFile("first.mp4", "first")
	second := writeFile("second.mp4", "second-content")

	var progressUpdates []SyncProgress
	report, err := service.Sync(ctx, []SyncFile{first, second}, func(report SyncReport) {
		progressUpdates = append(progressUpdates, report.Progress)
	})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if report.Uploaded != 2 || report.Failed != 0 {
		t.Fatalf("report = %+v", report)
	}
	if report.Progress.Total != 2 || report.Progress.Completed != 2 || report.Progress.Uploaded != 2 {
		t.Fatalf("final progress = %+v, want 2 completed uploads", report.Progress)
	}
	chunkProgressReported := false
	for _, update := range progressUpdates {
		if update.CurrentFile != "" && update.CurrentFileBytes > 0 && update.CurrentBytes > 0 {
			chunkProgressReported = true
			break
		}
	}
	if !chunkProgressReported {
		t.Fatalf("progress updates did not report upload bytes: %+v", progressUpdates)
	}
	again, err := service.Sync(ctx, []SyncFile{first, second}, nil)
	if err != nil {
		t.Fatalf("resync: %v", err)
	}
	if again.Skipped != 2 || again.Uploaded != 0 {
		t.Fatalf("unchanged files must be skipped: %+v", again)
	}
	// A changed size re-uploads; a failed upload is recorded and never aborts.
	third := writeFile("third.mp4", "third")
	stub.mu.Lock()
	stub.failUpload = true
	stub.mu.Unlock()
	final, err := service.Sync(ctx, []SyncFile{third}, nil)
	if err != nil {
		t.Fatalf("failed sync must not abort: %v", err)
	}
	if final.Failed != 1 || len(final.Errors) != 1 {
		t.Fatalf("failure report = %+v", final)
	}
	var status, message string
	if err := handleOf(service).QueryRowContext(ctx,
		"SELECT status, error FROM gdrive_media WHERE media_key = 'third.mp4'").Scan(&status, &message); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if status != "failed" || message == "" {
		t.Fatalf("row = %q %q", status, message)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.deleteCalls != 0 {
		t.Fatal("a backup must never delete from Drive")
	}
}

func TestSyncMovesExistingFlatBackupIntoVideoFolder(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	if _, err := service.ConnectSeeded(ctx); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	file := SyncFile{
		MediaKey: "video-1", VideoID: "video-1", Name: "clip.mp4",
		Content: []byte("video content"), ContentType: "video/mp4", Size: int64(len("video content")),
	}
	first, err := service.Sync(ctx, []SyncFile{file}, nil)
	if err != nil || first.Uploaded != 1 {
		t.Fatalf("initial flat backup = %+v, %v", first, err)
	}
	file.FolderName = "clip-video-1"
	migrated, err := service.Sync(ctx, []SyncFile{file}, nil)
	if err != nil || migrated.Skipped != 1 || migrated.Failed != 0 {
		t.Fatalf("move existing backup = %+v, %v", migrated, err)
	}

	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.uploadStarts != 1 {
		t.Fatalf("uploads = %d, want existing backup moved without reupload", stub.uploadStarts)
	}
	if got := stub.fileParents[stub.uploadIDs[0]]; len(got) != 1 || got[0] != "folder-child" {
		t.Fatalf("existing file parents = %v, want [folder-child]", got)
	}
}

func TestSyncReuploadsSameSizeSubtitleWhenContentChanges(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	if _, err := service.ConnectSeeded(ctx); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	file := SyncFile{
		MediaKey: "caption:video-1", VideoID: "video-1", Name: "clip.vtt",
		Content: []byte("subtitle A"), ContentType: "text/vtt; charset=utf-8", Size: int64(len("subtitle A")),
	}
	first, err := service.Sync(ctx, []SyncFile{file}, nil)
	if err != nil || first.Uploaded != 1 {
		t.Fatalf("first sync = %+v, %v", first, err)
	}
	unchanged, err := service.Sync(ctx, []SyncFile{file}, nil)
	if err != nil || unchanged.Skipped != 1 {
		t.Fatalf("unchanged sync = %+v, %v", unchanged, err)
	}

	file.Content = []byte("subtitle B")
	if int64(len(file.Content)) != file.Size {
		t.Fatal("test subtitles must have the same size")
	}
	updated, err := service.Sync(ctx, []SyncFile{file}, nil)
	if err != nil || updated.Uploaded != 1 || updated.Skipped != 0 {
		t.Fatalf("updated sync = %+v, %v", updated, err)
	}
	digest := sha256.Sum256(file.Content)
	var checksum string
	if err := handleOf(service).QueryRowContext(ctx,
		"SELECT checksum FROM gdrive_media WHERE media_key = ?", file.MediaKey).Scan(&checksum); err != nil {
		t.Fatalf("read checksum: %v", err)
	}
	if checksum != hex.EncodeToString(digest[:]) {
		t.Fatalf("checksum = %q, want %q", checksum, hex.EncodeToString(digest[:]))
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.uploadStarts != 2 {
		t.Fatalf("upload starts = %d, want 2", stub.uploadStarts)
	}
}

func TestSyncRecreatesBackupFolderWhenRememberedRootVanishes(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	// The registry remembers a backup folder Drive no longer knows: the run
	// must mint a fresh root and keep uploading instead of failing every file.
	stub.mu.Lock()
	stub.deadParents["ghost-folder"] = true
	stub.mu.Unlock()
	mustSeed(t, ctx, service, settings{
		Email: "owner@example.test", FolderID: "ghost-folder",
		Tokens: mustSeal(t, service, tokensJSON(Tokens{
			AccessToken: "access-token", RefreshToken: "refresh-token", ExpiresAt: clock().Add(time.Hour),
		})),
	})

	file := SyncFile{
		MediaKey: "video-1", VideoID: "video-1", FolderName: "clip-video-1", Name: "clip.mp4",
		Content: []byte("video content"), ContentType: "video/mp4", Size: int64(len("video content")),
	}
	report, err := service.Sync(ctx, []SyncFile{file}, nil)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if report.Uploaded != 1 || report.Failed != 0 {
		t.Fatalf("report = %+v, want one healed upload", report)
	}
	status, err := service.Status(ctx)
	if err != nil || status.FolderID != "folder-1" {
		t.Fatalf("backup folder = %q, %v; want the recreated root", status.FolderID, err)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if parents := stub.fileParents[stub.uploadIDs[0]]; len(parents) != 1 || parents[0] != "folder-child" {
		t.Fatalf("upload parents = %v, want [folder-child]", parents)
	}
}

func TestSyncReuploadsWhenRememberedDriveCopyVanishes(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	if _, err := service.ConnectSeeded(ctx); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	file := SyncFile{
		MediaKey: "video-1", VideoID: "video-1", FolderName: "clip-video-1", Name: "clip.mp4",
		Content: []byte("video content"), ContentType: "video/mp4", Size: int64(len("video content")),
	}
	first, err := service.Sync(ctx, []SyncFile{file}, nil)
	if err != nil || first.Uploaded != 1 {
		t.Fatalf("initial backup = %+v, %v", first, err)
	}
	stub.mu.Lock()
	delete(stub.fileParents, stub.uploadIDs[0]) // the cloud copy is gone
	stub.mu.Unlock()

	second, err := service.Sync(ctx, []SyncFile{file}, nil)
	if err != nil || second.Uploaded != 1 || second.Failed != 0 {
		t.Fatalf("vanished copy must re-upload = %+v, %v", second, err)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.uploadStarts != 2 {
		t.Fatalf("uploads = %d, want the vanished copy re-uploaded", stub.uploadStarts)
	}
}

func TestDriveAPIErrorCarriesGoogleReason(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stub.mu.Lock()
	stub.deadParents["ghost-folder"] = true
	stub.mu.Unlock()
	mustSeed(t, ctx, service, settings{
		Email: "owner@example.test",
		Tokens: mustSeal(t, service, tokensJSON(Tokens{
			AccessToken: "access-token", ExpiresAt: clock().Add(time.Hour),
		})),
	})
	_, err := service.FindOrCreateChildFolder(ctx, "ghost-folder", "clip-video-1")
	if err == nil {
		t.Fatal("creating a folder under a vanished parent must fail")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("error = %v, want a typed HTTP 404", err)
	}
	if !strings.Contains(err.Error(), "HTTP 404") || !strings.Contains(err.Error(), "File not found") {
		t.Fatalf("message = %q, want the status and Google's reason", err)
	}
}

func TestDisconnectClearsTokensKeepsRegistry(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	if _, err := service.ConnectSeeded(ctx); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	if err := service.recordFileForTest(ctx); err != nil {
		t.Fatalf("seed row: %v", err)
	}
	if err := service.Disconnect(ctx); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Connected || status.Email != "" {
		t.Fatalf("status after disconnect = %+v", status)
	}
	if status.FileCount != 1 {
		t.Fatalf("registry must survive a disconnect: %+v", status)
	}
}

// ---- test helpers on the service -------------------------------------------

// mustSeed writes the single settings row or fails the test.
func mustSeed(t *testing.T, ctx context.Context, service *Service, stored settings) {
	t.Helper()
	if err := service.saveSettings(ctx, stored); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// syncWithMidRunDisconnect runs one backup whose admin disconnects through the
// API while the first file is in flight, and returns the run's outcome.
func syncWithMidRunDisconnect(t *testing.T, service *Service, files []SyncFile) (SyncReport, error) {
	t.Helper()
	disconnected := false
	return service.Sync(context.Background(), files, func(SyncReport) {
		if !disconnected {
			disconnected = true
			if err := service.Disconnect(context.Background()); err != nil {
				t.Errorf("disconnect: %v", err)
			}
		}
	})
}

func stateFrom(authorize string) string {
	return strings.SplitN(strings.SplitN(authorize, "state=", 2)[1], "&", 2)[0]
}

func handleOf(service *Service) *sql.DB { return service.Handle }

func mustSeal(t *testing.T, service *Service, plain string) string {
	t.Helper()
	sealed, err := service.Seal(plain)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	return sealed
}

// ConnectSeeded drives the full connect once against the stub.
func (s *Service) ConnectSeeded(ctx context.Context) (Status, error) {
	authorize, err := s.BeginConnect(ctx, "https://x/callback")
	if err != nil {
		return Status{}, err
	}
	state := authorize[strings.Index(authorize, "state=")+6:]
	if index := strings.Index(state, "&"); index >= 0 {
		state = state[:index]
	}
	return s.Connect(ctx, state, "auth-code", "https://x/callback")
}

// recordFileForTest seeds one synced registry row.
func (s *Service) recordFileForTest(ctx context.Context) error {
	s.recordFile(ctx, SyncFile{MediaKey: "seed.mp4", VideoID: "video-1", Name: "seed.mp4", Size: 1},
		"file-seed", "synced", s.now().Format(time.RFC3339), "")
	return nil
}

func TestDeadRefreshGrantMarksReauthRequired(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stub.tokenRejectStatus = http.StatusBadRequest
	stub.tokenRejectCode = "invalid_grant"
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "stale", RefreshToken: "dead-refresh", ExpiresAt: clock().Add(-time.Hour),
	})), Email: "owner@example.test", FolderID: "folder-1"}
	mustSeed(t, ctx, service, stored)

	if _, err := service.bearerToken(ctx, false); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("err = %v, want ErrReauthRequired", err)
	}

	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !status.ReauthRequired || status.Email != "owner@example.test" || status.FolderID != "folder-1" {
		t.Fatalf("status = %+v, want reauth required with the account kept", status)
	}
	var payload string
	if err := handleOf(service).QueryRowContext(ctx,
		"SELECT payload FROM gdrive_settings WHERE id = 1").Scan(&payload); err != nil {
		t.Fatalf("read payload: %v", err)
	}
	if strings.Contains(payload, "SEALED(") || !strings.Contains(payload, `"needs_reauth":true`) {
		t.Fatalf("dead tokens must be dropped and the flag kept: %s", payload)
	}
}

func TestTransientRefreshFailureKeepsConnection(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stub.tokenRejectStatus = http.StatusInternalServerError
	stub.tokenRejectCode = "server_error"
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "stale", RefreshToken: "refresh-token", ExpiresAt: clock().Add(-time.Hour),
	})), Email: "owner@example.test", FolderID: "folder-1"}
	mustSeed(t, ctx, service, stored)

	_, err := service.bearerToken(ctx, false)
	if err == nil || errors.Is(err, ErrReauthRequired) {
		t.Fatalf("err = %v, want a transient failure that keeps the connection", err)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.ReauthRequired || !status.Connected {
		t.Fatalf("status = %+v, want the connection kept", status)
	}
}

func TestExpiredGrantWithoutRefreshTokenMarksReauth(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "stale", ExpiresAt: clock().Add(-time.Hour),
	})), Email: "owner@example.test"}
	mustSeed(t, ctx, service, stored)

	if _, err := service.bearerToken(ctx, false); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("err = %v, want ErrReauthRequired", err)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !status.ReauthRequired {
		t.Fatalf("status = %+v, want reauth required", status)
	}
	if len(stub.tokenGrants) != 0 {
		t.Fatalf("no token exchange without a refresh token: %v", stub.tokenGrants)
	}
}

func TestConnectClearsReauthFlag(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	mustSeed(t, ctx, service, settings{
		NeedsReauth: true, Email: "owner@example.test", FolderID: "folder-old",
	})
	authorize, err := service.BeginConnect(ctx, "https://x/callback")
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	state := stateFrom(authorize)

	status, err := service.Connect(ctx, state, "auth-code", "https://x/callback")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if status.ReauthRequired || !status.Connected || status.FolderID != "folder-1" {
		t.Fatalf("status = %+v, want a fresh connection without the flag", status)
	}
}

func TestDisconnectClearsReauthFlag(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	mustSeed(t, ctx, service, settings{
		NeedsReauth: true, Email: "owner@example.test", FolderID: "folder-1",
	})
	if err := service.Disconnect(ctx); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.ReauthRequired || status.Connected || status.Email != "" {
		t.Fatalf("status = %+v, want a clean disconnect", status)
	}
}

func TestSyncRefusesOnceWhenReauthRequired(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	mustSeed(t, ctx, service, settings{
		NeedsReauth: true, Email: "owner@example.test", FolderID: "folder-1",
	})
	files := []SyncFile{
		{MediaKey: "a.mp4", FolderName: "第一部", Name: "a.mp4", Path: "a.mp4", Size: 1},
		{MediaKey: "b.mp4", FolderName: "第二部", Name: "b.mp4", Path: "b.mp4", Size: 1},
	}
	report, err := service.Sync(ctx, files, nil)
	if !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("err = %v, want ErrReauthRequired", err)
	}
	if report.Failed != 0 || len(report.Errors) != 0 {
		t.Fatalf("report = %+v, want one clear refusal without per-file failures", report)
	}
	if len(stub.authorizations) != 0 {
		t.Fatalf("no Google call may happen while reauth is required: %v", stub.authorizations)
	}
}

func TestSyncAbortsOnceWhenGrantDiesMidRun(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stub.unauthorizedLeft = 8
	stub.tokenRejectStatus = http.StatusBadRequest
	stub.tokenRejectCode = "invalid_grant"
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "stale", RefreshToken: "dead-refresh", ExpiresAt: clock().Add(-time.Hour),
	})), Email: "owner@example.test", FolderID: "folder-1"}
	mustSeed(t, ctx, service, stored)
	files := []SyncFile{
		{MediaKey: "a.mp4", FolderName: "第一部", Name: "a.mp4", Path: "a.mp4", Size: 1},
		{MediaKey: "b.mp4", FolderName: "第二部", Name: "b.mp4", Path: "b.mp4", Size: 1},
	}

	report, err := service.Sync(ctx, files, nil)
	if !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("err = %v, want ErrReauthRequired", err)
	}
	if report.Failed != 0 || report.Uploaded != 0 {
		t.Fatalf("report = %+v, want the run aborted once without per-file failures", report)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !status.ReauthRequired {
		t.Fatalf("status = %+v, want reauth required", status)
	}
}

func TestDoForcesRefreshAfterUnauthorized(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stub.unauthorizedLeft = 1
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "revoked-but-fresh", RefreshToken: "refresh-token", ExpiresAt: clock().Add(time.Hour),
	})), Email: "owner@example.test"}
	mustSeed(t, ctx, service, stored)

	folderID, err := service.FindOrCreateFolder(ctx, DefaultFolderName)
	if err != nil || folderID != "folder-1" {
		t.Fatalf("folder = %q, %v", folderID, err)
	}
	if len(stub.tokenGrants) != 1 || stub.tokenGrants[0] != "refresh_token" {
		t.Fatalf("grants = %v, want one forced refresh", stub.tokenGrants)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.ReauthRequired {
		t.Fatalf("status = %+v, a recovered 401 must not mark the connection", status)
	}
}

func TestDoMarksReauthWhenFreshTokenStillRefused(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stub.unauthorizedLeft = 4
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "refused", RefreshToken: "refresh-token", ExpiresAt: clock().Add(time.Hour),
	})), Email: "owner@example.test"}
	mustSeed(t, ctx, service, stored)

	if _, err := service.FindOrCreateFolder(ctx, DefaultFolderName); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("err = %v, want ErrReauthRequired", err)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !status.ReauthRequired {
		t.Fatalf("status = %+v, want reauth required", status)
	}
}

func TestNonGrantTokenRejectionKeepsConnection(t *testing.T) {
	// A broken client configuration or a malformed request is not a dead grant:
	// the error surfaces with Google's own code and the stored grant survives.
	for _, code := range []string{"invalid_request", "invalid_client", "unauthorized_client"} {
		t.Run(code, func(t *testing.T) {
			stub := newStubGoogle(t)
			service, clock := testService(t, stub)
			ctx := context.Background()
			stub.tokenRejectStatus = http.StatusBadRequest
			stub.tokenRejectCode = code
			stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
				AccessToken: "stale", RefreshToken: "refresh-token", ExpiresAt: clock().Add(-time.Hour),
			})), Email: "owner@example.test", FolderID: "folder-1"}
			mustSeed(t, ctx, service, stored)

			_, err := service.bearerToken(ctx, false)
			var authErr *AuthError
			if !errors.As(err, &authErr) || !strings.Contains(err.Error(), code) {
				t.Fatalf("err = %v, want the typed rejection carrying %s", err, code)
			}
			status, statusErr := service.Status(ctx)
			if statusErr != nil {
				t.Fatalf("status: %v", statusErr)
			}
			if status.ReauthRequired || !status.Connected {
				t.Fatalf("status = %+v, %s must not destroy the grant", status, code)
			}
		})
	}
}

func TestSyncResumesSkippingAfterReauth(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "fresh", RefreshToken: "refresh-token", ExpiresAt: clock().Add(time.Hour),
	})), Email: "owner@example.test", FolderID: "folder-1"}
	mustSeed(t, ctx, service, stored)
	a := SyncFile{MediaKey: "a.mp4", FolderName: "第一部", Name: "a.mp4", Content: []byte("aaaaaaa"), Size: 7}
	b := SyncFile{MediaKey: "b.mp4", FolderName: "第二部", Name: "b.mp4", Content: []byte("bbbbbbb"), Size: 7}

	// Run 1 backs the first file up while the grant lives.
	report, err := service.Sync(ctx, []SyncFile{a}, nil)
	if err != nil || report.Uploaded != 1 {
		t.Fatalf("run 1 = %+v, %v, want one upload", report, err)
	}

	// The grant dies; the second run stops once without touching the registry.
	stub.unauthorizedLeft = 8
	stub.tokenRejectStatus = http.StatusBadRequest
	stub.tokenRejectCode = "invalid_grant"
	report, err = service.Sync(ctx, []SyncFile{a, b}, nil)
	if !errors.Is(err, ErrReauthRequired) || report.Failed != 0 {
		t.Fatalf("run 2 = %+v, %v, want one clear refusal", report, err)
	}

	// Re-authorization through the consent flow clears the flag …
	stub.tokenRejectStatus = 0
	stub.unauthorizedLeft = 0
	authorize, err := service.BeginConnect(ctx, "https://x/callback")
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	state := stateFrom(authorize)
	if _, err := service.Connect(ctx, state, "auth-code", "https://x/callback"); err != nil {
		t.Fatalf("reconnect: %v", err)
	}

	// … and the next run resumes: the backed-up file is skipped, the rest uploads.
	report, err = service.Sync(ctx, []SyncFile{a, b}, nil)
	if err != nil || report.Skipped != 1 || report.Uploaded != 1 {
		t.Fatalf("run 3 = %+v, %v, want 1 skipped and 1 uploaded", report, err)
	}
}

func TestConnectRefusedWhileSyncing(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	if err := service.BeginSync(ctx, 1); err != nil {
		t.Fatalf("begin sync: %v", err)
	}
	if _, err := service.BeginConnect(ctx, "https://x/callback"); !errors.Is(err, ErrSyncRunning) {
		t.Fatalf("begin connect = %v, want ErrSyncRunning", err)
	}
	mustSeed(t, ctx, service, settings{ConnectKey: "pending", ConnectDue: service.now().Add(time.Minute), Syncing: true})
	if _, err := service.Connect(ctx, "pending", "auth-code", "https://x/callback"); !errors.Is(err, ErrSyncRunning) {
		t.Fatalf("connect = %v, want ErrSyncRunning", err)
	}
	if len(stub.tokenGrants) != 0 {
		t.Fatalf("no token exchange may happen while a backup runs: %v", stub.tokenGrants)
	}
}

func TestSyncAbortsOnceOnClientConfigErrors(t *testing.T) {
	// Neither a client-configuration rejection nor a token-endpoint outage may
	// destroy the grant, but both must stop the run once instead of failing
	// every remaining file.
	for _, code := range []string{"invalid_client", "server_error"} {
		t.Run(code, func(t *testing.T) {
			stub := newStubGoogle(t)
			service, clock := testService(t, stub)
			ctx := context.Background()
			stub.tokenRejectStatus = http.StatusBadRequest
			if code == "server_error" {
				stub.tokenRejectStatus = http.StatusInternalServerError
			}
			stub.tokenRejectCode = code
			stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
				AccessToken: "stale", RefreshToken: "refresh-token", ExpiresAt: clock().Add(-time.Hour),
			})), Email: "owner@example.test", FolderID: "folder-1"}
			mustSeed(t, ctx, service, stored)
			files := []SyncFile{
				{MediaKey: "a.mp4", FolderName: "第一部", Name: "a.mp4", Content: []byte("aaaaaaa"), Size: 7},
				{MediaKey: "b.mp4", FolderName: "第二部", Name: "b.mp4", Content: []byte("bbbbbbb"), Size: 7},
			}

			report, err := service.Sync(ctx, files, nil)
			if err == nil || !strings.Contains(err.Error(), code) || report.Failed != 0 || len(report.Errors) != 0 {
				t.Fatalf("run = %+v, %v, want one clear %s failure without per-file noise", report, err, code)
			}
			status, statusErr := service.Status(ctx)
			if statusErr != nil {
				t.Fatalf("status: %v", statusErr)
			}
			if status.ReauthRequired || !status.Connected {
				t.Fatalf("status = %+v, %s must not destroy the grant", status, code)
			}
		})
	}
}

func TestSyncAbortsOnceWhenDisconnectedMidRun(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "fresh", RefreshToken: "refresh-token", ExpiresAt: clock().Add(time.Hour),
	})), Email: "owner@example.test", FolderID: "folder-1"}
	mustSeed(t, ctx, service, stored)
	files := []SyncFile{
		{MediaKey: "a.mp4", FolderName: "第一部", Name: "a.mp4", Content: []byte("aaaaaaa"), Size: 7},
		{MediaKey: "b.mp4", FolderName: "第二部", Name: "b.mp4", Content: []byte("bbbbbbb"), Size: 7},
	}
	// An admin disconnects through the API while the run is in flight.
	report, err := syncWithMidRunDisconnect(t, service, files)
	if !errors.Is(err, ErrNotConnected) || report.Failed != 0 || len(report.Errors) != 0 {
		t.Fatalf("run = %+v, %v, want one clear refusal without per-file failures", report, err)
	}
}

func TestFinishSyncAfterDisconnectRecordsAbortNotFailure(t *testing.T) {
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stub.tokenRejectStatus = http.StatusBadRequest
	stub.tokenRejectCode = "invalid_grant"
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "stale", RefreshToken: "dead-refresh", ExpiresAt: clock().Add(-time.Hour),
	})), Email: "owner@example.test", FolderID: "folder-1"}
	mustSeed(t, ctx, service, stored)
	report, runErr := service.Sync(ctx, []SyncFile{
		{MediaKey: "a.mp4", FolderName: "第一部", Name: "a.mp4", Content: []byte("aaaaaaa"), Size: 7},
	}, nil)
	if !errors.Is(runErr, ErrReauthRequired) {
		t.Fatalf("run = %v, want ErrReauthRequired", runErr)
	}
	// The admin cleans up before the run's summary lands: the recorded summary
	// must not claim a state the row no longer holds.
	if err := service.Disconnect(ctx); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if err := service.FinishSync(ctx, report, runErr); err != nil {
		t.Fatalf("finish: %v", err)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.LastSync != "備份中止：當時的 Google 授權已失效。" {
		t.Fatalf("last sync = %q, want the abort wording", status.LastSync)
	}
	if status.ReauthRequired || status.Connected {
		t.Fatalf("status = %+v, want a clean disconnect", status)
	}
}

func TestSyncAbortsOnceWhenTokenEndpointUnreachable(t *testing.T) {
	// The token endpoint cannot be reached at all: auth cannot refresh, so the
	// run stops once instead of failing every remaining file, and the outage
	// must not be recorded as a dead grant.
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	service.Endpoints.Token = "http://127.0.0.1:1/token"
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "stale", RefreshToken: "refresh-token", ExpiresAt: clock().Add(-time.Hour),
	})), Email: "owner@example.test", FolderID: "folder-1"}
	mustSeed(t, ctx, service, stored)
	files := []SyncFile{
		{MediaKey: "a.mp4", FolderName: "第一部", Name: "a.mp4", Content: []byte("aaaaaaa"), Size: 7},
		{MediaKey: "b.mp4", FolderName: "第二部", Name: "b.mp4", Content: []byte("bbbbbbb"), Size: 7},
	}

	report, err := service.Sync(ctx, files, nil)
	if !errors.Is(err, ErrTokenUnreachable) || report.Failed != 0 || len(report.Errors) != 0 {
		t.Fatalf("run = %+v, %v, want one clear refusal without per-file failures", report, err)
	}
	status, statusErr := service.Status(ctx)
	if statusErr != nil {
		t.Fatalf("status: %v", statusErr)
	}
	if status.ReauthRequired || !status.Connected {
		t.Fatalf("status = %+v, an outage must not destroy the grant", status)
	}
}

func TestFinishSyncAfterReconnectRecordsAbortNotFailure(t *testing.T) {
	// The mirror image of the disconnect case: a run aborted because the admin
	// disconnected, then a reconnect landed before the summary — the summary
	// must not claim 「尚未連接」 over a connected row.
	stub := newStubGoogle(t)
	service, clock := testService(t, stub)
	ctx := context.Background()
	stored := settings{Tokens: mustSeal(t, service, tokensJSON(Tokens{
		AccessToken: "fresh", RefreshToken: "refresh-token", ExpiresAt: clock().Add(time.Hour),
	})), Email: "owner@example.test", FolderID: "folder-1"}
	mustSeed(t, ctx, service, stored)
	report, runErr := syncWithMidRunDisconnect(t, service, []SyncFile{
		{MediaKey: "a.mp4", FolderName: "第一部", Name: "a.mp4", Content: []byte("aaaaaaa"), Size: 7},
	})
	if !errors.Is(runErr, ErrNotConnected) {
		t.Fatalf("run = %v, want ErrNotConnected", runErr)
	}
	authorize, err := service.BeginConnect(ctx, "https://x/callback")
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := service.Connect(ctx, stateFrom(authorize), "auth-code", "https://x/callback"); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	if err := service.FinishSync(ctx, report, runErr); err != nil {
		t.Fatalf("finish: %v", err)
	}
	status, err := service.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.LastSync != "備份中止：當時已中斷連線。" {
		t.Fatalf("last sync = %q, want the abort wording", status.LastSync)
	}
	if !status.Connected {
		t.Fatalf("status = %+v, want the reconnect kept", status)
	}
}

// TestDeleteFilePropagatesExplicitDeletion covers the one deletion the
// append-only backup allows: removing a backup copy because the user
// deleted the video. A file already gone is success so outbox retries
// stay idempotent.
func TestDeleteFilePropagatesExplicitDeletion(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	if _, err := service.ConnectSeeded(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	stub.mu.Lock()
	stub.fileParents["file-backup"] = []string{"folder-1"}
	stub.mu.Unlock()

	if err := service.DeleteFile(ctx, "file-backup"); err != nil {
		t.Fatalf("delete backup file: %v", err)
	}
	stub.mu.Lock()
	_, stillThere := stub.fileParents["file-backup"]
	calls := stub.deleteCalls
	stub.mu.Unlock()
	if stillThere || calls != 1 {
		t.Fatalf("file still present=%v delete calls=%d, want gone after 1 call", stillThere, calls)
	}
	// Retrying the same deletion (the outbox may replay it) is success.
	if err := service.DeleteFile(ctx, "file-backup"); err != nil {
		t.Fatalf("delete already-gone file: %v", err)
	}
	if err := service.DeleteFile(ctx, ""); err == nil {
		t.Fatal("empty file id must be rejected")
	}
}

// TestRecordFilePreservesSupersededBackupID proves a subtitle re-backup
// does not lose the previous Drive file id: explicit video deletion must
// be able to remove every retained copy, not only the latest.
func TestRecordFilePreservesSupersededBackupID(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)
	ctx := context.Background()
	file := SyncFile{MediaKey: "caption:video-1", VideoID: "video-1",
		Name: "caption.vtt", Size: 10, Checksum: "sum-1"}
	service.recordFile(ctx, file, "drive-caption-1", "synced", "2026-02-01T12:00:00Z", "")
	file.Checksum = "sum-2"
	service.recordFile(ctx, file, "drive-caption-2", "synced", "2026-02-01T13:00:00Z", "")

	var current string
	if err := handleOf(service).QueryRowContext(ctx,
		"SELECT drive_file_id FROM gdrive_media WHERE media_key = 'caption:video-1'").
		Scan(&current); err != nil {
		t.Fatal(err)
	}
	if current != "drive-caption-2" {
		t.Fatalf("registered id = %q, want the latest", current)
	}
	var superseded string
	if err := handleOf(service).QueryRowContext(ctx,
		"SELECT drive_file_id FROM gdrive_superseded_files WHERE video_id = 'video-1'").
		Scan(&superseded); err != nil {
		t.Fatalf("superseded id not preserved: %v", err)
	}
	if superseded != "drive-caption-1" {
		t.Fatalf("superseded id = %q, want drive-caption-1", superseded)
	}
}
