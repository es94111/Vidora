package web

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/chapters"
	"github.com/es94111/vidora/internal/store"
)

// Chapters are virtual sections derived from the complete timed transcript. The
// routes only validate and queue; the model work happens in the chapters job.

const (
	messageChapterFields    = "小節產生欄位不正確。"
	messageChapterList      = "請提供 expected_revision 與完整小節清單。"
	messageChapterNoAIKey   = "尚未設定 %s。"
	messageChaptersNoModule = "小節產生模組尚未載入。"
)

// chapterBodyKeys are the only fields POST /chapters/generate accepts.
var chapterBodyKeys = map[string]bool{"expected_revision": true, "overwrite_confirmed": true}

// apiGenerateChapters is POST /api/videos/{id}/chapters/generate.
func (s *Server) apiGenerateChapters(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, 4096)
	if !ok {
		return
	}
	for key := range body {
		if !chapterBodyKeys[key] {
			s.writeError(w, http.StatusBadRequest, messageChapterFields)
			return
		}
	}
	provider, err := s.chatProvider(r.Context())
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if !ai.HasAPIKey(provider) {
		s.writeError(w, http.StatusServiceUnavailable, fmt.Sprintf(messageChapterNoAIKey, ai.ChatKeyHint))
		return
	}
	s.createChaptersJob(w, r, videoID, owner, body)
}

// createChaptersJob queues the generation and maps every refusal the way
// _generate_chapters does: a conflict is 409, an occupied video is 409 with the
// running job attached, and any other rule failure is 400.
func (s *Server) createChaptersJob(w http.ResponseWriter, r *http.Request, videoID, owner string,
	body map[string]any) {
	job, err := s.store.CreateJob(r.Context(), store.JobOptions{
		VideoID: videoID,
		Owner:   &owner,
		Kind:    "chapters",
		Params:  body,
	})
	if err != nil {
		var conflict *chapters.Conflict
		if errors.As(err, &conflict) {
			s.writeError(w, http.StatusConflict, conflict.Message)
			return
		}
		var rule *store.JobRuleError
		if errors.As(err, &rule) {
			active, listErr := s.store.LatestJob(r.Context(), videoID, &owner)
			if listErr != nil {
				s.storeFailure(w, listErr)
				return
			}
			if active != nil {
				status := textOf(active["status"])
				if status == "queued" || status == "running" {
					writeJSON(w, http.StatusConflict, map[string]any{"error": rule.Message, "job": active})
					return
				}
			}
			s.writeError(w, http.StatusBadRequest, rule.Message)
			return
		}
		if s.writeChapterRequestError(w, err) {
			return
		}
		s.storeFailure(w, err)
		return
	}
	if job == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	s.startJob(job)
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

// writeChapterRequestError renders the chapters module's validation errors,
// the ValueError class Python answers with 400 and its message. Conflicts map
// to 409 in the callers; only unexpected failures deserve the internal-error
// envelope.
func (s *Server) writeChapterRequestError(w http.ResponseWriter, err error) bool {
	var invalid *chapters.Invalid
	if errors.As(err, &invalid) {
		s.writeError(w, http.StatusBadRequest, invalid.Error())
		return true
	}
	return false
}

// apiSaveChapters is PUT /api/videos/{id}/chapters.
func (s *Server) apiSaveChapters(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, 1024*1024)
	if !ok {
		return
	}
	if len(body) != 2 || body["expected_revision"] == nil {
		s.writeError(w, http.StatusBadRequest, messageChapterList)
		return
	}
	if _, present := body["chapters"]; !present {
		s.writeError(w, http.StatusBadRequest, messageChapterList)
		return
	}
	for key := range body {
		if key != "expected_revision" && key != "chapters" {
			s.writeError(w, http.StatusBadRequest, messageChapterList)
			return
		}
	}
	saved, err := s.store.SaveChapters(r.Context(), videoID, body["chapters"], body["expected_revision"], &owner)
	if err != nil {
		var conflict *chapters.Conflict
		if errors.As(err, &conflict) {
			s.writeError(w, http.StatusConflict, conflict.Message)
			return
		}
		if s.writeChapterRequestError(w, err) {
			return
		}
		var rule *store.JobRuleError
		if errors.As(err, &rule) {
			s.writeError(w, http.StatusBadRequest, rule.Message)
			return
		}
		s.storeFailure(w, err)
		return
	}
	if saved == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// apiVideoChapters is GET /api/videos/{id}/chapters.
func (s *Server) apiVideoChapters(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	payload, err := s.store.GetChapters(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if payload == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// apiVideoChapterRevisions is GET /api/videos/{id}/chapters/revisions.
func (s *Server) apiVideoChapterRevisions(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	revisions, err := s.store.ListChapterRevisions(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if revisions == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": revisions})
}
