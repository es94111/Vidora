package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/geoip"
	"github.com/es94111/vidora/internal/store"
)

// roundTripFunc feeds the geoip Locator canned provider responses, so the
// device list exercises the real parse and label path without the network.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

// TestUserSessionsDescribeDevice pins the security screen's device row: the
// device block must carry the lowercase UI keys (browser/version/os) the
// script reads — the same shape the sign-in history right below it returns —
// and the location label must use the shared "city · country" format.
func TestUserSessionsDescribeDevice(t *testing.T) {
	var handle *sql.DB
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		handle = options.DB
		options.Store = store.New(options.DB)
		options.GeoIP = geoip.New(geoip.Options{
			DB:       options.DB,
			Provider: "ipwho.is",
			Client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(
						`{"success":true,"country":"台灣","region":"台北市","city":"台北","latitude":25.033,"longitude":121.5654}`)),
				}, nil
			})},
		})
	})
	const agent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"
	token := manager.CreateSession(context.Background(), adminTestViewer, "subject-device", agent, "140.113.92.218")
	// The auth clock is pinned in May 2026 while ListDevices compares expiry
	// against the database's 'now'; stretch the row so it reads as live.
	if _, err := handle.ExecContext(context.Background(),
		"UPDATE user_sessions SET expires_at = ? WHERE email = ?",
		store.FormatTimestamp(time.Now().Add(24*time.Hour)), strings.ToLower(adminTestViewer)); err != nil {
		t.Fatalf("stretch session: %v", err)
	}
	recorder := adminRequest(t, server, http.MethodGet, "/api/user/sessions",
		&http.Cookie{Name: auth.CookieName, Value: token}, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var payload struct {
		Sessions []struct {
			Current  bool           `json:"current"`
			Device   map[string]any `json:"device"`
			Location struct {
				Label string `json:"label"`
			} `json:"location"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.Sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(payload.Sessions))
	}
	row := payload.Sessions[0]
	// Map lookup is case-sensitive, unlike typed decoding: the script reads the
	// lowercase keys, and a PascalCase payload renders 「未知瀏覽器 · 未知系統」.
	if row.Device["browser"] != "Chrome" || row.Device["version"] != "156.0.0.0" || row.Device["os"] != "macOS" {
		t.Fatalf("device = %v, want Chrome 156.0.0.0 · macOS under lowercase keys", row.Device)
	}
	if row.Location.Label != "台北 · 台灣" {
		t.Fatalf("location label = %q, want 台北 · 台灣", row.Location.Label)
	}
}
