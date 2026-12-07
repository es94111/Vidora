package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

type readingSpeechProvider interface {
	Providers(context.Context) []string
	Voices(context.Context, string) (readingvoice.VoiceOptions, error)
	Synthesize(context.Context, string, string, string) (*readingvoice.Result, error)
	Settings(context.Context) (readingvoice.Settings, error)
	SaveSettings(context.Context, string, map[string]any) (readingvoice.Settings, error)
}

func (s *Server) apiReadingVoices(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	provider := r.URL.Query().Get("provider")
	if !readingvoice.IsProvider(provider) {
		s.writeError(w, http.StatusBadRequest, "請選擇支援的朗讀服務。")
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
	if provider == readingvoice.ElevenLabs {
		preferences, err := s.store.ReadingVoicePreferences(r.Context(), owner, provider)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		voices := make([]readingvoice.Voice, 0, len(preferences.Presets)+len(options.Voices))
		for _, preset := range preferences.Presets {
			voices = append(voices, readingvoice.Voice{ID: preset.VoiceID, Name: preset.Label})
		}
		for _, fallback := range options.Voices {
			if !slices.ContainsFunc(voices, func(voice readingvoice.Voice) bool { return voice.ID == fallback.ID }) {
				voices = append(voices, fallback)
			}
		}
		options.Voices = voices
		if preferences.DefaultVoiceID != "" {
			options.DefaultVoiceID = preferences.DefaultVoiceID
		}
		switch {
		case len(voices) == 0:
			options.Notice = "請到「設定 → 朗讀語音」新增 ElevenLabs 音色。"
		case options.DefaultVoiceID == "":
			options.Notice = "請選擇音色，或到「設定 → 朗讀語音」設為預設。"
		}
	}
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
		if !valid || (provider != readingvoice.ElevenLabs && len(voice) > 80) {
			s.writeError(w, http.StatusBadRequest, "音色格式不正確。")
			return
		}
	}
	partValue, _ := payload["part"].(json.Number)
	part, err := partValue.Int64()
	// The client's logical-action id groups the attempts of one playback
	// (including its retries) in the admin log; a missing one simply makes
	// this call its own action.
	requestID := textOf(payload["request_id"])
	if requestID != "" && !usage.ValidRequestID(requestID) {
		s.writeError(w, http.StatusBadRequest, "請求識別碼格式不正確。")
		return
	}
	if requestID == "" {
		requestID = store.NewUUID()
	}
	typeIndex := slices.IndexFunc(readingTypes, func(candidate readingType) bool { return candidate.Kind == kind })
	if typeIndex < 0 || err != nil || part < 0 || len(revision) != 64 ||
		!readingvoice.IsProvider(provider) {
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
	if provider == readingvoice.ElevenLabs && voice == "" {
		voice, err = s.store.DefaultReadingVoice(r.Context(), owner, provider)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
	}
	s.serveReadingSynthesis(w, r, provider, voice, parts[part], usage.TrackEvent{
		Owner: owner, Operation: "reading_tts", VideoID: videoID,
		RequestID: requestID, SegmentRef: fmt.Sprintf("part:%d", part),
	}, len(parts))
}

func (s *Server) serveReadingSynthesis(w http.ResponseWriter, r *http.Request, provider, voice, text string,
	event usage.TrackEvent, parts int) {
	started := time.Now()
	result, err := s.readingSpeech.Synthesize(r.Context(), provider, voice, text)
	recordID := s.trackReadingSpeech(event, provider, text, started, result, err)
	if err != nil && r.Context().Err() != nil {
		// The listener is gone; the attempt is already recorded as cancelled.
		return
	}
	if err == nil {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Cache-Control", "private, no-store")
		if parts > 0 {
			w.Header().Set("X-Reading-Speech-Parts", strconv.Itoa(parts))
			if provider == readingvoice.ElevenLabs && readingvoice.ValidElevenLabsVoiceID(result.Voice) {
				w.Header().Set("X-Reading-Voice-Id", result.Voice)
			}
		}
		if eventCode := admin.EventCode(recordID); eventCode != "" {
			w.Header().Set("X-Reading-Event-Id", eventCode)
		}
		_, _ = w.Write(result.Audio)
		return
	}
	var failure *readingvoice.Failure
	errors.As(err, &failure)
	status, message := http.StatusBadGateway, "語音生成失敗，請稍後再試，或請管理員檢查服務設定。"
	switch {
	case errors.Is(err, readingvoice.ErrBusy):
		status, message = http.StatusTooManyRequests, "語音服務忙碌，請稍後再試。"
	case errors.Is(err, readingvoice.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "伺服器尚未設定此語音服務。"
	case errors.Is(err, readingvoice.ErrVoice):
		status, message = http.StatusBadRequest, "目前所選語音服務無法使用這個音色，請重新選擇。"
	case provider == readingvoice.ElevenLabs && failure != nil && failure.Code == readingvoice.CodeUnknown &&
		(failure.HTTPStatus == http.StatusBadRequest || failure.HTTPStatus == http.StatusNotFound):
		// Preserve the historic client status even when the upstream answer
		// supplies no evidence that the rejected request has a voice problem.
		status = http.StatusBadRequest
	}
	if failure != nil && failure.Message != "" {
		message = failure.Message
	}
	s.writeSpeechError(w, status, message, recordID, failure)
}

// writeSpeechError is writeError plus the event code (and the classified
// next step when there is one), so the listener can quote the code to an
// administrator who can find this exact attempt.
func (s *Server) writeSpeechError(w http.ResponseWriter, status int, message, recordID string, failure *readingvoice.Failure) {
	payload := map[string]any{"error": message}
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "10")
		payload["retry_after"] = 10
	}
	if recordID == "" {
		recordID = store.NewUUID()
		s.logger.Error("朗讀語音的事件未寫入資料庫", "error_id", recordID,
			"event_id", admin.EventCode(recordID), "http_status", status)
	}
	payload["event_id"] = admin.EventCode(recordID)
	if status >= http.StatusInternalServerError {
		// Use the full service_errors row ID for the standard error envelope.
		payload["error_id"] = recordID
	}
	if failure != nil {
		if failure.Code != "" {
			payload["error_code"] = failure.Code
		}
		if failure.NextStep != "" {
			payload["next_step"] = failure.NextStep
		}
	}
	writeJSON(w, status, payload)
}

// trackReadingSpeech records one synthesis attempt in the AI usage log
// (never charging the question quota) and returns the shared usage and
// error record ID. Recording runs on a short detached context and is best effort:
// a tracking failure is logged inside TrackQuiet and can neither fail the
// request nor make it repeat the upstream call.
func (s *Server) trackReadingSpeech(event usage.TrackEvent, provider, text string, started time.Time,
	result *readingvoice.Result, failure error) string {
	if s.usage == nil {
		return ""
	}
	estimated := int64(utf8.RuneCountInString(text))
	event.Kind = "tts"
	event.ServiceID = "reading-tts-" + provider
	event.ServiceName = "朗讀 TTS / " + readingvoice.DisplayName(provider)
	event.DurationMS = time.Since(started).Milliseconds()
	event.EstimatedChars = &estimated
	event.ErrorSource = "reading-tts"
	switch {
	case result != nil:
		event.Status = usage.StatusSuccess
		event.Model = result.Model
		event.ProviderRequestID = result.ProviderRequestID
		event.ReportedChars = result.ReportedChars
		if result.UpstreamStatus > 0 {
			event.UpstreamStatus = &result.UpstreamStatus
		}
	case failure != nil:
		var classified *readingvoice.Failure
		switch {
		case errors.As(failure, &classified):
			event.Model = classified.Model
			event.ErrorCode = classified.Code
			event.ErrorMessage = classified.Message
			event.ProviderRequestID = classified.ProviderRequestID
			if classified.HTTPStatus > 0 {
				event.UpstreamStatus = &classified.HTTPStatus
			}
			// An upstream answer (or a network/timeout attempt) is a real
			// generation attempt; a refusal before any call is not, so it
			// stays out of upstream usage.
			if classified.HTTPStatus > 0 || classified.Code == readingvoice.CodeNetwork ||
				classified.Code == readingvoice.CodeTimeout {
				event.Status = usage.StatusError
			} else {
				event.Status = usage.StatusLocalError
			}
		case errors.Is(failure, context.Canceled) || errors.Is(failure, context.DeadlineExceeded):
			event.Status = usage.StatusCancelled
			event.ErrorCode = "cancelled"
			event.ErrorMessage = "使用者已取消朗讀，未完成生成。"
		default:
			event.Status = usage.StatusError
			event.ErrorCode = readingvoice.CodeUnknown
			event.ErrorMessage = usage.SafeError(failure)
		}
	default:
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.usage.TrackQuiet(ctx, event)
}
