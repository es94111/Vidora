package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) apiVideoNotes(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	notes, err := s.store.ListStudyNotes(r.Context(), videoID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notes": notes})
}

func (s *Server) apiCreateVideoNote(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, 16*1024)
	if !ok {
		return
	}
	timestamp, valid := strictInteger(body["timestamp_ms"])
	if !valid {
		s.writeError(w, http.StatusBadRequest, "timestamp_ms 必須是非負整數。")
		return
	}
	text, valid := body["text"].(string)
	if !valid {
		s.writeError(w, http.StatusBadRequest, "text 必須是文字。")
		return
	}
	note, err := s.store.CreateStudyNote(r.Context(), videoID, owner, timestamp, text)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"note": note})
}

func (s *Server) apiUpdateVideoNote(w http.ResponseWriter, r *http.Request, videoID string, noteID int64) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, 16*1024)
	if !ok {
		return
	}
	timestamp, valid := strictInteger(body["timestamp_ms"])
	if !valid {
		s.writeError(w, http.StatusBadRequest, "timestamp_ms 必須是非負整數。")
		return
	}
	text, valid := body["text"].(string)
	if !valid {
		s.writeError(w, http.StatusBadRequest, "text 必須是文字。")
		return
	}
	note, err := s.store.UpdateStudyNote(r.Context(), videoID, owner, noteID, timestamp, text)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"note": note})
}

func (s *Server) apiDeleteVideoNote(w http.ResponseWriter, r *http.Request, videoID string, noteID int64) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	if err := s.store.DeleteStudyNote(r.Context(), videoID, owner, noteID); err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": noteID})
}

func (s *Server) apiCreateProblemReport(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	body, ok := readJSONBody(w, r, 16*1024)
	if !ok {
		return
	}
	description, valid := body["description"].(string)
	if !valid {
		s.writeError(w, http.StatusBadRequest, "description 必須是文字。")
		return
	}
	videoID := ""
	if raw, exists := body["video_id"]; exists {
		value, valid := raw.(string)
		if !valid {
			s.writeError(w, http.StatusBadRequest, "video_id 必須是文字。")
			return
		}
		videoID = strings.TrimSpace(value)
	}
	if videoID != "" && !objectIDParam(videoID) {
		s.writeError(w, http.StatusBadRequest, "video_id 格式不正確。")
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	report, err := s.store.CreateProblemReport(r.Context(), owner, videoID, description)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"report": map[string]any{"id": report.ID, "created_at": report.CreatedAt}})
}

func strictInteger(value any) (int64, bool) {
	switch number := value.(type) {
	case json.Number:
		parsed, err := strconv.ParseInt(number.String(), 10, 64)
		return parsed, err == nil && parsed >= 0
	case int64:
		return number, number >= 0
	case int:
		return int64(number), number >= 0
	default:
		return 0, false
	}
}
