package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/store"
)

func ensureAdminUser(t *testing.T, server *Server, email string) {
	t.Helper()
	if _, err := server.store.DB().ExecContext(context.Background(),
		"INSERT INTO admin_users (email, created_at, updated_at) VALUES (?, ?, ?) ON CONFLICT(email) DO NOTHING",
		email, "2026-05-04T12:00:00Z", "2026-05-04T12:00:00Z"); err != nil {
		t.Fatalf("admin user: %v", err)
	}
}

// oauthTokensFor walks a full authorization and returns the token response.
func oauthTokensFor(t *testing.T, server *Server, cookie *http.Cookie) (string, map[string]any) {
	t.Helper()
	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	verifier, challenge := pkcePair()
	location := authorize(t, server, cookie, url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"vidora.read"},
	}, "approve")
	issued := tokenRequest(t, server, url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
		"code": {location.Query().Get("code")}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if issued.Code != http.StatusOK {
		t.Fatalf("exchange status = %d, body = %s", issued.Code, issued.Body)
	}
	return clientID, decodeObject(t, issued)
}

func TestAPICredentialsDieWithAccountWideSignOut(t *testing.T) {
	for _, via := range []string{"admin", "user"} {
		t.Run(via, func(t *testing.T) {
			server, manager, service := apiTestServer(t)
			ctx := context.Background()
			ensureAdminUser(t, server, apiTestUser)
			cookie := signedIn(t, manager, apiTestUser)
			secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
			clientID, tokens := oauthTokensFor(t, server, cookie)
			access := tokens["access_token"].(string)
			for _, key := range []string{secret, access} {
				if got := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(key), nil, ""); got.Code != http.StatusOK {
					t.Fatalf("before sign-out status = %d", got.Code)
				}
			}
			switch via {
			case "admin":
				if _, err := service.RevokeUser(ctx, adminTestStaff, apiTestUser); err != nil {
					t.Fatalf("revoke user: %v", err)
				}
			case "user":
				if _, err := manager.RevokeAccountSessions(ctx, apiTestUser); err != nil {
					t.Fatalf("sign out everywhere: %v", err)
				}
			}
			for _, key := range []string{secret, access} {
				if got := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(key), nil, ""); got.Code != http.StatusUnauthorized {
					t.Fatalf("after sign-out status = %d", got.Code)
				}
			}
			refresh := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
				"refresh_token": {tokens["refresh_token"].(string)}})
			if refresh.Code != http.StatusBadRequest || decodeObject(t, refresh)["error"] != "invalid_grant" {
				t.Fatalf("refresh after sign-out status = %d, body = %s", refresh.Code, refresh.Body)
			}
		})
	}
}

func TestAPIStaleCredentialIsRejectedEvenIfRowWasMissed(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	secret, id := createPAT(t, server, cookie, `{"name":"agent"}`)
	// Mark the account signed out without touching the token row.
	if _, err := server.store.DB().ExecContext(ctx,
		"INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?)",
		apiTestUser, time.Now().Add(time.Minute).Unix(), "2026-05-04T12:00:00Z"); err != nil {
		t.Fatalf("revoke mark: %v", err)
	}
	var revokedAt string
	_ = server.store.DB().QueryRowContext(ctx, "SELECT revoked_at FROM api_tokens WHERE id = ?", id).Scan(&revokedAt)
	if revokedAt != "" {
		t.Fatal("the row must still look live for this test")
	}
	if got := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(secret), nil, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("stale key status = %d", got.Code)
	}
}

func TestOAuthCodeExchangeWithoutRedirectURI(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	cookie := signedIn(t, manager, apiTestUser)
	verifier, challenge := pkcePair()
	base := url.Values{"response_type": {"code"}, "client_id": {clientID},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"vidora.read"}}

	// Left out at authorize: may be left out at the token endpoint.
	location := authorize(t, server, cookie, base, "approve")
	exchange := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
		"code": {location.Query().Get("code")}, "code_verifier": {verifier}}
	if got := tokenRequest(t, server, exchange); got.Code != http.StatusOK {
		t.Fatalf("exchange without redirect_uri status = %d, body = %s", got.Code, got.Body)
	}

	// Sent at authorize: must be repeated at the token endpoint.
	withRedirect := cloneValues(base)
	withRedirect.Set("redirect_uri", redirect)
	location = authorize(t, server, cookie, withRedirect, "approve")
	exchange.Set("code", location.Query().Get("code"))
	if got := tokenRequest(t, server, exchange); got.Code != http.StatusBadRequest {
		t.Fatalf("missing repeated redirect_uri status = %d", got.Code)
	}
}

func TestAdminAPIReachesEmailRoutesAndBodylessChanges(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ensureAdminUser(t, server, apiTestUser)
	staff := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin"]}`)

	got := apiCall(t, server, http.MethodGet, "/api/v1/admin/users/"+apiTestUser+"/shares", bearer(adminKey), nil, "")
	if got.Code != http.StatusOK {
		t.Fatalf("email route via REST status = %d, body = %s", got.Code, got.Body)
	}
	reply := mcpCall(t, server, adminKey, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"admin_api_request","arguments":{"method":"POST","path":"/api/admin/users/`+apiTestUser+`/revoke-sessions"}}}`)
	result, ok := reply["result"].(map[string]any)
	if !ok || result["isError"] != false {
		t.Fatalf("bodyless POST to an email route via MCP = %v", reply)
	}
	if text := result["content"].([]any)[0].(map[string]any)["text"].(string); !strings.Contains(text, "revoked") {
		t.Fatalf("revoke-sessions answer = %s", text)
	}
}

func TestMCPRecorderCapsBufferedAnswer(t *testing.T) {
	recorder := newMCPRecorder()
	chunk := make([]byte, 1<<20)
	var err error
	for i := 0; i < 8 && err == nil; i++ {
		_, err = recorder.Write(chunk)
	}
	if err == nil || !recorder.overflow || recorder.body.Len() != 0 {
		t.Fatalf("overflow = %v, buffered = %d, err = %v", recorder.overflow, recorder.body.Len(), err)
	}
	small := newMCPRecorder()
	small.Header().Set("Content-Type", "application/json")
	if _, err := small.Write([]byte(`{}`)); err != nil || small.Code != http.StatusOK || small.body.String() != `{}` {
		t.Fatalf("small write: code %d body %q err %v", small.Code, small.body.String(), err)
	}
}

func TestBadTokensFromSharedAddressDoNotLockOutValidKeys(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
	server.apiAccess.failures = apitoken.NewLimiter(2, time.Minute, 64, nil)
	bad := bearer("vdr_pat_" + strings.Repeat("b", 43))
	for i := 0; i < 2; i++ {
		if got := apiCall(t, server, http.MethodGet, "/api/v1/me", bad, nil, ""); got.Code != http.StatusUnauthorized {
			t.Fatalf("bad token %d status = %d", i, got.Code)
		}
	}
	if got := apiCall(t, server, http.MethodGet, "/api/v1/me", bad, nil, ""); got.Code != http.StatusTooManyRequests {
		t.Fatalf("bad token over budget status = %d", got.Code)
	}
	if got := apiCall(t, server, http.MethodGet, "/api/v1/me", bearer(secret), nil, ""); got.Code != http.StatusOK {
		t.Fatalf("valid key from the same address status = %d", got.Code)
	}
}

func TestUserActivityHidesOtherOwnersVideoTitles(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
	theirs, _ := server.store.CreateVideo(ctx, "別人的秘密標題", nil, nil, adminTestStaff, "")
	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos/"+theirs["id"].(string), bearer(secret), nil, ""); got.Code != http.StatusNotFound {
		t.Fatalf("other owner's video status = %d", got.Code)
	}
	own := apiCall(t, server, http.MethodGet, "/api/user/activity?type=api", nil, cookie, "")
	if own.Code != http.StatusOK {
		t.Fatalf("own activity status = %d, body = %s", own.Code, own.Body)
	}
	if strings.Contains(own.Body.String(), "別人的秘密標題") {
		t.Fatalf("own activity leaks another owner's title: %s", own.Body)
	}
}

func TestRefreshCannotOutliveRevokeDuringRotation(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	_, tokens := oauthTokensFor(t, server, cookie)
	row, found, err := server.store.APITokenByHash(ctx, apitoken.Hash(tokens["refresh_token"].(string)))
	if err != nil || !found {
		t.Fatalf("refresh row: %v %v", found, err)
	}
	expires := time.Now().Add(time.Hour).UTC().Format("2006-01-02T15:04:05.000000+00:00")
	pair := func(kind, hash string) store.APIToken {
		return store.APIToken{Owner: apiTestUser, Kind: kind, TokenHash: hash, ClientID: row.ClientID,
			FamilyID: row.FamilyID, ExpiresAt: expires}
	}
	// A cancelled request rolls back: the parent stays usable, not "replayed".
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := server.store.InsertOAuthTokenPair(cancelled, pair(store.APITokenKindAccess, "c1"),
		pair(store.APITokenKindRefresh, "c2"), row.ID, row.CreatedAt, time.Now()); err == nil {
		t.Fatal("a cancelled context must fail the transaction")
	}
	if again, _, _ := server.store.APITokenByHash(ctx, row.TokenHash); again.RotatedAt != "" {
		t.Fatal("a failed refresh must leave the parent unrotated")
	}
	// The grant is revoked while a refresh is in flight: the pair is refused.
	if _, err := server.store.RevokeOAuthGrants(ctx, apiTestUser, row.ClientID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	outcome, err := server.store.InsertOAuthTokenPair(ctx, pair(store.APITokenKindAccess, "a1"),
		pair(store.APITokenKindRefresh, "r1"), row.ID, row.CreatedAt, time.Now())
	if err != nil || outcome != store.PairRevoked {
		t.Fatalf("pair after revoke outcome = %v (%v)", outcome, err)
	}
	var count int
	_ = server.store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM api_tokens WHERE token_hash IN ('a1', 'r1', 'c1', 'c2')").Scan(&count)
	if count != 0 {
		t.Fatalf("rows written = %d", count)
	}
}

func TestScopeDeniedCallsCountAgainstKeyBudget(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
	server.apiAccess.perToken = apitoken.NewLimiter(2, time.Minute, 64, nil)
	for i := 0; i < 2; i++ {
		if got := apiCall(t, server, http.MethodGet, "/api/v1/admin/overview", bearer(secret), nil, ""); got.Code != http.StatusForbidden {
			t.Fatalf("denied call %d status = %d", i, got.Code)
		}
	}
	if got := apiCall(t, server, http.MethodGet, "/api/v1/admin/overview", bearer(secret), nil, ""); got.Code != http.StatusTooManyRequests {
		t.Fatalf("denied call over budget status = %d", got.Code)
	}
}

func TestOAuthTokenBudgetIsPerGrantNotPerAddress(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	// Budget 2 per key: the old per-address key would refuse the 3rd token call.
	server.apiAccess.oauth = apitoken.NewLimiter(2, time.Minute, 64, nil)
	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	verifier, challenge := pkcePair()
	refreshTokens := []string{}
	// Two users of one hosted client behind one address.
	for _, email := range []string{apiTestUser, adminTestStaff} {
		location := authorize(t, server, signedIn(t, manager, email), url.Values{
			"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
			"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"vidora.read"},
		}, "approve")
		issued := tokenRequest(t, server, url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
			"code": {location.Query().Get("code")}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
		if issued.Code != http.StatusOK {
			t.Fatalf("exchange status = %d, body = %s", issued.Code, issued.Body)
		}
		refreshTokens = append(refreshTokens, decodeObject(t, issued)["refresh_token"].(string))
	}
	for _, refresh := range refreshTokens {
		got := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
			"refresh_token": {refresh}})
		if got.Code != http.StatusOK {
			t.Fatalf("refresh status = %d, body = %s", got.Code, got.Body)
		}
	}
}

func TestOAuthGrantListShowsApprovalTime(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	clientID, tokens := oauthTokensFor(t, server, cookie)
	before, _ := server.store.ListOAuthGrants(ctx, apiTestUser, time.Now())
	if len(before) != 1 {
		t.Fatalf("grants = %v", before)
	}
	time.Sleep(10 * time.Millisecond)
	if got := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
		"refresh_token": {tokens["refresh_token"].(string)}}); got.Code != http.StatusOK {
		t.Fatalf("refresh status = %d", got.Code)
	}
	after, _ := server.store.ListOAuthGrants(ctx, apiTestUser, time.Now())
	if len(after) != 1 || after[0].CreatedAt != before[0].CreatedAt {
		t.Fatalf("approval time moved on refresh: before %v after %v", before, after)
	}
}

func TestActivityCSVCutsLongAnswers(t *testing.T) {
	server, _, _ := apiTestServer(t)
	ctx := context.Background()
	video, err := server.store.CreateVideo(ctx, "長回答", nil, nil, apiTestUser, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	ask := server.store.BeginAskActivity(ctx, apiTestUser, video["id"].(string), "問題？", 0, "req-long", "")
	ask.Answer = strings.Repeat("答", 5000)
	ask.Finish(ctx, "success")
	body, _, err := server.activity.ExportCSV(ctx, adminTestStaff, map[string]string{"type": "ai"})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if !strings.Contains(string(body), strings.Repeat("答", 1000)) || strings.Contains(string(body), strings.Repeat("答", 1001)) {
		t.Fatal("the CSV must carry exactly the first 1000 characters of the answer")
	}
}

func TestJunkRefreshTokensDoNotSpendGrantBudget(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	clientID, tokens := oauthTokensFor(t, server, cookie)
	server.apiAccess.oauth = apitoken.NewLimiter(1, time.Minute, 64, nil)
	for i := 0; i < 3; i++ {
		got := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
			"refresh_token": {"vdr_junk_" + strings.Repeat("x", i+10)}})
		if got.Code != http.StatusBadRequest {
			t.Fatalf("junk refresh %d status = %d", i, got.Code)
		}
	}
	got := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
		"refresh_token": {tokens["refresh_token"].(string)}})
	if got.Code != http.StatusOK {
		t.Fatalf("real refresh after junk status = %d, body = %s", got.Code, got.Body)
	}
}

func TestOAuthGrantShowsLastUse(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	_, tokens := oauthTokensFor(t, server, cookie)
	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(tokens["access_token"].(string)), nil, ""); got.Code != http.StatusOK {
		t.Fatalf("access call status = %d, body = %s", got.Code, got.Body)
	}
	grants, err := server.store.ListOAuthGrants(ctx, apiTestUser, time.Now())
	if err != nil || len(grants) != 1 || grants[0].LastUsedAt == "" {
		t.Fatalf("grant last use missing: %v (%v)", grants, err)
	}
}

func TestAIActivityDoesNotShowAnotherOwnersLiveTitle(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	theirs, err := server.store.CreateVideo(ctx, "別人的即時標題", nil, nil, adminTestStaff, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	ask := server.store.BeginAskActivity(ctx, apiTestUser, theirs["id"].(string), "問題？", 0, "req-other", "")
	ask.Finish(ctx, "error")
	// The owner renames it later: the asker keeps the title they saw, not the new one.
	if _, err := server.store.DB().ExecContext(ctx, "UPDATE videos SET title = ? WHERE id = ?",
		"改名後的私人標題", theirs["id"]); err != nil {
		t.Fatalf("rename: %v", err)
	}
	own := apiCall(t, server, http.MethodGet, "/api/user/activity?type=ai", nil, cookie, "")
	if own.Code != http.StatusOK {
		t.Fatalf("own activity status = %d, body = %s", own.Code, own.Body)
	}
	if strings.Contains(own.Body.String(), "改名後的私人標題") {
		t.Fatalf("AI activity leaks another owner's live title: %s", own.Body)
	}
}

func TestNarrowRefreshKeepsWholeGrant(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	staff := signedIn(t, manager, adminTestStaff)
	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	verifier, challenge := pkcePair()
	location := authorize(t, server, staff, url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"vidora.read vidora.admin"},
	}, "approve")
	issued := tokenRequest(t, server, url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
		"code": {location.Query().Get("code")}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if issued.Code != http.StatusOK {
		t.Fatalf("exchange status = %d, body = %s", issued.Code, issued.Body)
	}
	refresh := decodeObject(t, issued)["refresh_token"].(string)
	narrow := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
		"refresh_token": {refresh}, "scope": {"vidora.read"}})
	if narrow.Code != http.StatusOK {
		t.Fatalf("narrow refresh status = %d, body = %s", narrow.Code, narrow.Body)
	}
	narrowed := decodeObject(t, narrow)
	if narrowed["scope"] != "vidora.read" {
		t.Fatalf("narrowed access scope = %v", narrowed["scope"])
	}
	wide := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
		"refresh_token": {narrowed["refresh_token"].(string)}, "scope": {"vidora.read vidora.admin"}})
	if wide.Code != http.StatusOK {
		t.Fatalf("grant shrank after a narrow refresh: status = %d, body = %s", wide.Code, wide.Body)
	}
}

func TestGrantListCombinesGrantsToOneClient(t *testing.T) {
	server, _, _ := apiTestServer(t)
	ctx := context.Background()
	now := time.Now()
	stamp := func(at time.Time) string { return store.FormatTimestamp(at) }
	for i, scopes := range []string{"vidora.read vidora.admin", "vidora.read"} {
		family := store.NewUUID()
		created := now.Add(time.Duration(i) * time.Minute)
		if _, err := server.store.InsertOAuthTokenPair(ctx,
			store.APIToken{Owner: adminTestStaff, Kind: store.APITokenKindAccess, TokenHash: "a" + family, ClientID: "c1",
				FamilyID: family, Scopes: scopes, CreatedAt: stamp(created), ExpiresAt: stamp(now.Add(time.Hour)),
				FamilyExpiresAt: stamp(now.Add(time.Duration(30-i*20) * 24 * time.Hour))},
			store.APIToken{Owner: adminTestStaff, Kind: store.APITokenKindRefresh, TokenHash: "r" + family, ClientID: "c1",
				FamilyID: family, Scopes: scopes, CreatedAt: stamp(created), ExpiresAt: stamp(now.Add(time.Duration(30-i*20) * 24 * time.Hour)),
				FamilyExpiresAt: stamp(now.Add(time.Duration(30-i*20) * 24 * time.Hour))},
			"", stamp(now), now); err != nil {
			t.Fatalf("insert grant %d: %v", i, err)
		}
	}
	grants, err := server.store.ListOAuthGrants(ctx, adminTestStaff, now)
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants = %v (%v)", grants, err)
	}
	if !strings.Contains(grants[0].Scopes, "vidora.admin") {
		t.Fatalf("combined grant hides the admin scope: %v", grants[0])
	}
}

func TestAuthorizeRepeatedParamDoesNotRedirectBeforeCheckingClient(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	got := apiCall(t, server, http.MethodGet, "/oauth/authorize?client_id=nobody&redirect_uri=https://evil.example/cb&state=a&state=b", nil, cookie, "")
	if got.Code >= 300 && got.Code < 400 {
		t.Fatalf("unknown client was redirected to %q", got.Header().Get("Location"))
	}
	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	ok := apiCall(t, server, http.MethodGet, "/oauth/authorize?client_id="+clientID+"&redirect_uri="+url.QueryEscape(redirect)+"&state=a&state=b", nil, cookie, "")
	location := ok.Header().Get("Location")
	if !strings.HasPrefix(location, redirect+"?") || !strings.Contains(location, "error=invalid_request") {
		t.Fatalf("checked client status = %d, location = %q", ok.Code, location)
	}
}

func TestMCPListVideosRefusesCommaTags(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
	reply := mcpCall(t, server, secret, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"list_videos","arguments":{"tags":["a,b"]}}}`)
	if _, failed := reply["error"]; !failed {
		t.Fatalf("comma tag was not refused: %v", reply)
	}
}

func TestExpiredTokensBehindOneAddressStillGet401(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	server.apiAccess.failures = apitoken.NewLimiter(2, time.Minute, 64, nil)
	secrets := []string{}
	for i := 0; i < 4; i++ {
		secret, _ := createPAT(t, server, cookie, `{"name":"agent`+strings.Repeat("x", i)+`"}`)
		secrets = append(secrets, secret)
	}
	past := store.FormatTimestamp(time.Now().Add(-time.Hour))
	if _, err := server.store.DB().ExecContext(ctx, "UPDATE api_tokens SET expires_at = ? WHERE owner = ?", past, apiTestUser); err != nil {
		t.Fatalf("expire: %v", err)
	}
	for i, secret := range secrets {
		got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(secret), nil, "")
		if got.Code != http.StatusUnauthorized {
			t.Fatalf("expired key %d status = %d, want the 401 that asks for a new token", i, got.Code)
		}
	}
}

func TestOwnActivityShowsAskQuestionsNotBackgroundUsage(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	now := store.FormatTimestamp(time.Now())
	if _, err := server.store.DB().ExecContext(ctx,
		"INSERT INTO ai_usage(id, owner, kind, model, operation, status, created_at, activity_actor, activity_viewer_type) "+
			"VALUES ('bg1', ?, 'chat', 'm', 'summary', 'success', ?, ?, 'account')", apiTestUser, now, apiTestUser); err != nil {
		t.Fatalf("usage: %v", err)
	}
	video, _ := server.store.CreateVideo(ctx, "提問影片", nil, nil, apiTestUser, "")
	ask := server.store.BeginAskActivity(ctx, apiTestUser, video["id"].(string), "真正的問題？", 0, "req-own", "")
	ask.Finish(ctx, "success")
	own := apiCall(t, server, http.MethodGet, "/api/user/activity?type=ai", nil, cookie, "")
	if own.Code != http.StatusOK {
		t.Fatalf("own activity status = %d, body = %s", own.Code, own.Body)
	}
	items := decodeObject(t, own)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["question"] != "真正的問題？" {
		t.Fatalf("own AI activity = %v", items)
	}
}

func TestRESTAdminAcceptsBodylessChange(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ensureAdminUser(t, server, apiTestUser)
	staff := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin"]}`)
	got := apiCall(t, server, http.MethodPost, "/api/v1/admin/users/"+apiTestUser+"/revoke-sessions", bearer(adminKey), nil, "")
	if got.Code >= 400 {
		t.Fatalf("bodyless REST admin change status = %d, body = %s", got.Code, got.Body)
	}
}

func TestMCPWhoamiIsOnTheTrail(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
	mcpCall(t, server, secret, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"whoami","arguments":{}}}`)
	var count int
	_ = server.store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM user_activity_log WHERE owner = ? AND action = 'tool whoami'", apiTestUser).Scan(&count)
	if count != 1 {
		t.Fatalf("whoami trail rows = %d", count)
	}
}

func TestRevokedClientCannotExchangePendingCode(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	clientID, _ := oauthTokensFor(t, server, cookie)
	redirect := "https://client.example/callback"
	verifier, challenge := pkcePair()
	location := authorize(t, server, cookie, url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"vidora.read"},
	}, "approve")
	if count, err := server.store.RevokeOAuthGrants(ctx, apiTestUser, clientID); err != nil || count != 1 {
		t.Fatalf("revoke = %d (%v)", count, err)
	}
	got := tokenRequest(t, server, url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
		"code": {location.Query().Get("code")}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if got.Code != http.StatusBadRequest {
		t.Fatalf("code exchanged after the grant was revoked: status = %d, body = %s", got.Code, got.Body)
	}
	if again, _ := server.store.RevokeOAuthGrants(ctx, apiTestUser, clientID); again != 0 {
		t.Fatalf("second revoke found %d grants", again)
	}
}

func TestKeyMintedJustAfterSignOutInSameSecondWorks(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
	now := time.Now()
	// The account was signed out everywhere earlier in this same second.
	if _, err := server.store.DB().ExecContext(ctx,
		"INSERT INTO revoked_accounts(email, revoked_before, revoked_at) VALUES (?, ?, ?)",
		apiTestUser, now.Unix(), store.FormatTimestamp(now.Add(-time.Microsecond))); err != nil {
		t.Fatalf("sign-out mark: %v", err)
	}
	if _, err := server.store.DB().ExecContext(ctx, "UPDATE api_tokens SET created_at = ? WHERE owner = ?",
		store.FormatTimestamp(now), apiTestUser); err != nil {
		t.Fatalf("created_at: %v", err)
	}
	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(secret), nil, ""); got.Code != http.StatusOK {
		t.Fatalf("key minted after the sign-out status = %d", got.Code)
	}
	if _, err := server.store.DB().ExecContext(ctx, "UPDATE revoked_accounts SET revoked_at = ? WHERE email = ?",
		store.FormatTimestamp(now.Add(time.Microsecond)), apiTestUser); err != nil {
		t.Fatalf("move mark: %v", err)
	}
	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(secret), nil, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("key minted before the sign-out status = %d", got.Code)
	}
}

func TestRESTAdminHeadActsLikeGet(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	staff := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin"]}`)
	if got := apiCall(t, server, http.MethodHead, "/api/v1/admin/overview", bearer(adminKey), nil, ""); got.Code != http.StatusOK {
		t.Fatalf("HEAD admin status = %d", got.Code)
	}
}

func TestJobListsArePagedAndMCPShowsActiveOnly(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
	owner := apiTestUser
	ids := []string{}
	for i := 0; i < 3; i++ {
		video, _ := server.store.CreateVideo(ctx, "工作影片", nil, nil, apiTestUser, "")
		job, err := server.store.CreateJob(ctx, store.JobOptions{VideoID: video["id"].(string), Owner: &owner})
		if err != nil {
			t.Fatalf("create job: %v", err)
		}
		ids = append(ids, job["id"].(string))
	}
	if _, err := server.store.DB().ExecContext(ctx, "UPDATE processing_jobs SET status = 'completed' WHERE id = ?", ids[0]); err != nil {
		t.Fatalf("finish job: %v", err)
	}
	paged := apiCall(t, server, http.MethodGet, "/api/v1/jobs?limit=2", bearer(secret), nil, "")
	if paged.Code != http.StatusOK {
		t.Fatalf("v1 jobs status = %d, body = %s", paged.Code, paged.Body)
	}
	body := decodeObject(t, paged)
	if len(body["jobs"].([]any)) != 2 || body["total"] != float64(3) {
		t.Fatalf("v1 jobs page = %v", body)
	}
	reply := mcpCall(t, server, secret, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_jobs","arguments":{}}}`)
	text := reply["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(text, ids[0]) || !strings.Contains(text, ids[1]) {
		t.Fatalf("list_jobs should list active jobs only: %s", text)
	}
}

func TestUnauthorizedChallengeAsksForReadOnly(t *testing.T) {
	server, _, _ := apiTestServer(t)
	got := apiCall(t, server, http.MethodPost, "/mcp", map[string]string{"Content-Type": "application/json"}, nil, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if got.Code != http.StatusUnauthorized || !strings.Contains(got.Header().Get("WWW-Authenticate"), `scope="vidora.read"`) {
		t.Fatalf("challenge = %d %q", got.Code, got.Header().Get("WWW-Authenticate"))
	}
}

func TestClientRevokingItsOldTokenDoesNotBlockNewCode(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	clientID, old := oauthTokensFor(t, server, cookie)
	redirect := "https://client.example/callback"
	verifier, challenge := pkcePair()
	location := authorize(t, server, cookie, url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"vidora.read"},
	}, "approve")
	if got := apiCall(t, server, http.MethodPost, "/oauth/revoke", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, nil,
		url.Values{"client_id": {clientID}, "token": {old["access_token"].(string)}}.Encode()); got.Code != http.StatusOK {
		t.Fatalf("client revoke status = %d", got.Code)
	}
	got := tokenRequest(t, server, url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
		"code": {location.Query().Get("code")}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if got.Code != http.StatusOK {
		t.Fatalf("new code refused after the client revoked its old token: %d %s", got.Code, got.Body)
	}
}

func TestRefreshDoesNotResetRequestBudget(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	clientID, tokens := oauthTokensFor(t, server, cookie)
	server.apiAccess.perToken = apitoken.NewLimiter(2, time.Minute, 64, nil)
	for i := 0; i < 2; i++ {
		if got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(tokens["access_token"].(string)), nil, ""); got.Code != http.StatusOK {
			t.Fatalf("call %d status = %d", i, got.Code)
		}
	}
	refreshed := tokenRequest(t, server, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
		"refresh_token": {tokens["refresh_token"].(string)}})
	if refreshed.Code != http.StatusOK {
		t.Fatalf("refresh status = %d, body = %s", refreshed.Code, refreshed.Body)
	}
	fresh := decodeObject(t, refreshed)["access_token"].(string)
	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(fresh), nil, ""); got.Code != http.StatusTooManyRequests {
		t.Fatalf("fresh access token status = %d, want 429 because the grant's budget is spent", got.Code)
	}
}

func TestRecentlyExpiredKeyKeepsItsOwn401(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	server.apiAccess.failures = apitoken.NewLimiter(1, time.Minute, 64, nil)
	first, _ := createPAT(t, server, cookie, `{"name":"old"}`)
	second, _ := createPAT(t, server, cookie, `{"name":"older"}`)
	past := store.FormatTimestamp(time.Now().Add(-time.Hour))
	if _, err := server.store.DB().ExecContext(ctx, "UPDATE api_tokens SET expires_at = ? WHERE owner = ?", past, apiTestUser); err != nil {
		t.Fatalf("expire: %v", err)
	}
	createPAT(t, server, cookie, `{"name":"new"}`)
	for i, old := range []string{first, second} {
		if got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(old), nil, ""); got.Code != http.StatusUnauthorized {
			t.Fatalf("recently expired key call %d status = %d, want 401", i, got.Code)
		}
	}
}

func TestGrantRevokeEarlierInSameSecondDoesNotBlockNewConsent(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	cookie := signedIn(t, manager, apiTestUser)
	consent := time.Now().UTC().Truncate(time.Second).Add(600 * time.Millisecond)
	server.apiAccess.now = func() time.Time { return consent }
	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	verifier, challenge := pkcePair()
	location := authorize(t, server, cookie, url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"vidora.read"},
	}, "approve")
	revokedAt := consent.Truncate(time.Second).Add(200 * time.Millisecond)
	if _, err := server.store.DB().ExecContext(ctx,
		"INSERT INTO auth_ephemeral (key, kind, payload, expires_at) VALUES (?, 'oauth_grant_revoked', ?, ?)",
		strings.ToLower(apiTestUser)+"\n"+clientID, store.FormatTimestamp(revokedAt),
		store.FormatTimestamp(time.Now().Add(10*time.Minute))); err != nil {
		t.Fatalf("mark: %v", err)
	}
	got := tokenRequest(t, server, url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
		"code": {location.Query().Get("code")}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if got.Code != http.StatusOK {
		t.Fatalf("consent given after the revoke was refused: %d %s", got.Code, got.Body)
	}
}

func TestReusedCodeRevokesTheGrantItIssued(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	redirect := "https://client.example/callback"
	clientID := registerClient(t, server, redirect)
	verifier, challenge := pkcePair()
	location := authorize(t, server, cookie, url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"vidora.read"},
	}, "approve")
	exchange := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
		"code": {location.Query().Get("code")}, "redirect_uri": {redirect}, "code_verifier": {verifier}}
	first := tokenRequest(t, server, exchange)
	if first.Code != http.StatusOK {
		t.Fatalf("first exchange status = %d, body = %s", first.Code, first.Body)
	}
	access := decodeObject(t, first)["access_token"].(string)
	if again := tokenRequest(t, server, exchange); again.Code != http.StatusBadRequest {
		t.Fatalf("second exchange status = %d", again.Code)
	}
	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos", bearer(access), nil, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("token from a reused code status = %d, want 401", got.Code)
	}
}

func TestBasicAuthFromProxyDoesNotBlockKeyPage(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	basic := map[string]string{"Authorization": "Basic dXNlcjpwYXNz"}
	for _, path := range []string{"/api/user/api-tokens", "/api/user/activity"} {
		if got := apiCall(t, server, http.MethodGet, path, basic, cookie, ""); got.Code != http.StatusOK {
			t.Fatalf("%s with a proxy Basic header status = %d, body = %s", path, got.Code, got.Body)
		}
		if got := apiCall(t, server, http.MethodGet, path, map[string]string{"Authorization": "Bearer junk"}, cookie, ""); got.Code != http.StatusForbidden {
			t.Fatalf("%s with a bearer header status = %d, want 403", path, got.Code)
		}
	}
}

func TestRESTAdminRefusesUnsupportedMethods(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	staff := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin"]}`)
	for _, method := range []string{http.MethodOptions, http.MethodPatch} {
		if got := apiCall(t, server, method, "/api/v1/admin/users", bearer(adminKey), nil, ""); got.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405", method, got.Code)
		}
	}
	var count int
	if err := server.store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_audit WHERE action = 'api.admin_request'").Scan(&count); err != nil {
		t.Fatalf("audit: %v", err)
	}
	if count != 0 {
		t.Fatalf("unsupported methods wrote %d admin audit rows", count)
	}
}

func TestMCPAdminBodyIsForwardedAsSent(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ensureAdminUser(t, server, apiTestUser)
	staff := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin"]}`)
	body := `{"monthly_limit":1e3}`
	rest := apiCall(t, server, http.MethodPut, "/api/v1/admin/users/"+apiTestUser,
		map[string]string{"Authorization": "Bearer " + adminKey, "Content-Type": "application/json"}, nil, body)
	reply := mcpCall(t, server, adminKey, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"admin_api_request","arguments":{"method":"PUT","path":"/api/admin/users/`+apiTestUser+`","body":`+body+`}}}`)
	result, ok := reply["result"].(map[string]any)
	if !ok {
		t.Fatalf("mcp reply = %v", reply)
	}
	if (rest.Code >= 400) != (result["isError"] == true) {
		t.Fatalf("REST status %d and MCP isError %v disagree on the same body", rest.Code, result["isError"])
	}
}

func TestDemotingToGuestRevokesKeys(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	ctx := context.Background()
	ensureAdminUser(t, server, apiTestUser)
	cookie := signedIn(t, manager, apiTestUser)
	createPAT(t, server, cookie, `{"name":"agent"}`)
	staff := signedIn(t, manager, adminTestStaff)
	adminKey, _ := createPAT(t, server, staff, `{"name":"admin","scopes":["vidora.admin"]}`)
	got := apiCall(t, server, http.MethodPut, "/api/v1/admin/users/"+apiTestUser,
		map[string]string{"Authorization": "Bearer " + adminKey, "Content-Type": "application/json"}, nil, `{"membership_role":"guest"}`)
	if got.Code >= 400 {
		t.Fatalf("demote status = %d, body = %s", got.Code, got.Body)
	}
	var live int
	if err := server.store.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM api_tokens WHERE owner = ? AND revoked_at = ''", apiTestUser).Scan(&live); err != nil {
		t.Fatalf("count: %v", err)
	}
	if live != 0 {
		t.Fatalf("%d keys still live after the demotion to guest", live)
	}
}

func TestRefusedAPICallsAreOnTheTrail(t *testing.T) {
	server, manager, _ := apiTestServer(t)
	cookie := signedIn(t, manager, apiTestUser)
	secret, _ := createPAT(t, server, cookie, `{"name":"agent"}`)
	if got := apiCall(t, server, http.MethodGet, "/api/v1/videos?limit=9999", bearer(secret), nil, ""); got.Code != http.StatusBadRequest {
		t.Fatalf("bad page size status = %d", got.Code)
	}
	if n := countActivity(t, server, "owner = ? AND source = 'api' AND status_code = 400", apiTestUser); n != 1 {
		t.Fatalf("refused read calls recorded = %d, want 1", n)
	}
}
