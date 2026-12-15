package web

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/store"
)

// User activity logging (store.RecordUserActivity).
//
// Every signed-in write under /api/ is recorded as an action and its object:
// the method, the route with identifiers folded to {id}, the email-redacted path, the
// video it touches and the status code. Bodies, query strings and changed
// content are never stored. Browsing (GET/HEAD) is not recorded.
//
// /api/v1 and /mcp record their own entries (recordAPIActivity), including
// reads, because the AI tool trail covers every call.

// webActivitySkipped are writes that are not user operations or are already
// recorded elsewhere: playback heartbeats (watch history), Ask AI (stored
// with its question and answer in ai_activity), upload chunks (the upload's
// start and completion are recorded), previews that change nothing, reading-audio
// failure telemetry, and the background push-device registration.
var webActivitySkipped = []*regexp.Regexp{
	regexp.MustCompile(`^POST /api/videos/[^/]+/watch$`),
	regexp.MustCompile(`^POST /api/videos/[^/]+/ask$`),
	regexp.MustCompile(`^PUT /api/videos/[^/]+/uploads/[^/]+$`),
	regexp.MustCompile(`^POST /api/videos/[^/]+/subtitle-layouts?/preview$`),
	regexp.MustCompile(`^POST /api/videos/[^/]+/subtitles/preview$`),
	regexp.MustCompile(`^POST /api/videos/[^/]+/reading/client-events$`),
	regexp.MustCompile(`^POST /api/user/reading-voice-preview$`),
	regexp.MustCompile(`^(PUT|DELETE) /api/push-device$`),
}

// activityIDSegment recognises an identifier in a path segment: digits only,
// or a token of at least eight id characters that contains a digit.
var activityIDSegment = regexp.MustCompile(`^(?:[0-9]+|[A-Za-z0-9_.~-]{8,})$`)

func activityIDLike(segment string) bool {
	if !activityIDSegment.MatchString(segment) {
		return false
	}
	return strings.ContainsAny(segment, "0123456789")
}

// activityRoute folds identifiers to {id} so actions group by route.
func activityRoute(path string) string { return activityPath(path, true) }

// Keep object IDs in targets, but never email addresses.
func activityPath(path string, foldIDs bool) string {
	segments := strings.Split(path, "/")
	for index, segment := range segments {
		// An email address in a path (raw or percent-encoded) is folded too,
		// so the route column never keeps one.
		if (foldIDs && activityIDLike(segment)) || strings.Contains(segment, "@") ||
			strings.Contains(strings.ToLower(segment), "%40") {
			segments[index] = "{id}"
		}
	}
	return strings.Join(segments, "/")
}

// activityVideoID returns the video a /api/videos/{id}/... (or the /api/v1
// mirror) path names.
func activityVideoID(path string) string {
	rest, ok := strings.CutPrefix(path, "/api/videos/")
	if !ok {
		rest, ok = strings.CutPrefix(path, "/api/v1/videos/")
	}
	if !ok {
		return ""
	}
	first, _, _ := strings.Cut(rest, "/")
	if activityIDLike(first) {
		return first
	}
	return ""
}

func webActivityRecorded(method, path string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if !strings.HasPrefix(path, "/api/") ||
		strings.HasPrefix(path, "/api/v1/") || path == "/api/v1" {
		return false
	}
	line := method + " " + path
	for _, pattern := range webActivitySkipped {
		if pattern.MatchString(line) {
			return false
		}
	}
	return true
}

// withUserActivity records signed-in web writes after they are served.
func (s *Server) withUserActivity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.store == nil || !s.authEnabled() || !webActivityRecorded(r.Method, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		// Resolve the account first: a request may end the session it acts in.
		session, err := s.sessions.ReadSession(r.Context(), cookieValue(r, auth.CookieName))
		if err != nil || session == nil {
			next.ServeHTTP(w, r)
			return
		}
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r.WithContext(context.WithValue(r.Context(), sessionCacheKey{}, &sessionCache{session: session})))
		_, _, activityIP, _ := RequestInfo(r)
		path := r.URL.Path
		s.store.RecordUserActivity(r.Context(), store.UserActivity{
			Owner:      session.Email,
			Source:     store.UserActivityWeb,
			Action:     r.Method + " " + activityRoute(path),
			Method:     r.Method,
			Target:     activityPath(path, false),
			VideoID:    activityVideoID(path),
			StatusCode: recorder.statusCode(),
			IPAddress:  activityIP,
		})
	})
}

// recordAPIActivity records one /api/v1 or MCP call made with a credential.
func (s *Server) recordAPIActivity(ctx context.Context, r *http.Request, principal *apiPrincipal, source, action, method, target string, status int) {
	if s.store == nil || principal == nil {
		return
	}
	if source == store.UserActivityMCP && (target == "" || method == "") {
		method, target = r.Method, r.URL.Path
	}
	_, _, activityIP, _ := RequestInfo(r)
	s.store.RecordUserActivity(ctx, store.UserActivity{
		Owner:      principal.Email,
		Source:     source,
		Action:     action,
		Method:     method,
		Target:     activityPath(target, false),
		VideoID:    activityVideoID(target),
		StatusCode: status,
		TokenID:    principal.TokenID,
		ClientID:   principal.ClientID,
		IPAddress:  activityIP,
	})
}
