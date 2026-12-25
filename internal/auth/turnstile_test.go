package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTurnstileSettings(t *testing.T) {
	oauth := Config{ClientID: "example", RedirectURI: "https://App.Example.org/auth/callback"}
	for _, tc := range []struct {
		name, flag, site, secret string
		enabled, invalid         bool
	}{
		{"unconfigured", "", "", "", false, false},
		{"automatic", "", "site", "test", true, false},
		{"explicit off", "0", "site", "test", false, false},
		{"site only", "", "site", "", false, true},
		{"secret only", "", "", "test", false, true},
		{"required", "1", "", "", false, true},
		{"unknown", "yes", "site", "test", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VIDORA_TURNSTILE_ENABLED", tc.flag)
			t.Setenv("VIDORA_TURNSTILE_SITE_KEY", tc.site)
			t.Setenv("VIDORA_TURNSTILE_SECRET_KEY", tc.secret)
			c, err := TurnstileConfigFromEnv(oauth)
			if (err != nil) != tc.invalid || c.Enabled != tc.enabled || (!c.Enabled && (c.SiteKey != "" || c.Secret != "")) {
				t.Fatal("unexpected configuration result")
			}
			encoded, err := json.Marshal(c)
			if err != nil || strings.Contains(string(encoded), "test") || strings.Contains(c.String(), "test") {
				t.Fatal("Turnstile secret in configuration output")
			}
			if c.Enabled && (c.Hostname != "app.example.org" || c.Action != "login") {
				t.Fatal("wrong hostname or action")
			}
		})
	}
}

func TestTurnstileSiteverify(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	cfg := TurnstileConfig{Enabled: true, Hostname: "app.example.org", Action: "login", Secret: "test"}
	records := openTestStore(t)
	valid := `{"success":true,"hostname":"app.example.org","action":"login","challenge_ts":"2026-01-01T01:00:00Z"}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"valid", 200, valid, true},
		{"last second", 200, strings.Replace(valid, "01:00:00", "00:55:00", 1), true},
		{"expired", 200, strings.Replace(valid, "01:00:00", "00:54:59", 1), false},
		{"future", 200, strings.Replace(valid, "01:00:00", "01:00:01", 1), false},
		{"wrong host", 200, strings.Replace(valid, "app.example.org", "example.org", 1), false},
		{"wrong action", 200, strings.Replace(valid, "login", ShareLoginAction, 1), false},
		{"declined", 200, strings.Replace(valid, "true", "false", 1), false},
		{"malformed", 200, "{", false},
		{"oversized", 200, valid + strings.Repeat(" ", maxSiteVerifyBody-len(valid)+1), false},
		{"service unavailable", 503, valid, false},
		{"redirect", 307, valid, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.PostFormValue("secret") != cfg.Secret || r.PostFormValue("response") != tc.name {
					t.Error("wrong verification request")
				}
				if r.URL.Path != "/verify" {
					t.Error("unexpected redirect")
					return
				}
				if tc.status == 307 {
					w.Header().Set("Location", "/redirect")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			verifier := func() *Verifier {
				return NewVerifier(NewStateStore(records), WithVerifierHTTP(server.Client(), server.URL+"/verify"), WithVerifierClock(func() time.Time { return now }))
			}
			if err := verifier().Verify(t.Context(), cfg, tc.name); (err == nil) != tc.ok {
				t.Fatalf("unexpected verification outcome: %v", err)
			}
			if err := verifier().Verify(t.Context(), cfg, tc.name); !errors.Is(err, ErrChallengeUsed) {
				t.Fatalf("second verification: %v", err)
			}
			if calls.Load() != 1 {
				t.Fatalf("requests: %d", calls.Load())
			}
		})
	}
}

func TestTurnstileRejectsInvalidInputLocally(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer server.Close()
	v := NewVerifier(NewStateStore(openTestStore(t)), WithVerifierHTTP(server.Client(), server.URL))
	cfg := TurnstileConfig{Enabled: true, Hostname: "app.example.org", Action: "login", Secret: "test"}
	for _, token := range []string{"", " ", " token", "token ", strings.Repeat("x", 2049)} {
		if err := v.Verify(t.Context(), cfg, token); err == nil {
			t.Error("accepted invalid input")
		}
	}
	if calls.Load() != 0 {
		t.Error("invalid input reached Siteverify")
	}
}

// Two servers sharing one database must redeem a challenge at most once,
// even when both receive it before Siteverify records the first request.
func TestTurnstileConcurrentReservation(t *testing.T) {
	records := openTestStore(t)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprintf(w, `{"success":true,"hostname":"app.example.org","action":"login","challenge_ts":%q}`, time.Now().UTC().Format(time.RFC3339))
	}))
	defer server.Close()
	cfg := TurnstileConfig{Enabled: true, Hostname: "app.example.org", Action: "login", Secret: "test"}
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		v := NewVerifier(NewStateStore(records), WithVerifierHTTP(server.Client(), server.URL))
		go func() { <-start; results <- v.Verify(t.Context(), cfg, "shared") }()
	}
	close(start)
	var accepted, rejected int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, ErrChallengeUsed):
			rejected++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if accepted != 1 || rejected != 1 || calls.Load() != 1 {
		t.Fatalf("accepted %d, rejected %d, requests %d", accepted, rejected, calls.Load())
	}
}
