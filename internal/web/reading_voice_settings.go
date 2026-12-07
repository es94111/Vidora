package web

import (
	"mime"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

const readingVoicePreviewText = "你好，這是 Vidora 的朗讀語音試聽。"

func (s *Server) apiReadingVoicePresets(w http.ResponseWriter, r *http.Request, previousID string) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	owner := strings.ToLower(session.Email)
	ctx := r.Context()
	if (r.Method == http.MethodPut || r.Method == http.MethodDelete) && !readingvoice.ValidElevenLabsVoiceID(previousID) {
		s.writeError(w, http.StatusBadRequest, "音色代碼格式不正確。")
		return
	}
	var err error
	switch r.Method {
	case http.MethodPost, http.MethodPut:
		payload, ok := s.readReadingVoicePayload(w, r, 2)
		if !ok {
			return
		}
		voiceID, ok := s.readReadingVoiceID(w, payload, false)
		if !ok {
			return
		}
		label, isString := payload["label"].(string)
		label = strings.TrimSpace(label)
		if !isString || label == "" || utf8.RuneCountInString(label) > 80 ||
			strings.ContainsFunc(label, unicode.IsControl) {
			s.writeError(w, http.StatusBadRequest, "名稱須為 1 至 80 個字元，且不可包含控制字元。")
			return
		}
		if r.Method == http.MethodPost {
			err = s.store.CreateReadingVoicePreset(ctx, owner, readingvoice.ElevenLabs, voiceID, label)
		} else {
			err = s.store.UpdateReadingVoicePreset(ctx, owner, readingvoice.ElevenLabs, previousID, voiceID, label)
		}
	case http.MethodDelete:
		err = s.store.DeleteReadingVoicePreset(ctx, owner, readingvoice.ElevenLabs, previousID)
	}
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	s.writeReadingVoicePreferences(w, r, owner)
}

func (s *Server) apiDefaultReadingVoice(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	payload, ok := s.readReadingVoicePayload(w, r, 1)
	if !ok {
		return
	}
	voiceID, ok := s.readReadingVoiceID(w, payload, true)
	if !ok {
		return
	}
	owner := strings.ToLower(session.Email)
	if err := s.store.SetDefaultReadingVoice(r.Context(), owner, readingvoice.ElevenLabs, voiceID); err != nil {
		s.storeFailure(w, err)
		return
	}
	s.writeReadingVoicePreferences(w, r, owner)
}

func (s *Server) writeReadingVoicePreferences(w http.ResponseWriter, r *http.Request, owner string) {
	preferences, err := s.store.ReadingVoicePreferences(r.Context(), owner, readingvoice.ElevenLabs)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preferences)
}

func (s *Server) apiPreviewReadingVoice(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	payload, ok := s.readReadingVoicePayload(w, r, 1)
	if !ok {
		return
	}
	voiceID, ok := s.readReadingVoiceID(w, payload, false)
	if !ok {
		return
	}
	owner := strings.ToLower(session.Email)
	found, err := s.store.HasReadingVoicePreset(r.Context(), owner, readingvoice.ElevenLabs, voiceID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if !found {
		s.storeFailure(w, store.ErrNotFound)
		return
	}
	decision, admitted := s.admitRequest(w, r, "ask", "reading-speech:"+owner)
	if !admitted {
		return
	}
	defer decision.Release()

	s.serveReadingSynthesis(w, r, readingvoice.ElevenLabs, voiceID, readingVoicePreviewText, usage.TrackEvent{
		Owner: owner, Operation: "reading_tts_preview", RequestID: store.NewUUID(),
	}, 0)
}

func (s *Server) readReadingVoicePayload(w http.ResponseWriter, r *http.Request, fieldCount int) (map[string]any, bool) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		s.writeError(w, http.StatusUnsupportedMediaType, "音色設定只接受 application/json。")
		return nil, false
	}
	payload, ok := readJSONObject(w, r, 2048, true)
	if !ok {
		return nil, false
	}
	if len(payload) != fieldCount {
		s.writeError(w, http.StatusBadRequest, "音色設定欄位不正確。")
		return nil, false
	}
	return payload, true
}

func (s *Server) readReadingVoiceID(w http.ResponseWriter, payload map[string]any, allowEmpty bool) (string, bool) {
	raw, isString := payload["voice_id"].(string)
	voiceID := strings.TrimSpace(raw)
	if !isString || (!readingvoice.ValidElevenLabsVoiceID(voiceID) && !(allowEmpty && raw == "")) {
		s.writeError(w, http.StatusBadRequest, "音色代碼須為 1 至 80 個英文字母、數字、連字號或底線。")
		return "", false
	}
	return voiceID, true
}
