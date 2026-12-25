package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/activity"
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/alerts"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/costs"
	"github.com/es94111/vidora/internal/limits"
	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/quality"
	"github.com/es94111/vidora/internal/search"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
	"github.com/es94111/vidora/internal/transport"
)

const (
	adminTestStaff  = "admin@example.test"
	adminTestViewer = "viewer@example.test"
	adminTestSecret = "session-secret-for-tests-0123456789"
)

func adminTestServer(t *testing.T) (*Server, *auth.Manager, *admin.Service) {
	t.Helper()
	return adminTestServerWith(t, nil)
}

// adminTestServerWith lets one test adjust the options before the server is
// built, so a case can inject or omit an optional PR-11d service.
func adminTestServerWith(t *testing.T, mutate func(*Options)) (*Server, *auth.Manager, *admin.Service) {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{
		"home.html":    "<title>home</title>",
		"index.html":   "v__VIDORA_VERSION__ __VIDORA_APP_REVISION__",
		"admin.html":   "<title>admin</title>",
		"login.html":   "<title>login</title>",
		"history.html": "<title>history</title>",
		"app.js":       "console.log(1);",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	key, err := hex.DecodeString(strings.Repeat("5a", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := testpg.OpenForParity(t, context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	environment := map[string]string{
		"VIDORA_KEY_ENCRYPTION_KEY":  base64.URLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"VIDORA_ADMIN_EMAILS":        adminTestStaff,
		"VIDORA_AUTH_ALLOWED_EMAILS": adminTestStaff + "," + adminTestViewer,
		"VIDORA_VIEWER_EMAILS":       adminTestViewer,
	}
	t.Setenv("VIDORA_ADMIN_EMAILS", adminTestStaff)
	t.Setenv("VIDORA_AUTH_ALLOWED_EMAILS", adminTestStaff+","+adminTestViewer)
	t.Setenv("VIDORA_VIEWER_EMAILS", adminTestViewer)
	t.Setenv("VIDORA_GOOGLE_CLIENT_ID", "client-id")
	t.Setenv("VIDORA_SESSION_SECRET", adminTestSecret)

	storeHandle := store.New(handle)
	service := admin.NewService(storeHandle, environment)
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	manager := auth.NewManager(storeHandle,
		auth.WithConfig(func() auth.Config {
			return auth.Config{
				ClientID:      "client-id",
				SessionSecret: adminTestSecret,
				AllowedEmails: map[string]bool{adminTestStaff: true, adminTestViewer: true},
			}
		}),
		auth.WithClock(func() time.Time { return now }, func() time.Time { return now }),
		auth.WithAllow(func(context.Context, string, map[string]bool) (bool, error) { return true, nil }),
	)
	pricingService := &pricing.Service{DB: handle, Store: storeHandle}
	options := Options{
		StaticDir:   root,
		Version:     "1.2.3",
		Revision:    "rev",
		DB:          handle,
		Policy:      &transport.Policy{},
		Sessions:    manager,
		Admin:       service,
		LoginLimits: auth.NewLoginLimits(storeHandle, func() time.Time { return now }),
		RateLimits:  auth.NewRateLimits(storeHandle, func() time.Time { return now }),
		Costs:       costs.New(handle, pricingService),
		Quality:     &quality.Service{DB: handle},
		Alerts:      alerts.New(handle),
		Pricing:     pricingService,
		Shares:      share.New(storeHandle),
		Search:      search.New(service),
		Activity:    activity.New(service),
		DataDir:     t.TempDir(),
	}
	if mutate != nil {
		mutate(&options)
	}
	server, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server, manager, service
}

func signedIn(t *testing.T, manager *auth.Manager, email string) *http.Cookie {
	t.Helper()
	token := manager.CreateSession(context.Background(), email, "subject-"+email, "go-test", "127.0.0.1")
	return &http.Cookie{Name: auth.CookieName, Value: token}
}

func adminRequest(t *testing.T, server *Server, method, target string,
	cookie *http.Cookie, contentType string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	switch value := body.(type) {
	case nil:
		reader = bytes.NewReader(nil)
	case string:
		reader = bytes.NewReader([]byte(value))
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, target, reader)
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestAdminRequiresSession(t *testing.T) {
	server, _, _ := adminTestServer(t)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/overview", nil, "", nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != adminAuthMessage {
		t.Fatalf("error = %v", got)
	}
}

func TestAdminOverviewRedactsForStaff(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/overview",
		signedIn(t, manager, adminTestStaff), "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["period_days"] != float64(30) {
		t.Fatalf("period_days = %v", payload["period_days"])
	}
}

// The dashboard renderer rejects anything but an array in services; a null
// field is the whole overview's error state, so the wire shape is contractual.
func TestAdminOverviewServicesIsArray(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/overview",
		signedIn(t, manager, adminTestStaff), "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := payload["services"].([]any); !ok {
		t.Fatalf("services must be a JSON array, got %T (%v)", payload["services"], payload["services"])
	}
}

func TestAdminViewerCannotWrite(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestViewer)
	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/users", cookie,
		"application/json", map[string]any{"email": "new@example.test"})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != adminDeniedMessage {
		t.Fatalf("error = %v", got)
	}
}

func TestAdminWriteRequiresJSON(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/users",
		signedIn(t, manager, adminTestStaff), "text/plain", map[string]any{})
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestAdminCreatesUser(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	recorder := adminRequest(t, server, http.MethodPost, "/api/admin/users",
		signedIn(t, manager, adminTestStaff), "application/json",
		map[string]any{"email": "new@example.test", "display_name": "New"})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	user, _ := payload["user"].(map[string]any)
	if user == nil || !strings.EqualFold(user["email"].(string), "new@example.test") {
		t.Fatalf("payload = %v", payload)
	}
}

func TestAdminExportSetsHeaders(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/export/audit",
		signedIn(t, manager, adminTestStaff), "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := recorder.Header().Get("X-Export-Limit"); got != "10000" {
		t.Fatalf("X-Export-Limit = %q", got)
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/csv") {
		t.Fatalf("content-type = %q", got)
	}
}

func TestAdminUnknownPath(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/nope",
		signedIn(t, manager, adminTestStaff), "", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != adminPathMessage {
		t.Fatalf("error = %v", got)
	}
}

func TestAdminRateLimitSettingsRoundTrip(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/api-rate-limits", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var settings map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &settings); err != nil {
		t.Fatalf("decode: %v", err)
	}
	policies, _ := settings["policies"].([]any)
	if len(policies) != 4 || settings["window_hours"] != float64(24) {
		t.Fatalf("settings = %v", settings)
	}
	invalid := map[string]any{}
	for _, entry := range auth.RatePolicies {
		invalid[entry.ID] = map[string]any{
			"enabled": true, "attempts": 0, "window_seconds": 60,
			"cooldown_seconds": 60, "concurrency": 0,
		}
	}
	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/api-rate-limits", cookie,
		"application/json", invalid)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; !strings.Contains(got.(string), "ask.attempts") {
		t.Fatalf("error = %v", got)
	}
}

func TestAdminLoginRateLimitSettingsRoundTrip(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodPut, "/api/admin/login-rate-limit", cookie,
		"application/json", map[string]any{
			"attempts": 7, "window_seconds": 120, "cooldown_seconds": 45,
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/login-rate-limit", cookie, "", nil)
	var settings map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &settings); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if settings["attempts"] != float64(7) || settings["cooldown_seconds"] != float64(45) {
		t.Fatalf("settings = %v", settings)
	}
}

func TestAdminAlertFieldsByRole(t *testing.T) {
	server, manager, service := adminTestServer(t)
	now := service.Now().Format(time.RFC3339)
	if _, err := service.Store.DB().Exec(`INSERT INTO admin_alerts
		(id,dedup_key,kind,title,message,severity,metadata,created_at,updated_at,last_notified_at,acknowledged_at,acknowledged_by)
		VALUES ('a1','budget-1','budget','Title','Message','warning','{"count":2}',?,?,?,?,?)`,
		now, now, now, now, adminTestStaff); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{adminTestViewer, adminTestStaff} {
		recorder := adminRequest(t, server, http.MethodGet, "/api/admin/alerts",
			signedIn(t, manager, actor), "", nil)
		var page struct {
			Items []map[string]any `json:"items"`
			Total int              `json:"total"`
		}
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &page) != nil ||
			page.Total != 1 || len(page.Items) != 1 || page.Items[0]["severity"] != "warning" {
			t.Fatalf("unexpected alert page: %d %s", recorder.Code, recorder.Body)
		}
		item := page.Items[0]
		_, metadata := item["metadata"]
		_, dedup := item["dedup_key"]
		if actor == adminTestViewer {
			const hidden = "（唯讀角色已遮蔽內容）"
			if metadata || dedup || item["title"] != hidden || item["message"] != hidden ||
				item["acknowledged_by"] != "•••@example.test" {
				t.Errorf("viewer alert = %v", item)
			}
		} else if !metadata || !dedup || item["title"] != "Title" || item["message"] != "Message" ||
			item["acknowledged_by"] != adminTestStaff {
			t.Errorf("admin alert = %v", item)
		}
	}
}

func TestAdminCostsMaskViewerEmails(t *testing.T) {
	server, manager, service := adminTestServer(t)
	month := time.Now().UTC().Format("2006-01")
	if _, err := service.Store.DB().Exec(
		"INSERT INTO ai_cost_monthly(owner, month, known, unknown, pending, cost_micro) VALUES (?, ?, 2, 0, 0, '100')",
		adminTestViewer, month); err != nil {
		t.Fatalf("seed costs: %v", err)
	}
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/costs",
		signedIn(t, manager, adminTestViewer), "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var report map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, present := report["budgets"]; present {
		t.Fatalf("viewer received budgets: %v", report)
	}
	owners, _ := report["owners"].([]any)
	if len(owners) != 1 {
		t.Fatalf("owners = %v", owners)
	}
	owner, _ := owners[0].(map[string]any)
	if owner["owner"] != "•••@example.test" {
		t.Fatalf("owner = %v", owner["owner"])
	}
}

func TestAdminBudgetsAndPricing(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodPut, "/api/admin/budgets", cookie,
		"application/json", map[string]any{
			"global_usd": "50", "per_owner_usd": map[string]any{},
			"warn_percent": 80, "enforcement": "warn_only",
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("budgets status = %d, body = %s", recorder.Code, recorder.Body)
	}
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/pricing", cookie,
		"application/json", map[string]any{
			"service_id": "openai", "model": "gpt-test",
			"input_usd_per_million": "1.5", "output_usd_per_million": "2.5",
		})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("pricing status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var saved map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode: %v", err)
	}
	price, _ := saved["price"].(map[string]any)
	if price == nil || price["model"] != "gpt-test" {
		t.Fatalf("payload = %v", saved)
	}
	recorder = adminRequest(t, server, http.MethodDelete, "/api/admin/pricing/"+price["id"].(string),
		cookie, "application/json", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestAdminMembershipAndAlertSettings(t *testing.T) {
	server, manager, _ := adminTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/membership/settings", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("membership status = %d, body = %s", recorder.Code, recorder.Body)
	}
	recorder = adminRequest(t, server, http.MethodPost, "/api/admin/membership/settings", cookie,
		"application/json", map[string]any{"registration_open": false})
	if recorder.Code != http.StatusOK {
		t.Fatalf("save membership status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var policy map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &policy); err != nil {
		t.Fatalf("decode membership: %v", err)
	}
	if policy["registration_open"] != false {
		t.Fatalf("membership = %v", policy)
	}
	if _, retired := policy["guest_monthly_limit"]; retired {
		t.Fatalf("the retired guest allowance must not come back: %v", policy)
	}
	recorder = adminRequest(t, server, http.MethodGet, "/api/admin/alerts/settings", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("alerts status = %d, body = %s", recorder.Code, recorder.Body)
	}
	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/alerts/settings", cookie,
		"application/json", map[string]any{"enabled": false})
	if recorder.Code != http.StatusOK {
		t.Fatalf("save alerts status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var settings map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &settings); err != nil {
		t.Fatalf("decode alerts: %v", err)
	}
	if settings["enabled"] != false {
		t.Fatalf("alerts = %v", settings)
	}
}

func TestAdminModelLimitsRoundTrip(t *testing.T) {
	server, manager, service := adminTestServer(t)
	catalog := limits.New(filepath.Join(t.TempDir(), limits.FileName))
	document, err := limits.Parse(`{
      "schema_version": 1,
      "providers": [
        {
          "id": "openai",
          "name": "OpenAI",
          "tiers": [{"id": "build", "name": "Build"}],
          "models": [
            {"id": "gpt-5.5", "match": ["gpt-5.5*"], "limits": {"build": {"rpm": 5000}}}
          ]
        }
      ]
    }`)
	if err != nil {
		t.Fatalf("fixture must parse: %v", err)
	}
	if err := catalog.Save(document); err != nil {
		t.Fatalf("seed catalog: %v", err)
	}
	service.Limits = catalog

	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/model-limits", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("read status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["path"] != catalog.Path {
		t.Fatalf("path = %v, want %s", payload["path"], catalog.Path)
	}
	if _, ok := payload["document"].(map[string]any); !ok {
		t.Fatalf("document = %T", payload["document"])
	}

	// Unknown fields fail validation and the file keeps its content.
	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/model-limits", cookie,
		"application/json", map[string]any{"document": map[string]any{
			"schema_version": 1, "bogus": true, "providers": []any{},
		}})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d, body = %s", recorder.Code, recorder.Body)
	}

	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/model-limits", cookie,
		"application/json", map[string]any{"document": map[string]any{
			"schema_version": 1,
			"providers": []any{map[string]any{
				"id": "google", "name": "Google",
				"tiers": []any{map[string]any{"id": "paid", "name": "付費層"}},
				"models": []any{map[string]any{
					"id": "gemini-3", "match": []any{"gemini-3*"},
					"limits": map[string]any{"paid": map[string]any{"rpm": 360, "tpm": 4000000, "rpd": 14400}},
				}},
			}},
		}})
	if recorder.Code != http.StatusOK {
		t.Fatalf("save status = %d, body = %s", recorder.Code, recorder.Body)
	}
	entry := service.Limits.Resolve("gemini-3.1-flash", "chat", "google:paid")
	if !entry.Found || entry.Limits.RPM == nil || *entry.Limits.RPM != 360 {
		t.Fatalf("resolve after save = %+v", entry)
	}
}
