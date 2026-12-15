package web

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/store"
)

// Personal API keys and OAuth grants, managed from the signed-in account page.
//
// These endpoints accept the browser session only. A bearer credential can
// never list, mint or revoke credentials, so an AI tool that holds one key
// cannot extend its own reach or lifetime.

const (
	maxAPITokenNameRunes = 64
	apiTokenBodyLimit    = 4 << 10
)

var (
	apiTokenIDPattern    = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)
	oauthClientIDPattern = regexp.MustCompile(`^vdr_client_[A-Za-z0-9_-]{22,64}$`)
)

// requireTokenManager admits the signed-in, non-guest account owner of a
// cookie session. It returns the session or writes the refusal.
func (s *Server) requireTokenManager(w http.ResponseWriter, r *http.Request) (*auth.Session, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.authEnabled() || s.store == nil {
		s.writeError(w, http.StatusNotFound, messageAPIDisabled)
		return nil, false
	}
	if principalOf(r) != nil || r.Header.Get("Authorization") != "" {
		// Credential management is cookie-only on purpose.
		s.writeError(w, http.StatusForbidden, "API 金鑰只能在登入後的帳號設定頁管理。")
		return nil, false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			s.writeError(w, http.StatusForbidden, MessageCrossOrigin)
			return nil, false
		}
	}
	session, ok := s.requireSession(w, r)
	if !ok {
		return nil, false
	}
	if account.Role(r.Context(), s.store, session.Email) == account.RoleGuest {
		s.writeError(w, http.StatusForbidden, messageAPIGuest)
		return nil, false
	}
	if retry := s.apiAccess.oauth.Allow("manage:" + strings.ToLower(session.Email)); retry > 0 {
		writeThrottled(w, messageAPIThrottled, retry)
		return nil, false
	}
	return session, true
}

type apiTokenView struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Hint       string   `json:"hint"`
	Scopes     []string `json:"scopes"`
	CreatedAt  string   `json:"created_at"`
	ExpiresAt  string   `json:"expires_at"`
	LastUsedAt *string  `json:"last_used_at"`
}

func viewAPIToken(row store.APIToken) apiTokenView {
	view := apiTokenView{
		ID:        row.ID,
		Name:      row.Name,
		Hint:      apitoken.PrefixPersonal + "…" + row.TokenHint,
		Scopes:    strings.Fields(row.Scopes),
		CreatedAt: row.CreatedAt,
		ExpiresAt: row.ExpiresAt,
	}
	if row.LastUsedAt != "" {
		last := row.LastUsedAt
		view.LastUsedAt = &last
	}
	return view
}

// apiTokensList answers GET /api/user/api-tokens.
func (s *Server) apiTokensList(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireTokenManager(w, r)
	if !ok {
		return
	}
	rows, err := s.store.ListAPITokens(r.Context(), session.Email, store.APITokenKindPersonal, s.apiAccess.now())
	if err != nil {
		s.logger.Error("列出 API 金鑰失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	tokens := make([]apiTokenView, 0, len(rows))
	for _, row := range rows {
		tokens = append(tokens, viewAPIToken(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tokens":           tokens,
		"limit":            apitoken.MaxPersonalTokens,
		"admin_allowed":    staffRole(session.Email),
		"max_days":         int(apitoken.MaxPersonalLifetime / (24 * time.Hour)),
		"max_admin_days":   int(apitoken.MaxAdminLifetime / (24 * time.Hour)),
		"default_days":     int(apitoken.DefaultPersonalLifetime / (24 * time.Hour)),
		"rate_limit_rpm":   apitoken.RequestsPerMinute,
		"available_scopes": apitoken.AllScopes,
	})
}

// validTokenName accepts 1–64 printable characters.
func validTokenName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > maxAPITokenNameRunes || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == ' ' || r == ' ' || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

// apiTokensCreate answers POST /api/user/api-tokens.
func (s *Server) apiTokensCreate(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireTokenManager(w, r)
	if !ok {
		return
	}
	if mediaType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]); !strings.EqualFold(mediaType, "application/json") {
		s.writeError(w, http.StatusUnsupportedMediaType, "請以 application/json 送出。")
		return
	}
	payload, ok := readJSONObject(w, r, apiTokenBodyLimit, true)
	if !ok {
		return
	}
	for key := range payload {
		switch key {
		case "name", "scopes", "expires_in_days":
		default:
			s.writeError(w, http.StatusBadRequest, "不支援的欄位："+key)
			return
		}
	}
	name, _ := payload["name"].(string)
	name = strings.TrimSpace(name)
	if !validTokenName(name) {
		s.writeError(w, http.StatusBadRequest, "名稱必須是 1 到 64 個可見字元。")
		return
	}
	scopes := []string{apitoken.ScopeRead}
	if raw, present := payload["scopes"]; present {
		list, isList := raw.([]any)
		if !isList || len(list) == 0 || len(list) > len(apitoken.AllScopes) {
			s.writeError(w, http.StatusBadRequest, "scopes 必須是非空的權限範圍陣列。")
			return
		}
		names := make([]string, 0, len(list))
		for _, item := range list {
			text, isText := item.(string)
			if !isText {
				s.writeError(w, http.StatusBadRequest, "scopes 只能包含字串。")
				return
			}
			names = append(names, text)
		}
		parsed, valid := apitoken.ParseScopes(strings.Join(names, " "))
		if !valid || len(parsed) == 0 {
			s.writeError(w, http.StatusBadRequest, "不支援的權限範圍。")
			return
		}
		scopes = parsed
	}
	isAdmin := apitoken.HasScope(strings.Join(scopes, " "), apitoken.ScopeAdmin)
	if isAdmin && !staffRole(session.Email) {
		s.writeError(w, http.StatusForbidden, messageAPIAdminRole)
		return
	}
	lifetime := apitoken.DefaultLifetime(scopes)
	if raw, present := payload["expires_in_days"]; present {
		number, isNumber := raw.(json.Number)
		days, err := number.Int64()
		if !isNumber || err != nil {
			s.writeError(w, http.StatusBadRequest, "expires_in_days 必須是整數。")
			return
		}
		maxDays := int64(apitoken.MaxLifetime(scopes) / (24 * time.Hour))
		if days < 1 || days > maxDays {
			s.writeError(w, http.StatusBadRequest, "有效天數必須介於 1 到 "+itoa(int(maxDays))+" 天。")
			return
		}
		lifetime = time.Duration(days) * 24 * time.Hour
	}
	now := s.apiAccess.now().UTC()
	_ = s.store.PruneAPITokens(r.Context(), now.Add(-apiPruneGrace))
	live, err := s.store.CountLiveAPITokens(r.Context(), session.Email, store.APITokenKindPersonal, now)
	if err != nil {
		s.logger.Error("計算 API 金鑰數量失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if live >= apitoken.MaxPersonalTokens {
		s.writeError(w, http.StatusConflict, "每個帳號最多 "+itoa(apitoken.MaxPersonalTokens)+" 把有效的 API 金鑰，請先撤銷不用的金鑰。")
		return
	}
	secret, err := apitoken.Mint(apitoken.PrefixPersonal)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	row, inserted, err := s.store.InsertAPITokenCapped(r.Context(), store.APIToken{
		Owner:     strings.ToLower(session.Email),
		Kind:      store.APITokenKindPersonal,
		Name:      name,
		TokenHash: apitoken.Hash(secret),
		TokenHint: apitoken.Hint(secret),
		Scopes:    apitoken.JoinScopes(scopes),
		CreatedAt: store.FormatTimestamp(now),
		ExpiresAt: store.FormatTimestamp(now.Add(lifetime)),
	}, apitoken.MaxPersonalTokens, now)
	if err != nil {
		s.logger.Error("建立 API 金鑰失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !inserted {
		s.writeError(w, http.StatusConflict, "每個帳號最多 "+itoa(apitoken.MaxPersonalTokens)+" 把有效的 API 金鑰，請先撤銷不用的金鑰。")
		return
	}
	s.auditAPI(r.Context(), session.Email, "api_token.create", row.ID,
		"scopes="+row.Scopes+" expires_at="+row.ExpiresAt)
	view := viewAPIToken(row)
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":  view,
		"secret": secret,
		"notice": "這是唯一一次顯示完整金鑰，請立刻妥善保存。",
	})
}

// apiTokensRevoke answers DELETE /api/user/api-tokens/{tokenId}.
func (s *Server) apiTokensRevoke(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireTokenManager(w, r)
	if !ok {
		return
	}
	id := r.PathValue("tokenId")
	if !apiTokenIDPattern.MatchString(id) {
		s.writeError(w, http.StatusNotFound, "找不到這把 API 金鑰。")
		return
	}
	revoked, err := s.store.RevokeAPIToken(r.Context(), session.Email, store.APITokenKindPersonal, id)
	if err != nil {
		s.logger.Error("撤銷 API 金鑰失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !revoked {
		// Someone else's id answers exactly like a missing one (no BOLA oracle).
		s.writeError(w, http.StatusNotFound, "找不到這把 API 金鑰。")
		return
	}
	s.auditAPI(r.Context(), session.Email, "api_token.revoke", id, "")
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

// oauthGrantsList answers GET /api/user/oauth-grants.
func (s *Server) oauthGrantsList(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireTokenManager(w, r)
	if !ok {
		return
	}
	grants, err := s.store.ListOAuthGrants(r.Context(), session.Email, s.apiAccess.now())
	if err != nil {
		s.logger.Error("列出 OAuth 授權失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	views := make([]map[string]any, 0, len(grants))
	for _, grant := range grants {
		var lastUsed any
		if grant.LastUsedAt != "" {
			lastUsed = grant.LastUsedAt
		}
		views = append(views, map[string]any{
			"client_id":    grant.ClientID,
			"client_name":  grant.ClientName,
			"scopes":       strings.Fields(grant.Scopes),
			"created_at":   grant.CreatedAt,
			"last_used_at": lastUsed,
			"expires_at":   grant.ExpiresAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": views})
}

// oauthGrantsRevoke answers DELETE /api/user/oauth-grants/{clientId}: every
// access and refresh token the account gave that client stops working.
func (s *Server) oauthGrantsRevoke(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireTokenManager(w, r)
	if !ok {
		return
	}
	clientID := r.PathValue("clientId")
	if !oauthClientIDPattern.MatchString(clientID) {
		s.writeError(w, http.StatusNotFound, "找不到這個授權。")
		return
	}
	count, err := s.store.RevokeOAuthGrants(r.Context(), session.Email, clientID)
	if err != nil {
		s.logger.Error("撤銷 OAuth 授權失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if count == 0 {
		s.writeError(w, http.StatusNotFound, "找不到這個授權。")
		return
	}
	s.auditAPI(r.Context(), session.Email, "oauth_grant.revoke", clientID, "grants="+itoa(count))
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}
