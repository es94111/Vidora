package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/geoip"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

// The application surface. Python's handler dispatches with a chain of
// `if path == ...` tests in one fixed order, so every route group here keeps
// that order inside a single prefix dispatcher rather than relying on mux
// patterns to express precedence.

const (
	// noOwner is the owner key for a request without a session, mirroring
	// NO_OWNER in vidora/server.py. It can never collide with an email.
	noOwner = "\x00anonymous"
	// localOwner is the owner used when Google sign-in is not configured:
	// single-user deployments keep their library under "local".
	localOwner = "local"
	// maxJSONBytes caps one JSON request body like MAX_JSON_BYTES.
	maxJSONBytes int64 = 8 * 1024 * 1024
)

// objectIDPattern is Python's VIDEO_ID / FOLDER_ID guard. It is deliberately
// not a strict UUID: it only keeps "/" and ".." out of the path segment.
var objectIDPattern = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

// apiAccessDenied mirrors _require_api_access: an anonymous caller is asked to
// sign in, a signed-in guest without API access is told what still works.
const (
	messageSignInRequired = "請先使用已授權的 Google 帳號登入。"
	messageGuestLimited   = "登入訪客目前只能使用個人分享觀看紀錄與帳號安全功能。"
	messageSessionExpired = "工作階段已失效，請重新登入。"
	messageUserSignIn     = "請先使用已授權的帳號登入。"
	messageWatchSignIn    = "記錄觀看活動需要登入。"
	messageDatabaseNotSet = "管理資料庫尚未就緒。"
)

// cookieValue reads one cookie the way _cookie does: the first exact match
// wins, and a malformed header simply yields "".
func cookieValue(r *http.Request, name string) string {
	cookie, err := r.Cookie(name)
	if err != nil || cookie == nil {
		return ""
	}
	return cookie.Value
}

// sessionOf verifies the session cookie. A nil session with a nil error means
// "not signed in", which is how ReadSession reports every rejection.
//
// A request that arrived through /api/v1 or /mcp carries a verified API
// principal instead; it stands in for the cookie and the cookie is ignored.
func (s *Server) sessionOf(r *http.Request) (*auth.Session, error) {
	if s.sessions == nil || !s.sessions.Enabled() {
		return nil, nil
	}
	if principal := principalOf(r); principal != nil {
		return principal.session(), nil
	}
	if cached, ok := r.Context().Value(sessionCacheKey{}).(*sessionCache); ok && cached.used.CompareAndSwap(false, true) {
		return cached.session, nil
	}
	return s.sessions.ReadSession(r.Context(), cookieValue(r, auth.CookieName))
}

// sessionCache hands the session that withUserActivity already resolved to the
// handler's first sessionOf call, so a signed-in write checks the cookie once.
// Later calls read it again, in case the handler ended the session.
type sessionCache struct {
	session *auth.Session
	used    atomic.Bool
}

type sessionCacheKey struct{}

// authEnabled reports whether Google sign-in is configured.
func (s *Server) authEnabled() bool {
	return s.sessions != nil && s.sessions.Enabled()
}

// owner resolves the storage owner for this request: "local" while sign-in is
// off, the lower-cased address for a session, and noOwner otherwise.
func (s *Server) owner(r *http.Request) (string, error) {
	if !s.authEnabled() {
		return localOwner, nil
	}
	session, err := s.sessionOf(r)
	if err != nil {
		return "", err
	}
	if session == nil {
		return noOwner, nil
	}
	return strings.ToLower(session.Email), nil
}

// requireAPIAccess enforces _require_api_access. It writes the response and
// returns false when the caller must stop.
func (s *Server) requireAPIAccess(w http.ResponseWriter, r *http.Request) bool {
	if !s.authEnabled() {
		return true
	}
	session, err := s.sessionOf(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return false
	}
	if session == nil {
		s.writeError(w, http.StatusUnauthorized, messageSignInRequired)
		return false
	}
	if s.store == nil {
		s.writeError(w, http.StatusServiceUnavailable, messageDatabaseNotSet)
		return false
	}
	if !account.APIAllowed(r.Context(), s.store, session.Email, r.Method, r.URL.Path) {
		s.writeError(w, http.StatusForbidden, messageGuestLimited)
		return false
	}
	return true
}

// requireSession is _user_session: the signed-in account, or a 401.
func (s *Server) requireSession(w http.ResponseWriter, r *http.Request) (*auth.Session, bool) {
	session, err := s.sessionOf(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return nil, false
	}
	if session == nil {
		s.writeError(w, http.StatusUnauthorized, messageUserSignIn)
		return nil, false
	}
	return session, true
}

// jsonAtEOF reports whether the decoder consumed exactly one JSON value and
// nothing more: `{"a":1} garbage` 整體並非有效 JSON。
func jsonAtEOF(decoder *json.Decoder) bool {
	_, err := decoder.Token()
	return err == io.EOF
}

// readJSONBody is _body: a UTF-8 JSON object of at most limit bytes. It never
// trusts a Content-Length beyond the cap.
func readJSONBody(w http.ResponseWriter, r *http.Request, limit int64) (map[string]any, bool) {
	return readJSONObject(w, r, limit, false)
}

func readJSONObject(w http.ResponseWriter, r *http.Request, limit int64, required bool) (map[string]any, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "讀取請求內容失敗。"})
		return nil, false
	}
	if int64(len(body)) > limit {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "請求內容過大。"})
		return nil, false
	}
	trimmed := strings.TrimSpace(string(body))
	if !required && (trimmed == "" || trimmed == "null") {
		return map[string]any{}, true
	}
	// Numbers stay json.Number so an integer field can reject 5.0 the way
	// Python's `type(value) is int` does.
	var payload any
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "請求內容必須是有效的 JSON。"})
		return nil, false
	}
	// 尾端不得再有內容：`{"a":1} garbage` 整體並非有效 JSON。
	if !jsonAtEOF(decoder) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "請求內容必須是有效的 JSON。"})
		return nil, false
	}
	object, ok := payload.(map[string]any)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "請求內容必須是 JSON 物件。"})
		return nil, false
	}
	return object, true
}

// setCookie writes a cookie in the exact shape _set_cookie produces.
func setCookie(w http.ResponseWriter, name, value string, maxAge int, secure bool) {
	cookie := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	}
	if maxAge <= 0 {
		// MaxAge < 0 renders "Max-Age=0", which deletes the cookie.
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
}

// secureAuthCookie is _secure_auth_cookie: any HTTPS deployment marks the
// session cookie Secure, even when the proxy terminated TLS.
func (s *Server) secureAuthCookie(r *http.Request) bool {
	if _, _, _, secure := RequestInfo(r); secure {
		return true
	}
	return s.policy.Secure()
}

// redirect is _redirect: a 302 with no body.
func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusFound)
}

// writeHTML is _send_html: an HTML page that must not be cached.
func writeHTML(w http.ResponseWriter, status int, body string) {
	encoded := []byte(body)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(encoded)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}

// objectIDParam reports whether a path segment is a plausible object id.
func objectIDParam(value string) bool { return objectIDPattern.MatchString(value) }

// queryFlag reads a boolean query parameter the way Python's bool_params do.
func queryFlag(r *http.Request, name string) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// api dispatches every /api/* request. Routes are grouped by method and, within
// a group, tested in the same order as the Python handler so the first match
// wins identically.
func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.apiGet(w, r, path)
	case http.MethodPost:
		s.apiPost(w, r, path)
	case http.MethodPut:
		s.apiPut(w, r, path)
	case http.MethodDelete:
		s.apiDelete(w, r, path)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST, PUT, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": MessageMethodNotAllowed})
	}
}

func (s *Server) apiGet(w http.ResponseWriter, r *http.Request, path string) {
	// Public: reachable without a session, before the access gate.
	switch path {
	case "/api/auth/config":
		s.apiAuthConfig(w, r)
		return
	case "/api/session":
		s.apiSession(w, r)
		return
	case "/api/user/sessions":
		s.apiUserSessions(w, r)
		return
	case "/api/user/login-activity":
		s.apiUserLoginActivity(w, r)
		return
	case "/api/user/history":
		s.apiUserHistory(w, r)
		return
	}
	if !s.requireAPIAccess(w, r) {
		return
	}
	// Literal paths first, in the order do_GET tests them.
	switch path {
	case "/api/user/reading-voice-presets":
		s.apiReadingVoicePresets(w, r, "")
		return
	case "/api/config":
		s.apiConfig(w, r)
		return
	case "/api/folders":
		s.apiFoldersList(w, r)
		return
	case "/api/videos/move-undos":
		s.apiMoveUndos(w, r)
		return
	case "/api/videos":
		s.apiVideosList(w, r)
		return
	case "/api/languages":
		s.apiLanguages(w, r)
		return
	case "/api/lexicon":
		s.apiLexicon(w, r)
		return
	case "/api/correction-lexicon":
		s.apiCorrectionLexicon(w, r)
		return
	case "/api/jobs":
		s.apiJobsList(w, r)
		return
	}
	if videoID, _, ok := sharePath(path, "/api/videos/"); ok {
		s.shareManagement(w, r, videoID, "")
		return
	}
	if folderID, _, ok := sharePath(path, "/api/folders/"); ok {
		s.folderShareManagement(w, r, folderID, "")
		return
	}
	if rest, ok := strings.CutPrefix(path, "/api/folders/"); ok {
		if folderID, ok := strings.CutSuffix(rest, "/order"); ok && !strings.Contains(folderID, "/") {
			s.apiFolderOrder(w, r, folderID)
			return
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/jobs/"); ok && rest != "" {
		if jobID, ok := strings.CutSuffix(rest, "/logs"); ok && !strings.Contains(jobID, "/") {
			s.apiJobLogs(w, r, jobID)
			return
		}
		if !strings.Contains(rest, "/") {
			s.apiJobItem(w, r, rest)
			return
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/chat/generations/"); ok && rest != "" {
		if generationID, cancel, ok := chatGenerationPath(path); ok && !cancel {
			s.apiChatGeneration(w, r, generationID)
			return
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/videos/"); ok && rest != "" {
		segments := strings.Split(rest, "/")
		if len(segments) == 2 {
			switch segments[1] {
			case "playback":
				s.apiPlayback(w, r, segments[0])
				return
			case "storyboards":
				s.apiStoryboards(w, r, segments[0])
				return
			}
		}
		if len(segments) > 1 {
			s.videoGet(w, r, segments[0], segments[1:])
			return
		}
		s.apiVideoItem(w, r, segments[0])
		return
	}
	s.notFound(w, r)
}
func (s *Server) apiPost(w http.ResponseWriter, r *http.Request, path string) {
	if !s.requireAPIAccess(w, r) {
		return
	}
	if rest, ok := strings.CutPrefix(path, "/api/videos/"); ok {
		if videoID, ok := strings.CutSuffix(rest, "/watch"); ok && videoID != "" && !strings.Contains(videoID, "/") {
			s.apiWatchActivity(w, r, videoID)
			return
		}
	}
	switch path {
	case "/api/user/reading-voice-presets":
		s.apiReadingVoicePresets(w, r, "")
		return
	case "/api/user/reading-voice-preview":
		s.apiPreviewReadingVoice(w, r)
		return
	case "/api/feedback":
		s.apiCreateProblemReport(w, r)
		return
	case "/api/user/sessions/revoke-others":
		s.apiUserRevokeOthers(w, r)
		return
	case "/api/videos/move":
		s.apiMoveVideos(w, r)
		return
	case "/api/folders":
		s.apiCreateFolder(w, r)
		return
	case "/api/videos":
		s.apiCreateVideo(w, r)
		return
	case "/api/videos/import-url":
		s.apiImportURL(w, r)
		return
	case "/api/videos/import-url/resolutions":
		s.apiImportURLResolutions(w, r)
		return
	case "/api/videos/import-url/confirm":
		s.apiConfirmPlaylistImport(w, r)
		return
	case "/api/videos/import-url/cancel":
		s.apiCancelPlaylistImport(w, r)
		return
	}
	if videoID, shareID, ok := sharePath(path, "/api/videos/"); ok {
		s.shareManagement(w, r, videoID, shareID)
		return
	}
	if folderID, shareID, ok := sharePath(path, "/api/folders/"); ok {
		s.folderShareManagement(w, r, folderID, shareID)
		return
	}
	if rest, ok := strings.CutPrefix(path, "/api/chat/generations/"); ok && rest != "" {
		if generationID, cancel, ok := chatGenerationPath(path); ok && cancel {
			s.apiCancelChatGeneration(w, r, generationID)
			return
		}
	}
	if jobID, action, ok := jobActionPath(path); ok {
		s.apiJobAction(w, r, jobID, action)
		return
	}
	if rest, ok := strings.CutPrefix(path, "/api/videos/move-undos/"); ok {
		if undoID, ok := strings.CutSuffix(rest, "/undo"); ok && !strings.Contains(undoID, "/") {
			s.apiUndoMove(w, r, undoID)
			return
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/videos/"); ok {
		parts := strings.Split(rest, "/")
		if len(parts) > 1 && parts[0] != "" {
			s.videoPost(w, r, parts[0], parts[1:])
			return
		}
	}
	s.notFound(w, r)
}

func (s *Server) apiPut(w http.ResponseWriter, r *http.Request, path string) {
	if !s.requireAPIAccess(w, r) {
		return
	}
	if videoID, shareID, ok := sharePath(path, "/api/videos/"); ok {
		s.shareManagement(w, r, videoID, shareID)
		return
	}
	if folderID, shareID, ok := sharePath(path, "/api/folders/"); ok {
		s.folderShareManagement(w, r, folderID, shareID)
		return
	}
	switch path {
	case "/api/user/reading-voice-default":
		s.apiDefaultReadingVoice(w, r)
		return
	case "/api/push-device":
		s.apiRegisterPushDevice(w, r)
		return
	case "/api/lexicon":
		s.apiSaveLexicon(w, r)
		return
	case "/api/correction-lexicon":
		s.apiSaveCorrectionLexicon(w, r)
		return
	}
	if voiceID, ok := strings.CutPrefix(path, "/api/user/reading-voice-presets/"); ok {
		s.apiReadingVoicePresets(w, r, voiceID)
		return
	}
	if rest, ok := strings.CutPrefix(path, "/api/folders/"); ok {
		if folderID, ok := strings.CutSuffix(rest, "/order"); ok && !strings.Contains(folderID, "/") {
			s.apiReorderFolder(w, r, folderID)
			return
		}
		if !strings.Contains(rest, "/") {
			s.apiUpdateFolder(w, r, rest)
			return
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/videos/"); ok && rest != "" {
		if !strings.Contains(rest, "/") {
			s.apiUpdateVideo(w, r, rest)
			return
		}
		parts := strings.Split(rest, "/")
		if parts[0] != "" {
			s.videoPut(w, r, parts[0], parts[1:])
			return
		}
	}
	s.notFound(w, r)
}

func (s *Server) apiDelete(w http.ResponseWriter, r *http.Request, path string) {
	if !s.requireAPIAccess(w, r) {
		return
	}
	if voiceID, ok := strings.CutPrefix(path, "/api/user/reading-voice-presets/"); ok {
		s.apiReadingVoicePresets(w, r, voiceID)
		return
	}
	if rest, ok := strings.CutPrefix(path, "/api/user/sessions/"); ok && deviceJTI.MatchString(rest) {
		s.apiUserRevokeSession(w, r, strings.ToLower(rest))
		return
	}
	switch path {
	case "/api/push-device":
		s.apiUnregisterPushDevice(w, r)
		return
	}
	if videoID, shareID, ok := sharePath(path, "/api/videos/"); ok {
		s.shareManagement(w, r, videoID, shareID)
		return
	}
	if folderID, shareID, ok := sharePath(path, "/api/folders/"); ok {
		s.folderShareManagement(w, r, folderID, shareID)
		return
	}
	if rest, ok := strings.CutPrefix(path, "/api/folders/"); ok && !strings.Contains(rest, "/") {
		s.apiDeleteFolder(w, r, rest)
		return
	}
	if rest, ok := strings.CutPrefix(path, "/api/videos/"); ok && rest != "" {
		if videoID, ok := strings.CutSuffix(rest, "/chat"); ok && videoID != "" && !strings.Contains(videoID, "/") {
			s.apiClearChat(w, r, videoID)
			return
		}
		if !strings.Contains(rest, "/") {
			s.apiDeleteVideo(w, r, rest)
			return
		}
		parts := strings.Split(rest, "/")
		if parts[0] != "" && len(parts) > 1 {
			s.videoDelete(w, r, parts[0], parts[1:])
			return
		}
	}
	s.notFound(w, r)
}

// sharePath splits /api/{videos|folders}/{id}/shares[/{shareID}]. The
// collection form lists or creates links; the item form updates, revokes or
// (?permanent=1) deletes one.
func sharePath(path, prefix string) (string, string, bool) {
	rest, ok := strings.CutPrefix(path, prefix)
	if !ok {
		return "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] != "shares" {
		return "", "", false
	}
	if len(parts) == 2 {
		return parts[0], "", true
	}
	if parts[2] == "" {
		return "", "", false
	}
	return parts[0], parts[2], true
}

// sessionPayload renders _session(): who is signed in and what they may do.
func (s *Server) sessionPayload(r *http.Request) (map[string]any, error) {
	if !s.authEnabled() {
		return map[string]any{
			"auth_enabled":       false,
			"authenticated":      true,
			"email":              "",
			"display_name":       "",
			"is_admin":           false,
			"admin_role":         "",
			"admin_capabilities": []any{},
			"membership_role":    "user",
		}, nil
	}
	session, err := s.sessionOf(r)
	if err != nil {
		return nil, err
	}
	webSearchAvailable := s.search != nil && s.search.Available(r.Context())
	productRole := ""
	email := ""
	if session != nil {
		email = session.Email
		if s.store != nil {
			productRole = account.Role(r.Context(), s.store, email)
		}
	}
	payload := map[string]any{
		"auth_enabled":            true,
		"authenticated":           session != nil,
		"email":                   email,
		"display_name":            "",
		"is_admin":                false,
		"admin_role":              "",
		"admin_capabilities":      []any{},
		"membership_role":         productRole,
		"google_search_available": webSearchAvailable,
		"web_search_available":    webSearchAvailable,
		"ai_available":            s.aiReady(r.Context()),
	}
	if session == nil {
		return payload, nil
	}
	if s.store != nil {
		payload["ask_prompt_reviews_available"] = true
		payload["display_name"] = account.DisplayName(r.Context(), s.store, email)
		payload["is_admin"] = account.IsFullAdmin(r.Context(), s.store, email)
	}
	payload["admin_role"] = access.Role(email)
	capabilities := access.Capabilities(email)
	listed := make([]any, len(capabilities))
	for index, capability := range capabilities {
		listed[index] = capability
	}
	payload["admin_capabilities"] = listed
	return payload, nil
}

func (s *Server) apiSession(w http.ResponseWriter, r *http.Request) {
	payload, err := s.sessionPayload(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// apiAuthConfig reports the browser-side Turnstile settings.
func (s *Server) apiAuthConfig(w http.ResponseWriter, r *http.Request) {
	config, err := auth.TurnstileConfigFromEnv(auth.Load())
	if err != nil {
		s.writeError(w, http.StatusServiceUnavailable, "登入驗證設定不完整，請聯絡管理員。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":      config.Enabled,
		"site_key":     config.SiteKey,
		"action":       config.Action,
		"share_action": auth.ShareLoginAction,
	})
}

// apiUserSessions lists the account's signed-in devices.
func (s *Server) apiUserSessions(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	rows, err := s.deviceSessions(r.Context(), session)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions":    rows,
		"current_jti": session.JTI,
	})
}

// apiUserLoginActivity reports the account's recent sign-in history.
func (s *Server) apiUserLoginActivity(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if s.loginActivity == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"events": []any{},
			"days":   account.ActivityLookbackDays,
		})
		return
	}
	events, err := s.loginActivity.ListFor(r.Context(), session.Email, account.ActivityLookbackDays,
		loginActivityEventLimit)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	listed := make([]any, 0, len(events))
	for _, event := range events {
		listed = append(listed, event)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events": listed,
		"days":   account.ActivityLookbackDays,
	})
}

// apiUserHistory is GET /api/user/history: the viewer's resumable shared links.
func (s *Server) apiUserHistory(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	items := []map[string]any{}
	if s.shares != nil {
		var err error
		items, err = s.shares.History(r.Context(), session.Email)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, MessageInternal)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// loginActivityEventLimit is login_activity.EVENT_LIMIT.
const loginActivityEventLimit = 50

// watchActivityBodyLimit is the 4 KiB bound _watch_activity applies.
const watchActivityBodyLimit int64 = 4096

// apiWatchActivity is _watch_activity: one playback event from a signed-in
// account. Guests have no activity log, so the event needs a session first.
func (s *Server) apiWatchActivity(w http.ResponseWriter, r *http.Request, videoID string) {
	session, err := s.sessionOf(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if session == nil {
		s.writeError(w, http.StatusUnauthorized, messageWatchSignIn)
		return
	}
	if !isJSONRequest(r) {
		s.writeError(w, http.StatusUnsupportedMediaType, "觀看事件只接受 application/json。")
		return
	}
	payload, ok := readJSONBody(w, r, watchActivityBodyLimit)
	if !ok {
		return
	}
	if s.activity == nil {
		s.writeError(w, http.StatusServiceUnavailable, messageDatabaseNotSet)
		return
	}
	result, err := s.activity.RecordWatch(r.Context(), videoID, strings.ToLower(session.Email), payload)
	if err != nil {
		if status, message := share.StatusOf(err); status != 0 {
			writeJSON(w, status, map[string]any{"error": message})
			return
		}
		var adminErr *admin.Error
		if errors.As(err, &adminErr) {
			writeJSON(w, adminErr.Status, map[string]any{"error": adminErr.Message})
			return
		}
		s.logger.Error("記錄觀看活動失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// deviceSessions renders user_sessions.list_for for one account.
func (s *Server) deviceSessions(ctx context.Context, session *auth.Session) ([]any, error) {
	if s.store == nil {
		return []any{}, nil
	}
	rows, err := s.store.ListDevices(ctx, session.Email)
	if err != nil {
		return nil, err
	}
	listed := make([]any, 0, len(rows))
	for _, row := range rows {
		listed = append(listed, s.devicePayload(ctx, row, session.JTI))
	}
	return listed, nil
}

func (s *Server) devicePayload(ctx context.Context, row store.DeviceSession, currentJTI string) map[string]any {
	payload := map[string]any{
		"jti":        row.JTI,
		"current":    row.JTI == currentJTI,
		"user_agent": row.UserAgent,
		// .Payload() carries the lowercase keys the UI reads; the bare struct
		// marshals PascalCase and renders 「未知瀏覽器 · 未知系統」 instead.
		"device":         store.DescribeAgent(row.UserAgent).Payload(),
		"ip_address":     row.IPAddress,
		"created_at":     row.CreatedAt,
		"last_active_at": row.LastActiveAt,
		"expires_at":     row.ExpiresAt,
	}
	if row.IPAddress == "" {
		payload["location"] = geoip.Empty("")
		return payload
	}
	if s.geoip == nil {
		payload["location"] = geoip.Empty("")
		return payload
	}
	payload["location"] = s.geoip.Describe(ctx, row.IPAddress)
	return payload
}

// configuredChunkSize is uploads.configured_chunk_size(): the environment value
// clamped to the supported range.
func configuredChunkSize() int64 {
	const (
		defaultChunk = 4 * 1024 * 1024
		minChunk     = 1024 * 1024
		maxChunk     = 64 * 1024 * 1024
	)
	raw := strings.TrimSpace(os.Getenv("VIDORA_UPLOAD_CHUNK_BYTES"))
	if raw == "" {
		return defaultChunk
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return defaultChunk
	}
	if value < minChunk {
		return minChunk
	}
	if value > maxChunk {
		return maxChunk
	}
	return value
}

// apiConfig renders /api/config: the capabilities and bounds the interface
// builds itself from.
func (s *Server) apiConfig(w http.ResponseWriter, r *http.Request) {
	limit, err := maxUploadBytes()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	var searchStatus map[string]any
	if s.search != nil {
		searchStatus = s.search.Status(r.Context())
	} else {
		searchStatus = map[string]any{
			"provider": "", "label": "尚未設定", "available": false,
			"notice": "", "fallback_enabled": false, "providers": []any{},
		}
	}
	webSearchAvailable, _ := searchStatus["available"].(bool)
	writeJSON(w, http.StatusOK, map[string]any{
		"version":                                 s.version,
		"build_commit":                            s.build.BuildCommit,
		"ai_available":                            s.aiReady(r.Context()),
		"vision_available":                        s.visionAvailable,
		"transcription_available":                 s.transcriptionReady(r.Context()),
		"audio_backgrounds_available":             s.mediaStorage() != nil,
		"google_search_available":                 webSearchAvailable,
		"web_search_available":                    webSearchAvailable,
		"search":                                  searchStatus,
		"max_upload_bytes":                        limit,
		"upload_chunk_bytes":                      configuredChunkSize(),
		"max_duration_seconds":                    0, // Kept for older clients; zero means no duration limit.
		"caption_style":                           captions.StyleSchemaPayload(),
		"push_available":                          s.push != nil,
		"url_import_resolution_available":         true,
		"url_import_resolution_preview_available": true,
		"correction_passes":                       ai.CorrectionPasses(s.settings(), nil),
	})
}
