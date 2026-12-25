package web

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/store"
)

// OAuth 2.1 authorization server for AI tools (MCP clients and others).
//
//   - Public clients only, registered dynamically (RFC 7591); no client secrets.
//   - Authorization code with PKCE S256 only (OAuth 2.1 §4.1); no implicit or
//     password grants.
//   - Exact redirect URI matching (loopback ports may vary, RFC 8252 §7.3).
//   - The user approves every grant on a server-rendered consent page. The
//     approval is bound to the browser session that saw it.
//   - Authorization codes live 60 seconds and are single use.
//   - Refresh tokens rotate on every use; presenting a rotated one revokes the
//     whole grant (OAuth 2.1 §4.3.1, refresh token replay detection).
//   - Access tokens are audience-bound to the resource the client named
//     (RFC 8707) and last one hour.
//   - Authorization responses carry iss (RFC 9207) against mix-up attacks.

const (
	oauthCodeTTL       = 60 * time.Second
	oauthPendingTTL    = 10 * time.Minute
	oauthConsentTTL    = 10 * time.Minute
	oauthClientCap     = 500
	oauthClientIdleTTL = 24 * time.Hour
	// A client that once completed an authorization is kept well past the
	// longest grant, because AI tools cache their client_id and reuse it to
	// reconnect after a revoke or an expired grant.
	oauthUsedClientTTL  = 400 * 24 * time.Hour
	oauthMaxRedirects   = 5
	oauthMaxRedirectLen = 512
	oauthMaxStateLen    = 1024
	oauthFormLimit      = 8 << 10
	oauthRegisterLimit  = 8 << 10
	oauthResumeCookie   = "vidora_oauth_resume"

	ephemeralOAuthPending = "oauth_pending"
	ephemeralOAuthConsent = "oauth_consent"
	ephemeralOAuthCode    = "oauth_code"
	// ephemeralOAuthCodeUsed remembers a spent code's grant for a while, so a
	// second exchange of the same code revokes what the first one issued
	// (OAuth 2.1 section 4.1.3).
	ephemeralOAuthCodeUsed = "oauth_code_used"
	oauthCodeUsedMemory    = 10 * time.Minute

	oauthClientPrefix = "vdr_client_"
)

var (
	oauthOpaqueIDPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	oauthChallengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	oauthVerifierPattern  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	oauthSchemePattern    = regexp.MustCompile(`^[a-z][a-z0-9+.-]{1,63}$`)
	oauthStatePattern     = regexp.MustCompile(`^[\x20-\x7e]*$`)

	// Schemes a redirect may never use: script, local-file and opaque
	// document schemes, and plain web schemes outside loopback.
	oauthForbiddenSchemes = map[string]bool{
		"javascript": true, "data": true, "file": true, "vbscript": true, "about": true,
		"blob": true, "filesystem": true, "view-source": true, "ws": true, "wss": true,
		"ftp": true, "mailto": true, "tel": true, "sms": true, "intent": true, "chrome": true,
		"chrome-extension": true, "moz-extension": true, "jar": true,
	}
)

// randomOpaque returns 32 random bytes, base64url without padding (43 chars).
func randomOpaque() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func (s *Server) oauthIssuer(r *http.Request) string {
	origin, _, _, _ := RequestInfo(r)
	return origin
}

// ---------------------------------------------------------------------------
// Discovery
// ---------------------------------------------------------------------------

func (s *Server) oauthAvailable(w http.ResponseWriter) bool {
	if !s.authEnabled() || s.store == nil || s.sessions == nil {
		s.writeError(w, http.StatusNotFound, messageAPIDisabled)
		return false
	}
	return true
}

// oauthServerMetadata answers RFC 8414 discovery.
func (s *Server) oauthServerMetadata(w http.ResponseWriter, r *http.Request) {
	if !s.oauthAvailable(w) {
		return
	}
	issuer := s.oauthIssuer(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         issuer,
		"authorization_endpoint":                         issuer + "/oauth/authorize",
		"token_endpoint":                                 issuer + "/oauth/token",
		"registration_endpoint":                          issuer + "/oauth/register",
		"revocation_endpoint":                            issuer + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               apitoken.AllScopes,
		"authorization_response_iss_parameter_supported": true,
		"service_documentation":                          issuer + "/openapi.yaml",
	})
}

// oauthResourceMetadata answers RFC 9728 discovery for the API.
func (s *Server) oauthResourceMetadata(w http.ResponseWriter, r *http.Request) {
	s.writeResourceMetadata(w, r, "")
}

// oauthResourceMetadataMCP answers RFC 9728 discovery for /mcp.
func (s *Server) oauthResourceMetadataMCP(w http.ResponseWriter, r *http.Request) {
	s.writeResourceMetadata(w, r, "/mcp")
}

func (s *Server) writeResourceMetadata(w http.ResponseWriter, r *http.Request, suffix string) {
	if !s.oauthAvailable(w) {
		return
	}
	issuer := s.oauthIssuer(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 issuer + suffix,
		"authorization_servers":    []string{issuer},
		"scopes_supported":         apitoken.AllScopes,
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "Vidora",
		"resource_documentation":   issuer + "/openapi.yaml",
	})
}

// ---------------------------------------------------------------------------
// Dynamic client registration (RFC 7591)
// ---------------------------------------------------------------------------

func oauthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, status, map[string]any{"error": code, "error_description": description})
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// validRedirectURI applies the OAuth 2.1 / RFC 8252 redirect rules.
func validRedirectURI(raw string) bool {
	if raw == "" || len(raw) > oauthMaxRedirectLen || strings.ContainsAny(raw, " \t\r\n\\") {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Fragment != "" || strings.Contains(raw, "#") || parsed.User != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != parsed.Scheme || oauthForbiddenSchemes[scheme] || !oauthSchemePattern.MatchString(scheme) {
		return false
	}
	switch scheme {
	case "https":
		return parsed.Hostname() != "" && parsed.Opaque == ""
	case "http":
		return parsed.Opaque == "" && isLoopbackHost(parsed.Hostname())
	default:
		// Private-use URI scheme for a native app (RFC 8252 §7.1).
		return true
	}
}

// redirectMatches compares a requested redirect URI with a registered one:
// exact string match, except that a loopback http redirect may use any port.
func redirectMatches(registered, requested string) bool {
	if registered == requested {
		return true
	}
	reg, errA := url.Parse(registered)
	req, errB := url.Parse(requested)
	if errA != nil || errB != nil || reg.Scheme != "http" || req.Scheme != "http" ||
		!isLoopbackHost(reg.Hostname()) || reg.Hostname() != req.Hostname() {
		return false
	}
	return reg.Path == req.Path && reg.RawQuery == req.RawQuery && req.User == nil && req.Fragment == ""
}

func validClientName(name string) bool {
	return name == "" || validTokenName(name)
}

// oauthRegister answers POST /oauth/register.
func (s *Server) oauthRegister(w http.ResponseWriter, r *http.Request) {
	if !s.oauthAvailable(w) {
		return
	}
	_, loginIP, _, _ := RequestInfo(r)
	if retry := s.apiAccess.register.Allow("ip:" + loginIP); retry > 0 {
		w.Header().Set("Retry-After", itoa(retry))
		oauthError(w, http.StatusTooManyRequests, "slow_down", "註冊太頻繁，請稍後再試。")
		return
	}
	if mediaType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]); !strings.EqualFold(mediaType, "application/json") {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "請以 application/json 送出。")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, oauthRegisterLimit+1))
	if err != nil || len(body) > oauthRegisterLimit {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "請求內容過大或無法讀取。")
		return
	}
	var metadata struct {
		RedirectURIs            []string `json:"redirect_uris"`
		ClientName              string   `json:"client_name"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		Scope                   string   `json:"scope"`
	}
	if err := json.Unmarshal(body, &metadata); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "請求內容必須是有效的 JSON 物件。")
		return
	}
	if len(metadata.RedirectURIs) == 0 || len(metadata.RedirectURIs) > oauthMaxRedirects {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris 必須有 1 到 5 個。")
		return
	}
	for _, uri := range metadata.RedirectURIs {
		if !validRedirectURI(uri) {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri",
				"redirect_uri 必須是 https、本機迴路 http，或原生應用程式的自訂 scheme，且不可含片段。")
			return
		}
	}
	name := strings.TrimSpace(metadata.ClientName)
	if !validClientName(name) {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "client_name 必須是 64 個以內的可見字元。")
		return
	}
	if metadata.TokenEndpointAuthMethod != "" && metadata.TokenEndpointAuthMethod != "none" {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "只支援公開用戶端（token_endpoint_auth_method=none）。")
		return
	}
	for _, grant := range metadata.GrantTypes {
		if grant != "authorization_code" && grant != "refresh_token" {
			oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "只支援 authorization_code 與 refresh_token。")
			return
		}
	}
	for _, response := range metadata.ResponseTypes {
		if response != "code" {
			oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "只支援 response_type=code。")
			return
		}
	}
	if _, ok := apitoken.ParseScopes(metadata.Scope); !ok {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "不支援的權限範圍。")
		return
	}
	now := s.apiAccess.now().UTC()
	_ = s.store.PruneOAuthClients(r.Context(), now.Add(-oauthClientIdleTTL), now.Add(-oauthUsedClientTTL), now)
	suffix, err := randomOpaque()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	clientID := oauthClientPrefix + suffix[:32]
	uris, _ := json.Marshal(metadata.RedirectURIs)
	stored, err := s.store.InsertOAuthClientCapped(r.Context(), store.OAuthClient{
		ClientID: clientID, ClientName: name, RedirectURIs: string(uris), CreatedAt: store.FormatTimestamp(now),
	}, oauthClientCap, now.Add(-oauthPendingTTL))
	if err != nil {
		s.logger.Error("註冊 OAuth 用戶端失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !stored {
		oauthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "已註冊的用戶端太多，請稍後再試。")
		return
	}
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  clientID,
		"client_id_issued_at":        now.Unix(),
		"client_name":                name,
		"redirect_uris":              metadata.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// ---------------------------------------------------------------------------
// Authorization endpoint
// ---------------------------------------------------------------------------

// oauthRequest is one validated authorization request.
type oauthRequest struct {
	ClientID      string   `json:"client_id"`
	RedirectURI   string   `json:"redirect_uri"`
	CodeChallenge string   `json:"code_challenge"`
	Scopes        []string `json:"scopes"`
	State         string   `json:"state"`
	Resource      string   `json:"resource"`
	// RedirectSent records that the authorize request carried redirect_uri,
	// which then must be repeated at the token endpoint (RFC 6749 4.1.3).
	RedirectSent bool `json:"redirect_sent,omitempty"`
	// IssuedAt is when the code was issued (unix seconds), so an account-wide
	// sign-out after consent also kills the unexchanged code.
	IssuedAt int64 `json:"iat,omitempty"`
	// Issued is the same moment as a full timestamp, so a grant revoke in the
	// same second as the consent is still told apart by its microseconds.
	Issued string `json:"issued,omitempty"`
	// Bound at consent time.
	Email string `json:"email,omitempty"`
	JTI   string `json:"jti,omitempty"`
}

func oauthPage(w http.ResponseWriter, status int, title, message string) {
	writeHTML(w, status, "<!doctype html><html lang=\"zh-Hant\"><meta charset=utf-8>"+
		"<meta name=viewport content=\"width=device-width,initial-scale=1\"><title>"+html.EscapeString(title)+
		"</title><body style=\"font-family:system-ui,sans-serif;max-width:32rem;margin:3rem auto;padding:0 1rem\">"+
		"<h1 style=\"font-size:1.25rem\">"+html.EscapeString(title)+"</h1><p>"+html.EscapeString(message)+
		"</p><p><a href=\"/workspace\">回到 Vidora</a></p></body></html>")
}

// redirectWithParams sends the browser back to the client with extra query
// parameters, keeping any query the registered redirect URI already has.
func redirectWithParams(w http.ResponseWriter, r *http.Request, target string, params url.Values) {
	parsed, err := url.Parse(target)
	if err != nil {
		oauthPage(w, http.StatusBadRequest, "授權失敗", "無法返回應用程式。")
		return
	}
	query := parsed.Query()
	for key, values := range params {
		for _, value := range values {
			query.Add(key, value)
		}
	}
	parsed.RawQuery = query.Encode()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", parsed.String())
	w.WriteHeader(http.StatusSeeOther)
}

func (s *Server) oauthRedirectError(w http.ResponseWriter, r *http.Request, request oauthRequest, code, description string) {
	params := url.Values{"error": {code}, "iss": {s.oauthIssuer(r)}}
	if description != "" {
		params.Set("error_description", description)
	}
	if request.State != "" {
		params.Set("state", request.State)
	}
	redirectWithParams(w, r, request.RedirectURI, params)
}

// loadClient returns the registered client and its redirect URIs.
func (s *Server) loadClient(r *http.Request, clientID string) (store.OAuthClient, []string, bool) {
	if !strings.HasPrefix(clientID, oauthClientPrefix) || len(clientID) > 96 {
		return store.OAuthClient{}, nil, false
	}
	client, found, err := s.store.OAuthClientByID(r.Context(), clientID)
	if err != nil || !found {
		return store.OAuthClient{}, nil, false
	}
	var uris []string
	if json.Unmarshal([]byte(client.RedirectURIs), &uris) != nil {
		return store.OAuthClient{}, nil, false
	}
	return client, uris, true
}

// singleParam returns a parameter that appears at most once (RFC 6749 §3.1).
func singleParam(values url.Values, key string) (string, bool) {
	list := values[key]
	if len(list) > 1 {
		return "", false
	}
	if len(list) == 0 {
		return "", true
	}
	return list[0], true
}

// parseAuthorizeRequest validates an authorization request. clientErr means the
// client or redirect URI could not be trusted: the error is shown here and the
// browser is never redirected.
func (s *Server) parseAuthorizeRequest(r *http.Request, values url.Values) (request oauthRequest, client store.OAuthClient, clientErr, redirectErr string) {
	for _, key := range []string{"client_id", "redirect_uri"} {
		if _, ok := singleParam(values, key); !ok {
			return request, client, "參數 " + key + " 重複。", ""
		}
	}
	// Other repeated parameters are only answered by redirect once the
	// redirect_uri has been checked against the client's registration.
	repeated := false
	for _, key := range []string{"response_type", "code_challenge", "code_challenge_method", "scope", "state", "resource"} {
		if _, ok := singleParam(values, key); !ok {
			repeated = true
		}
	}
	request.ClientID = values.Get("client_id")
	client, uris, ok := s.loadClient(r, request.ClientID)
	if !ok {
		return request, client, "找不到這個應用程式（client_id 無效）。", ""
	}
	requested := values.Get("redirect_uri")
	request.RedirectSent = requested != ""
	if requested == "" && len(uris) == 1 {
		requested = uris[0]
	}
	matched := false
	for _, uri := range uris {
		if requested != "" && redirectMatches(uri, requested) {
			matched = true
			break
		}
	}
	if !matched || !validRedirectURI(requested) {
		return request, client, "返回網址（redirect_uri）與應用程式註冊的不一致。", ""
	}
	request.RedirectURI = requested
	if repeated {
		return request, client, "", "invalid_request"
	}
	request.State = values.Get("state")
	if len(request.State) > oauthMaxStateLen || !oauthStatePattern.MatchString(request.State) {
		request.State = ""
		return request, client, "", "invalid_request"
	}
	if values.Get("response_type") != "code" {
		return request, client, "", "unsupported_response_type"
	}
	request.CodeChallenge = values.Get("code_challenge")
	if values.Get("code_challenge_method") != "S256" || !oauthChallengePattern.MatchString(request.CodeChallenge) {
		return request, client, "", "invalid_request"
	}
	scopes, ok := apitoken.ParseScopes(values.Get("scope"))
	if !ok {
		return request, client, "", "invalid_scope"
	}
	if len(scopes) == 0 {
		scopes = []string{apitoken.ScopeRead}
	}
	request.Scopes = scopes
	request.Resource = values.Get("resource")
	if request.Resource != "" && !apiResourceAllowed(r, request.Resource, false) && !apiResourceAllowed(r, request.Resource, true) {
		return request, client, "", "invalid_target"
	}
	return request, client, "", ""
}

// oauthAuthorize answers GET /oauth/authorize.
func (s *Server) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() || s.store == nil || s.sessions == nil {
		oauthPage(w, http.StatusNotFound, "無法授權", messageAPIDisabled)
		return
	}
	_, loginIP, _, secure := RequestInfo(r)
	if retry := s.apiAccess.oauth.Allow("authorize:" + loginIP); retry > 0 {
		w.Header().Set("Retry-After", itoa(retry))
		oauthPage(w, http.StatusTooManyRequests, "請稍後再試", "授權請求太頻繁。")
		return
	}
	values := r.URL.Query()
	now := s.apiAccess.now().UTC()
	if resume := values.Get("resume"); resume != "" {
		// Coming back from sign-in: the request was validated before and
		// parked server side, bound to this browser by the resume cookie.
		cookie, err := r.Cookie(oauthResumeCookie)
		setOAuthResumeCookie(w, "", 0, secure)
		if err != nil || !oauthOpaqueIDPattern.MatchString(resume) ||
			subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(resume)) != 1 {
			oauthPage(w, http.StatusBadRequest, "授權已失效", "請回到應用程式重新開始連線。")
			return
		}
		payload, ok, err := s.store.ConsumeAuthEphemeral(r.Context(), apitoken.Hash(resume), ephemeralOAuthPending, now)
		if err != nil || !ok {
			oauthPage(w, http.StatusBadRequest, "授權已失效", "請回到應用程式重新開始連線。")
			return
		}
		parked, err := url.ParseQuery(payload)
		if err != nil {
			oauthPage(w, http.StatusBadRequest, "授權已失效", "請回到應用程式重新開始連線。")
			return
		}
		values = parked
	}
	request, client, clientErr, redirectErr := s.parseAuthorizeRequest(r, values)
	if clientErr != "" {
		oauthPage(w, http.StatusBadRequest, "無法授權", clientErr)
		return
	}
	if redirectErr != "" {
		s.oauthRedirectError(w, r, request, redirectErr, "")
		return
	}
	session, err := s.sessionOf(r)
	if err != nil {
		oauthPage(w, http.StatusInternalServerError, "無法授權", MessageInternal)
		return
	}
	if session == nil {
		// Park the validated request and send the browser to sign in.
		id, err := randomOpaque()
		if err != nil {
			oauthPage(w, http.StatusInternalServerError, "無法授權", MessageInternal)
			return
		}
		if _, err := s.store.TryInsertAuthEphemeral(r.Context(), apitoken.Hash(id), ephemeralOAuthPending,
			values.Encode(), now.Add(oauthPendingTTL)); err != nil {
			oauthPage(w, http.StatusInternalServerError, "無法授權", MessageInternal)
			return
		}
		setOAuthResumeCookie(w, id, int(oauthPendingTTL.Seconds()), secure)
		redirect(w, "/login")
		return
	}
	if account.Role(r.Context(), s.store, session.Email) == account.RoleGuest {
		s.oauthRedirectError(w, r, request, "access_denied", "guest accounts cannot use the API")
		return
	}
	if slices.Contains(request.Scopes, apitoken.ScopeAdmin) && !staffRole(session.Email) {
		// Down-scope: an account without a console role cannot grant admin.
		request.Scopes = slices.DeleteFunc(slices.Clone(request.Scopes), func(v string) bool { return v == apitoken.ScopeAdmin })
		if len(request.Scopes) == 0 {
			request.Scopes = []string{apitoken.ScopeRead}
		}
	}
	request.Email = strings.ToLower(session.Email)
	request.JTI = session.JTI
	requestID, err := randomOpaque()
	if err != nil {
		oauthPage(w, http.StatusInternalServerError, "無法授權", MessageInternal)
		return
	}
	encoded, _ := json.Marshal(request)
	if _, err := s.store.TryInsertAuthEphemeral(r.Context(), apitoken.Hash(requestID), ephemeralOAuthConsent,
		string(encoded), now.Add(oauthConsentTTL)); err != nil {
		oauthPage(w, http.StatusInternalServerError, "無法授權", MessageInternal)
		return
	}
	s.renderConsent(w, request, client, requestID)
}

func setOAuthResumeCookie(w http.ResponseWriter, value string, maxAge int, secure bool) {
	if maxAge <= 0 {
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name: oauthResumeCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure,
	})
}

// oauthResumeTarget is where the Google callback sends a browser that started
// an OAuth authorization before signing in; "" when there is none.
func oauthResumeTarget(r *http.Request) string {
	cookie, err := r.Cookie(oauthResumeCookie)
	if err != nil || !oauthOpaqueIDPattern.MatchString(cookie.Value) {
		return ""
	}
	return "/oauth/authorize?resume=" + cookie.Value
}

// formActionSource is the CSP source that lets the consent form's redirect
// reach the client (browsers apply form-action to the redirect target).
func formActionSource(redirectURI string) string {
	parsed, err := url.Parse(redirectURI)
	if err != nil {
		return ""
	}
	switch parsed.Scheme {
	case "http", "https":
		return parsed.Scheme + "://" + parsed.Host
	default:
		return parsed.Scheme + ":"
	}
}

var scopeDescriptions = map[string]string{
	apitoken.ScopeRead:  "讀取你的影片清單、原始檔案、逐字稿、AI 對話、個人辭典、章節、閱讀模式內容、筆記、資料夾與處理工作狀態。",
	apitoken.ScopeWrite: "修改、移動、分享或刪除你的影片與資料夾，以及編輯字幕和筆記。這些操作不會呼叫 AI。",
	apitoken.ScopeAI:    "執行語音辨識、AI 校正、Ask AI、翻譯、章節、摘要等會產生費用的操作。這項 OAuth 授權不代表同意任何單次執行；應用程式每次執行前都必須先向你說明數量與原因，取得你的同意。",
	apitoken.ScopeAdmin: "以你的管理員身分使用管理主控台的所有功能，權限與你在 Vidora 管理頁面上相同，包括修改設定、管理帳號與刪除資料。",
}

func (s *Server) renderConsent(w http.ResponseWriter, request oauthRequest, client store.OAuthClient, requestID string) {
	name := client.ClientName
	if name == "" {
		name = "未命名的應用程式"
	}
	destination := request.RedirectURI
	if parsed, err := url.Parse(request.RedirectURI); err == nil {
		if parsed.Host != "" {
			destination = parsed.Scheme + "://" + parsed.Host
		} else {
			destination = parsed.Scheme + ":"
		}
	}
	var scopes strings.Builder
	for _, scope := range request.Scopes {
		scopes.WriteString("<li><strong>" + html.EscapeString(scope) + "</strong>：" +
			html.EscapeString(scopeDescriptions[scope]) + "</li>")
	}
	warning := ""
	if slices.Contains(request.Scopes, apitoken.ScopeAdmin) {
		warning = "<p style=\"background:#fff3cd;border:1px solid #e0b100;padding:.75rem;border-radius:.5rem\">" +
			"<strong>注意：</strong>這會讓這個應用程式擁有和你管理員帳號相同的權限，存取期限最長 30 天。" +
			"只授權給你完全信任的工具。</p>"
	}
	page := "<!doctype html><html lang=\"zh-Hant\"><meta charset=utf-8>" +
		"<meta name=viewport content=\"width=device-width,initial-scale=1\"><title>授權應用程式存取 Vidora</title>" +
		"<body style=\"font-family:system-ui,sans-serif;max-width:34rem;margin:3rem auto;padding:0 1rem;line-height:1.6\">" +
		"<h1 style=\"font-size:1.3rem\">授權應用程式存取 Vidora</h1>" +
		"<p>應用程式自稱「<strong>" + html.EscapeString(name) + "</strong>」，想以 <strong>" +
		html.EscapeString(request.Email) + "</strong> 的身分存取 Vidora。</p>" +
		"<p>授權後會返回：<code>" + html.EscapeString(destination) + "</code>。如果你不認得這個位址，請拒絕。</p>" +
		"<p>要求的權限：</p><ul>" + scopes.String() + "</ul>" + warning +
		"<p>你隨時可以在帳號設定的「API 金鑰」區撤銷這項授權。</p>" +
		"<form method=post action=\"/oauth/authorize\" style=\"display:flex;gap:.75rem\">" +
		"<input type=hidden name=request_id value=\"" + html.EscapeString(requestID) + "\">" +
		"<button type=submit name=decision value=approve style=\"padding:.5rem 1rem\">允許</button>" +
		"<button type=submit name=decision value=deny style=\"padding:.5rem 1rem\">拒絕</button>" +
		"</form></body></html>"
	if source := formActionSource(request.RedirectURI); source != "" {
		w.Header().Set("Content-Security-Policy",
			strings.Replace(cspDefault, "form-action 'self';", "form-action 'self' "+source+";", 1))
	}
	w.Header().Set("X-Frame-Options", "DENY")
	writeHTML(w, http.StatusOK, page)
}

// oauthAuthorizeDecision answers POST /oauth/authorize (the consent form).
func (s *Server) oauthAuthorizeDecision(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() || s.store == nil || s.sessions == nil {
		oauthPage(w, http.StatusNotFound, "無法授權", messageAPIDisabled)
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		oauthPage(w, http.StatusForbidden, "無法授權", MessageCrossOrigin)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, oauthFormLimit)
	if err := r.ParseForm(); err != nil {
		oauthPage(w, http.StatusBadRequest, "無法授權", "表單內容無效。")
		return
	}
	requestID, ok := singleParam(r.PostForm, "request_id")
	decision, okDecision := singleParam(r.PostForm, "decision")
	if !ok || !okDecision || !oauthOpaqueIDPattern.MatchString(requestID) {
		oauthPage(w, http.StatusBadRequest, "授權已失效", "請回到應用程式重新開始連線。")
		return
	}
	session, err := s.sessionOf(r)
	if err != nil || session == nil {
		oauthPage(w, http.StatusUnauthorized, "授權已失效", "登入狀態已失效，請回到應用程式重新開始連線。")
		return
	}
	now := s.apiAccess.now().UTC()
	payload, found, err := s.store.ConsumeAuthEphemeral(r.Context(), apitoken.Hash(requestID), ephemeralOAuthConsent, now)
	if err != nil || !found {
		oauthPage(w, http.StatusBadRequest, "授權已失效", "這個授權頁已經用過或過期，請回到應用程式重新開始連線。")
		return
	}
	var request oauthRequest
	if json.Unmarshal([]byte(payload), &request) != nil ||
		request.Email != strings.ToLower(session.Email) ||
		subtle.ConstantTimeCompare([]byte(request.JTI), []byte(session.JTI)) != 1 {
		oauthPage(w, http.StatusForbidden, "無法授權", "這個授權頁不屬於目前登入的帳號。")
		return
	}
	// The client may have been pruned meanwhile; re-check before redirecting.
	if _, uris, ok := s.loadClient(r, request.ClientID); !ok || !slices.ContainsFunc(uris, func(u string) bool {
		return redirectMatches(u, request.RedirectURI)
	}) {
		oauthPage(w, http.StatusBadRequest, "無法授權", "找不到這個應用程式。")
		return
	}
	if decision != "approve" {
		s.oauthRedirectError(w, r, request, "access_denied", "")
		return
	}
	code, err := randomOpaque()
	if err != nil {
		oauthPage(w, http.StatusInternalServerError, "無法授權", MessageInternal)
		return
	}
	request.JTI = ""
	request.IssuedAt = now.Unix()
	request.Issued = store.FormatTimestamp(now)
	encoded, _ := json.Marshal(request)
	if _, err := s.store.TryInsertAuthEphemeral(r.Context(), apitoken.Hash(code), ephemeralOAuthCode,
		string(encoded), now.Add(oauthCodeTTL)); err != nil {
		oauthPage(w, http.StatusInternalServerError, "無法授權", MessageInternal)
		return
	}
	_ = s.store.MarkOAuthClientUsed(r.Context(), request.ClientID, now)
	s.auditAPI(r.Context(), request.Email, "oauth.authorize", request.ClientID,
		"scopes="+strings.Join(request.Scopes, " "))
	params := url.Values{"code": {code}, "iss": {s.oauthIssuer(r)}}
	if request.State != "" {
		params.Set("state", request.State)
	}
	redirectWithParams(w, r, request.RedirectURI, params)
}

// ---------------------------------------------------------------------------
// Token endpoint
// ---------------------------------------------------------------------------

// readOAuthForm parses an application/x-www-form-urlencoded body and refuses
// repeated parameters.
func readOAuthForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	if mediaType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]); !strings.EqualFold(mediaType, "application/x-www-form-urlencoded") {
		oauthError(w, http.StatusBadRequest, "invalid_request", "請以 application/x-www-form-urlencoded 送出。")
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, oauthFormLimit+1))
	if err != nil || len(body) > oauthFormLimit {
		oauthError(w, http.StatusBadRequest, "invalid_request", "請求內容過大或無法讀取。")
		return nil, false
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "表單內容無效。")
		return nil, false
	}
	for key, list := range values {
		if len(list) > 1 {
			oauthError(w, http.StatusBadRequest, "invalid_request", "參數 "+key+" 重複。")
			return nil, false
		}
	}
	if r.URL.RawQuery != "" {
		// Credentials belong in the body, never in a URL that proxies log.
		oauthError(w, http.StatusBadRequest, "invalid_request", "權杖端點不接受網址查詢參數。")
		return nil, false
	}
	return values, true
}

func pkceMatches(verifier, challenge string) bool {
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

// oauthToken answers POST /oauth/token.
func (s *Server) oauthToken(w http.ResponseWriter, r *http.Request) {
	if !s.oauthAvailable(w) {
		return
	}
	_, loginIP, _, _ := RequestInfo(r)
	if retry := s.apiAccess.tokenIP.Allow("token:" + loginIP); retry > 0 {
		w.Header().Set("Retry-After", itoa(retry))
		oauthError(w, http.StatusTooManyRequests, "slow_down", "請求太頻繁，請稍後再試。")
		return
	}
	if r.Header.Get("Authorization") != "" {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "只支援公開用戶端，請勿送出用戶端密鑰。")
		return
	}
	values, ok := readOAuthForm(w, r)
	if !ok {
		return
	}
	clientID := values.Get("client_id")
	if _, _, found := s.loadClient(r, clientID); !found {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "client_id 無效。")
		return
	}
	switch values.Get("grant_type") {
	case "authorization_code":
		s.oauthExchangeCode(w, r, values, clientID)
	case "refresh_token":
		s.oauthRefresh(w, r, values, clientID)
	case "":
		oauthError(w, http.StatusBadRequest, "invalid_request", "缺少 grant_type。")
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "只支援 authorization_code 與 refresh_token。")
	}
}

func (s *Server) oauthExchangeCode(w http.ResponseWriter, r *http.Request, values url.Values, clientID string) {
	code := values.Get("code")
	verifier := values.Get("code_verifier")
	if !oauthOpaqueIDPattern.MatchString(code) || !oauthVerifierPattern.MatchString(verifier) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "授權碼或 code_verifier 無效。")
		return
	}
	now := s.apiAccess.now().UTC()
	payload, found, err := s.store.ConsumeAuthEphemeral(r.Context(), apitoken.Hash(code), ephemeralOAuthCode, now)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	var request oauthRequest
	if !found {
		s.revokeReusedCode(r, code, now)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "授權碼無效、已使用或已過期。")
		return
	}
	if json.Unmarshal([]byte(payload), &request) != nil {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "授權碼無效、已使用或已過期。")
		return
	}
	familyID := store.NewUUID()
	if _, err := s.store.TryInsertAuthEphemeral(r.Context(), apitoken.Hash(code), ephemeralOAuthCodeUsed,
		familyID+"\n"+request.Email+"\n"+request.ClientID, now.Add(oauthCodeUsedMemory)); err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	redirect, redirectGiven := values.Get("redirect_uri"), values.Has("redirect_uri")
	redirectOK := redirect == request.RedirectURI || (!request.RedirectSent && !redirectGiven)
	if request.ClientID != clientID || !redirectOK || !pkceMatches(verifier, request.CodeChallenge) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "授權碼與用戶端、redirect_uri 或 code_verifier 不符。")
		return
	}
	resource := request.Resource
	if requested := values.Get("resource"); requested != "" {
		if resource != "" && requested != resource {
			oauthError(w, http.StatusBadRequest, "invalid_target", "resource 與授權時不同。")
			return
		}
		if !apiResourceAllowed(r, requested, false) && !apiResourceAllowed(r, requested, true) {
			oauthError(w, http.StatusBadRequest, "invalid_target", "不支援的 resource。")
			return
		}
		resource = requested
	}
	if revoked, err := s.store.SessionRevocation(r.Context(), "", request.Email, request.IssuedAt); err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	} else if revoked {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "授權碼無效、已使用或已過期。")
		return
	}
	scopes, check := s.grantableScopes(w, r, request.Email, request.Scopes)
	if check != grantOK {
		return
	}
	familyExpires := now.Add(oauthFamilyLifetime(scopes))
	chainStart := request.Issued
	if chainStart == "" {
		chainStart = store.FormatTimestamp(time.Unix(request.IssuedAt, 0))
	}
	s.issueOAuthTokens(w, r, request.Email, clientID, scopes, scopes, resource, familyID, familyExpires, "", chainStart)
}

// revokeReusedCode revokes the grant a spent code issued when the same code
// comes back: one of the two exchanges is not the real client.
func (s *Server) revokeReusedCode(r *http.Request, code string, now time.Time) {
	marker, found, err := s.store.ConsumeAuthEphemeral(r.Context(), apitoken.Hash(code), ephemeralOAuthCodeUsed, now)
	if err != nil || !found {
		return
	}
	parts := strings.SplitN(marker, "\n", 3)
	if len(parts) != 3 || parts[0] == "" {
		return
	}
	// The first exchange may not have stored its tokens yet: the mark makes
	// it refuse to, as well as revoking anything already stored.
	if err := s.store.RevokeOAuthFamilyAhead(r.Context(), parts[0], now.Add(oauthCodeUsedMemory)); err != nil {
		s.logger.Error("撤銷重複使用授權碼的授權失敗", "error", err)
		return
	}
	s.auditAPI(r.Context(), parts[1], "oauth.code_replay", parts[2], "family="+parts[0])
}

// oauthFamilyLifetime is how long a grant may be refreshed: 90 days for read,
// 30 days when it carries the admin scope.
func oauthFamilyLifetime(scopes []string) time.Duration {
	if slices.Contains(scopes, apitoken.ScopeAdmin) {
		return apitoken.MaxAdminLifetime
	}
	return apitoken.DefaultPersonalLifetime
}

// grantableScopes re-checks the account at token time: it must still be an
// active non-guest account, and admin scope is dropped if the console role is
// gone.
//
// The second result is grantOK, grantDenied (the account can no longer hold
// this grant: an answer was written and the caller may revoke it) or
// grantFailed (an internal error was written: the grant must be left alone so
// the client can retry).
func (s *Server) grantableScopes(w http.ResponseWriter, r *http.Request, email string, scopes []string) ([]string, grantCheck) {
	active, err := s.sessions.AccountActive(r.Context(), email)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return nil, grantFailed
	}
	if !active || account.Role(r.Context(), s.store, email) == account.RoleGuest {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "這個帳號目前無法使用 API。")
		return nil, grantDenied
	}
	granted := slices.Clone(scopes)
	if !staffRole(email) {
		granted = slices.DeleteFunc(granted, func(v string) bool { return v == apitoken.ScopeAdmin })
	}
	if len(granted) == 0 {
		oauthError(w, http.StatusBadRequest, "invalid_scope", "這個帳號已沒有可授予的權限範圍。")
		return nil, grantDenied
	}
	return granted, grantOK
}

type grantCheck int

const (
	grantOK grantCheck = iota
	grantDenied
	grantFailed
)

// issueOAuthTokens mints and stores a new access and refresh token. The access
// token carries scopes; the refresh token keeps grantScopes, the whole grant,
// so narrowing one refresh does not shrink the grant (RFC 6749 §6). parentID is
// the refresh row being rotated (empty for a code exchange) and chainStart is
// when the grant step began (a timestamp); the store refuses the pair if the
// grant or the account was revoked in the meantime.
func (s *Server) issueOAuthTokens(w http.ResponseWriter, r *http.Request, email, clientID string, scopes, grantScopes []string,
	resource, familyID string, familyExpires time.Time, parentID, chainStart string) {
	now := s.apiAccess.now().UTC()
	access, errA := apitoken.Mint(apitoken.PrefixAccess)
	refresh, errB := apitoken.Mint(apitoken.PrefixRefresh)
	if errA != nil || errB != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	accessExpires := now.Add(apitoken.AccessTokenLifetime)
	if accessExpires.After(familyExpires) {
		accessExpires = familyExpires
	}
	joined := apitoken.JoinScopes(scopes)
	base := store.APIToken{
		Owner: email, ClientID: clientID, FamilyID: familyID, Resource: resource, Scopes: joined,
		CreatedAt: store.FormatTimestamp(now), FamilyExpiresAt: store.FormatTimestamp(familyExpires),
	}
	accessRow := base
	accessRow.Kind = store.APITokenKindAccess
	accessRow.TokenHash = apitoken.Hash(access)
	accessRow.TokenHint = apitoken.Hint(access)
	accessRow.ExpiresAt = store.FormatTimestamp(accessExpires)
	refreshRow := base
	refreshRow.Kind = store.APITokenKindRefresh
	refreshRow.TokenHash = apitoken.Hash(refresh)
	refreshRow.TokenHint = apitoken.Hint(refresh)
	refreshRow.ExpiresAt = store.FormatTimestamp(familyExpires)
	refreshRow.Scopes = apitoken.JoinScopes(grantScopes)
	outcome, err := s.store.InsertOAuthTokenPair(r.Context(), accessRow, refreshRow, parentID, chainStart, now)
	if err != nil {
		s.logger.Error("簽發 OAuth 權杖失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	switch outcome {
	case store.PairReplayed:
		_ = s.store.RevokeAPITokenFamily(r.Context(), familyID)
		s.auditAPI(r.Context(), email, "oauth.refresh_replay", clientID, "family="+familyID)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "更新權杖已使用過，這項授權已全部撤銷。")
		return
	case store.PairRevoked:
		oauthError(w, http.StatusBadRequest, "invalid_grant", "這項授權已撤銷。")
		return
	}
	_ = s.store.PruneAPITokens(r.Context(), now.Add(-apiPruneGrace))
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(accessExpires.Sub(now).Seconds()),
		"refresh_token": refresh,
		"scope":         joined,
	})
}

func (s *Server) oauthRefresh(w http.ResponseWriter, r *http.Request, values url.Values, clientID string) {
	token := values.Get("refresh_token")
	prefix, err := apitoken.Kind(token)
	if err != nil || prefix != apitoken.PrefixRefresh {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "更新權杖無效。")
		return
	}
	digest := apitoken.Hash(token)
	row, found, err := s.store.APITokenByHash(r.Context(), digest)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !found || !apitoken.HashesEqual(row.TokenHash, digest) || row.Kind != store.APITokenKindRefresh ||
		row.ClientID != clientID {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "更新權杖無效。")
		return
	}
	now := s.apiAccess.now().UTC()
	if row.RotatedAt != "" && row.RevokedAt == "" {
		// A rotated token came back: someone holds a stolen copy. Kill the grant.
		_ = s.store.RevokeAPITokenFamily(r.Context(), row.FamilyID)
		s.auditAPI(r.Context(), row.Owner, "oauth.refresh_replay", row.ClientID, "family="+row.FamilyID)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "更新權杖已使用過，這項授權已全部撤銷。")
		return
	}
	familyExpires, err := store.ParseTimestamp(row.FamilyExpiresAt)
	revoked, revErr := s.credentialRevoked(r.Context(), row.Owner, row.CreatedAt)
	if revErr != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if row.RevokedAt != "" || revoked || err != nil || !now.Before(familyExpires) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "更新權杖已撤銷或過期。")
		return
	}
	scopes := strings.Fields(row.Scopes)
	var narrowed []string
	if requested := values.Get("scope"); requested != "" {
		parsed, ok := apitoken.ParseScopes(requested)
		if !ok || len(parsed) == 0 {
			oauthError(w, http.StatusBadRequest, "invalid_scope", "不支援的權限範圍。")
			return
		}
		for _, scope := range parsed {
			if !slices.Contains(scopes, scope) {
				oauthError(w, http.StatusBadRequest, "invalid_scope", "更新時不能擴大權限範圍。")
				return
			}
		}
		narrowed = parsed
	}
	if requested := values.Get("resource"); requested != "" && requested != row.Resource {
		oauthError(w, http.StatusBadRequest, "invalid_target", "resource 與授權時不同。")
		return
	}
	// The tight budget is per grant, charged only for a real refresh token, so
	// made-up tokens cannot fill the limiter and many users of one hosted
	// client do not share it. tokenIP still caps each address.
	if retry := s.apiAccess.oauth.Allow("token:family:" + row.FamilyID); retry > 0 {
		w.Header().Set("Retry-After", itoa(retry))
		oauthError(w, http.StatusTooManyRequests, "slow_down", "請求太頻繁，請稍後再試。")
		return
	}
	// The refresh row is rotated inside issueOAuthTokens' transaction, so a
	// failure from here on leaves it usable for a retry.
	granted, check := s.grantableScopes(w, r, row.Owner, scopes)
	switch check {
	case grantFailed:
		return
	case grantDenied:
		_ = s.store.RevokeAPITokenFamily(r.Context(), row.FamilyID)
		return
	}
	access := granted
	if narrowed != nil {
		access = slices.DeleteFunc(slices.Clone(narrowed), func(v string) bool { return !slices.Contains(granted, v) })
		if len(access) == 0 {
			oauthError(w, http.StatusBadRequest, "invalid_scope", "這個帳號已沒有可授予的權限範圍。")
			return
		}
	}
	s.issueOAuthTokens(w, r, row.Owner, clientID, access, granted, row.Resource, row.FamilyID, familyExpires, row.ID, row.CreatedAt)
}

// oauthRevoke answers POST /oauth/revoke (RFC 7009). It always answers 200 so
// the endpoint cannot be used to test whether a token exists.
func (s *Server) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	if !s.oauthAvailable(w) {
		return
	}
	_, loginIP, _, _ := RequestInfo(r)
	// Revocation must keep working for hosted clients that revoke for many
	// users from shared addresses, so it gets the loose per-address cap.
	if retry := s.apiAccess.tokenIP.Allow("revoke:" + loginIP); retry > 0 {
		w.Header().Set("Retry-After", itoa(retry))
		oauthError(w, http.StatusTooManyRequests, "slow_down", "請求太頻繁，請稍後再試。")
		return
	}
	values, ok := readOAuthForm(w, r)
	if !ok {
		return
	}
	token := values.Get("token")
	if token == "" {
		oauthError(w, http.StatusBadRequest, "invalid_request", "缺少 token。")
		return
	}
	if _, err := apitoken.Kind(token); err == nil {
		digest := apitoken.Hash(token)
		if row, found, err := s.store.APITokenByHash(r.Context(), digest); err == nil && found &&
			apitoken.HashesEqual(row.TokenHash, digest) && row.RevokedAt == "" {
			switch {
			case row.Kind == store.APITokenKindPersonal:
				// Whoever holds a leaked personal key may kill it.
				_, _ = s.store.RevokeAPIToken(r.Context(), row.Owner, row.Kind, row.ID)
				s.auditAPI(r.Context(), row.Owner, "api_token.revoke", row.ID, "via=oauth_revoke")
			case row.ClientID == values.Get("client_id") && row.Kind == store.APITokenKindRefresh:
				_ = s.store.RevokeAPITokenFamily(r.Context(), row.FamilyID)
			case row.ClientID == values.Get("client_id"):
				_, _ = s.store.RevokeAPIToken(r.Context(), row.Owner, row.Kind, row.ID)
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}
