package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/store"
)

const apiTestUser = "member@example.test"

// apiTestServer is adminTestServer with the library store wired in, which the
// token endpoints and the read mirrors need.
func apiTestServer(t *testing.T) (*Server, *auth.Manager, *admin.Service) {
	t.Helper()
	return adminTestServerWith(t, func(options *Options) {
		if options.Store == nil {
			options.Store = store.New(options.DB)
		}
	})
}

// apiCall sends one request through the full handler chain.
func apiCall(t *testing.T, server *Server, method, target string, headers map[string]string, cookie *http.Cookie, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func decodeObject(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	return payload
}

// createPAT mints a personal key through the account endpoint.
func createPAT(t *testing.T, server *Server, cookie *http.Cookie, body string) (string, string) {
	t.Helper()
	recorder := apiCall(t, server, http.MethodPost, "/api/user/api-tokens",
		map[string]string{"Content-Type": "application/json"}, cookie, body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create token status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeObject(t, recorder)
	token := payload["token"].(map[string]any)
	return payload["secret"].(string), token["id"].(string)
}

func TestAPIV1PersonalTokenLifecycle(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	mine, err := server.store.CreateVideo(ctx, "我的影片", nil, nil, apiTestUser, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	theirs, err := server.store.CreateVideo(ctx, "別人的影片", nil, nil, adminTestStaff, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}

	secret, id := createPAT(t, server, cookie, `{"name":"Claude Desktop"}`)
	if !regexp.MustCompile(`^vdr_pat_[A-Za-z0-9_-]{43}$`).MatchString(secret) {
		t.Fatalf("secret format = %q", secret)
	}
	var stored int
	if err := server.store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM api_tokens WHERE token_hash = ?", apitoken.Hash(secret)).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("hash row = %d, %v", stored, err)
	}
	if err := server.store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM api_tokens WHERE token_hash = ? OR name = ?", secret, secret).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("the plain secret must never be stored (rows = %d, %v)", stored, err)
	}

	list := apiCall(t, server, http.MethodGet, "/api/user/api-tokens", nil, cookie, "")
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), secret) {
		t.Fatalf("list status = %d, leaks secret = %v", list.Code, strings.Contains(list.Body.String(), secret))
	}

	me := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(secret), nil, "")
	if me.Code != http.StatusOK {
		t.Fatalf("me status = %d, body = %s", me.Code, me.Body)
	}
	if got := decodeObject(t, me); got["email"] != apiTestUser || got["token_type"] != "personal" {
		t.Fatalf("me = %v", got)
	}
	if me.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("v1 responses must not be cached: %q", me.Header().Get("Cache-Control"))
	}

	videos := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(secret), nil, "")
	if videos.Code != http.StatusOK || !strings.Contains(videos.Body.String(), mine["id"].(string)) ||
		strings.Contains(videos.Body.String(), theirs["id"].(string)) {
		t.Fatalf("videos status = %d, body = %s", videos.Code, videos.Body)
	}
	if own := apiCall(t, server, http.MethodGet, "/api/v1/videos/"+mine["id"].(string), bearer(secret), nil, ""); own.Code != http.StatusOK {
		t.Fatalf("own video status = %d, body = %s", own.Code, own.Body)
	}
	// BOLA: another owner's object answers like a missing one.
	if other := apiCall(t, server, http.MethodGet, "/api/v1/videos/"+theirs["id"].(string), bearer(secret), nil, ""); other.Code != http.StatusNotFound {
		t.Fatalf("other owner's video status = %d, body = %s", other.Code, other.Body)
	}
	if bad := apiCall(t, server, http.MethodGet, "/api/v1/videos/..%2f..%2fadmin", bearer(secret), nil, ""); bad.Code != http.StatusNotFound {
		t.Fatalf("malformed id status = %d", bad.Code)
	}
	if page := apiCall(t, server, http.MethodGet, "/api/v1/videos?limit=5000", bearer(secret), nil, ""); page.Code != http.StatusBadRequest {
		t.Fatalf("unbounded page status = %d", page.Code)
	}

	// The cookie never authenticates /api/v1, and a bearer never
	// authenticates the cookie API.
	cookieOnly := apiCall(t, server, http.MethodGet, "/api/v1/videos", nil, cookie, "")
	if cookieOnly.Code != http.StatusUnauthorized ||
		!strings.Contains(cookieOnly.Header().Get("WWW-Authenticate"), `resource_metadata="http://localhost/.well-known/oauth-protected-resource"`) {
		t.Fatalf("cookie on v1 status = %d, challenge = %q", cookieOnly.Code, cookieOnly.Header().Get("WWW-Authenticate"))
	}
	if legacy := apiCall(t, server, http.MethodGet, "/api/videos", bearer(secret), nil, ""); legacy.Code != http.StatusUnauthorized {
		t.Fatalf("bearer on cookie API status = %d", legacy.Code)
	}
	// No write is reachable on the read allow-list.
	if write := apiCall(t, server, http.MethodDelete, "/api/v1/videos/"+mine["id"].(string), bearer(secret), nil, ""); write.Code != http.StatusMethodNotAllowed {
		t.Fatalf("delete on v1 status = %d", write.Code)
	}
	if unknown := apiCall(t, server, http.MethodPost, "/api/v1/ask", bearer(secret), nil, "{}"); unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown v1 path status = %d", unknown.Code)
	}

	// A key cannot manage keys.
	if self := apiCall(t, server, http.MethodPost, "/api/user/api-tokens",
		map[string]string{"Authorization": "Bearer " + secret, "Content-Type": "application/json"}, nil, `{"name":"x"}`); self.Code != http.StatusForbidden {
		t.Fatalf("token minting a token status = %d", self.Code)
	}

	// Someone else cannot revoke it; the owner can, and it stops at once.
	other := signedIn(t, manager, "someone@example.test")
	if stolen := apiCall(t, server, http.MethodDelete, "/api/user/api-tokens/"+id, nil, other, ""); stolen.Code != http.StatusNotFound {
		t.Fatalf("foreign revoke status = %d", stolen.Code)
	}
	if revoke := apiCall(t, server, http.MethodDelete, "/api/user/api-tokens/"+id, nil, cookie, ""); revoke.Code != http.StatusOK {
		t.Fatalf("revoke status = %d, body = %s", revoke.Code, revoke.Body)
	}
	if after := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(secret), nil, ""); after.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d", after.Code)
	}
	var audited int
	_ = server.store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM admin_audit WHERE action IN ('api_token.create', 'api_token.revoke') AND actor = ?", apiTestUser).Scan(&audited)
	if audited != 2 {
		t.Fatalf("audit rows = %d, want 2", audited)
	}
}

func TestAPIV1TokenValidationAndLimits(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	json := map[string]string{"Content-Type": "application/json"}
	cases := []struct {
		body string
		want int
	}{
		{`{"name":""}`, http.StatusBadRequest},
		{`{"name":"a\u0000b"}`, http.StatusBadRequest},
		{`{"name":"x","scopes":["vidora.write"]}`, http.StatusBadRequest},
		{`{"name":"x","expires_in_days":366}`, http.StatusBadRequest},
		{`{"name":"x","expires_in_days":1.5}`, http.StatusBadRequest},
		{`{"name":"x","owner":"admin@example.test"}`, http.StatusBadRequest},
		// A member without a console role cannot hold admin scope.
		{`{"name":"x","scopes":["vidora.admin"]}`, http.StatusForbidden},
	}
	for _, c := range cases {
		if got := apiCall(t, server, http.MethodPost, "/api/user/api-tokens", json, cookie, c.body); got.Code != c.want {
			t.Errorf("%s status = %d, want %d (%s)", c.body, got.Code, c.want, got.Body)
		}
	}
	if form := apiCall(t, server, http.MethodPost, "/api/user/api-tokens",
		map[string]string{"Content-Type": "text/plain"}, cookie, `{"name":"x"}`); form.Code != http.StatusUnsupportedMediaType {
		t.Errorf("non-JSON create status = %d", form.Code)
	}
	if cross := apiCall(t, server, http.MethodPost, "/api/user/api-tokens",
		map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"}, cookie, `{"name":"x"}`); cross.Code != http.StatusForbidden {
		t.Errorf("cross-site create status = %d", cross.Code)
	}
	for i := 0; i < apitoken.MaxPersonalTokens; i++ {
		createPAT(t, server, cookie, `{"name":"key"}`)
	}
	if over := apiCall(t, server, http.MethodPost, "/api/user/api-tokens", json, cookie, `{"name":"one too many"}`); over.Code != http.StatusConflict {
		t.Fatalf("11th key status = %d", over.Code)
	}

	staff := signedIn(t, manager, adminTestStaff)
	if long := apiCall(t, server, http.MethodPost, "/api/user/api-tokens", json, staff,
		`{"name":"admin","scopes":["vidora.admin"],"expires_in_days":31}`); long.Code != http.StatusBadRequest {
		t.Fatalf("31-day admin key status = %d", long.Code)
	}
	secret, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin","vidora.read"]}`)
	var expires string
	_ = server.store.DB().QueryRowContext(context.Background(),
		"SELECT expires_at FROM api_tokens WHERE token_hash = ?", apitoken.Hash(secret)).Scan(&expires)
	at, _ := time.Parse("2006-01-02T15:04:05.000000+00:00", expires)
	if d := time.Until(at); d > 30*24*time.Hour+time.Minute || d < 29*24*time.Hour {
		t.Fatalf("admin key default lifetime = %v", d)
	}
}

func TestAPIV1ExpiryRateLimitAndGuest(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"short","expires_in_days":1}`)

	server.apiAccess.perToken = apitoken.NewLimiter(2, time.Minute, 64, nil)
	for i := 0; i < 2; i++ {
		if got := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(secret), nil, ""); got.Code != http.StatusOK {
			t.Fatalf("request %d status = %d", i, got.Code)
		}
	}
	limited := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(secret), nil, "")
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") == "" {
		t.Fatalf("over budget status = %d, retry = %q", limited.Code, limited.Header().Get("Retry-After"))
	}
	if n := countActivity(t, server, "owner = ? AND source = 'api' AND status_code = 429", apiTestUser); n != 1 {
		t.Fatalf("throttled rows = %d", n)
	}
	server.apiAccess.perToken = apitoken.NewLimiter(60, time.Minute, 64, nil)

	real := server.apiAccess.now
	server.apiAccess.now = func() time.Time { return real().Add(25 * time.Hour) }
	if expired := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(secret), nil, ""); expired.Code != http.StatusUnauthorized {
		t.Fatalf("expired key status = %d", expired.Code)
	}
	server.apiAccess.now = real

	for _, header := range []string{"Bearer", "Basic " + secret, "Bearer " + secret + "x", "Bearer vdr_rt_" + strings.Repeat("a", 43)} {
		if got := apiCall(t, server, http.MethodGet, "/api/v1/me", map[string]string{"Authorization": header}, nil, ""); got.Code != http.StatusUnauthorized {
			t.Errorf("Authorization %q status = %d", header, got.Code)
		}
	}

	// A guest account keeps its key row but the key stops working.
	if _, err := server.store.DB().ExecContext(context.Background(),
		"INSERT INTO admin_users (email, membership_role, created_at, updated_at) VALUES (?, 'guest', ?, ?)",
		apiTestUser, "2026-05-04T12:00:00Z", "2026-05-04T12:00:00Z"); err != nil {
		t.Fatalf("make guest: %v", err)
	}
	if guest := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(secret), nil, ""); guest.Code != http.StatusForbidden {
		t.Fatalf("guest key status = %d", guest.Code)
	}
}

func TestAPIV1AdminParity(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	member := signedIn(t, manager, apiTestUser)
	readKey, _ := createPAT(t, server, member, `{"name":"read"}`)
	if got := apiCall(t, server, http.MethodGet, "/api/v1/admin/overview", bearer(readKey), nil, ""); got.Code != http.StatusForbidden ||
		!strings.Contains(got.Header().Get("WWW-Authenticate"), `error="insufficient_scope"`) {
		t.Fatalf("read key on admin status = %d, challenge = %q", got.Code, got.Header().Get("WWW-Authenticate"))
	}

	staff := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin"]}`)
	if got := apiCall(t, server, http.MethodGet, "/api/v1/admin/overview", bearer(adminKey), nil, ""); got.Code != http.StatusOK {
		t.Fatalf("admin overview status = %d, body = %s", got.Code, got.Body)
	}
	// An admin-only key cannot read the member library.
	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(adminKey), nil, ""); got.Code != http.StatusForbidden {
		t.Fatalf("admin-only key on library status = %d", got.Code)
	}
	if got := apiCall(t, server, http.MethodGet, "/api/v1/admin/../videos", bearer(adminKey), nil, ""); got.Code == http.StatusOK {
		t.Fatalf("dot segments must not escape the admin mount")
	}
	write := apiCall(t, server, http.MethodPost, "/api/v1/admin/users",
		map[string]string{"Authorization": "Bearer " + adminKey, "Content-Type": "application/json"}, nil, `{}`)
	if write.Code == http.StatusUnauthorized || write.Code == http.StatusForbidden {
		t.Fatalf("staff admin write status = %d, body = %s", write.Code, write.Body)
	}
	var audited int
	_ = server.store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM admin_audit WHERE action = 'api.admin_request' AND actor = ?", adminTestStaff).Scan(&audited)
	if audited != 1 {
		t.Fatalf("admin request audit rows = %d", audited)
	}

	for _, route := range []struct{ method, suffix string }{
		{http.MethodGet, "tunnel"},
		{http.MethodPut, "tunnel"},
		{http.MethodGet, "updates"},
		{http.MethodPost, "updates/check"},
		{http.MethodPost, "updates/install"},
		{http.MethodGet, "backups"},
		{http.MethodPost, "backups"},
		{http.MethodGet, "backups/settings"},
		{http.MethodPut, "backups/settings"},
		{http.MethodGet, "backups/old/download"},
		{http.MethodPost, "backups/old/restore"},
		{http.MethodPost, "backups/old/validate"},
		{http.MethodDelete, "backups/old"},
		{http.MethodPost, "backups/upload"},
		{http.MethodPost, "backups/secrets-manifest"},
		{http.MethodPost, "backups/secrets-manifest/check"},
		{http.MethodGet, "restic"},
		{http.MethodPut, "restic/schedule"},
		{http.MethodPost, "restic/run"},
		{http.MethodGet, "gdrive"},
		{http.MethodGet, "gdrive/callback"},
		{http.MethodPost, "gdrive/connect"},
		{http.MethodPost, "gdrive/disconnect"},
		{http.MethodPost, "gdrive/sync"},
		{http.MethodPost, "megas4/backup"},
	} {
		if got := adminRequest(t, server, route.method, "/api/admin/"+route.suffix, staff, "application/json", nil); got.Code != http.StatusNotFound {
			t.Errorf("admin %s %s: status = %d, want 404", route.method, route.suffix, got.Code)
		}
		if got := apiCall(t, server, route.method, "/api/v1/admin/"+route.suffix, bearer(adminKey), nil, ""); got.Code != http.StatusNotFound {
			t.Errorf("admin API v1 %s %s: status = %d, want 404", route.method, route.suffix, got.Code)
		}
	}

	// A viewer key carries the viewer's console limits, not more.
	viewer := signedIn(t, manager, adminTestViewer)
	viewerKey, _ := createPAT(t, server, viewer, `{"name":"viewer","scopes":["vidora.admin"]}`)
	denied := apiCall(t, server, http.MethodPost, "/api/v1/admin/users",
		map[string]string{"Authorization": "Bearer " + viewerKey, "Content-Type": "application/json"}, nil, `{}`)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("viewer admin write status = %d, body = %s", denied.Code, denied.Body)
	}
}

func TestAPIV1DisabledInSingleUserMode(t *testing.T) {
	server := newStaticServer(t)
	for _, target := range []string{"/api/v1/me", "/api/v1/videos", "/api/user/api-tokens"} {
		if got := apiCall(t, server, http.MethodGet, target, bearer("vdr_pat_"+strings.Repeat("a", 43)), nil, ""); got.Code != http.StatusNotFound {
			t.Errorf("%s status = %d", target, got.Code)
		}
	}
}

// ---------------------------------------------------------------------------
// OAuth 2.1
// ---------------------------------------------------------------------------

func pkcePair() (string, string) {
	verifier := strings.Repeat("v", 50)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func registerClient(t *testing.T, server *Server, redirect string) string {
	t.Helper()
	got := apiCall(t, server, http.MethodPost, "/oauth/register", map[string]string{"Content-Type": "application/json"}, nil,
		`{"client_name":"Test AI","redirect_uris":["`+redirect+`"]}`)
	if got.Code != http.StatusCreated {
		t.Fatalf("register status = %d, body = %s", got.Code, got.Body)
	}
	return decodeObject(t, got)["client_id"].(string)
}

var requestIDPattern = regexp.MustCompile(`name=request_id value="([A-Za-z0-9_-]{43})"`)

// authorize walks consent and returns the redirect Location.
func authorize(t *testing.T, server *Server, cookie *http.Cookie, query url.Values, decision string) *url.URL {
	t.Helper()
	page := apiCall(t, server, http.MethodGet, "/oauth/authorize?"+query.Encode(), nil, cookie, "")
	if page.Code != http.StatusOK {
		t.Fatalf("authorize status = %d, body = %s", page.Code, page.Body)
	}
	match := requestIDPattern.FindStringSubmatch(page.Body.String())
	if match == nil {
		t.Fatalf("consent page has no request id: %s", page.Body)
	}
	if !strings.Contains(page.Header().Get("Content-Security-Policy"), "form-action 'self' https://client.example") {
		t.Fatalf("consent CSP = %q", page.Header().Get("Content-Security-Policy"))
	}
	form := url.Values{"request_id": {match[1]}, "decision": {decision}}
	posted := apiCall(t, server, http.MethodPost, "/oauth/authorize",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "http://localhost"}, cookie, form.Encode())
	if posted.Code != http.StatusSeeOther {
		t.Fatalf("decision status = %d, body = %s", posted.Code, posted.Body)
	}
	location, err := url.Parse(posted.Header().Get("Location"))
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	return location
}

func tokenRequest(t *testing.T, server *Server, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return apiCall(t, server, http.MethodPost, "/oauth/token",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, nil, form.Encode())
}

func TestOAuthAuthorizationCodeFlow(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	cookie := signedIn(t, manager, apiTestUser)
	verifier, challenge := pkcePair()
	query := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {"xyz"},
		"scope": {"vidora.read vidora.admin"}, "resource": {"http://localhost/mcp"},
	}
	location := authorize(t, server, cookie, query, "approve")
	if location.Host != "client.example" || location.Query().Get("state") != "xyz" ||
		location.Query().Get("iss") != "http://localhost" || location.Query().Get("code") == "" {
		t.Fatalf("redirect = %s", location)
	}
	code := location.Query().Get("code")

	exchange := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code},
		"redirect_uri": {redirect}, "code_verifier": {strings.Repeat("w", 50)}}
	if wrong := tokenRequest(t, server, exchange); wrong.Code != http.StatusBadRequest || decodeObject(t, wrong)["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier status = %d, body = %s", wrong.Code, wrong.Body)
	}
	// The failed attempt burned the code: codes are single use.
	location = authorize(t, server, cookie, query, "approve")
	exchange.Set("code", location.Query().Get("code"))
	exchange.Set("code_verifier", verifier)
	issued := tokenRequest(t, server, exchange)
	if issued.Code != http.StatusOK || issued.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("exchange status = %d, body = %s", issued.Code, issued.Body)
	}
	tokens := decodeObject(t, issued)
	if tokens["scope"] != "vidora.read" {
		t.Fatalf("a member must be down-scoped to read, got %v", tokens["scope"])
	}
	// A replayed code also revokes this grant; TestReusedCodeRevokesTheGrantItIssued
	// covers that, so this flow does not replay it.
	access := tokens["access_token"].(string)
	me := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(access), nil, "")
	mcpCall(t, server, access, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if me.Code != http.StatusUnauthorized {
		t.Fatalf("oauth me status = %d, body = %s", me.Code, me.Body)
	}

	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {tokens["refresh_token"].(string)}}
	rotated := tokenRequest(t, server, refresh)
	if rotated.Code != http.StatusOK {
		t.Fatalf("refresh status = %d, body = %s", rotated.Code, rotated.Body)
	}
	next := decodeObject(t, rotated)
	if next["refresh_token"] == tokens["refresh_token"] {
		t.Fatal("refresh tokens must rotate")
	}
	// Replaying the old refresh token revokes the whole grant.
	if replay := tokenRequest(t, server, refresh); replay.Code != http.StatusBadRequest {
		t.Fatalf("refresh replay status = %d", replay.Code)
	}
	if revoked := apiCall(t, server, http.MethodPost, "/mcp", bearer(next["access_token"].(string)), nil, ""); revoked.Code != http.StatusUnauthorized {
		t.Fatalf("access token after replay status = %d", revoked.Code)
	}
	if again := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
		"refresh_token": {next["refresh_token"].(string)}}); again.Code != http.StatusBadRequest {
		t.Fatalf("rotated family refresh status = %d", again.Code)
	}
}

func TestOAuthRejectsUnsafeRequests(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	for _, redirect := range []string{"javascript:alert(1)", "http://evil.example/cb", "https://client.example/cb#frag",
		"data:text/html,x", "https://user:pw@client.example/cb", "file:///etc/passwd"} {
		got := apiCall(t, server, http.MethodPost, "/oauth/register", map[string]string{"Content-Type": "application/json"}, nil,
			`{"redirect_uris":["`+redirect+`"]}`)
		if got.Code != http.StatusBadRequest {
			t.Errorf("register %q status = %d", redirect, got.Code)
		}
	}
	if secret := apiCall(t, server, http.MethodPost, "/oauth/register", map[string]string{"Content-Type": "application/json"}, nil,
		`{"redirect_uris":["https://client.example/cb"],"token_endpoint_auth_method":"client_secret_basic"}`); secret.Code != http.StatusBadRequest {
		t.Errorf("confidential client status = %d", secret.Code)
	}
	for _, redirect := range []string{"http://127.0.0.1:8123/cb", "com.example.app:/oauth"} {
		if got := apiCall(t, server, http.MethodPost, "/oauth/register", map[string]string{"Content-Type": "application/json"}, nil,
			`{"redirect_uris":["`+redirect+`"]}`); got.Code != http.StatusCreated {
			t.Errorf("register %q status = %d, body = %s", redirect, got.Code, got.Body)
		}
	}

	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	cookie := signedIn(t, manager, apiTestUser)
	_, challenge := pkcePair()
	base := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {"s"}}

	// An unregistered redirect never receives a redirect.
	mismatch := cloneValues(base)
	mismatch.Set("redirect_uri", "https://client.example/other")
	if got := apiCall(t, server, http.MethodGet, "/oauth/authorize?"+mismatch.Encode(), nil, cookie, ""); got.Code != http.StatusBadRequest || got.Header().Get("Location") != "" {
		t.Fatalf("redirect mismatch status = %d, location = %q", got.Code, got.Header().Get("Location"))
	}
	plain := cloneValues(base)
	plain.Set("code_challenge_method", "plain")
	if got := apiCall(t, server, http.MethodGet, "/oauth/authorize?"+plain.Encode(), nil, cookie, ""); got.Code != http.StatusSeeOther ||
		!strings.Contains(got.Header().Get("Location"), "error=invalid_request") {
		t.Fatalf("plain PKCE status = %d, location = %q", got.Code, got.Header().Get("Location"))
	}
	if got := apiCall(t, server, http.MethodGet, "/oauth/authorize?"+base.Encode()+"&client_id="+clientID, nil, cookie, ""); got.Code != http.StatusBadRequest {
		t.Fatalf("repeated client_id status = %d", got.Code)
	}
	evil := cloneValues(base)
	evil.Set("resource", "https://evil.example/")
	if got := apiCall(t, server, http.MethodGet, "/oauth/authorize?"+evil.Encode(), nil, cookie, ""); !strings.Contains(got.Header().Get("Location"), "error=invalid_target") {
		t.Fatalf("foreign resource location = %q", got.Header().Get("Location"))
	}

	// Signed out: the request is parked and the browser goes to sign in.
	parked := apiCall(t, server, http.MethodGet, "/oauth/authorize?"+base.Encode(), nil, nil, "")
	if parked.Code != http.StatusFound || parked.Header().Get("Location") != "/login" {
		t.Fatalf("signed-out status = %d, location = %q", parked.Code, parked.Header().Get("Location"))
	}
	var resume *http.Cookie
	for _, c := range parked.Result().Cookies() {
		if c.Name == oauthResumeCookie {
			resume = c
		}
	}
	if resume == nil || !resume.HttpOnly {
		t.Fatalf("resume cookie = %+v", resume)
	}
	request := httptest.NewRequest(http.MethodGet, "/auth/callback", nil)
	request.AddCookie(resume)
	if target := oauthResumeTarget(request); target != "/oauth/authorize?resume="+resume.Value {
		t.Fatalf("resume target = %q", target)
	}
	resumed := httptest.NewRequest(http.MethodGet, "/oauth/authorize?resume="+resume.Value, nil)
	resumed.Host = "localhost"
	resumed.RemoteAddr = "127.0.0.1:43210"
	resumed.AddCookie(resume)
	resumed.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, resumed)
	if recorder.Code != http.StatusOK || !requestIDPattern.MatchString(recorder.Body.String()) {
		t.Fatalf("resume status = %d, body = %s", recorder.Code, recorder.Body)
	}

	// A consent page is bound to the session that saw it.
	page := apiCall(t, server, http.MethodGet, "/oauth/authorize?"+base.Encode(), nil, cookie, "")
	id := requestIDPattern.FindStringSubmatch(page.Body.String())[1]
	intruder := signedIn(t, manager, "intruder@example.test")
	stolen := apiCall(t, server, http.MethodPost, "/oauth/authorize",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, intruder,
		url.Values{"request_id": {id}, "decision": {"approve"}}.Encode())
	if stolen.Code != http.StatusForbidden || stolen.Header().Get("Location") != "" {
		t.Fatalf("foreign consent status = %d, location = %q", stolen.Code, stolen.Header().Get("Location"))
	}

	denied := authorize(t, server, cookie, base, "deny")
	if denied.Query().Get("error") != "access_denied" || denied.Query().Get("code") != "" {
		t.Fatalf("deny redirect = %s", denied)
	}
}

func cloneValues(values url.Values) url.Values {
	clone := url.Values{}
	for key, list := range values {
		clone[key] = append([]string(nil), list...)
	}
	return clone
}

func TestOAuthDiscoveryMetadata(t *testing.T) {
	server, _, _ := apiTestServer(t)
	metadata := decodeObject(t, apiCall(t, server, http.MethodGet, "/.well-known/oauth-authorization-server", nil, nil, ""))
	if metadata["issuer"] != "http://localhost" || metadata["code_challenge_methods_supported"].([]any)[0] != "S256" {
		t.Fatalf("metadata = %v", metadata)
	}
	resource := decodeObject(t, apiCall(t, server, http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil, nil, ""))
	if resource["resource"] != "http://localhost/mcp" {
		t.Fatalf("resource metadata = %v", resource)
	}
}

// ---------------------------------------------------------------------------
// MCP
// ---------------------------------------------------------------------------

func mcpCall(t *testing.T, server *Server, token, body string) map[string]any {
	t.Helper()
	got := apiCall(t, server, http.MethodPost, "/mcp",
		map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json", "MCP-Protocol-Version": "2025-06-18"}, nil, body)
	if got.Code != http.StatusOK {
		t.Fatalf("mcp status = %d, body = %s", got.Code, got.Body)
	}
	return decodeObject(t, got)
}

func TestMCPToolsShareAPIPermissions(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	member := signedIn(t, manager, apiTestUser)
	readKey, _ := createPAT(t, server, member, `{"name":"mcp"}`)
	mine, _ := server.store.CreateVideo(ctx, "MCP 影片", nil, nil, apiTestUser, "")
	theirs, _ := server.store.CreateVideo(ctx, "別人的", nil, nil, adminTestStaff, "")

	unauth := apiCall(t, server, http.MethodPost, "/mcp", map[string]string{"Content-Type": "application/json"}, nil, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if unauth.Code != http.StatusUnauthorized ||
		!strings.Contains(unauth.Header().Get("WWW-Authenticate"), "/.well-known/oauth-protected-resource/mcp") {
		t.Fatalf("unauthenticated mcp status = %d, challenge = %q", unauth.Code, unauth.Header().Get("WWW-Authenticate"))
	}
	if stream := apiCall(t, server, http.MethodGet, "/mcp", bearer(readKey), nil, ""); stream.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status = %d", stream.Code)
	}

	initialized := mcpCall(t, server, readKey, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	if initialized["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize = %v", initialized)
	}
	notification := apiCall(t, server, http.MethodPost, "/mcp",
		map[string]string{"Authorization": "Bearer " + readKey, "Content-Type": "application/json"}, nil, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if notification.Code != http.StatusAccepted {
		t.Fatalf("notification status = %d", notification.Code)
	}

	listed := mcpCall(t, server, readKey, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	names := []string{}
	for _, tool := range listed["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	if strings.Contains(strings.Join(names, ","), "admin_api_request") || !strings.Contains(strings.Join(names, ","), "get_video") {
		t.Fatalf("read tools = %v", names)
	}

	call := func(token, name, args string) map[string]any {
		reply := mcpCall(t, server, token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
		result, ok := reply["result"].(map[string]any)
		if !ok {
			t.Fatalf("%s reply = %v", name, reply)
		}
		return result
	}
	own := call(readKey, "get_video", `{"video_id":"`+mine["id"].(string)+`"}`)
	if own["isError"] != false || !strings.Contains(own["content"].([]any)[0].(map[string]any)["text"].(string), "MCP 影片") {
		t.Fatalf("own video = %v", own)
	}
	if other := call(readKey, "get_video", `{"video_id":"`+theirs["id"].(string)+`"}`); other["isError"] != true {
		t.Fatalf("other owner's video via MCP = %v", other)
	}
	if denied := call(readKey, "admin_api_request", `{"method":"GET","path":"/api/admin/overview"}`); denied["isError"] != true {
		t.Fatalf("admin tool with read key = %v", denied)
	}
	if bad := mcpCall(t, server, readKey, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_video","arguments":{"video_id":"../x"}}}`); bad["error"] == nil {
		t.Fatalf("invalid argument = %v", bad)
	}
	if batch := mcpCall(t, server, readKey, `[{"jsonrpc":"2.0","id":5,"method":"ping"}]`); batch["error"] == nil {
		t.Fatalf("batch = %v", batch)
	}

	staff := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin"]}`)
	overview := call(adminKey, "admin_api_request", `{"method":"GET","path":"/api/admin/overview"}`)
	if overview["isError"] != false {
		t.Fatalf("admin overview via MCP = %v", overview)
	}
	// The argument check rejects a dot segment before any handler runs.
	if escape := mcpCall(t, server, adminKey, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"admin_api_request","arguments":{"method":"GET","path":"/api/admin/../videos"}}}`); escape["error"] == nil {
		t.Fatalf("path escape = %v", escape)
	}
}

func TestBearerHelpers(t *testing.T) {
	if apitoken.FromAuthorization("bearer abc") != "abc" || apitoken.FromAuthorization("Bearer a b") != "" {
		t.Fatal("bearer parsing")
	}
	if !redirectMatches("http://127.0.0.1:1234/cb", "http://127.0.0.1:5678/cb") || redirectMatches("https://a.example/cb", "https://a.example/cb2") {
		t.Fatal("redirect matching")
	}
}
