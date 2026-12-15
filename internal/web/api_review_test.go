package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/apitoken"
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
