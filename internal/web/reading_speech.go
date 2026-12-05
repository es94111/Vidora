package web

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/readingvoice"
)

type readingSpeechProvider interface {
	Providers(context.Context) []string
	Voices(context.Context, string) (readingvoice.VoiceOptions, error)
	Synthesize(context.Context, string, string, string) ([]byte, error)
	Settings(context.Context) (readingvoice.Settings, error)
	SaveSettings(context.Context, string, map[string]any) (readingvoice.Settings, error)
}

func (s *Server) apiReadingVoices(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	provider := r.URL.Query().Get("provider")
	if provider != readingvoice.OpenAI && provider != readingvoice.ElevenLabs {
		s.writeError(w, http.StatusBadRequest, "請選擇 OpenAI 或 ElevenLabs。")
		return
	}
	decision, admitted := s.admitRequest(w, r, "ask", "reading-voices:"+owner)
	if !admitted {
		return
	}
	defer decision.Release()
	options, err := s.readingSpeech.Voices(r.Context(), provider)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		s.writeError(w, http.StatusServiceUnavailable, "伺服器尚未設定此語音服務。")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, options)
}

func (s *Server) apiReadingSpeech(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		s.writeError(w, http.StatusUnsupportedMediaType, "朗讀請求只接受 application/json。")
		return
	}
	payload, ok := readJSONObject(w, r, 1024, true)
	if !ok {
		return
	}
	kind := textOf(payload["kind"])
	provider := textOf(payload["provider"])
	revision := textOf(payload["revision"])
	var voice string
	if raw, supplied := payload["voice"]; supplied {
		var valid bool
		voice, valid = raw.(string)
		if !valid || len(voice) > 80 {
			s.writeError(w, http.StatusBadRequest, "音色格式不正確。")
			return
		}
	}
	partValue, _ := payload["part"].(json.Number)
	part, err := partValue.Int64()
	typeIndex := slices.IndexFunc(readingTypes, func(candidate readingType) bool { return candidate.Kind == kind })
	if typeIndex < 0 || err != nil || part < 0 || len(revision) != 64 ||
		(provider != readingvoice.OpenAI && provider != readingvoice.ElevenLabs) {
		s.writeError(w, http.StatusBadRequest, "朗讀文件、語音服務或分段無效。")
		return
	}
	decision, admitted := s.admitRequest(w, r, "ask", "reading-speech:"+owner)
	if !admitted {
		return
	}
	defer decision.Release()

	isTranscript := strings.HasPrefix(kind, "transcript_")
	var segments []map[string]any
	if isTranscript {
		segments, err = s.store.ListSegments(r.Context(), videoID, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
	}
	documents, err := s.readingDocumentsFor(r, videoID, &owner, segments, readingTypes[typeIndex:typeIndex+1])
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	body := textOf(documents[0]["body"])
	if readingvoice.Revision(body) != revision {
		s.writeError(w, http.StatusConflict, "閱讀內容已更新，請重新開啟閱讀後再試。")
		return
	}
	parts := readingvoice.Parts(body, isTranscript)
	if len(parts) == 0 || part >= int64(len(parts)) {
		s.writeError(w, http.StatusBadRequest, "這個段落沒有可朗讀的內容。")
		return
	}
	audio, err := s.readingSpeech.Synthesize(r.Context(), provider, voice, parts[part])
	switch {
	case r.Context().Err() != nil:
		return
	case errors.Is(err, readingvoice.ErrBusy):
		writeThrottled(w, "語音服務忙碌，請稍後再試。", 10)
	case errors.Is(err, readingvoice.ErrUnavailable):
		s.writeError(w, http.StatusServiceUnavailable, "伺服器尚未設定此語音服務。")
	case errors.Is(err, readingvoice.ErrVoice):
		s.writeError(w, http.StatusBadRequest, "目前所選語音服務無法使用這個音色，請重新選擇。")
	case errors.Is(err, readingvoice.ErrEmptyCatalog):
		s.writeError(w, http.StatusBadRequest, "ElevenLabs 帳號目前沒有可用音色，請管理員先在 ElevenLabs 加入或建立音色。")
	case errors.Is(err, readingvoice.ErrCatalog):
		s.writeError(w, http.StatusServiceUnavailable, "暫時無法確認 ElevenLabs 音色，請稍後重試。")
	case err != nil:
		s.writeError(w, http.StatusBadGateway, "語音生成失敗，請稍後再試，或請管理員檢查服務設定。")
	default:
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Reading-Speech-Parts", strconv.Itoa(len(parts)))
		_, _ = w.Write(audio)
	}
}
