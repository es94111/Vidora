package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/push"
	"github.com/es94111/vidora/internal/store"
)

// iPhone push registrations (schema v56). Only workspace members reach these
// handlers: the API gate answers a guest 403 before they run.

const (
	messagePushUnavailable = "伺服器尚未設定推播通知。"
	messagePushToken       = "推播裝置代碼格式不正確。"
	messagePushEnvironment = "推播環境必須是 production 或 development。"
	// pushNotifyTimeout bounds one job's whole fan-out in the background.
	pushNotifyTimeout = time.Minute
)

func pushTokenOf(body map[string]any) (string, bool) {
	token, _ := body["token"].(string)
	token = strings.TrimSpace(token)
	if !push.TokenPattern.MatchString(token) {
		return "", false
	}
	return strings.ToLower(token), true
}

// apiRegisterPushDevice is PUT /api/push-device `{token, environment}`: the
// token is bound to the caller's account and current session, moving it from
// whoever held it before.
func (s *Server) apiRegisterPushDevice(w http.ResponseWriter, r *http.Request) {
	if s.push == nil {
		s.writeError(w, http.StatusServiceUnavailable, messagePushUnavailable)
		return
	}
	if s.store == nil {
		s.writeError(w, http.StatusServiceUnavailable, messageDatabaseNotSet)
		return
	}
	body, ok := readJSONBody(w, r, 4096)
	if !ok {
		return
	}
	token, ok := pushTokenOf(body)
	if !ok {
		s.writeError(w, http.StatusBadRequest, messagePushToken)
		return
	}
	environment, _ := body["environment"].(string)
	if environment != store.PushEnvironmentProduction && environment != store.PushEnvironmentDevelopment {
		s.writeError(w, http.StatusBadRequest, messagePushEnvironment)
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	sessionJTI := ""
	if session, err := s.sessionOf(r); err == nil && session != nil {
		sessionJTI = session.JTI
	}
	if err := s.store.RegisterPushDevice(r.Context(), token, owner, sessionJTI, environment); err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"registered": true, "environment": environment})
}

// apiUnregisterPushDevice is DELETE /api/push-device `{token}`. It only ever
// removes the caller's own registration; the app calls it before signing out.
func (s *Server) apiUnregisterPushDevice(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		s.writeError(w, http.StatusServiceUnavailable, messageDatabaseNotSet)
		return
	}
	body, ok := readJSONBody(w, r, 4096)
	if !ok {
		return
	}
	token, ok := pushTokenOf(body)
	if !ok {
		s.writeError(w, http.StatusBadRequest, messagePushToken)
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	removed, err := s.store.UnregisterPushDevice(r.Context(), token, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
}

func finishedJobOf(job map[string]any) push.FinishedJob {
	autoProcess, _ := job["auto_process"].(bool)
	return push.FinishedJob{
		Kind: textOf(job["kind"]), Status: textOf(job["status"]),
		VideoID: textOf(job["video_id"]), JobID: textOf(job["id"]),
		AutoProcess: autoProcess,
	}
}

// notifyJobFinished is the worker pool's finish observer. It returns at once:
// the delivery runs in the background so APNs latency never holds a worker.
func (s *Server) notifyJobFinished(job map[string]any) {
	if s.push == nil || !finishedJobOf(job).Notifies() {
		return
	}
	s.pushPending.Add(1)
	go func() {
		defer s.pushPending.Done()
		ctx, cancel := context.WithTimeout(context.Background(), pushNotifyTimeout)
		defer cancel()
		s.deliverJobNotification(ctx, job)
	}()
}

// deliverJobNotification checks that the owner may still use the workspace,
// then alerts every phone they registered.
func (s *Server) deliverJobNotification(ctx context.Context, job map[string]any) {
	owner := textOf(job["owner"])
	videoID := textOf(job["video_id"])
	if owner == "" || !s.pushAllowed(ctx, owner) {
		return
	}
	title := ""
	if video, err := s.store.GetVideo(ctx, videoID, &owner); err == nil {
		title = textOf(video["title"])
	}
	notification, ok := push.ForJob(finishedJobOf(job), title)
	if !ok {
		return
	}
	s.push.Notify(ctx, owner, notification)
}

// pushAllowed re-checks the owner at send time: an account removed from the
// allowlist, disabled or demoted to guest since registering gets nothing.
func (s *Server) pushAllowed(ctx context.Context, owner string) bool {
	if s.store == nil {
		return false
	}
	if !s.authEnabled() {
		return owner == localOwner
	}
	allowed, err := account.Allowed(ctx, s.store, owner, auth.Load().AllowedEmails)
	if err != nil || !allowed {
		return false
	}
	return account.APIAllowed(ctx, s.store, owner, http.MethodPut, "/api/push-device")
}

// waitPushDeliveries blocks until background deliveries finish; tests use it.
func (s *Server) waitPushDeliveries() { s.pushPending.Wait() }
