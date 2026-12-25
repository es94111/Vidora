package web

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/store"
)

func TestOAuthConsentExplainsWriteAndMeteredScopes(t *testing.T) {
	server, _, _ := apiTestServer(t)
	response := httptest.NewRecorder()
	server.renderConsent(response, oauthRequest{
		Email: "member@example.test", RedirectURI: "https://tool.example/callback",
		Scopes: []string{apitoken.ScopeRead, apitoken.ScopeWrite, apitoken.ScopeAI},
	}, store.OAuthClient{ClientName: "Example learning tool"}, "request-id")
	body := response.Body.String()
	for _, want := range []string{
		"讀取你的影片清單",
		"修改、移動、分享或刪除",
		"會產生費用",
		"任何單次執行",
		"數量與原因",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("consent does not explain %q", want)
		}
	}
}
