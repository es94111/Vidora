package web

import (
	"errors"
	"net/http"

	"github.com/es94111/vidora/internal/admin"
)

// apiUserActivity is GET /api/user/activity: the signed-in user's own
// workspace operations, AI tool calls and Ask AI questions with answers from
// the last 90 days. It is session-only: an API credential cannot read the
// trail of what API credentials did.
func (s *Server) apiUserActivity(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if principalOf(r) != nil || r.Header.Get("Authorization") != "" {
		s.writeError(w, http.StatusForbidden, "操作紀錄只能在登入後的帳號設定頁查看。")
		return
	}
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if s.activity == nil {
		s.writeError(w, http.StatusServiceUnavailable, "活動紀錄尚未就緒。")
		return
	}
	values := r.URL.Query()
	query := map[string]string{}
	for _, key := range []string{"type", "limit", "offset"} {
		if values.Has(key) {
			query[key] = values.Get(key)
		}
	}
	result, err := s.activity.OwnRecords(r.Context(), session.Email, query)
	if err != nil {
		var adminErr *admin.Error
		if errors.As(err, &adminErr) {
			writeJSON(w, adminErr.Status, map[string]any{"error": adminErr.Message})
			return
		}
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
