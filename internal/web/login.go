package web

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

// Google sign-in: /auth/google, /auth/callback and /auth/logout. The three
// routes share one dispatcher because the OAuth state cookie ties them together.

// deviceSignals collects the hardware evidence one request presents: the
// User-Agent plus the Client Hints the login pages asked for, and the
// negotiated TLS parameters when this process terminates TLS (the one
// application-layer signal a header forger cannot rewrite). The values are
// hashed into the recorded device fingerprint by store.DeviceSignals. A JA4
// hash forwarded by a trusted proxy rides along as audit evidence only; it is
// never part of that hash, so a browser update cannot mint a new device.
func (s *Server) deviceSignals(r *http.Request) store.DeviceSignals {
	signals := store.DeviceSignalsFromHeader(r.Header)
	if r.TLS != nil {
		signals = signals.WithTLS(
			fmt.Sprintf("%04x/%04x", r.TLS.Version, r.TLS.CipherSuite), true)
	}
	return signals.WithJA4(requestJA4(r))
}

// requestDeviceHints asks the browser to volunteer its hardware hints on the
// next same-origin requests, so the OAuth callback that proves the identity
// carries the model, platform and architecture answers. Critical-CH makes the
// browser retry this GET with the hints; it is never set on the callback,
// where a retry would replay a single-use code.
func requestDeviceHints(w http.ResponseWriter) {
	w.Header().Add("Accept-CH", store.DeviceHintRequest)
	w.Header().Add("Critical-CH", store.DeviceHintRequest)
}

// authRoutes dispatches /auth/*.
func (s *Server) authRoutes(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/auth/logout":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.authLogout(w, r)
	case "/auth/google":
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			methodNotAllowed(w, "GET, POST")
			return
		}
		s.authGoogle(w, r)
	case "/auth/callback":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.authCallback(w, r)
	case "/auth/mobile/start":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.authMobileStart(w, r)
	case "/auth/mobile/token":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.authMobileToken(w, r)
	default:
		s.notFound(w, r)
	}
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": MessageMethodNotAllowed})
}

// authLogout revokes the current session (or every session of the account) and
// always clears the cookie. A revocation failure is logged rather than surfaced,
// because the visitor's next request fails anyway.
func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	if !s.requireAPIAccess(w, r) {
		return
	}
	session, _ := s.sessionOf(r)
	token := cookieValue(r, auth.CookieName)
	everywhere := queryFlag(r, "all")
	if s.sessions != nil {
		var err error
		if everywhere && session != nil && session.Email != "" {
			_, err = s.sessions.RevokeAccountSessions(r.Context(), session.Email)
		} else {
			_, err = s.sessions.RevokeSession(r.Context(), token)
		}
		if err != nil {
			s.logger.Error("無法撤銷工作階段", "error", err)
		}
	}
	body, err := json.Marshal(map[string]any{
		"logged_out":         true,
		"revoked_everywhere": everywhere,
	})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	setCookie(w, auth.CookieName, "", 0, s.secureAuthCookie(r))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// authGoogle is _start_google_login for both the browser redirect and the JSON
// caller the interface uses.
func (s *Server) authGoogle(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() {
		s.writeError(w, http.StatusNotFound, "Google 登入尚未設定。")
		return
	}
	wantsJSON := r.Header.Get("Accept") == "application/json"
	session, err := s.sessionOf(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	// An app login in progress must reach Google even when this browser already
	// has a web session: the app needs its own.
	mobile := pendingMobileChallenge(r)
	if session != nil && mobile == "" {
		if wantsJSON {
			writeJSON(w, http.StatusOK, map[string]any{"authorization_url": "/workspace"})
			return
		}
		redirect(w, "/workspace")
		return
	}
	config, err := auth.TurnstileConfigFromEnv(auth.Load())
	if err != nil {
		s.writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if config.Enabled && r.Method == http.MethodGet && !wantsJSON {
		// The challenge needs a page that can render it.
		redirect(w, "/login")
		return
	}
	if !s.admitLogin(w, r, "start") {
		return
	}
	if config.Enabled {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusForbidden, "請從登入頁面完成 Turnstile 驗證。")
			return
		}
		token, ok := s.turnstileResponse(w, r)
		if !ok {
			return
		}
		if err := s.verifyLoginChallenge(r, config, token); err != nil {
			s.writeError(w, http.StatusForbidden, err.Error())
			return
		}
	}
	binding := ""
	if mobile != "" {
		binding = auth.MobileStatePrefix + mobile
	}
	state, err := s.states.NewState(binding)
	if err != nil {
		s.writeError(w, http.StatusForbidden, err.Error())
		return
	}
	setCookie(w, auth.StateCookieName, state, int(auth.OAuthStateTTL.Seconds()), s.secureAuthCookie(r))
	if mobile != "" {
		// The state now carries the challenge; the cookie has done its job.
		setCookie(w, auth.MobileLoginCookieName, "", 0, s.secureAuthCookie(r))
	}
	if wantsJSON {
		writeJSON(w, http.StatusOK, map[string]any{
			"authorization_url": s.signIn.AuthorizationURL(state, mobile != ""),
		})
		return
	}
	redirect(w, s.signIn.AuthorizationURL(state, mobile != ""))
}

// The transport middleware checks any supplied Origin against the canonical
// origin. Turnstile is a browser-only flow, so also require its presence.
func (s *Server) verifyLoginChallenge(r *http.Request, config auth.TurnstileConfig, token string) error {
	if r.Header.Get("Origin") == "" {
		return errors.New(MessageCrossOrigin)
	}
	return s.turnstile.Verify(r.Context(), config, token)
}

// turnstileResponse reads the challenge answer from the POST body. Python
// accepts form encoding only, with a small body and few fields.
func (s *Server) turnstileResponse(w http.ResponseWriter, r *http.Request) (string, bool) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/x-www-form-urlencoded" {
		s.writeError(w, http.StatusBadRequest, "登入要求格式不正確。")
		return "", false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil || len(r.PostForm) > 5 || len(r.PostForm["cf-turnstile-response"]) > 1 {
		s.writeError(w, http.StatusBadRequest, "登入要求格式不正確。")
		return "", false
	}
	return r.PostForm.Get("cf-turnstile-response"), true
}

// authCallback completes the OAuth round trip and issues the session cookie.
func (s *Server) authCallback(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() {
		writeHTML(w, http.StatusNotFound, "<!doctype html><meta charset=utf-8><title>登入未設定</title>"+
			"<p>Google 登入尚未設定。</p>")
		return
	}
	if !s.admitLogin(w, r, "callback") {
		return
	}
	secure := s.secureAuthCookie(r)
	query := r.URL.Query()
	state := query.Get("state")
	stored := cookieValue(r, auth.StateCookieName)
	if state == "" || stored == "" ||
		subtle.ConstantTimeCompare([]byte(state), []byte(stored)) != 1 {
		s.callbackFailure(w, http.StatusBadRequest, "登入狀態驗證失敗，請返回 Vidora 重試。")
		return
	}
	shareToken, ok := s.states.ConsumeLoginState(state)
	if !ok {
		s.callbackFailure(w, http.StatusBadRequest, "登入狀態驗證失敗，請返回 Vidora 重試。")
		return
	}
	if challenge, ok := strings.CutPrefix(shareToken, auth.MobileStatePrefix); ok {
		s.completeMobileLogin(w, r, challenge, secure)
		return
	}
	if shareToken != "" {
		s.completeShareGoogleLogin(w, r, shareToken, secure)
		return
	}
	if query.Get("error") != "" {
		setCookie(w, auth.StateCookieName, "", 0, secure)
		redirect(w, "/login?auth_error=cancelled")
		return
	}
	code := query.Get("code")
	if code == "" {
		setCookie(w, auth.StateCookieName, "", 0, secure)
		redirect(w, "/login?auth_error=missing_code")
		return
	}
	_, _, activityIP, _ := RequestInfo(r)
	token, err := s.signIn.ExchangeCode(r.Context(), code, s.deviceSignals(r), activityIP)
	if err != nil {
		if errors.Is(err, auth.ErrNotAllowed) {
			writeHTML(w, http.StatusForbidden, "<!doctype html><meta charset=utf-8><title>未獲授權</title><p>"+
				html.EscapeString(err.Error())+"</p><p><a href='/login'>返回登入頁面</a></p>")
			return
		}
		s.logger.Error("Google 登入失敗", "error", err)
		writeHTML(w, http.StatusBadGateway, "<!doctype html><meta charset=utf-8><title>登入失敗</title>"+
			"<p>Google 登入失敗，請稍後再試。</p><p><a href='/login'>返回登入頁面</a></p>")
		return
	}
	setCookie(w, auth.CookieName, token, int(auth.SessionTTL.Seconds()), secure)
	setCookie(w, auth.StateCookieName, "", 0, secure)
	if target := oauthResumeTarget(r); target != "" {
		// An AI tool started an OAuth authorization before this sign-in.
		redirect(w, target)
		return
	}
	redirect(w, "/workspace")
}

// completeShareGoogleLogin is _complete_share_google_login: an allowlisted
// viewer proves one Google account and the link remembers it in its own cookie.
// A member who proves the same identity also keeps a Vidora session.
func (s *Server) completeShareGoogleLogin(w http.ResponseWriter, r *http.Request, token string, secure bool) {
	page := "/s/" + token + "/"
	query := r.URL.Query()
	if query.Get("error") != "" {
		s.shareCallbackFailure(w, page+"?google=cancelled", secure)
		return
	}
	code := query.Get("code")
	if code == "" {
		s.shareCallbackFailure(w, page+"?google=failed", secure)
		return
	}
	if s.shares == nil || s.signIn == nil {
		s.shareCallbackFailure(w, page+"?google=failed", secure)
		return
	}
	_, _, activityIP, _ := RequestInfo(r)
	device := s.deviceSignals(r)
	identity, err := s.signIn.ExchangeIdentity(r.Context(), code, device, activityIP)
	if err != nil {
		s.logger.Error("分享連結的 Google 驗證失敗", "error", err)
		s.shareCallbackFailure(w, page+"?google=failed", secure)
		return
	}
	credential, err := s.shares.CreateGoogleIdentity(r.Context(), token, identityMap(identity))
	if err != nil {
		if status, _ := share.StatusOf(err); status == 0 {
			s.logger.Error("分享連結的 Google 身分無法簽發", "error", err)
			s.shareCallbackFailure(w, page+"?google=failed", secure)
			return
		}
		if identity.EmailVerified && identity.Email != "" {
			s.signIn.RecordActivity(r.Context(), "failure", identity.Email, "share_not_allowed",
				activityIP, device)
		}
		s.shareCallbackFailure(w, page+"?google=denied", secure)
		return
	}
	s.signIn.RecordActivity(r.Context(), "success", identity.Email, "", activityIP, device)
	memberSession := ""
	if issued, err := s.signIn.SignInMember(r.Context(), identity, device, activityIP, false); err != nil {
		s.logger.Error("分享驗證後無法登入會員", "error", err)
	} else {
		memberSession = issued
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	setCookie(w, auth.StateCookieName, "", 0, secure)
	if memberSession != "" {
		setCookie(w, auth.CookieName, memberSession, int(auth.SessionTTL.Seconds()), secure)
	}
	w.Header().Add("Set-Cookie", shareGoogleCookie(token, credential, secure))
	redirect(w, page)
}

// shareCallbackFailure sends a failed verification back to the link page with
// the reason the guest page renders, clearing the OAuth state on the way.
func (s *Server) shareCallbackFailure(w http.ResponseWriter, location string, secure bool) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	setCookie(w, auth.StateCookieName, "", 0, secure)
	redirect(w, location)
}

// identityMap is the map form share identity signing expects.
func identityMap(identity auth.Identity) map[string]any {
	return map[string]any{
		"email":          identity.Email,
		"sub":            identity.Subject,
		"email_verified": identity.EmailVerified,
	}
}

// shareGoogleCookie renders the verified-identity cookie. It is scoped to one
// link so a guest can hold several links with different allowlists.
func shareGoogleCookie(token, credential string, secure bool) string {
	attributes := []string{
		share.GoogleCookie + "=" + credential,
		"Path=/s/" + token + "/",
		"HttpOnly",
		"SameSite=Lax",
		"Max-Age=" + strconv.Itoa(share.ViewTTL),
	}
	if secure {
		attributes = append(attributes, "Secure")
	}
	return strings.Join(attributes, "; ")
}

// callbackFailure renders the HTML page a browser sees when the state check
// fails, matching _google_callback.
func (s *Server) callbackFailure(w http.ResponseWriter, status int, message string) {
	writeHTML(w, status, "<!doctype html><meta charset=utf-8><title>登入失敗</title><p>"+
		html.EscapeString(message)+"</p>")
}
