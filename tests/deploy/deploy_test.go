// Package deploy hosts integration tests for deployment safety and persistence.
//
// Each case boots real Vidora processes sharing one data directory. Processes
// rather than containers keep these cross-process persistence and startup-role
// checks runnable with `go test ./...` without a Docker dependency.
//
// Covered: startup role safety, chunked uploads, OAuth state consumption,
// empty-data-dir refusal, and the shipped frontend's API contract.
package deploy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/testpg"
)

var binaryPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "vidora-deploy-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, "temp dir:", err)
		os.Exit(1)
	}
	binaryPath = filepath.Join(dir, "vidora")
	build := exec.Command("go", "build", "-tags", "sqlite_fts5 sqlite_json1",
		"-o", binaryPath, "../../cmd/vidora")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build vidora:", err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

var listeningPattern = regexp.MustCompile(`listening on http://[^:]+:(\d+)`)

type instance struct {
	base   string
	output *strings.Builder
}

// databaseURLs maps a shared data directory to the one PostgreSQL database
// its processes share, mirroring the single database file they used before
// PostgreSQL became the only backend.
var databaseURLs sync.Map

// databaseURL returns the isolated PostgreSQL DSN bound to dataDir,
// creating the database on first use. It skips the test when
// VIDORA_TEST_POSTGRES_URL is unset (see internal/testpg).
func databaseURL(t *testing.T, dataDir string) string {
	t.Helper()
	if dsn, ok := databaseURLs.Load(dataDir); ok {
		return dsn.(string)
	}
	dsn := testpg.URL(t)
	actual, _ := databaseURLs.LoadOrStore(dataDir, dsn)
	return actual.(string)
}

// start boots one vidora process against the shared data directory and waits
// for its listening line. t.Cleanup tears the process down.
func start(t *testing.T, dataDir string, extra map[string]string) *instance {
	t.Helper()
	staticDir, err := filepath.Abs("../../static")
	if err != nil {
		t.Fatalf("static dir: %v", err)
	}
	command := exec.Command(binaryPath, "-static", staticDir)
	command.Env = environment(merge(map[string]string{
		"VIDORA_DATABASE_URL": databaseURL(t, dataDir),
		"VIDORA_DATA_DIR":     dataDir,
		"VIDORA_HOST":         "127.0.0.1",
		"VIDORA_PORT":         "0",
		"VIDORA_DEPLOY_ROLE":  "active",
	}, extra))
	return startCommand(t, command)
}

func startCommand(t *testing.T, command *exec.Cmd) *instance {
	t.Helper()
	output := &strings.Builder{}
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	// Capture both streams through the same pipe so only one goroutine writes the log.
	command.Stderr = command.Stdout
	if err := command.Start(); err != nil {
		t.Fatalf("start vidora: %v", err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	})

	lines := make(chan string, 32)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("vidora exited before listening:\n%s", output.String())
			}
			fmt.Fprintln(output, line)
			if match := listeningPattern.FindStringSubmatch(line); match != nil {
				port, _ := strconv.Atoi(match[1])
				return &instance{base: "http://127.0.0.1:" + strconv.Itoa(port), output: output}
			}
		case <-deadline.C:
			t.Fatalf("vidora did not listen in time:\n%s", output.String())
		}
	}
}

// environment layers overrides onto the process environment, replacing
// existing keys instead of duplicating them.
func environment(overrides map[string]string) []string {
	env := []string{}
	for _, entry := range os.Environ() {
		key := strings.SplitN(entry, "=", 2)[0]
		if _, replaced := overrides[key]; !replaced {
			env = append(env, entry)
		}
	}
	for key, value := range overrides {
		env = append(env, key+"="+value)
	}
	return env
}

func merge(base, extra map[string]string) map[string]string {
	combined := map[string]string{}
	for key, value := range base {
		combined[key] = value
	}
	for key, value := range extra {
		combined[key] = value
	}
	return combined
}

func queryValue(location, key string) string {
	parsed, err := url.Parse(location)
	if err != nil {
		return ""
	}
	return parsed.Query().Get(key)
}

func (i *instance) request(t *testing.T, method, path string, body io.Reader, headers map[string]string) (int, string, http.Header) {
	t.Helper()
	// Never follow redirects: the sign-in flow answers 302 to Google, and the
	// harness must observe that response untouched (no external calls).
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	request, err := http.NewRequest(method, i.base+path, body)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v (%s)", method, path, err, i.output.String())
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return response.StatusCode, string(payload), response.Header
}

func (i *instance) json(t *testing.T, method, path string, payload map[string]any) (int, map[string]any) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		body = strings.NewReader(string(encoded))
	}
	status, raw, _ := i.request(t, method, path, body, map[string]string{"Content-Type": "application/json"})
	decoded := map[string]any{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			t.Fatalf("%s %s: decode %q: %v", method, path, raw, err)
		}
	}
	return status, decoded
}

func videoID(t *testing.T, i *instance) string {
	t.Helper()
	status, payload := i.json(t, http.MethodPost, "/api/videos", map[string]any{"title": "測試影片"})
	if status != http.StatusCreated {
		t.Fatalf("create video = %d %v", status, payload)
	}
	video, _ := payload["video"].(map[string]any)
	id, _ := video["id"].(string)
	if id == "" {
		t.Fatalf("created video has no id: %v", payload)
	}
	return id
}

func uploadID(t *testing.T, i *instance, video string) string {
	t.Helper()
	status, payload := i.json(t, http.MethodPost, "/api/videos/"+video+"/uploads",
		map[string]any{"filename": "clip.mp4", "size": 8, "content_type": "video/mp4"})
	if status != http.StatusCreated {
		t.Fatalf("create upload = %d %v", status, payload)
	}
	upload, _ := payload["upload"].(map[string]any)
	id, _ := upload["upload_id"].(string)
	if id == "" {
		t.Fatalf("created upload has no id: %v", payload)
	}
	return id
}

func appendChunk(t *testing.T, i *instance, video, upload string, offset int, chunk string) int {
	t.Helper()
	status, body, _ := i.request(t, http.MethodPut,
		fmt.Sprintf("/api/videos/%s/uploads/%s?offset=%d", video, upload, offset),
		strings.NewReader(chunk), map[string]string{"Content-Type": "application/octet-stream"})
	if status != http.StatusOK {
		t.Fatalf("append at %d = %d %s", offset, status, body)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode append response: %v", err)
	}
	return responseOffset(decoded)
}

// responseOffset reads the offset from an upload payload, whether it arrives
// bare or wrapped in an "upload" object.
func responseOffset(decoded map[string]any) int {
	uploadPayload, _ := decoded["upload"].(map[string]any)
	if uploadPayload == nil {
		uploadPayload = decoded
	}
	offset, _ := uploadPayload["offset"].(float64)
	return int(offset)
}

func uploadOffset(t *testing.T, i *instance, video, upload string) int {
	t.Helper()
	status, body, _ := i.request(t, http.MethodGet,
		"/api/videos/"+video+"/uploads/"+upload, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("upload status = %d %s", status, body)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	return responseOffset(decoded)
}

// readUploadFile finds the single upload temp file in the shared directory —
// the byte-level proof that chunks from two processes landed in one file.
func readUploadFile(t *testing.T, dataDir string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dataDir, "vidora-upload-*"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("upload temp files = %v (%v)", matches, err)
	}
	content, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read upload file: %v", err)
	}
	return string(content)
}

// TestUploadContinuesAcrossProcesses verifies that an upload continues across
// separate processes without starting over.
func TestUploadContinuesAcrossProcesses(t *testing.T) {
	dataDir := t.TempDir()
	first := start(t, dataDir, nil)
	video := videoID(t, first)
	upload := uploadID(t, first, video)
	if offset := appendChunk(t, first, video, upload, 0, "abcd"); offset != 4 {
		t.Fatalf("first chunk offset = %d", offset)
	}

	second := start(t, dataDir, map[string]string{"VIDORA_DEPLOY_ROLE": "candidate"})
	if offset := uploadOffset(t, second, video, upload); offset != 4 {
		t.Fatalf("candidate sees offset %d, want 4", offset)
	}
	if offset := appendChunk(t, second, video, upload, 4, "efgh"); offset != 8 {
		t.Fatalf("cross-process chunk offset = %d", offset)
	}
	if content := readUploadFile(t, dataDir); content != "abcdefgh" {
		t.Fatalf("upload file = %q", content)
	}
}

// TestCandidateBootIsSideEffectFree verifies that non-active roles do not
// reclaim shared files, while an active boot reclaims true orphans.
func TestCandidateBootIsSideEffectFree(t *testing.T) {
	dataDir := t.TempDir()
	first := start(t, dataDir, nil)
	video := videoID(t, first)
	upload := uploadID(t, first, video)
	appendChunk(t, first, video, upload, 0, "abcd")

	// A crash leftover without a row, next to the live session's file.
	orphan := filepath.Join(dataDir, "vidora-upload-orphan")
	if err := os.WriteFile(orphan, []byte("x"), 0o600); err != nil {
		t.Fatalf("write orphan: %v", err)
	}

	start(t, dataDir, map[string]string{"VIDORA_DEPLOY_ROLE": "candidate"})
	if _, err := os.Stat(orphan); err != nil {
		t.Fatalf("candidate boot reclaimed a temp file: %v", err)
	}
	if offset := uploadOffset(t, first, video, upload); offset != 4 {
		t.Fatalf("candidate boot damaged the live upload: offset %d", offset)
	}

	// The active role owns reclaim: its boot removes the rowless orphan only.
	start(t, dataDir, nil)
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("active boot kept the orphan: %v", err)
	}
	if content := readUploadFile(t, dataDir); content != "abcd" {
		t.Fatalf("active boot damaged the live upload: %q", content)
	}
}

// TestCandidateRefusesEmptyDataDir verifies the fail-closed data mount guard:
// a non-active role refuses to create a database in an empty directory.
func TestCandidateRefusesEmptyDataDir(t *testing.T) {
	staticDir, err := filepath.Abs("../../static")
	if err != nil {
		t.Fatalf("static dir: %v", err)
	}
	command := exec.Command(binaryPath, "-static", staticDir)
	command.Env = environment(map[string]string{
		"VIDORA_DATABASE_URL": testpg.URL(t),
		"VIDORA_DATA_DIR":     t.TempDir(),
		"VIDORA_HOST":         "127.0.0.1",
		"VIDORA_PORT":         "0",
		"VIDORA_DEPLOY_ROLE":  "candidate",
	})
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("candidate accepted an empty data directory:\n%s", output)
	}
	if !strings.Contains(string(output), "不建立新資料庫") {
		t.Fatalf("refusal message missing:\n%s", output)
	}
}

func TestStartupRequiresPublicOAuth(t *testing.T) {
	const publicOrigin = "https://vidora.example.test"
	public := map[string]string{
		"VIDORA_PUBLIC_ORIGIN":   publicOrigin,
		"VIDORA_TRUSTED_PROXIES": "127.0.0.1/32",
	}
	oauth := map[string]string{
		"VIDORA_GOOGLE_CLIENT_ID":     "test-client",
		"VIDORA_GOOGLE_CLIENT_SECRET": "test-client-secret",
		"VIDORA_GOOGLE_REDIRECT_URI":  publicOrigin + "/auth/callback",
		"VIDORA_SESSION_SECRET":       strings.Repeat("s", 32),
		"VIDORA_AUTH_ALLOWED_EMAILS":  "owner@example.test",
	}
	ready := merge(public, oauth)
	cases := []struct {
		name     string
		settings map[string]string
		withData bool
		wantErr  string
	}{
		{name: "local without OAuth", withData: true},
		{name: "public with OAuth", settings: ready, withData: true},
		{name: "public without OAuth", settings: public, withData: true,
			wantErr: "public deployment requires Google OAuth"},
		{name: "public with incomplete OAuth", withData: true,
			settings: merge(public, map[string]string{"VIDORA_GOOGLE_CLIENT_ID": "test-client"}),
			wantErr:  "Google 登入設定不完整"},
		{name: "public with mismatched callback", withData: true,
			settings: merge(ready, map[string]string{"VIDORA_GOOGLE_REDIRECT_URI": "https://other.example.test/auth/callback"}),
			wantErr:  "Google callback must be VIDORA_PUBLIC_ORIGIN/auth/callback"},
		{name: "public callback with user info", withData: true,
			settings: merge(ready, map[string]string{"VIDORA_GOOGLE_REDIRECT_URI": "https://test-user@vidora.example.test/auth/callback"}),
			wantErr:  "Google callback must be VIDORA_PUBLIC_ORIGIN/auth/callback"},
		{name: "public callback with escaped path", withData: true,
			settings: merge(ready, map[string]string{"VIDORA_GOOGLE_REDIRECT_URI": publicOrigin + "/%61uth/callback"}),
			wantErr:  "Google callback must be VIDORA_PUBLIC_ORIGIN/auth/callback"},
		{name: "public callback with empty query", withData: true,
			settings: merge(ready, map[string]string{"VIDORA_GOOGLE_REDIRECT_URI": publicOrigin + "/auth/callback?"}),
			wantErr:  "Google callback must be VIDORA_PUBLIC_ORIGIN/auth/callback"},
		{name: "public callback with empty fragment", withData: true,
			settings: merge(ready, map[string]string{"VIDORA_GOOGLE_REDIRECT_URI": publicOrigin + "/auth/callback#"}),
			wantErr:  "Google callback must be VIDORA_PUBLIC_ORIGIN/auth/callback"},
		{name: "public without database", settings: ready,
			wantErr: "公開部署需要設定 VIDORA_DATA_DIR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			t.Cleanup(cancel)
			command := exec.CommandContext(ctx, binaryPath, "-static", "../../static")
			settings := merge(map[string]string{"VIDORA_HOST": "127.0.0.1", "VIDORA_PORT": "0"}, tc.settings)
			if tc.withData {
				settings["VIDORA_DATA_DIR"] = t.TempDir()
				settings["VIDORA_DATABASE_URL"] = testpg.URL(t)
			}
			for key, value := range settings {
				command.Env = append(command.Env, key+"="+value)
			}
			if tc.wantErr == "" {
				server := startCommand(t, command)
				if status, body, _ := server.request(t, http.MethodGet, "/healthz", nil, nil); status != http.StatusOK {
					t.Fatalf("healthz = %d: %s", status, body)
				}
				return
			}
			output, err := command.CombinedOutput()
			var exit *exec.ExitError
			if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 ||
				listeningPattern.Match(output) || !strings.Contains(string(output), tc.wantErr) {
				t.Fatalf("want startup refusal %q, got %v:\n%s", tc.wantErr, err, output)
			}
			if tc.withData {
				// Validation must refuse before anything is written to the
				// data directory (the database itself is PostgreSQL now and
				// leaves no local file to stat for).
				entries, err := os.ReadDir(settings["VIDORA_DATA_DIR"])
				if err != nil || len(entries) != 0 {
					t.Fatalf("data dir must stay untouched before validation: entries=%v err=%v", entries, err)
				}
			}
		})
	}
}

// TestOAuthStateConsumesExactlyOnceAcrossProcesses verifies the real login
// wiring consumes OAuth state once across processes and rejects replays.
func TestOAuthStateConsumesExactlyOnceAcrossProcesses(t *testing.T) {
	dataDir := t.TempDir()
	google := map[string]string{
		"VIDORA_GOOGLE_CLIENT_ID":     "fake-client",
		"VIDORA_GOOGLE_CLIENT_SECRET": "fake-secret",
		"VIDORA_GOOGLE_REDIRECT_URI":  "http://127.0.0.1/auth/callback",
		"VIDORA_SESSION_SECRET":       strings.Repeat("s", 32),
	}
	first := start(t, dataDir, google)

	// The sign-in flow starts with a POST (the mutation-protected endpoint).
	status, body, headers := first.request(t, http.MethodPost, "/auth/google", strings.NewReader(""), nil)
	if status != http.StatusFound {
		t.Fatalf("auth start = %d %q headers=%v", status, body, headers)
	}
	location := headers.Get("Location")
	state := queryValue(location, "state")
	if state == "" {
		t.Fatalf("redirect has no state: %s", location)
	}
	cookie := ""
	for _, value := range headers.Values("Set-Cookie") {
		if strings.HasPrefix(value, "vidora_oauth_state=") {
			cookie = strings.SplitN(strings.TrimPrefix(value, "vidora_oauth_state="), ";", 2)[0]
		}
	}
	if cookie == "" {
		t.Fatalf("redirect has no state cookie: %v", headers.Values("Set-Cookie"))
	}

	second := start(t, dataDir, merge(google, map[string]string{"VIDORA_DEPLOY_ROLE": "candidate"}))
	callback := "/auth/callback?state=" + url.QueryEscape(state)
	authHeaders := map[string]string{"Cookie": "vidora_oauth_state=" + cookie}

	// The missing-code redirect is reached only after consuming state, without
	// contacting the OAuth provider.
	status, body, headers = second.request(t, http.MethodGet, callback, nil, authHeaders)
	if status != http.StatusFound || headers.Get("Location") != "/login?auth_error=missing_code" {
		t.Fatalf("cross-process state was not consumed: %d %s headers=%v", status, body, headers)
	}
	status, body, _ = second.request(t, http.MethodGet, callback, nil, authHeaders)
	if status != http.StatusBadRequest || !strings.Contains(body, "登入狀態驗證失敗") {
		t.Fatalf("replayed state was accepted: %d %s", status, body)
	}
}

// TestFrontendAPIContract keeps the response shapes consumed by the shipped
// frontend stable. The matrix lives in
// tests/fixtures/frontend_api_contract.json; dynamic payloads are pinned here.
func TestFrontendAPIContract(t *testing.T) {
	i := start(t, t.TempDir(), nil)
	raw, err := os.ReadFile(filepath.Clean("../../tests/fixtures/frontend_api_contract.json"))
	if err != nil {
		t.Fatalf("read contract fixture: %v", err)
	}
	var cases []struct {
		Method   string   `json:"method"`
		Path     string   `json:"path"`
		Status   int      `json:"status"`
		Contains []string `json:"contains"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("decode contract fixture: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("contract fixture is empty")
	}
	for _, testCase := range cases {
		status, body, _ := i.request(t, testCase.Method, testCase.Path, nil, nil)
		if status != testCase.Status {
			t.Errorf("%s %s = %d, want %d", testCase.Method, testCase.Path, status, testCase.Status)
		}
		for _, expected := range testCase.Contains {
			if !strings.Contains(body, expected) {
				t.Errorf("%s %s = %s, want it to contain %q", testCase.Method, testCase.Path, body, expected)
			}
		}
	}

	// The resumable-upload payload is a frozen Python-compat wire shape.
	video := videoID(t, i)
	status, payload := i.json(t, http.MethodPost, "/api/videos/"+video+"/uploads",
		map[string]any{"filename": "clip.mp4", "size": 8, "content_type": "video/mp4"})
	if status != http.StatusCreated {
		t.Fatalf("create upload = %d %v", status, payload)
	}
	upload, _ := payload["upload"].(map[string]any)
	for _, field := range []string{"upload_id", "filename", "size", "offset", "chunk_size", "expires_in"} {
		if _, present := upload[field]; !present {
			t.Errorf("upload payload lost field %q: %v", field, upload)
		}
	}
}
