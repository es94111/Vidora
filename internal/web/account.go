package web

import (
	"net/http"
	"regexp"

	"github.com/es94111/vidora/internal/auth"
)

// Device management for a signed-in account: list, revoke one, revoke the rest.

// deviceJTI is user_sessions' jti shape, which is also what the list exposes.
var deviceJTI = regexp.MustCompile(`^[0-9a-f]{32}$`)

// apiUserRevokeOthers signs every other browser of the account out.
func (s *Server) apiUserRevokeOthers(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		s.writeError(w, http.StatusUnauthorized, messageUserSignIn)
		return
	}
	removed, err := s.sessions.RevokeOtherSessions(r.Context(), cookieValue(r, auth.CookieName))
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if removed == nil {
		s.writeError(w, http.StatusUnauthorized, messageSessionExpired)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": *removed})
}

// apiUserRevokeSession signs one listed device out. The caller's own cookie is
// deliberately refused so a mis-click cannot end the current session.
func (s *Server) apiUserRevokeSession(w http.ResponseWriter, r *http.Request, jti string) {
	if s.sessions == nil {
		s.writeError(w, http.StatusUnauthorized, messageUserSignIn)
		return
	}
	if !deviceJTI.MatchString(jti) {
		s.writeError(w, http.StatusNotFound, "找不到這個裝置。")
		return
	}
	revoked, err := s.sessions.RevokeSessionByJTI(r.Context(), cookieValue(r, auth.CookieName), jti)
	if err != nil {
		if err == auth.ErrOwnSession {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if revoked == nil {
		s.writeError(w, http.StatusUnauthorized, messageSessionExpired)
		return
	}
	if !*revoked {
		s.writeError(w, http.StatusNotFound, "找不到這個裝置，或它已經登出。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}
