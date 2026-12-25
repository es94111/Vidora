package web

import (
	_ "embed"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/store"
)

// library_routes.txt is also the input to scripts/openapi-v1-mirror.py.
// Do not infer permissions from the method alone: some POSTs start paid jobs.
//
//go:embed library_routes.txt
var libraryRoutes string

type libraryRoute struct {
	method, path, scope string
	mcp                 bool
	parts               []string
}

var v1Routes = parseLibraryRoutes()
var v1Segment = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.:-]{0,159}$`)

func parseLibraryRoutes() []libraryRoute {
	var routes []libraryRoute
	for line := range strings.Lines(libraryRoutes) {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] == "#" {
			continue
		}
		if len(fields) != 4 || !strings.HasPrefix(fields[1], "/api/") || (fields[3] != "rest" && fields[3] != "json") {
			panic("invalid library route: " + line)
		}
		routes = append(routes, libraryRoute{fields[0], fields[1], fields[2], fields[3] == "json", strings.Split(strings.TrimPrefix(fields[1], "/api/"), "/")})
	}
	return routes
}

func (route libraryRoute) matches(parts []string) bool {
	if len(parts) != len(route.parts) {
		return false
	}
	for i, token := range route.parts {
		part := parts[i]
		switch token {
		case "{videoId}":
			if !objectIDParam(part) {
				return false
			}
		case "{jobId}":
			if !v1JobIDPattern.MatchString(part) {
				return false
			}
		case "{kind}":
			if part != store.DictionaryTranscription && part != store.DictionaryProofreading {
				return false
			}
		case "{action}", "{view}":
			if route.parts[0] == "jobs" {
				return part == "retry" || part == "cancel"
			}
			if route.method == http.MethodGet {
				return part == "active" || part == "history"
			}
			return part == "preview" || part == "apply" || part == "restore"
		default:
			if strings.HasPrefix(token, "{") {
				if !v1Segment.MatchString(part) || strings.Contains(part, "..") {
					return false
				}
			} else if part != token {
				return false
			}
		}
	}
	return true
}

func matchV1Operation(method, path string) (libraryRoute, bool) {
	rest, ok := strings.CutPrefix(path, "/api/v1/")
	if !ok || len(path) > 512 {
		return libraryRoute{}, false
	}
	if method == http.MethodHead {
		method = http.MethodGet
	}
	parts := strings.Split(rest, "/")
	for _, route := range v1Routes {
		if route.method == method && route.matches(parts) {
			if route.path == "/api/jobs/{jobId}/{action}" && parts[2] == "cancel" {
				route.scope = apitoken.ScopeWrite
			}
			return route, true
		}
	}
	return libraryRoute{}, false
}

func v1OperationScope(method, path string) (string, bool) {
	route, _ := matchV1Operation(method, path)
	return route.scope, route.mcp
}

func v1EffectiveScope(scope, method, path string, query url.Values) string {
	if scope == apitoken.ScopeWrite && (method == http.MethodPut && strings.HasSuffix(path, "/media") ||
		method == http.MethodPost && strings.HasSuffix(path, "/complete")) {
		if auto := query.Get("auto_process"); auto == "1" || auto == "true" {
			return apitoken.ScopeAI
		}
	}
	return scope
}

var paidAdminPath = regexp.MustCompile(`^(services/[^/]+/(test|test-transcription)|ask-prompts/rounds(/[^/]+/validate)?|jobs/[^/]+/retry)$`)

func v1PaidAdmin(method, suffix string) bool {
	return method == http.MethodPost && paidAdminPath.MatchString(suffix)
}

// A credential grants capability, not approval. This explicit attestation is
// supplied by the client for one request only. Never put the reason in logs.
func (s *Server) requireV1Approval(w http.ResponseWriter, r *http.Request, principal *apiPrincipal) bool {
	if !principal.has(apitoken.ScopeAI) || !principal.has(apitoken.ScopeWrite) {
		s.writeError(w, http.StatusForbidden, messageAPIScope)
		return false
	}
	h := r.Header
	quantity, err := strconv.Atoi(h.Get("X-Vidora-AI-Quantity"))
	reason, decodeErr := url.QueryUnescape(h.Get("X-Vidora-AI-Reason"))
	if h.Get("X-Vidora-AI-Confirmed") != "true" || err != nil || quantity < 1 || quantity > 10000 ||
		decodeErr != nil || !utf8.ValidString(reason) || strings.TrimSpace(reason) == "" || utf8.RuneCountInString(reason) > 300 || strings.ContainsFunc(reason, unicode.IsControl) {
		s.writeError(w, http.StatusPreconditionRequired, "請先向使用者說明付費數量與原因並取得同意，再提供 X-Vidora-AI-Confirmed、X-Vidora-AI-Quantity、X-Vidora-AI-Reason。")
		return false
	}
	return true
}

func (s *Server) apiV1Library(w http.ResponseWriter, r *http.Request) {
	w = &noStoreWriter{ResponseWriter: w}
	r.Header.Del("Cookie")
	route, ok := matchV1Operation(r.Method, r.URL.Path)
	if !ok || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		s.writeError(w, http.StatusNotFound, messageAPINotFound)
		return
	}
	scope := v1EffectiveScope(route.scope, r.Method, r.URL.Path, r.URL.Query())
	principal := s.authenticateBearer(w, r, scope, false)
	if principal == nil {
		return
	}
	recorder := &statusRecorder{ResponseWriter: w}
	s.serveV1Operation(recorder, r, principal)
	s.recordAPIActivity(r.Context(), r, principal, store.UserActivityAPI, r.Method+" /api/v1"+strings.TrimPrefix(route.path, "/api"), r.Method, r.URL.Path, recorder.statusCode())
}

// serveV1Operation is shared by REST and MCP. The inner mux supplies path values
// for dedicated handlers (audio, dictionaries, etc.) as it does for the web UI.
func (s *Server) serveV1Operation(w http.ResponseWriter, r *http.Request, principal *apiPrincipal) {
	scope, _ := v1OperationScope(r.Method, r.URL.Path)
	if scope == "" {
		s.writeError(w, http.StatusNotFound, messageAPINotFound)
		return
	}
	if len(r.URL.RawQuery) > maxV1QueryLength {
		s.writeError(w, http.StatusRequestURITooLong, "查詢參數過長。")
		return
	}
	scope = v1EffectiveScope(scope, r.Method, r.URL.Path, r.URL.Query())
	if !principal.has(scope) {
		s.writeError(w, http.StatusForbidden, messageAPIScope)
		return
	}
	if scope == apitoken.ScopeAI && !s.requireV1Approval(w, r, principal) {
		return
	}
	target := "/api/" + strings.TrimPrefix(r.URL.Path, "/api/v1/")
	method := r.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	rawQuery := r.URL.RawQuery
	if method == http.MethodGet && (target == "/api/videos" || target == "/api/jobs") {
		normalized, message := normalizeV1Paging(r.URL.Query())
		if message != "" {
			s.writeError(w, http.StatusBadRequest, message)
			return
		}
		rawQuery = normalized
	}
	inner := internalRequest(withPrincipal(r, principal), method, target, rawQuery)
	if method == http.MethodGet {
		inner.Body = http.NoBody
		inner.ContentLength = 0
		if interval := r.Header.Get("Range"); interval != "" {
			inner.Header.Set("Range", interval)
		}
	}
	s.mux.ServeHTTP(w, inner)
}
