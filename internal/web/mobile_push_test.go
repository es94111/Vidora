package web

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/push"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/transport"
)

const (
	mobileOwner       = "owner@example.com"
	mobileVerifier    = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk" // RFC 7636 Appendix B
	testPKCEChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	mobileDevice      = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// googleSignInStub answers the token and userinfo calls of the OAuth exchange
// in-process, so the whole login round trip runs without a network.
type googleSignInStub struct {
	mu    sync.Mutex
	email string
}

func (g *googleSignInStub) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	email := g.email
	g.mu.Unlock()
	body := `{"access_token":"google-access"}`
	if r.URL.Path == "/userinfo" {
		body = fmt.Sprintf(`{"email":%q,"email_verified":true,"sub":"sub-%s"}`, email, email)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}, nil
}

type recordingSender struct {
	mu   sync.Mutex
	sent []push.Notification
}

func (r *recordingSender) Send(_ context.Context, _, _ string, notification push.Notification) (push.Result, error) {
	r.mu.Lock()
	r.sent = append(r.sent, notification)
	r.mu.Unlock()
	return push.Result{Status: http.StatusOK}, nil
}

func (r *recordingSender) take() []push.Notification {
	r.mu.Lock()
	defer r.mu.Unlock()
	sent := r.sent
	r.sent = nil
	return sent
}

type mobileFixture struct {
	t       *testing.T
	server  *Server
	store   *store.Store
	manager *auth.Manager
	google  *googleSignInStub
	sender  *recordingSender
	jobs    *jobs.Service
}

func newMobileFixture(t *testing.T, withPush bool, managerOptions ...auth.ManagerOption) *mobileFixture {
	t.Helper()
	t.Setenv("VIDORA_FRONTEND_PAGES", "")
	t.Setenv("VIDORA_SESSION_SECRET", strings.Repeat("s", 40))
	t.Setenv("VIDORA_GOOGLE_CLIENT_ID", "client")
	t.Setenv("VIDORA_GOOGLE_CLIENT_SECRET", "test-secret")
	t.Setenv("VIDORA_GOOGLE_REDIRECT_URI", "http://localhost/auth/callback")
	t.Setenv("VIDORA_AUTH_ALLOWED_EMAILS", mobileOwner)
	t.Setenv("VIDORA_TURNSTILE_ENABLED", "")
	t.Setenv("VIDORA_TURNSTILE_SITE_KEY", "")
	t.Setenv("VIDORA_TURNSTILE_SECRET_KEY", "")

	static := t.TempDir()
	for name, body := range map[string]string{
		"login.html": "<!doctype html><title>login</title>",
		"index.html": "<!doctype html><title>index</title>",
		"home.html":  "<!doctype html><title>home</title>",
		"app.js":     "console.log(1);",
		"styles.css": "body{}",
	} {
		if err := os.WriteFile(filepath.Join(static, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	key, _ := hex.DecodeString(strings.Repeat("2f", 32))
	ctx := context.Background()
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database := store.New(handle)
	config := func() auth.Config {
		return auth.Config{
			ClientID: "client", ClientSecret: "test-secret",
			RedirectURI:   "http://localhost/auth/callback",
			SessionSecret: strings.Repeat("s", 40),
			AllowedEmails: map[string]bool{mobileOwner: true},
		}
	}
	manager := auth.NewManager(database, append([]auth.ManagerOption{auth.WithConfig(config)}, managerOptions...)...)
	google := &googleSignInStub{email: mobileOwner}
	signIn := auth.NewSignIn(manager, database,
		auth.WithSignInConfig(config),
		auth.WithSignInHTTP(&http.Client{Transport: google}),
		auth.WithSignInEndpoints(auth.Endpoints{
			Authorization: "https://accounts.example/auth",
			Token:         "https://accounts.example/token",
			UserInfo:      "https://accounts.example/userinfo",
		}))
	pool := jobs.NewService(database, 1, 30, 0.05, func(logging.Level, string, ...any) {})
	sender := &recordingSender{}
	options := Options{
		StaticDir:   static,
		Version:     "9.9.9",
		Revision:    "abc123",
		Policy:      &transport.Policy{},
		Store:       database,
		Sessions:    manager,
		SignIn:      signIn,
		States:      auth.NewStateStore(database),
		LoginLimits: auth.NewLoginLimits(database, time.Now),
		Jobs:        pool,
	}
	if withPush {
		options.Push = &push.Notifier{Sender: sender, Store: database}
	}
	server, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return &mobileFixture{t: t, server: server, store: database, manager: manager,
		google: google, sender: sender, jobs: pool}
}

func (f *mobileFixture) do(method, target, body string, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	if body != "" && headers["Content-Type"] == "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func (f *mobileFixture) session(email string) *http.Cookie {
	f.t.Helper()
	token := f.manager.CreateSession(context.Background(), email, "subject-"+email, "go-test", "127.0.0.1")
	if token == "" {
		f.t.Fatal("could not mint a session")
	}
	return &http.Cookie{Name: auth.CookieName, Value: token}
}

func responseCookie(recorder *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func locationQuery(t *testing.T, recorder *httptest.ResponseRecorder, prefix string) url.Values {
	t.Helper()
	location := recorder.Header().Get("Location")
	if recorder.Code != http.StatusFound || !strings.HasPrefix(location, prefix) {
		t.Fatalf("status %d Location %q, want 302 to %s (body %q)", recorder.Code, location, prefix, recorder.Body.String())
	}
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parse %q: %v", location, err)
	}
	return parsed.Query()
}

func mobileStartPath() string {
	return "/auth/mobile/start?code_challenge=" + testPKCEChallenge +
		"&code_challenge_method=S256&redirect_uri=" + url.QueryEscape(auth.MobileRedirectURI)
}

// googleRoundTrip runs start → Google → callback and returns the callback
// response the app's browser receives.
func (f *mobileFixture) googleRoundTrip(callbackQuery string) *httptest.ResponseRecorder {
	f.t.Helper()
	start := f.do(http.MethodGet, mobileStartPath(), "", nil, nil)
	query := locationQuery(f.t, start, "https://accounts.example/auth?")
	if query.Get("prompt") != "select_account" {
		f.t.Fatalf("app login should let the user pick the Google account: %v", query)
	}
	stateCookie := responseCookie(start, auth.StateCookieName)
	if stateCookie == nil || stateCookie.Value != query.Get("state") {
		f.t.Fatalf("state cookie %v does not match %q", stateCookie, query.Get("state"))
	}
	return f.do(http.MethodGet, "/auth/callback?state="+url.QueryEscape(query.Get("state"))+callbackQuery,
		"", []*http.Cookie{stateCookie}, nil)
}

func (f *mobileFixture) exchange(code, verifier string) *httptest.ResponseRecorder {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"code": code, "code_verifier": verifier})
	return f.do(http.MethodPost, "/auth/mobile/token", string(body), nil, nil)
}

func decodeBody(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	payload := map[string]any{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	return payload
}

func TestMobileJobListIncludesTranslatedVideoTitle(t *testing.T) {
	f := newMobileFixture(t, false)
	ctx := context.Background()
	video, err := f.store.CreateVideo(ctx, "Final Presentation", nil, nil, mobileOwner, "期末簡報")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	if _, err := f.store.CreateJob(ctx, store.JobOptions{VideoID: textOf(video["id"])}); err != nil {
		t.Fatalf("create job: %v", err)
	}

	response := f.do(http.MethodGet, "/api/jobs", "", []*http.Cookie{f.session(mobileOwner)}, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("job list status %d, body %q", response.Code, response.Body.String())
	}
	jobs, ok := decodeBody(t, response)["jobs"].([]any)
	if !ok || len(jobs) != 1 {
		t.Fatalf("expected one job, got %v", jobs)
	}
	job, ok := jobs[0].(map[string]any)
	if !ok || job["video_title"] != "Final Presentation" || job["video_translated_title"] != "期末簡報" {
		t.Fatalf("expected the original and translated titles, got %v", jobs[0])
	}
}

func TestMobileLoginHandsTheAppItsOwnSession(t *testing.T) {
	issued := time.Now().UTC().Truncate(time.Second)
	now := issued
	f := newMobileFixture(t, false, auth.WithClock(func() time.Time { return now }, time.Now))
	callback := f.googleRoundTrip("&code=google-code")
	query := locationQuery(t, callback, auth.MobileRedirectURI+"?code=")
	if cookie := responseCookie(callback, auth.CookieName); cookie != nil && cookie.Value != "" {
		t.Fatalf("the system browser must not be signed in by an app login: %v", cookie)
	}

	exchanged := f.exchange(query.Get("code"), mobileVerifier)
	if exchanged.Code != http.StatusOK {
		t.Fatalf("exchange status %d body %q", exchanged.Code, exchanged.Body.String())
	}
	if exchanged.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("the session token must not be cached")
	}
	payload := decodeBody(t, exchanged)
	token, _ := payload["session_token"].(string)
	expires, _ := payload["expires_at"].(float64)
	deadline := issued.Add(30 * 24 * time.Hour)
	if token == "" || payload["email"] != mobileOwner || int64(expires) != deadline.Unix() {
		t.Fatalf("exchange expiry = %v, want %d (email = %v, token present = %t)",
			expires, deadline.Unix(), payload["email"], token != "")
	}
	ctx := context.Background()
	session, err := f.manager.ReadSession(ctx, token)
	if err != nil || session == nil || session.IssuedAt != issued.Unix() || session.ExpiresAt != deadline.Unix() {
		t.Fatalf("signed session = %+v (%v), want expiry %v", session, err, deadline)
	}
	device, err := f.store.GetDevice(ctx, mobileOwner, session.JTI)
	deviceExpiry, parseErr := time.Parse(time.RFC3339Nano, device.ExpiresAt)
	if err != nil || parseErr != nil || !deviceExpiry.Equal(deadline) {
		t.Fatalf("device expiry = %q (%v, %v), want %v", device.ExpiresAt, err, parseErr, deadline)
	}

	again := f.exchange(query.Get("code"), mobileVerifier)
	if again.Code != http.StatusBadRequest || decodeBody(t, again)["error"] != auth.ErrMobileCode.Error() {
		t.Fatalf("reused code status %d body %q", again.Code, again.Body.String())
	}

	cookies := []*http.Cookie{{Name: auth.CookieName, Value: token}}
	// Tokens minted before the change have the same signed shape as this
	// ordinary 8-hour session, so their original expiry still applies.
	previous := f.session(mobileOwner)
	now = issued.Add(8*time.Hour + time.Second)
	if response := f.do(http.MethodGet, "/api/user/sessions", "", []*http.Cookie{previous}, nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("8-hour token after its expiry = %d, want 401", response.Code)
	}
	if response := f.do(http.MethodGet, "/api/user/sessions", "", cookies, nil); response.Code != http.StatusOK {
		t.Fatalf("mobile token after 8 hours = %d, want 200", response.Code)
	}
	now = deadline.Add(-time.Second)
	if response := f.do(http.MethodGet, "/api/user/sessions", "", cookies, nil); response.Code != http.StatusOK {
		t.Fatalf("mobile token just before expiry = %d, want 200", response.Code)
	}
	now = deadline
	if response := f.do(http.MethodGet, "/api/user/sessions", "", cookies, nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("mobile token at expiry = %d, want 401", response.Code)
	}
}

func TestMobileSessionCanBeRevokedBeforeExpiry(t *testing.T) {
	for _, action := range []string{"logout", "device revocation", "account disabled"} {
		t.Run(action, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Second)
			f := newMobileFixture(t, false, auth.WithClock(func() time.Time { return now }, time.Now))
			query := locationQuery(t, f.googleRoundTrip("&code=google-code"), auth.MobileRedirectURI+"?code=")
			exchanged := f.exchange(query.Get("code"), mobileVerifier)
			if exchanged.Code != http.StatusOK {
				t.Fatalf("token exchange = %d", exchanged.Code)
			}
			token, _ := decodeBody(t, exchanged)["session_token"].(string)
			cookies := []*http.Cookie{{Name: auth.CookieName, Value: token}}
			now = now.Add(24 * time.Hour)
			session, err := f.manager.ReadSession(context.Background(), token)
			if err != nil || session == nil {
				t.Fatalf("mobile session after one day = %+v (%v)", session, err)
			}
			switch action {
			case "logout":
				if response := f.do(http.MethodPost, "/auth/logout", "", cookies, nil); response.Code != http.StatusOK {
					t.Fatalf("logout = %d, body %q", response.Code, response.Body.String())
				}
			case "device revocation":
				browser := []*http.Cookie{f.session(mobileOwner)}
				if response := f.do(http.MethodDelete, "/api/user/sessions/"+session.JTI, "", browser, nil); response.Code != http.StatusOK {
					t.Fatalf("revocation = %d, body %q", response.Code, response.Body.String())
				}
			case "account disabled":
				if _, err := f.store.DB().Exec("UPDATE admin_users SET enabled = 0 WHERE email = ?", mobileOwner); err != nil {
					t.Fatalf("disable account: %v", err)
				}
			}
			if response := f.do(http.MethodGet, "/api/user/sessions", "", cookies, nil); response.Code != http.StatusUnauthorized {
				t.Fatalf("revoked mobile token = %d, want 401", response.Code)
			}
		})
	}
}

func TestMobileLoginWrongVerifierBurnsTheCode(t *testing.T) {
	f := newMobileFixture(t, false)
	query := locationQuery(t, f.googleRoundTrip("&code=google-code"), auth.MobileRedirectURI+"?code=")
	if wrong := f.exchange(query.Get("code"), mobileVerifier[:42]+"Y"); wrong.Code != http.StatusBadRequest {
		t.Fatalf("wrong verifier status %d", wrong.Code)
	}
	if late := f.exchange(query.Get("code"), mobileVerifier); late.Code != http.StatusBadRequest {
		t.Fatalf("burnt code must stay unusable, got %d", late.Code)
	}
}

func TestMobileLoginRejectsBadParameters(t *testing.T) {
	f := newMobileFixture(t, false)
	redirectURI := "&redirect_uri=" + url.QueryEscape(auth.MobileRedirectURI)
	for name, target := range map[string]string{
		"missing challenge": "/auth/mobile/start?" + redirectURI[1:],
		"short challenge":   "/auth/mobile/start?code_challenge=abc" + redirectURI,
		"foreign redirect":  "/auth/mobile/start?code_challenge=" + testPKCEChallenge + "&redirect_uri=" + url.QueryEscape("https://evil.example/cb"),
		"plain method":      "/auth/mobile/start?code_challenge=" + testPKCEChallenge + "&code_challenge_method=plain" + redirectURI,
	} {
		recorder := f.do(http.MethodGet, target, "", nil, nil)
		if recorder.Code != http.StatusBadRequest || decodeBody(t, recorder)["error"] != messageMobileLoginInvalid {
			t.Errorf("%s: status %d body %q", name, recorder.Code, recorder.Body.String())
		}
	}
	if recorder := f.do(http.MethodPost, "/auth/mobile/start", "", nil, nil); recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST start status %d, want 405", recorder.Code)
	}
	if recorder := f.do(http.MethodGet, "/auth/mobile/token", "", nil, nil); recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET token status %d, want 405", recorder.Code)
	}
	if recorder := f.exchange("", mobileVerifier); recorder.Code != http.StatusBadRequest {
		t.Errorf("empty code status %d, want 400", recorder.Code)
	}
}

func TestMobileLoginFailuresReturnToTheApp(t *testing.T) {
	f := newMobileFixture(t, false)
	if query := locationQuery(t, f.googleRoundTrip("&error=access_denied"), auth.MobileRedirectURI+"?"); query.Get("error") != "cancelled" {
		t.Fatalf("cancelled consent = %v", query)
	}
	if query := locationQuery(t, f.googleRoundTrip(""), auth.MobileRedirectURI+"?"); query.Get("error") != "missing_code" {
		t.Fatalf("missing code = %v", query)
	}
	if _, err := f.store.DB().Exec("UPDATE membership_settings SET registration_open = 0"); err != nil {
		t.Fatalf("close registration: %v", err)
	}
	f.google.mu.Lock()
	f.google.email = "stranger@example.com"
	f.google.mu.Unlock()
	if query := locationQuery(t, f.googleRoundTrip("&code=google-code"), auth.MobileRedirectURI+"?"); query.Get("error") != "not_allowed" {
		t.Fatalf("stranger = %v", query)
	}
}

func TestMobileTokenExchangeIsThrottled(t *testing.T) {
	f := newMobileFixture(t, false)
	var last *httptest.ResponseRecorder
	for attempt := 0; attempt < 11; attempt++ {
		last = f.exchange("guess", mobileVerifier)
	}
	if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" {
		t.Fatalf("11th exchange status %d, want 429 with Retry-After", last.Code)
	}
}

func TestWebLoginIsUnchangedByMobileLogin(t *testing.T) {
	f := newMobileFixture(t, false)
	start := f.do(http.MethodGet, "/auth/google", "", nil, nil)
	query := locationQuery(t, start, "https://accounts.example/auth?")
	if query.Get("prompt") != "" {
		t.Fatalf("the web login keeps its consent URL: %v", query)
	}
	callback := f.do(http.MethodGet, "/auth/callback?code=google-code&state="+url.QueryEscape(query.Get("state")),
		"", []*http.Cookie{responseCookie(start, auth.StateCookieName)}, nil)
	if callback.Code != http.StatusFound || callback.Header().Get("Location") != "/workspace" {
		t.Fatalf("web callback status %d Location %q", callback.Code, callback.Header().Get("Location"))
	}
	cookie := responseCookie(callback, auth.CookieName)
	if cookie == nil || cookie.Value == "" || cookie.MaxAge != 8*60*60 {
		t.Fatal("the web login must set an 8-hour session cookie")
	}
	session, err := f.manager.ReadSession(context.Background(), cookie.Value)
	if err != nil || session == nil || session.ExpiresAt-session.IssuedAt != 8*60*60 {
		t.Fatalf("web session = %+v (%v), want an 8-hour token", session, err)
	}
}

func TestMobileLoginThroughTurnstileLoginPage(t *testing.T) {
	f := newMobileFixture(t, false)
	t.Setenv("VIDORA_TURNSTILE_SITE_KEY", "site-key")
	t.Setenv("VIDORA_TURNSTILE_SECRET_KEY", "secret-key")
	web := f.session(mobileOwner)

	start := f.do(http.MethodGet, mobileStartPath(), "", []*http.Cookie{web}, nil)
	if start.Code != http.StatusFound || start.Header().Get("Location") != "/login" {
		t.Fatalf("start with Turnstile status %d Location %q", start.Code, start.Header().Get("Location"))
	}
	pending := responseCookie(start, auth.MobileLoginCookieName)
	if pending == nil || pending.Value != testPKCEChallenge {
		t.Fatalf("pending app login cookie = %v", pending)
	}
	// A signed-in browser keeps the login page while an app login is pending.
	if page := f.do(http.MethodGet, "/login", "", []*http.Cookie{web, pending}, nil); page.Code != http.StatusOK {
		t.Fatalf("login page with a pending app login status %d", page.Code)
	}
	if page := f.do(http.MethodGet, "/login", "", []*http.Cookie{web}, nil); page.Code != http.StatusFound {
		t.Fatalf("login page without one must still redirect, got %d", page.Code)
	}

	submit := f.do(http.MethodPost, "/auth/google", "cf-turnstile-response=token",
		[]*http.Cookie{web, pending},
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json", "Origin": "http://localhost"})
	if submit.Code != http.StatusOK {
		t.Fatalf("submit status %d body %q", submit.Code, submit.Body.String())
	}
	authorization, _ := decodeBody(t, submit)["authorization_url"].(string)
	parsed, err := url.Parse(authorization)
	if err != nil || parsed.Query().Get("prompt") != "select_account" {
		t.Fatalf("authorization_url = %q", authorization)
	}
	if cleared := responseCookie(submit, auth.MobileLoginCookieName); cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("the pending cookie must be cleared once the state carries it: %v", cleared)
	}
	callback := f.do(http.MethodGet, "/auth/callback?code=google-code&state="+url.QueryEscape(parsed.Query().Get("state")),
		"", []*http.Cookie{responseCookie(submit, auth.StateCookieName)}, nil)
	query := locationQuery(t, callback, auth.MobileRedirectURI+"?code=")
	if exchanged := f.exchange(query.Get("code"), mobileVerifier); exchanged.Code != http.StatusOK {
		t.Fatalf("exchange after Turnstile status %d", exchanged.Code)
	}
}

func TestPushDeviceRegistration(t *testing.T) {
	without := newMobileFixture(t, false)
	owner := without.session(mobileOwner)
	if config := decodeBody(t, without.do(http.MethodGet, "/api/config", "", []*http.Cookie{owner}, nil)); config["push_available"] != false {
		t.Fatalf("push_available without APNs = %v", config["push_available"])
	}
	body := `{"token":"` + mobileDevice + `","environment":"production"}`
	if recorder := without.do(http.MethodPut, "/api/push-device", body, []*http.Cookie{owner}, nil); recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("register without APNs status %d", recorder.Code)
	}

	f := newMobileFixture(t, true)
	ctx := context.Background()
	owner = f.session(mobileOwner)
	if config := decodeBody(t, f.do(http.MethodGet, "/api/config", "", []*http.Cookie{owner}, nil)); config["push_available"] != true {
		t.Fatalf("push_available with APNs = %v", config["push_available"])
	}
	if recorder := f.do(http.MethodPut, "/api/push-device", body, nil, nil); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous register status %d, want 401", recorder.Code)
	}
	// iOS hands out lower-case hex, but a token is stored normalised either way.
	upper := `{"token":"` + strings.ToUpper(mobileDevice) + `","environment":"production"}`
	registered := f.do(http.MethodPut, "/api/push-device", upper, []*http.Cookie{owner}, nil)
	if registered.Code != http.StatusOK || decodeBody(t, registered)["registered"] != true {
		t.Fatalf("register status %d body %q", registered.Code, registered.Body.String())
	}
	session, _ := f.manager.ReadSession(ctx, owner.Value)
	devices, _ := f.store.PushDevicesFor(ctx, mobileOwner)
	if len(devices) != 1 || devices[0].Token != mobileDevice || devices[0].SessionJTI != session.JTI ||
		devices[0].Environment != "production" {
		t.Fatalf("stored devices = %v", devices)
	}
	for name, bad := range map[string]string{
		"short token":   `{"token":"abc","environment":"production"}`,
		"non-hex token": `{"token":"` + strings.Repeat("z", 64) + `","environment":"production"}`,
		"environment":   `{"token":"` + mobileDevice + `","environment":"staging"}`,
	} {
		if recorder := f.do(http.MethodPut, "/api/push-device", bad, []*http.Cookie{owner}, nil); recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, recorder.Code)
		}
	}

	// A guest has no workspace, so no push either.
	if _, err := f.store.DB().Exec("INSERT INTO admin_users(email, enabled, source, membership_role, created_at, updated_at) " +
		"VALUES ('guest@example.com', 1, 'database', 'guest', 'now', 'now')"); err != nil {
		t.Fatalf("seed guest: %v", err)
	}
	guest := f.session("guest@example.com")
	if recorder := f.do(http.MethodPut, "/api/push-device", body, []*http.Cookie{guest}, nil); recorder.Code != http.StatusForbidden {
		t.Fatalf("guest register status %d, want 403", recorder.Code)
	}

	// Someone else cannot unregister the owner's phone.
	if _, err := f.store.DB().Exec("INSERT INTO admin_users(email, enabled, source, membership_role, created_at, updated_at) " +
		"VALUES ('member@example.com', 1, 'database', 'user', 'now', 'now')"); err != nil {
		t.Fatalf("seed member: %v", err)
	}
	member := f.session("member@example.com")
	deleteBody := `{"token":"` + mobileDevice + `"}`
	if removed := decodeBody(t, f.do(http.MethodDelete, "/api/push-device", deleteBody, []*http.Cookie{member}, nil)); removed["removed"] != false {
		t.Fatalf("foreign delete = %v", removed)
	}
	if removed := decodeBody(t, f.do(http.MethodDelete, "/api/push-device", deleteBody, []*http.Cookie{owner}, nil)); removed["removed"] != true {
		t.Fatalf("own delete = %v", removed)
	}
	if devices, _ := f.store.PushDevicesFor(ctx, mobileOwner); len(devices) != 0 {
		t.Fatalf("devices after delete = %v", devices)
	}
}

func TestFinishedTranscriptionsNotifyTheOwnersPhone(t *testing.T) {
	f := newMobileFixture(t, true)
	ctx := context.Background()
	if err := f.store.RegisterPushDevice(ctx, mobileDevice, mobileOwner, "jti", "production"); err != nil {
		t.Fatalf("register: %v", err)
	}
	video, err := f.store.CreateVideo(ctx, "期末簡報", nil, nil, mobileOwner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID, _ := video["id"].(string)
	run := func(kind string, handler jobs.Handler) {
		t.Helper()
		f.jobs.Register(kind, handler)
		owner := mobileOwner
		job, err := f.store.CreateJob(ctx, store.JobOptions{VideoID: videoID, Owner: &owner, Kind: kind, AutoProcess: true})
		if err != nil {
			t.Fatalf("create %s job: %v", kind, err)
		}
		if _, err := f.jobs.RunJob(ctx, textOf(job["id"])); err != nil {
			t.Fatalf("run %s job: %v", kind, err)
		}
		f.server.waitPushDeliveries()
	}
	succeed := func(context.Context, *jobs.Context) error { return nil }
	fail := func(context.Context, *jobs.Context) error { return fmt.Errorf("轉錄服務逾時") }
	cancel := func(context.Context, *jobs.Context) error { return jobs.ErrCancelled }

	run("transcribe", succeed)
	sent := f.sender.take()
	if len(sent) != 1 || sent[0].Title != "轉錄完成" || sent[0].Body != "《期末簡報》的字幕已可查看" ||
		sent[0].ThreadID != videoID || sent[0].Data["video_id"] != videoID || sent[0].Data["job_id"] == "" {
		t.Fatalf("completed transcription sent %+v", sent)
	}
	run("pipeline", fail)
	if sent := f.sender.take(); len(sent) != 1 || sent[0].Title != "轉錄失敗" {
		t.Fatalf("failed import sent %+v", sent)
	}
	run("transcribe", cancel)
	run("translate_preview", succeed)
	// An import that only downloads (no AI configured) has nothing to report.
	f.jobs.Register("pipeline", succeed)
	downloadOwner := mobileOwner
	downloadOnly, err := f.store.CreateJob(ctx, store.JobOptions{VideoID: videoID, Owner: &downloadOwner, Kind: "pipeline"})
	if err != nil {
		t.Fatalf("create download-only job: %v", err)
	}
	if _, err := f.jobs.RunJob(ctx, textOf(downloadOnly["id"])); err != nil {
		t.Fatalf("run download-only job: %v", err)
	}
	f.server.waitPushDeliveries()
	run("translate", succeed)
	if sent := f.sender.take(); len(sent) != 0 {
		t.Fatalf("cancelled and non-transcription jobs must stay silent, sent %+v", sent)
	}

	// An owner demoted to guest while the job ran gets nothing.
	f.jobs.Register("transcribe", succeed)
	owner := mobileOwner
	queued, err := f.store.CreateJob(ctx, store.JobOptions{VideoID: videoID, Owner: &owner, Kind: "transcribe"})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, err := f.store.DB().Exec("INSERT INTO admin_users(email, enabled, source, membership_role, created_at, updated_at) " +
		"VALUES ('owner@example.com', 1, 'environment', 'guest', 'now', 'now')"); err != nil {
		t.Fatalf("demote owner: %v", err)
	}
	if _, err := f.jobs.RunJob(ctx, textOf(queued["id"])); err != nil {
		t.Fatalf("run job: %v", err)
	}
	f.server.waitPushDeliveries()
	if sent := f.sender.take(); len(sent) != 0 {
		t.Fatalf("a guest must not be notified, sent %+v", sent)
	}
}
