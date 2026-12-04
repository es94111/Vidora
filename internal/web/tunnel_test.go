package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/tunnel"
)

// tunnelTestServer wires a tunnel service (with test seal functions)
// into the admin test server; no supervisor is attached, so the
// reported state is the settings-only one.
func tunnelTestServer(t *testing.T) (*Server, *http.Cookie) {
	t.Helper()
	seal := func(plain string) (string, error) {
		return "sealed:" + base64.StdEncoding.EncodeToString([]byte(plain)), nil
	}
	open := func(ciphertext string) (string, error) {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, "sealed:"))
		return string(raw), err
	}
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		options.Tunnel = tunnel.New(options.DB, seal, open)
	})
	return server, signedIn(t, manager, adminTestStaff)
}

func TestAdminTunnelSettingsRoutes(t *testing.T) {
	server, cookie := tunnelTestServer(t)

	recorder := adminRequest(t, server, http.MethodGet, "/api/admin/tunnel", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var status map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if status["enabled"] != false || status["has_token"] != false || status["state"] != tunnel.StateDisabled {
		t.Fatalf("initial status = %v", status)
	}

	// Enabling without any token is a 400, not a silent save.
	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/tunnel", cookie, "application/json",
		map[string]any{"enabled": true})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("PUT enable-without-token status = %d, body = %s", recorder.Code, recorder.Body)
	}

	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/tunnel", cookie, "application/json",
		map[string]any{"enabled": true, "token": "route-test-token"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if strings.Contains(recorder.Body.String(), "route-test-token") || strings.Contains(recorder.Body.String(), "sealed:") {
		t.Fatalf("PUT response leaks the token: %s", recorder.Body)
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode PUT: %v", err)
	}
	if status["enabled"] != true || status["has_token"] != true || status["configured"] != true {
		t.Fatalf("status after save = %v", status)
	}

	// Disabling keeps the stored token (has_token stays true).
	recorder = adminRequest(t, server, http.MethodPut, "/api/admin/tunnel", cookie, "application/json",
		map[string]any{"enabled": false})
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT disable status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode PUT disable: %v", err)
	}
	if status["enabled"] != false || status["has_token"] != true {
		t.Fatalf("status after disable = %v", status)
	}
}
