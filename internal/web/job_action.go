package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/es94111/vidora/internal/store"
)

// apiJobAction serves POST /api/jobs/{id}/{retry|cancel}, mirroring _job_action.
func (s *Server) apiJobAction(w http.ResponseWriter, r *http.Request, jobID, action string) {
	owner := s.scopedOwner(w, r)
	if owner == nil {
		return
	}
	ctx := r.Context()
	if action == "cancel" {
		s.cancelJob(w, ctx, jobID, owner)
		return
	}
	retried, err := s.store.RetryJob(ctx, jobID, owner)
	if err != nil {
		if message := jobRuleMessage(err); message != "" {
			s.writeError(w, http.StatusConflict, message)
			return
		}
		s.storeFailure(w, err)
		return
	}
	if retried == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個工作。")
		return
	}
	s.startJob(retried)
	writeJSON(w, http.StatusAccepted, map[string]any{"job": retried})
}

// cancelJob is the cancel half of _job_action. A finished job cannot be
// cancelled, which the status check reports before touching the row.
func (s *Server) cancelJob(w http.ResponseWriter, ctx context.Context, jobID string, owner *string) {
	job, err := s.store.GetJob(ctx, jobID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if job == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個工作。")
		return
	}
	switch textOf(job["status"]) {
	case "completed", "failed":
		s.writeError(w, http.StatusConflict, "工作已結束，無法取消。")
		return
	}
	updated, err := s.store.RequestJobCancel(ctx, jobID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if updated == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個工作。")
		return
	}
	if s.jobs != nil && textOf(updated["status"]) == "cancelled" {
		s.jobs.WakeQueued(ctx)
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": updated})
}

// jobActionPath matches /api/jobs/{id}/{retry|cancel}.
func jobActionPath(path string) (string, string, bool) {
	rest, ok := strings.CutPrefix(path, "/api/jobs/")
	if !ok || rest == "" {
		return "", "", false
	}
	jobID, action, ok := strings.Cut(rest, "/")
	if !ok || jobID == "" || action != "retry" && action != "cancel" {
		return "", "", false
	}
	return jobID, action, true
}

// jobRuleMessage returns the user-facing text of a rejected store rule, or ""
// when the error is not a rule rejection.
func jobRuleMessage(err error) string {
	var rule *store.JobRuleError
	if errors.As(err, &rule) {
		return rule.Message
	}
	return ""
}

// scopedOwner reads the signed-in owner for an owner-scoped store call.
func (s *Server) scopedOwner(w http.ResponseWriter, r *http.Request) *string {
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return nil
	}
	return &owner
}
