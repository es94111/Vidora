package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/corrections"
	"github.com/es94111/vidora/internal/store"
)

// Lexicon saves, mirroring the PUT handlers in vidora/server.py. Both endpoints
// replace the whole collection, so each body carries the revision it was read
// at; a save built on an older one is refused with 409 and the current state, so
// the interface can show what it missed instead of silently losing it.

const (
	messageLexiconNotList       = "詞彙必須是清單。"
	messageCorrectionNotList    = "校正規則必須是清單。"
	messageLexiconStale         = "詞庫已在其他分頁更新，請重新載入後再儲存。"
	messageCorrectionStale      = "校正詞庫已在其他分頁更新，請重新載入後再儲存。"
	messageRevisionNotAnInteger = "版本編號必須是整數。"
)

// apiCorrectionLexicon is GET /api/correction-lexicon.
func (s *Server) apiCorrectionLexicon(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	payload, err := s.store.GetCorrectionLexicon(r.Context(), owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// apiSaveLexicon is PUT /api/lexicon.
func (s *Server) apiSaveLexicon(w http.ResponseWriter, r *http.Request) {
	s.saveLexicon(w, r, "lexicon")
}

// apiSaveCorrectionLexicon is PUT /api/correction-lexicon.
func (s *Server) apiSaveCorrectionLexicon(w http.ResponseWriter, r *http.Request) {
	s.saveLexicon(w, r, "correction_lexicon")
}

func (s *Server) saveLexicon(w http.ResponseWriter, r *http.Request, kind string) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	entries, ok := body["entries"].([]any)
	if !ok {
		message := messageLexiconNotList
		if kind == "correction_lexicon" {
			message = messageCorrectionNotList
		}
		s.writeError(w, http.StatusBadRequest, message)
		return
	}
	revision, err := revisionValue(body["revision"])
	if err != nil {
		s.writeError(w, http.StatusBadRequest, messageRevisionNotAnInteger)
		return
	}
	var saved map[string]any
	if kind == "correction_lexicon" {
		saved, err = s.store.SaveCorrectionLexicon(r.Context(), owner, entries, revision)
	} else {
		saved, err = s.store.SaveLexicon(r.Context(), owner, entries, revision)
	}
	var ruleError *corrections.RuleError
	if errors.As(err, &ruleError) {
		s.writeError(w, http.StatusBadRequest, ruleError.Message)
		return
	}
	if errors.Is(err, store.ErrStaleRevision) {
		s.conflictWithCurrentLexicon(w, r, owner, kind)
		return
	}
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// conflictWithCurrentLexicon answers a stale save with the state the client
// should reload, under the key that endpoint uses.
func (s *Server) conflictWithCurrentLexicon(w http.ResponseWriter, r *http.Request, owner, kind string) {
	payload := map[string]any{"error": messageLexiconStale}
	var current map[string]any
	var err error
	if kind == "correction_lexicon" {
		payload["error"] = messageCorrectionStale
		current, err = s.store.GetCorrectionLexicon(r.Context(), owner)
		payload["correction_lexicon"] = current
	} else {
		current, err = s.store.GetLexicon(r.Context(), owner)
		payload["lexicon"] = current
	}
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusConflict, payload)
}

// revisionValue is Python's int() over a decoded JSON value: JSON numbers keep
// their text, strings are parsed, and true/false count as one and zero. A
// missing revision means the caller takes part in no conflict check.
func revisionValue(value any) (*int64, error) {
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case bool:
		number := int64(0)
		if typed {
			number = 1
		}
		return &number, nil
	case json.Number:
		if parsed, err := strconv.ParseInt(typed.String(), 10, 64); err == nil {
			return &parsed, nil
		}
		floating, err := typed.Float64()
		if err != nil {
			return nil, err
		}
		number := int64(floating)
		return &number, nil
	case float64:
		number := int64(typed)
		return &number, nil
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return nil, err
		}
		return &parsed, nil
	}
	return nil, errors.New("web: revision is not an integer")
}
