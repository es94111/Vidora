package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/es94111/vidora/internal/auth"
)

// iPhone app sign-in. The app opens /auth/mobile/start in the system browser
// with a PKCE challenge; the ordinary Google round trip finishes on
// /auth/callback, which redirects to the app with a one-time code instead of
// setting a cookie; the app then trades code + verifier at /auth/mobile/token
// for a session token it sends as the vidora_session cookie.

const (
	messageMobileLoginInvalid = "手機登入參數不正確。"
	messageMobileLoginFailed  = "登入狀態驗證失敗，請返回 Vidora App 重試。"
)

// pendingMobileChallenge returns the PKCE challenge a pending app login left in the
// browser, or "" when this browser is not in the middle of one.
func pendingMobileChallenge(r *http.Request) string {
	challenge := cookieValue(r, auth.MobileLoginCookieName)
	if !auth.ValidPKCEChallenge(challenge) {
		return ""
	}
	return challenge
}

// mobileAppRedirect sends the browser back to the app. Only the fixed callback
// URI is ever used, so the server can never be turned into an open redirector.
func mobileAppRedirect(w http.ResponseWriter, key, value string) {
	redirect(w, auth.MobileRedirectURI+"?"+url.Values{key: {value}}.Encode())
}

// authMobileStart is GET /auth/mobile/start.
func (s *Server) authMobileStart(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() {
		s.writeError(w, http.StatusNotFound, "Google 登入尚未設定。")
		return
	}
	query := r.URL.Query()
	challenge := query.Get("code_challenge")
	if !auth.ValidPKCEChallenge(challenge) || query.Get("redirect_uri") != auth.MobileRedirectURI ||
		(query.Has("code_challenge_method") && query.Get("code_challenge_method") != "S256") {
		s.writeError(w, http.StatusBadRequest, messageMobileLoginInvalid)
		return
	}
	config, err := auth.TurnstileConfigFromEnv(auth.Load())
	if err != nil {
		s.writeError(w, http.StatusForbidden, err.Error())
		return
	}
	secure := s.secureAuthCookie(r)
	if config.Enabled {
		// The challenge needs the login page; the cookie carries the PKCE
		// challenge through it to /auth/google.
		setCookie(w, auth.MobileLoginCookieName, challenge, int(auth.MobileLoginTTL.Seconds()), secure)
		redirect(w, "/login")
		return
	}
	if !s.admitLogin(w, r, "start") {
		return
	}
	state, err := s.states.NewState(auth.MobileStatePrefix + challenge)
	if err != nil {
		s.writeError(w, http.StatusForbidden, err.Error())
		return
	}
	setCookie(w, auth.StateCookieName, state, int(auth.OAuthStateTTL.Seconds()), secure)
	redirect(w, s.signIn.AuthorizationURL(state, true))
}

// completeMobileLogin finishes an app login on /auth/callback: the session is
// parked behind a one-time code and the browser returns to the app. No cookie
// is set, so the system browser does not stay signed in to Vidora.
func (s *Server) completeMobileLogin(w http.ResponseWriter, r *http.Request, challenge string, secure bool) {
	setCookie(w, auth.StateCookieName, "", 0, secure)
	query := r.URL.Query()
	if query.Get("error") != "" {
		mobileAppRedirect(w, "error", "cancelled")
		return
	}
	code := query.Get("code")
	if code == "" {
		mobileAppRedirect(w, "error", "missing_code")
		return
	}
	_, _, activityIP, _ := RequestInfo(r)
	token, err := s.signIn.ExchangeCodeForMobile(r.Context(), code, s.deviceSignals(r), activityIP)
	if err != nil {
		if errors.Is(err, auth.ErrNotAllowed) {
			mobileAppRedirect(w, "error", "not_allowed")
			return
		}
		s.logger.Error("手機 Google 登入失敗", "error", err)
		mobileAppRedirect(w, "error", "failed")
		return
	}
	if token == "" {
		mobileAppRedirect(w, "error", "failed")
		return
	}
	exchange, err := s.states.NewMobileCode(token, challenge)
	if err != nil {
		s.logger.Error("無法建立手機登入碼", "error", err)
		mobileAppRedirect(w, "error", "failed")
		return
	}
	mobileAppRedirect(w, "code", exchange)
}

// authMobileToken is POST /auth/mobile/token: one code, one verifier, one
// session. Every failure answers the same 400 so the endpoint reveals nothing
// about which part was wrong.
func (s *Server) authMobileToken(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() {
		s.writeError(w, http.StatusNotFound, "Google 登入尚未設定。")
		return
	}
	if !s.admitLogin(w, r, "exchange") {
		return
	}
	body, ok := readJSONBody(w, r, 4096)
	if !ok {
		return
	}
	code, _ := body["code"].(string)
	verifier, _ := body["code_verifier"].(string)
	token, err := s.states.ExchangeMobileCode(strings.TrimSpace(code), strings.TrimSpace(verifier))
	if err != nil {
		if !errors.Is(err, auth.ErrMobileCode) {
			s.logger.Error("手機登入碼交換失敗", "error", err)
		}
		s.writeError(w, http.StatusBadRequest, auth.ErrMobileCode.Error())
		return
	}
	session, err := s.sessions.ReadSession(r.Context(), token)
	if err != nil || session == nil {
		// Revoked or expired while parked: the code is spent either way.
		s.writeError(w, http.StatusBadRequest, auth.ErrMobileCode.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session_token": token,
		"expires_at":    session.ExpiresAt,
		"email":         session.Email,
	})
}
