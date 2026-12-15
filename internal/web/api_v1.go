package web

import (
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/store"
)

// /api/v1: the versioned surface for AI tools and scripts.
//
//   - Everything here authenticates with a bearer credential only. Cookies are
//     stripped before any handler runs, so a browser session can never be
//     ridden into /api/v1 (no CSRF surface) and /api/v1 never widens the
//     cookie API.
//   - Library routes are an explicit allow-list of read-only GET handlers
//     (scope vidora.read). Nothing that writes, asks the AI, shares, deletes
//     or streams media is reachable.
//   - /api/v1/admin/* mirrors the administration console /api/admin/* for
//     credentials with scope vidora.admin. The console's own checks decide
//     every request: deployment role, per-endpoint capability and the
//     full-admin gates, so an admin credential can do exactly what the
//     account can do in the console — no more.

// v1ReadRoutes maps each registered read pattern to the handler path it
// serves. Path values are validated before they are substituted.
var v1ReadRoutes = map[string]string{
	"GET /api/v1/videos":                              "/api/videos",
	"GET /api/v1/videos/{videoId}":                    "/api/videos/{videoId}",
	"GET /api/v1/videos/{videoId}/chapters":           "/api/videos/{videoId}/chapters",
	"GET /api/v1/videos/{videoId}/reading":            "/api/videos/{videoId}/reading",
	"GET /api/v1/videos/{videoId}/notes":              "/api/videos/{videoId}/notes",
	"GET /api/v1/videos/{videoId}/subtitle-revisions": "/api/videos/{videoId}/subtitle-revisions",
	"GET /api/v1/videos/{videoId}/job":                "/api/videos/{videoId}/job",
	"GET /api/v1/folders":                             "/api/folders",
	"GET /api/v1/jobs":                                "/api/jobs",
	"GET /api/v1/jobs/{jobId}":                        "/api/jobs/{jobId}",
	"GET /api/v1/jobs/{jobId}/logs":                   "/api/jobs/{jobId}/logs",
	"GET /api/v1/languages":                           "/api/languages",
}

var (
	v1JobIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	// Admin routes carry ids and account emails (users/{email}); r.URL.Path is
	// already decoded, so "@", "+" and capitals must pass. ".." and "//" are
	// rejected separately.
	v1AdminPathPattern = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9_.@+~/-]{0,199}$`)
)

const maxV1QueryLength = 2048

// noStoreWriter keeps every /api/v1 answer out of shared caches: responses
// carry account data and must never be stored by a proxy.
type noStoreWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *noStoreWriter) WriteHeader(status int) {
	if !w.wrote {
		w.wrote = true
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("ETag")
		w.Header().Del("Last-Modified")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *noStoreWriter) Write(body []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func (w *noStoreWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// internalRequest clones r for an inner handler: new method and path, no
// cookies and no Authorization header (the principal already carries the
// identity), and the given body.
func internalRequest(r *http.Request, method, path, rawQuery string) *http.Request {
	inner := r.Clone(r.Context())
	inner.Method = method
	inner.URL = &url.URL{Path: path, RawQuery: rawQuery}
	inner.RequestURI = inner.URL.RequestURI()
	inner.Header = r.Header.Clone()
	inner.Header.Del("Cookie")
	inner.Header.Del("Authorization")
	for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range", "Range"} {
		inner.Header.Del(name)
	}
	return inner
}

// v1ReadPath resolves a matched read pattern into the handler path, or "" when
// a path value fails validation.
func v1ReadPath(pattern string, value func(string) string) string {
	template, ok := v1ReadRoutes[pattern]
	if !ok {
		return ""
	}
	if strings.Contains(template, "{videoId}") {
		videoID := value("videoId")
		if !objectIDParam(videoID) {
			return ""
		}
		template = strings.Replace(template, "{videoId}", videoID, 1)
	}
	if strings.Contains(template, "{jobId}") {
		jobID := value("jobId")
		if !v1JobIDPattern.MatchString(jobID) {
			return ""
		}
		template = strings.Replace(template, "{jobId}", jobID, 1)
	}
	return template
}

// apiV1Read serves the read-only library allow-list.
func (s *Server) apiV1Read(w http.ResponseWriter, r *http.Request) {
	w = &noStoreWriter{ResponseWriter: w}
	r.Header.Del("Cookie")
	principal := s.authenticateBearer(w, r, apitoken.ScopeRead, false)
	if principal == nil {
		return
	}
	// Refusals after the key checked out are on the trail too, so the owner
	// can see a key being used to probe.
	refuse := func(status int, message string) {
		s.writeError(w, status, message)
		s.recordAPIActivity(r.Context(), r, principal, store.UserActivityAPI,
			r.Pattern, http.MethodGet, r.URL.Path, status)
	}
	if len(r.URL.RawQuery) > maxV1QueryLength {
		refuse(http.StatusRequestURITooLong, "查詢參數過長。")
		return
	}
	target := v1ReadPath(r.Pattern, r.PathValue)
	if target == "" {
		refuse(http.StatusNotFound, messageAPINotFound)
		return
	}
	rawQuery := r.URL.RawQuery
	if target == "/api/videos" || target == "/api/jobs" {
		normalized, message := normalizeV1Paging(r.URL.Query())
		if message != "" {
			refuse(http.StatusBadRequest, message)
			return
		}
		rawQuery = normalized
	}
	inner := internalRequest(withPrincipal(r, principal), http.MethodGet, target, rawQuery)
	inner.Body = http.NoBody
	inner.ContentLength = 0
	recorder := &statusRecorder{ResponseWriter: w}
	s.api(recorder, inner)
	s.recordAPIActivity(r.Context(), r, principal, store.UserActivityAPI,
		r.Pattern, http.MethodGet, r.URL.Path, recorder.statusCode())
}

const (
	v1DefaultPageSize = 50
	v1MaxPageSize     = 200
	v1MaxOffset       = 100000
)

// normalizeV1Paging bounds the video and job lists: /api/v1 never returns an unbounded
// page (OWASP API4, unrestricted resource consumption).
func normalizeV1Paging(values url.Values) (string, string) {
	limit := v1DefaultPageSize
	if raw := values.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > v1MaxPageSize {
			return "", "limit 必須介於 1 到 200。"
		}
		limit = parsed
	}
	offset := 0
	if raw := values.Get("offset"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 || parsed > v1MaxOffset {
			return "", "offset 必須介於 0 到 100000。"
		}
		offset = parsed
	}
	if mode := values.Get("tag_mode"); mode != "" && mode != "and" && mode != "or" {
		return "", "tag_mode 只能是 and 或 or。"
	}
	values.Set("limit", strconv.Itoa(limit))
	values.Set("offset", strconv.Itoa(offset))
	return values.Encode(), ""
}

// apiV1Me describes the calling credential: who it acts for and what it may do.
func (s *Server) apiV1Me(w http.ResponseWriter, r *http.Request) {
	w = &noStoreWriter{ResponseWriter: w}
	r.Header.Del("Cookie")
	principal := s.authenticateBearer(w, r, "", false)
	if principal == nil {
		return
	}
	writeJSON(w, http.StatusOK, s.mePayload(r, principal))
	s.recordAPIActivity(r.Context(), r, principal, store.UserActivityAPI,
		"GET /api/v1/me", http.MethodGet, r.URL.Path, http.StatusOK)
}

// mePayload describes a verified credential (GET /api/v1/me, MCP whoami).
func (s *Server) mePayload(r *http.Request, principal *apiPrincipal) map[string]any {
	adminRole := access.Role(principal.Email)
	tokenType := "personal"
	if principal.ClientID != "" {
		tokenType = "oauth"
	}
	payload := map[string]any{
		"email":        principal.Email,
		"account_role": account.Role(r.Context(), s.store, principal.Email),
		"admin_role":   nil,
		"scopes":       strings.Fields(principal.Scopes),
		"token_type":   tokenType,
		"expires_at":   principal.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"),
		"rate_limit":   map[string]any{"requests_per_minute": apitoken.RequestsPerMinute},
	}
	if adminRole != "" {
		payload["admin_role"] = adminRole
		payload["admin_capabilities"] = access.Capabilities(principal.Email)
	}
	return payload
}

// apiV1Admin mirrors /api/admin/* for admin-scoped credentials.
func (s *Server) apiV1Admin(w http.ResponseWriter, r *http.Request) {
	w = &noStoreWriter{ResponseWriter: w}
	r.Header.Del("Cookie")
	principal := s.authenticateBearer(w, r, apitoken.ScopeAdmin, false)
	if principal == nil {
		return
	}
	refused := func(status int) {
		s.recordAPIActivity(r.Context(), r, principal, store.UserActivityAPI,
			r.Method+" "+activityRoute(r.URL.Path), r.Method, r.URL.Path, status)
	}
	if !staffRole(principal.Email) {
		writeBearerError(w, r, http.StatusForbidden, "insufficient_scope", messageAPIAdminRole, "", false)
		refused(http.StatusForbidden)
		return
	}
	suffix, ok := strings.CutPrefix(r.URL.Path, "/api/v1/admin/")
	if !ok || !v1AdminPathPattern.MatchString(suffix) || strings.Contains(suffix, "..") ||
		strings.Contains(suffix, "//") || !canonicalPath(r.URL.Path) {
		s.writeError(w, http.StatusNotFound, messageAPINotFound)
		refused(http.StatusNotFound)
		return
	}
	if len(r.URL.RawQuery) > maxV1QueryLength {
		s.writeError(w, http.StatusRequestURITooLong, "查詢參數過長。")
		refused(http.StatusRequestURITooLong)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST, PUT, DELETE")
		s.writeError(w, http.StatusMethodNotAllowed, "不支援這個 HTTP 方法。")
		refused(http.StatusMethodNotAllowed)
		return
	}
	method := r.Method
	if method == http.MethodHead {
		// adminAPI treats every method but GET as a change; HEAD is a read, and
		// the server drops the body of a HEAD answer.
		method = http.MethodGet
	}
	inner := internalRequest(withPrincipal(r, principal), method, "/api/admin/"+suffix, r.URL.RawQuery)
	// A change with no body (a DELETE, a bare POST action) is sent as "{}" so
	// adminAPI's JSON-only rule does not refuse it, matching the MCP admin tool.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.ContentLength == 0 &&
		r.Header.Get("Transfer-Encoding") == "" && len(r.TransferEncoding) == 0 {
		inner.Body = io.NopCloser(strings.NewReader("{}"))
		inner.ContentLength = 2
		inner.Header.Set("Content-Type", "application/json")
	}
	recorder := &statusRecorder{ResponseWriter: w}
	s.adminAPI(recorder, inner)
	s.recordAPIActivity(r.Context(), r, principal, store.UserActivityAPI,
		r.Method+" "+activityRoute(r.URL.Path), r.Method, r.URL.Path, recorder.statusCode())
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		via := "personal-token:" + principal.TokenID
		if principal.ClientID != "" {
			via = "oauth-client:" + principal.ClientID
		}
		s.auditAPI(r.Context(), principal.Email, "api.admin_request", r.Method+" /api/admin/"+suffix,
			via+" status="+itoa(recorder.statusCode()))
	}
}

// apiV1Fallback answers unknown /api/v1 paths with the JSON envelope. Known
// read routes answer other methods with 405 through Server.get.
func (s *Server) apiV1Fallback(w http.ResponseWriter, r *http.Request) {
	w = &noStoreWriter{ResponseWriter: w}
	s.writeError(w, http.StatusNotFound, messageAPINotFound)
}

func itoa(value int) string { return strconv.Itoa(value) }
