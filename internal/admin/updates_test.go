package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/es94111/vidora/internal/updateauth"
)

const updateTestToken = "0123456789abcdef0123456789abcdef"

func updateService(t *testing.T, server *httptest.Server) *Service {
	t.Helper()
	return adminStore(t, map[string]string{
		"VIDORA_UPDATER_URL":   server.URL,
		"VIDORA_UPDATER_TOKEN": updateTestToken,
		"VIDORA_VERSION":       "1.45.0",
		"VIDORA_BUILD_COMMIT":  strings.Repeat("c", 50),
	})
}

func TestUpdatesStatusAllowlistsAndTruncates(t *testing.T) {
	long := strings.Repeat("錯", 600)
	imageID := "sha256:" + strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" || r.Method != http.MethodGet {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+updateTestToken {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"phase": "current", "can_update": true, "message": long,
			"current_version": "1.45.0", "latest_version": 7,
			"current_image_id": imageID, "latest_image_id": imageID,
			"operation_id": "op", "private": "secret",
		})
	}))
	defer server.Close()
	service := updateService(t, server)
	result := service.UpdatesStatus(context.Background())
	if result["phase"] != "current" || result["can_update"] != false {
		t.Fatalf("status = %v", result)
	}
	if result["latest_version"] != nil || result["current_version"] != "1.45.0" {
		t.Fatalf("version fields = %v/%v", result["current_version"], result["latest_version"])
	}
	if result["message"] != strings.Repeat("錯", 512) {
		t.Fatalf("message length = %d", len([]rune(result["message"].(string))))
	}
	if _, found := result["private"]; found {
		t.Fatal("private field leaked")
	}
	if result["configured"] != true || result["reachable"] != true {
		t.Fatalf("flags = %v/%v", result["configured"], result["reachable"])
	}
	if result["app_version"] != "1.45.0" || result["build_commit"] != strings.Repeat("c", 40) {
		t.Fatalf("build identity = %v/%v", result["app_version"], result["build_commit"])
	}
}

func TestUpdatesStatusRecomputesCanUpdate(t *testing.T) {
	current := "sha256:" + strings.Repeat("a", 64)
	latest := "sha256:" + strings.Repeat("b", 64)
	cases := []struct {
		phase    string
		can      bool
		current  string
		latest   string
		expected bool
	}{
		{"available", true, current, latest, true},
		{"rolled_back", true, current, latest, true},
		{"available", false, current, latest, false},
		{"current", true, current, current, false},
		{"checking", true, current, latest, false},
		{"available", true, "", latest, false},
		{"available", true, current, "", false},
	}
	for _, test := range cases {
		payload := map[string]any{"phase": test.phase, "can_update": test.can,
			"current_image_id": test.current, "latest_image_id": test.latest}
		result, err := publicUpdateStatus(payload)
		if err != nil {
			t.Fatalf("%s: %v", test.phase, err)
		}
		if result["can_update"] != test.expected {
			t.Fatalf("%s/%v: can_update = %v", test.phase, test.can, result["can_update"])
		}
	}
	if _, err := publicUpdateStatus(map[string]any{"phase": "unknown"}); err == nil {
		t.Fatal("unknown phase accepted")
	}
	if _, err := publicUpdateStatus([]any{}); err == nil {
		t.Fatal("non-object accepted")
	}
}

func TestUpdatesStatusUnavailableMessages(t *testing.T) {
	service := adminStore(t, map[string]string{})
	result := service.UpdatesStatus(context.Background())
	if result["configured"] != false || result["reachable"] != false || result["phase"] != "unavailable" {
		t.Fatalf("unconfigured status = %v", result)
	}
	if result["message"] != "尚未啟用網頁更新。請在原部署主機套用新版 Compose。" {
		t.Fatalf("message = %v", result["message"])
	}

	invalid := adminStore(t, map[string]string{
		"VIDORA_UPDATER_URL":   "http://user:pass@example.test",
		"VIDORA_UPDATER_TOKEN": updateTestToken,
	})
	result = invalid.UpdatesStatus(context.Background())
	if result["configured"] != true || result["reachable"] != false {
		t.Fatalf("invalid status = %v", result)
	}
	if result["message"] != "更新服務設定不完整或無效；請檢查部署環境的 URL 與共用權杖。" {
		t.Fatalf("invalid message = %v", result["message"])
	}
}

func TestUpdatesUseTokenProvisionedAfterStartup(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	var wanted atomic.Pointer[string]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected := wanted.Load()
		if expected == nil || r.Header.Get("Authorization") != "Bearer "+*expected {
			t.Error("missing generated token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"phase":"idle"}`)
	}))
	defer server.Close()
	service := adminStore(t, map[string]string{
		"VIDORA_UPDATER_URL": server.URL,
		updateauth.FileEnv:   tokenFile,
	})
	ctx := context.Background()
	result := service.UpdatesStatus(ctx)
	if result["configured"] != true || result["reachable"] != false || result["phase"] != "unavailable" ||
		!strings.Contains(result["message"].(string), "建立通訊權杖") {
		t.Fatalf("unprovisioned status = %v", result)
	}
	token, err := updateauth.EnsureToken(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	wanted.Store(&token)
	result = service.UpdatesStatus(ctx)
	if result["reachable"] != true || result["phase"] != "idle" {
		t.Fatalf("initialized status = %v", result)
	}
	if result, err = service.RequestUpdateOperation(ctx, "admin@vidora.test", "check", map[string]any{}); err != nil ||
		result["reachable"] != true {
		t.Fatalf("check with initialized token = %v, %v", result, err)
	}

	invalid := "invalid-secret"
	if err := os.WriteFile(tokenFile, []byte(invalid), 0o644); err != nil {
		t.Fatal(err)
	}
	result = service.UpdatesStatus(ctx)
	if result["reachable"] != false || !strings.Contains(result["message"].(string), "無法讀取更新器權杖") ||
		strings.Contains(result["message"].(string), invalid) {
		t.Fatalf("invalid credential response = %v", result)
	}
}

func TestExplicitUpdaterTokenStillTakesPrecedence(t *testing.T) {
	service := adminStore(t, map[string]string{
		"VIDORA_UPDATER_URL": "http://updater:8080",
		updateauth.TokenEnv:  updateTestToken,
		updateauth.FileEnv:   filepath.Join(t.TempDir(), "missing"),
	})
	configuration, err := service.updateConfig()
	if err != nil || configuration.token != updateTestToken {
		t.Fatalf("legacy token configuration: %v", err)
	}
}

func TestUpdaterClientBypassesEnvironmentProxy(t *testing.T) {
	transport, ok := UpdateHTTPClient().Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Fatal("updater client must connect directly")
	}
}

func TestUpdateConfigurationRejectsUnsafeURLs(t *testing.T) {
	valid := []string{"http://example.test", "https://example.test/", "http://[::1]:8080",
		"http://@example.test", "http://example.test:65535"}
	for _, raw := range valid {
		if _, err := parseUpdateURL(raw, updateTestToken); err != nil {
			t.Fatalf("%q rejected: %v", raw, err)
		}
	}
	invalid := []string{"", "ftp://example.test", "http://", "http://example.test/path",
		"http://example.test?x=1", "http://example.test#f", "http://:pass@example.test",
		"http://user@example.test", "http://user:pass@example.test", "http://exa mple.test", "http://example.test:0",
		"http://example.test:65536", "http://example.test:bad"}
	for _, raw := range invalid {
		if _, err := parseUpdateURL(raw, updateTestToken); err == nil {
			t.Fatalf("%q accepted", raw)
		}
	}
	if _, err := parseUpdateURL("http://example.test", "short"); err == nil {
		t.Fatal("short token accepted")
	}
}

func TestRequestUpdateOperationValidatesAuditsAndForwards(t *testing.T) {
	var requests atomic.Int32
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/check" && r.URL.Path != "/update" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"phase":"checking","can_update":false}`))
	}))
	defer server.Close()
	service := updateService(t, server)
	ctx := context.Background()

	result, err := service.RequestUpdateOperation(ctx, adminStaff, "check", map[string]any{})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if result["phase"] != "checking" || result["reachable"] != true {
		t.Fatalf("check result = %v", result)
	}
	if body != "{}" {
		t.Fatalf("check body = %q", body)
	}
	rows := auditRows(t, service, "update.check.requested")
	if len(rows) != 1 || rows[0]["target"] != "latest" || rows[0]["actor"] != adminStaff {
		t.Fatalf("check audit = %v", rows)
	}

	imageID := "sha256:" + strings.Repeat("b", 64)
	if _, err := service.RequestUpdateOperation(ctx, adminStaff, "install",
		map[string]any{"confirm": "UPDATE", "expected_image_id": imageID}); err != nil {
		t.Fatalf("install: %v", err)
	}
	if !strings.Contains(body, imageID) || !strings.Contains(body, `"confirm":"UPDATE"`) {
		t.Fatalf("install body = %q", body)
	}
	rows = auditRows(t, service, "update.install.requested")
	if len(rows) != 1 || rows[0]["target"] != imageID {
		t.Fatalf("install audit = %v", rows)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d", requests.Load())
	}

	invalid := []struct {
		operation string
		payload   any
		status    int
	}{
		{"check", map[string]any{"x": 1}, 400},
		{"install", map[string]any{}, 400},
		{"install", map[string]any{"confirm": "UPDATE"}, 400},
		{"install", map[string]any{"confirm": "update", "expected_image_id": imageID}, 400},
		{"install", map[string]any{"confirm": "UPDATE", "expected_image_id": "sha256:abc"}, 400},
		{"install", map[string]any{"confirm": "UPDATE", "expected_image_id": imageID, "x": 1}, 400},
		{"other", map[string]any{}, 404},
		{"check", []any{}, 400},
	}
	for _, test := range invalid {
		_, err := service.RequestUpdateOperation(ctx, adminStaff, test.operation, test.payload)
		failure, ok := err.(*Error)
		if !ok || failure.Status != test.status {
			t.Fatalf("%s/%v: error = %v", test.operation, test.payload, err)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("invalid payloads reached the updater: %d", requests.Load())
	}
}

func TestUpdateRequestMapsUpstreamFailures(t *testing.T) {
	cases := []struct {
		status      int
		contentType string
		body        string
		message     string
	}{
		{409, "application/json", `{}`, "已有更新操作進行中，或檢查結果已變更；請重新整理狀態後再試。"},
		{503, "application/json", `{}`, "更新服務拒絕要求；請確認服務狀態、共用權杖與目標容器設定。"},
		{200, "text/plain", `{}`, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。"},
		{200, "application/json", `not json`, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。"},
		{200, "application/json", `{"phase":"nope"}`, "無法連線至更新服務或回應無效；請確認 Compose 的 updater 已啟動且位於相同私有網路。"},
		{302, "application/json", `{}`, "更新服務拒絕要求；請確認服務狀態、共用權杖與目標容器設定。"},
	}
	for _, test := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", test.contentType)
			w.WriteHeader(test.status)
			_, _ = w.Write([]byte(test.body))
		}))
		service := updateService(t, server)
		result := service.UpdatesStatus(context.Background())
		if result["reachable"] != false || result["message"] != test.message {
			t.Fatalf("status %d/%s: %v", test.status, test.contentType, result)
		}
		server.Close()
	}
}

func TestUpdateRequestBoundsAndNeverFollowsRedirects(t *testing.T) {
	var redirected atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"phase":"idle","can_update":false,"message":"` +
				strings.Repeat("x", MaxUpdateResponse) + `"}`))
			return
		}
		redirected.Add(1)
	}))
	defer server.Close()
	service := updateService(t, server)
	result := service.UpdatesStatus(context.Background())
	if result["reachable"] != false {
		t.Fatalf("oversized response accepted: %v", result["phase"])
	}

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer redirect.Close()
	service = updateService(t, redirect)
	result = service.UpdatesStatus(context.Background())
	if result["reachable"] != false {
		t.Fatalf("redirect accepted: %v", result)
	}
	if redirected.Load() != 0 {
		t.Fatal("updater client followed a redirect")
	}
}
