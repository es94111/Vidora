package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/share"
)

func enableTestTurnstile(t *testing.T, s *Server) {
	t.Helper()
	t.Setenv("VIDORA_TURNSTILE_ENABLED", "1")
	t.Setenv("VIDORA_TURNSTILE_SITE_KEY", "site-key")
	t.Setenv("VIDORA_TURNSTILE_SECRET_KEY", "secret-key")
	stub := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := "login"
		if r.PostFormValue("response") == "guest" {
			action = "share_login"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "action": action, "hostname": "localhost", "challenge_ts": time.Now().UTC().Format(time.RFC3339)})
	}))
	t.Cleanup(stub.Close)
	s.turnstile = auth.NewVerifier(s.states, auth.WithVerifierHTTP(stub.Client(), stub.URL))
}

func TestTurnstileMemberLogin(t *testing.T) {
	f := newMobileFixture(t, false)
	enableTestTurnstile(t, f.server)
	cfg := decodeBody(t, f.do(http.MethodGet, "/api/auth/config", "", nil, nil))
	if cfg["action"] != "login" || cfg["share_action"] != "share_login" || cfg["enabled"] != true {
		t.Fatal("incorrect public login settings")
	}
	submit := func(origin, form string, want int) {
		t.Helper()
		headers := map[string]string{"Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded"}
		if origin != "" {
			headers["Origin"] = origin
		}
		rec := f.do(http.MethodPost, "/auth/google", form, nil, headers)
		if rec.Code != want || (responseCookie(rec, auth.StateCookieName) != nil) != (want == 200) {
			t.Fatalf("status %d, wanted %d with corresponding state cookie", rec.Code, want)
		}
	}
	const body = "cf-turnstile-response=member"
	const origin = "http://localhost"
	submit("", body, 403)
	submit(origin, body+"&"+body, 400)
	submit(origin, "cf-turnstile-response=guest", 403)
	submit(origin, body, 200)
	submit(origin, body, 403)
	f.server.turnstile = nil
	submit(origin, "cf-turnstile-response=other", 403)
}

func TestTurnstileShareLogin(t *testing.T) {
	f := newShareServer(t)
	f.server.signIn = auth.NewSignIn(f.auth, f.store)
	f.server.states = auth.NewStateStore(f.store)
	enableTestTurnstile(t, f.server)
	token := f.shareLink(share.VideoScope(f.seedVideo()), map[string]any{"allowed_emails": []string{"viewer@example.com"}})
	submit := func(body string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/s/"+token+"/google", strings.NewReader(body))
		r.Host = "localhost"
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://localhost")
		rec := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(rec, r)
		if rec.Code != want || (responseCookie(rec, auth.StateCookieName) != nil) != (want == 200) {
			t.Fatalf("status %d, wanted %d with corresponding state cookie", rec.Code, want)
		}
	}
	submit(`{"cf-turnstile-response":"member"}`, 403)
	submit(`{"cf-turnstile-response":"guest"}`, 200)
	f.server.turnstile = nil
	submit(`{"cf-turnstile-response":"other"}`, 403)
	t.Setenv("VIDORA_TURNSTILE_ENABLED", "0")
	submit("{}", 200)
}
