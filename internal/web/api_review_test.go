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
	// The refresh was consumed, then the grant was revoked before the new pair
	// was stored: the store must refuse the pair.
	if _, err := server.store.ConsumeRefreshToken(ctx, row.ID, time.Now()); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if _, err := server.store.RevokeOAuthGrants(ctx, apiTestUser, row.ClientID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	expires := time.Now().Add(time.Hour).UTC().Format("2006-01-02T15:04:05.000000+00:00")
	pair := func(kind, hash string) store.APIToken {
		return store.APIToken{Owner: apiTestUser, Kind: kind, TokenHash: hash, ClientID: row.ClientID,
			FamilyID: row.FamilyID, ExpiresAt: expires}
	}
	stored, err := server.store.InsertOAuthTokenPair(ctx, pair(store.APITokenKindAccess, "a1"),
		pair(store.APITokenKindRefresh, "r1"), row.ID, time.Now().Unix())
	if err != nil || stored {
		t.Fatalf("pair after revoke stored = %v (%v)", stored, err)
	}
	var count int
	_ = server.store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM api_tokens WHERE token_hash IN ('a1', 'r1')").Scan(&count)
	if count != 0 {
		t.Fatalf("rows written after revoke = %d", count)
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
