package web

import (
	"errors"
	"net/http"

	"github.com/es94111/vidora/internal/apitoken"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

// Share bodies mirror the Python limits: a single-video link stays small, a
// folder link may carry a whole selection.
const (
	shareBodyLimit       = 16 * 1024
	folderShareBodyLimit = 128 * 1024
)

// A link can let viewers spend the owner's AI allowance. Changing that
// policy does not run a model. A write-only tool can still turn AI off.
func (s *Server) readShareBody(w http.ResponseWriter, r *http.Request, limit int64) (map[string]any, bool) {
	body, ok := readJSONBody(w, r, limit)
	if !ok {
		return nil, false
	}
	if principal := principalOf(r); principal != nil && !principal.has(apitoken.ScopeAI) &&
		(body["allow_ai"] == true || body["ai_anonymous_limit"] != nil) {
		s.writeError(w, http.StatusForbidden, "開放分享頁 AI 或設定匿名額度需要 vidora.ai 權限。")
		return nil, false
	}
	return body, true
}

// shareManagement owns /api/videos/{id}/shares and /api/videos/{id}/shares/{share}.
func (s *Server) shareManagement(w http.ResponseWriter, r *http.Request, videoID, shareID string) {
	if !s.storeReady(w) {
		return
	}
	video, err := s.ownedVideo(r, videoID)
	if err != nil {
		s.logger.Error("讀取影片失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, "找不到這部影片。")
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if s.shares == nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	scope := share.VideoScope(videoID)
	if r.Method == http.MethodGet && shareID == "" {
		links, err := s.shares.List(r.Context(), scope, owner)
		if err != nil {
			s.videoShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"shares":          links,
			"sharing_enabled": share.Enabled(),
			"email_available": share.EmailAvailable(),
		})
		return
	}
	switch {
	case r.Method == http.MethodPost && shareID == "":
		payload, ok := s.readShareBody(w, r, shareBodyLimit)
		if !ok {
			return
		}
		created, err := s.shares.Create(r.Context(), scope, owner, payload)
		if err != nil {
			s.videoShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"share": created})
	case r.Method == http.MethodPut && shareID != "":
		payload, ok := s.readShareBody(w, r, shareBodyLimit)
		if !ok {
			return
		}
		var updated map[string]any
		if share.CarriesSettings(payload) {
			updated, err = s.shares.Update(r.Context(), scope, shareID, owner, payload)
		} else {
			updated, err = s.shares.UpdateAI(r.Context(), scope, shareID, owner, payload)
		}
		if err != nil {
			s.videoShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"share": updated})
	case r.Method == http.MethodDelete && shareID != "":
		if queryFlag(r, "permanent") {
			if err := s.shares.Delete(r.Context(), scope, shareID, owner); err != nil {
				s.videoShareFailure(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
			return
		}
		if err := s.shares.Revoke(r.Context(), scope, shareID, owner); err != nil {
			s.videoShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
	default:
		s.writeError(w, http.StatusNotFound, "找不到這個分享操作。")
	}
}

// folderShareManagement owns /api/folders/{id}/shares and
// /api/folders/{id}/shares/{share}.
func (s *Server) folderShareManagement(w http.ResponseWriter, r *http.Request, folderID, shareID string) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	folder, err := s.store.GetFolder(r.Context(), folderID, &owner)
	if errors.Is(err, store.ErrNotFound) || (err == nil && folder == nil) {
		s.writeError(w, http.StatusNotFound, "找不到這個資料夾。")
		return
	}
	if err != nil {
		s.logger.Error("讀取資料夾失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if r.Method == http.MethodGet && shareID == "" {
		if s.shares == nil {
			s.writeError(w, http.StatusInternalServerError, MessageInternal)
			return
		}
		links, err := s.shares.List(r.Context(), share.FolderScope(folderID), owner)
		if err != nil {
			s.folderShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"shares":          links,
			"sharing_enabled": share.Enabled(),
			"email_available": share.EmailAvailable(),
		})
		return
	}
	if s.shares == nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	scope := share.FolderScope(folderID)
	switch {
	case r.Method == http.MethodPost && shareID == "":
		payload, ok := s.readShareBody(w, r, folderShareBodyLimit)
		if !ok {
			return
		}
		created, err := s.shares.Create(r.Context(), scope, owner, payload)
		if err != nil {
			s.folderShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"share": created})
	case r.Method == http.MethodPut && shareID != "":
		s.folderShareUpdate(w, r, folderID, shareID, owner)
	case r.Method == http.MethodDelete && shareID != "":
		if queryFlag(r, "permanent") {
			if err := s.shares.Delete(r.Context(), scope, shareID, owner); err != nil {
				s.folderShareFailure(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
			return
		}
		if err := s.shares.Revoke(r.Context(), scope, shareID, owner); err != nil {
			s.folderShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
	default:
		s.writeError(w, http.StatusNotFound, "找不到這個分享操作。")
	}
}

// folderShareUpdate keeps the four folder PUT intents apart: settings, a
// change notification, AI limits and the video selection.
func (s *Server) folderShareUpdate(w http.ResponseWriter, r *http.Request, folderID, shareID, owner string) {
	payload, ok := s.readShareBody(w, r, folderShareBodyLimit)
	if !ok {
		return
	}
	ctx := r.Context()
	if share.CarriesSettings(payload) {
		updated, err := s.shares.Update(ctx, share.FolderScope(folderID), shareID, owner, payload)
		if err != nil {
			s.folderShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"share": updated})
		return
	}
	if notification, present := payload["notification"]; present {
		changes, ok := notification.(map[string]any)
		if !ok || len(payload) != 1 {
			writeJSON(w, http.StatusBadRequest,
				map[string]any{"error": "請將內容更新與通知分開送出。"})
			return
		}
		body, err := s.shares.NotifyFolderChanges(ctx, folderID, shareID, owner, changes)
		if err != nil {
			s.folderShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, body)
		return
	}
	_, allowAI := payload["allow_ai"]
	_, aiLimit := payload["ai_anonymous_limit"]
	if allowAI || aiLimit {
		if _, present := payload["video_ids"]; present {
			writeJSON(w, http.StatusBadRequest,
				map[string]any{"error": "請將 AI 設定與影片選取分開送出。"})
			return
		}
		updated, err := s.shares.UpdateAI(ctx, share.FolderScope(folderID), shareID, owner, payload)
		if err != nil {
			s.folderShareFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"share": updated})
		return
	}
	updated, err := s.shares.UpdateSelection(ctx, folderID, shareID, owner,
		payload["video_ids"], payload["expected_revision"])
	if err != nil {
		s.folderShareFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"share": updated})
}

// videoShareFailure renders a video share error the way _share_management does,
// including the catch-all message for unexpected faults.
func (s *Server) videoShareFailure(w http.ResponseWriter, err error) {
	if status, message := share.StatusOf(err); status != 0 {
		writeJSON(w, status, map[string]any{"error": message})
		return
	}
	s.logger.Error("更新影片分享失敗", "error", err)
	s.writeError(w, http.StatusInternalServerError, "無法更新影片分享，請稍後再試。")
}

// folderShareFailure renders a folder share error. The Python route has no
// catch-all, so an unexpected fault becomes the generic 500.
func (s *Server) folderShareFailure(w http.ResponseWriter, err error) {
	if status, message := share.StatusOf(err); status != 0 {
		writeJSON(w, status, map[string]any{"error": message})
		return
	}
	s.logger.Error("更新資料夾分享失敗", "error", err)
	s.writeError(w, http.StatusInternalServerError, MessageInternal)
}
