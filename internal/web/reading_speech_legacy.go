package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
)

func (s *Server) serveLegacySavedSpeech(w http.ResponseWriter, r *http.Request,
	key store.ReadingSpeechDocument, revision, provider, voice, requestID, clientPlaybackID string, total, index int) {
	ctx := r.Context()
	settings, err := s.speechSettings(ctx, key, revision, provider, voice)
	if err != nil {
		s.savedSpeechAPIError(w, err)
		return
	}
	playbackKey := speechEventID("legacy-request", clientPlaybackID)
	if clientPlaybackID == "" {
		// Older iOS builds omit a playback ID. They have one reading player
		// per signed-in session, and part zero starts a new playback.
		sessionID := localOwner
		session, err := s.sessionOf(r)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		if session != nil {
			sessionID = session.JTI
		}
		playbackKey = speechEventID("legacy-session", sessionID, provider, revision)
	}

	g, err := s.store.StartReadingSpeech(ctx, store.StartReadingSpeech{
		Document: key, Settings: settings, RequestID: requestID, Total: total, Part: index,
		PlaybackKey: playbackKey, RestartPlayback: clientPlaybackID == "" && index == 0,
	})
	if err != nil {
		s.savedSpeechAPIError(w, err)
		return
	}
	part, err := s.store.ReadingSpeechPart(ctx, g.ID, index)
	if err != nil {
		s.savedSpeechAPIError(w, err)
		return
	}
	if part.State == "failed" && legacyCanRetrySpeech(part) {
		if err := s.store.RetryLegacyReadingSpeechPart(ctx, g.ID, part, requestID); err != nil {
			s.savedSpeechAPIError(w, err)
			return
		}
		part, err = s.store.ReadingSpeechPart(ctx, g.ID, index)
		if err != nil {
			s.savedSpeechAPIError(w, err)
			return
		}
	}
	cache := part.State == "ready"
	var recordID string
	if part.State == "waiting" || part.State == "working" {
		recordID, err = s.runSavedSpeechPart(ctx, g, index)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var failure *readingvoice.Failure
			if errors.As(err, &failure) {
				s.writeReadingSynthesisFailure(w, provider, err, recordID)
			} else {
				s.savedSpeechAPIError(w, err)
			}
			return
		}
		part, err = s.store.ReadingSpeechPart(ctx, g.ID, index)
		if err != nil {
			s.savedSpeechAPIError(w, err)
			return
		}
	}
	if part.State == "working" {
		part, err = s.waitForLegacySpeechPart(ctx, g.ID, index)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, context.DeadlineExceeded) {
				s.writeReadingSynthesisFailure(w, provider, readingvoice.SavedFailure(readingvoice.CodeServiceBusy), "")
			} else {
				s.savedSpeechAPIError(w, err)
			}
			return
		}
	}

	switch part.State {
	case "ready":
		audio, err := s.savedSpeechBytes(ctx, g, part)
		if errors.Is(err, errSavedSpeechDamaged) {
			s.writeError(w, http.StatusConflict, "朗讀音檔遺失或損壞，請在網頁選擇修復。")
			return
		}
		if err != nil {
			s.writeError(w, http.StatusServiceUnavailable, "目前無法讀取已存朗讀音檔。")
			return
		}
		if cache || recordID == "" {
			recordID = s.trackSavedSpeechHit(g, requestID, index)
		}
		if recordID == "" && s.usage != nil {
			recordID = part.AttemptID
		}
		writeReadingAudioHeaders(w, g.Provider, g.Voice, g.Total, recordID)
		_, _ = w.Write(audio)
	case "failed":
		if part.Problem == "saved_audio_damaged" || part.Problem == "reading_changed" {
			s.writeError(w, http.StatusConflict, "請重新開啟閱讀，或在網頁選擇修復。")
			return
		}
		failure := readingvoice.SavedFailure(part.Problem)
		if part.NeedsNewAttempt {
			failure.NextStep = "請到網頁閱讀面板確認是否重新合成此段。"
		}
		failure.HTTPStatus = part.UpstreamStatus
		s.writeReadingSynthesisFailure(w, provider, failure, part.EventID)
	default:
		s.writeReadingSynthesisFailure(w, provider, readingvoice.SavedFailure(readingvoice.CodeServiceBusy), "")
	}
}

// A background worker or another Vidora instance can already hold this
// part's lease. Wait for its MP3 within the legacy client's request deadline.
func (s *Server) waitForLegacySpeechPart(parent context.Context, generationID string, part int) (store.ReadingSpeechPart, error) {
	ctx, cancel := context.WithTimeout(parent, 64*time.Second)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		current, err := s.store.ReadingSpeechPart(ctx, generationID, part)
		if err != nil || current.State != "working" {
			return current, err
		}
		select {
		case <-ctx.Done():
			return current, ctx.Err()
		case <-tick.C:
		}
	}
}

func legacyCanRetrySpeech(part store.ReadingSpeechPart) bool {
	switch part.Problem {
	case readingvoice.CodeServiceBusy, readingvoice.CodeRateLimited, readingvoice.CodeUnavailable,
		readingvoice.CodeAuthPermission, readingvoice.CodeQuotaExceeded:
		return true
	case readingvoice.CodeStorageFailed:
		return !part.NeedsNewAttempt
	default:
		return false
	}
}

func writeReadingAudioHeaders(w http.ResponseWriter, provider, voice string, parts int, recordID string) {
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Cache-Control", "private, no-store")
	if parts > 0 {
		w.Header().Set("X-Reading-Speech-Parts", strconv.Itoa(parts))
		if provider == readingvoice.ElevenLabs && readingvoice.ValidElevenLabsVoiceID(voice) {
			w.Header().Set("X-Reading-Voice-Id", voice)
		}
	}
	if eventCode := admin.EventCode(recordID); eventCode != "" {
		w.Header().Set("X-Reading-Event-Id", eventCode)
	}
}
