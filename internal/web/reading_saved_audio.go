package web

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"slices"
	"strconv"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

func (s *Server) apiSavedReadingSpeech(w http.ResponseWriter, r *http.Request) {
	if !s.requireAPIAccess(w, r) {
		return
	}
	videoID, generationID := r.PathValue("videoId"), r.PathValue("generationId")
	method := r.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if s.mediaStorage() == nil {
		s.writeError(w, http.StatusServiceUnavailable, "伺服器尚未設定朗讀音檔儲存。")
		return
	}
	if generationID == "" {
		key := store.ReadingSpeechDocument{Owner: owner, VideoID: videoID, Kind: r.URL.Query().Get("kind")}
		switch method {
		case http.MethodGet:
			s.lookupSavedReadingSpeech(w, r, key)
		case http.MethodPost:
			s.createSavedReadingSpeech(w, r, owner, videoID)
		case http.MethodDelete:
			if readingTypeIndex(key.Kind) < 0 {
				s.writeError(w, http.StatusBadRequest, "請選擇有效的閱讀文件。")
				return
			}
			if err := s.store.ClearReadingSpeech(r.Context(), owner, videoID, key.Kind); err != nil {
				s.storeFailure(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			s.notFound(w, r)
		}
		return
	}
	if !usage.ValidRequestID(generationID) {
		s.notFound(w, r)
		return
	}
	generation, err := s.store.ReadingSpeechGeneration(r.Context(), owner, videoID, generationID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if generation == nil {
		s.notFound(w, r)
		return
	}
	switch {
	case method == http.MethodGet && r.PathValue("part") == "":
		revision, _, err := s.readSpeechDocument(r.Context(), generation.ReadingSpeechDocument)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, viewSavedSpeech(generation, revision == generation.Revision))
	case method == http.MethodGet:
		part, err := strconv.Atoi(r.PathValue("part"))
		if err != nil || part < 0 || part >= generation.Total {
			s.notFound(w, r)
			return
		}
		s.streamSavedSpeech(w, r, generation, part)
	case method == http.MethodPost:
		s.retrySavedReadingSpeech(w, r, generation)
	default:
		s.notFound(w, r)
	}
}

func (s *Server) lookupSavedReadingSpeech(w http.ResponseWriter, r *http.Request, key store.ReadingSpeechDocument) {
	provider, voice := r.URL.Query().Get("provider"), r.URL.Query().Get("voice")
	if readingTypeIndex(key.Kind) < 0 || (provider != "" && !readingvoice.IsProvider(provider)) || len(voice) > 80 {
		s.writeError(w, http.StatusBadRequest, "朗讀文件或音色設定不正確。")
		return
	}
	ctx := r.Context()
	revision, parts, err := s.readSpeechDocument(ctx, key)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	selected, err := s.store.ReadingSpeechLookup(ctx, key)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	var settings store.ReadingSpeechSettings
	if provider != "" {
		settings, err = s.speechSettings(ctx, key, revision, provider, voice)
		var classified *readingvoice.Failure
		if err != nil && !errors.As(err, &classified) {
			s.storeFailure(w, err)
			return
		}
	}
	matches := func(g *store.ReadingSpeechGeneration) bool {
		return g != nil && g.Revision == revision && (provider == "" ||
			(err == nil && settings.Matches(g.ReadingSpeechSettings)))
	}
	active := viewSavedSpeech(selected.Active, matches(selected.Active))
	candidate := viewSavedSpeech(selected.Candidate, matches(selected.Candidate))
	status := "not_generated"
	switch {
	case candidate != nil && candidate.Current:
		status = candidate.Status
	case active != nil:
		status = active.Status
	case candidate != nil:
		status = "needs_update"
	}
	providers := s.readingSpeech.Providers(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"status": status, "revision": revision, "active": active, "candidate": candidate,
		"can_generate": len(parts) > 0 && provider != "" && err == nil && slices.Contains(providers, provider),
	})
}

type savedSpeechView struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Revision    string `json:"revision"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Voice       string `json:"voice"`
	VoiceLabel  string `json:"voice_label"`
	CreatedAt   string `json:"created_at"`
	CompletedAt string `json:"completed_at"`
	Ready       int    `json:"ready_parts"`
	Total       int    `json:"total_parts"`
	FirstReady  bool   `json:"first_part_ready"`
	Current     bool   `json:"current"`
	Problem     string `json:"problem,omitempty"`
	EventCode   string `json:"event_code,omitempty"`
	NeedsNew    bool   `json:"retry_requires_confirmation"`
}

func viewSavedSpeech(g *store.ReadingSpeechGeneration, matches bool) *savedSpeechView {
	if g == nil {
		return nil
	}
	status := "not_generated"
	switch {
	case !matches || g.State == store.ReadingSpeechStale:
		status = "needs_update"
	case g.Problem == "saved_audio_damaged":
		status = "needs_repair"
	case g.Problem != "" && g.Ready > 0:
		status = "partial"
	case g.Problem != "":
		status = "failed"
	case g.State == store.ReadingSpeechActive && g.Ready == g.Total:
		status = "completed"
	case g.Working > 0:
		status = "generating"
	case g.Ready > 0:
		status = "partial"
	}
	return &savedSpeechView{ID: g.ID, Status: status, Revision: g.Revision, Provider: g.Provider, Model: g.Model,
		Voice: g.Voice, VoiceLabel: g.VoiceLabel, CreatedAt: g.CreatedAt, CompletedAt: g.CompletedAt, Current: matches && g.State != store.ReadingSpeechStale,
		Ready: g.Ready, Total: g.Total, FirstReady: g.FirstReady, Problem: g.Problem,
		EventCode: admin.EventCode(g.ProblemEventID), NeedsNew: g.NeedsNewAttempt}
}

func (s *Server) readSavedSpeechPayload(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		s.writeError(w, http.StatusUnsupportedMediaType, "朗讀請求只接受 application/json。")
		return nil, false
	}
	return readJSONObject(w, r, 2048, true)
}

func (s *Server) createSavedReadingSpeech(w http.ResponseWriter, r *http.Request, owner, videoID string) {
	payload, ok := s.readSavedSpeechPayload(w, r)
	if !ok {
		return
	}
	key := store.ReadingSpeechDocument{Owner: owner, VideoID: videoID, Kind: textOf(payload["kind"])}
	provider, voice := textOf(payload["provider"]), textOf(payload["voice"])
	mode, requestID := textOf(payload["mode"]), textOf(payload["request_id"])
	if readingTypeIndex(key.Kind) < 0 || !readingvoice.IsProvider(provider) || !usage.ValidRequestID(requestID) ||
		len(voice) > 80 || (mode != "reuse" && mode != "regenerate") {
		s.writeError(w, http.StatusBadRequest, "朗讀文件、音色或請求識別碼不正確。")
		return
	}
	var replace *string
	if mode == "regenerate" {
		if confirmed, _ := payload["confirmed"].(bool); !confirmed {
			s.writeError(w, http.StatusBadRequest, "請先確認重新生成可能增加語音用量。")
			return
		}
		expected := textOf(payload["expected_generation_id"])
		replace = &expected
	}
	ctx := r.Context()
	revision, parts, err := s.readSpeechDocument(ctx, key)
	if err != nil || revision != textOf(payload["revision"]) {
		s.savedSpeechAPIError(w, errOrSpeechChanged(err))
		return
	}
	if len(parts) == 0 {
		s.writeError(w, http.StatusBadRequest, "這份文件沒有可朗讀的內容。")
		return
	}
	settings, err := s.speechSettings(ctx, key, revision, provider, voice)
	if err != nil {
		s.savedSpeechAPIError(w, err)
		return
	}
	selection, err := s.store.ReadingSpeechLookup(ctx, key)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if mode == "reuse" && selection.Active != nil && settings.Matches(selection.Active.ReadingSpeechSettings) {
		writeJSON(w, http.StatusOK, viewSavedSpeech(selection.Active, true))
		return
	}
	if !slices.Contains(s.readingSpeech.Providers(ctx), provider) {
		s.savedSpeechAPIError(w, readingvoice.SavedFailure(readingvoice.CodeUnavailable))
		return
	}
	decision, admitted := s.admitRequest(w, r, "ask", "reading-speech:"+owner)
	if !admitted {
		return
	}
	defer decision.Release()
	g, err := s.store.StartReadingSpeech(ctx, store.StartReadingSpeech{
		Document: key, Settings: settings, RequestID: requestID, Total: len(parts), Part: -1, Replace: replace,
	})
	if err != nil {
		s.savedSpeechAPIError(w, err)
		return
	}
	s.savedSpeechAccepted(w, r, g)
}

func (s *Server) retrySavedReadingSpeech(w http.ResponseWriter, r *http.Request, g *store.ReadingSpeechGeneration) {
	payload, ok := s.readSavedSpeechPayload(w, r)
	if !ok {
		return
	}
	requestID := textOf(payload["request_id"])
	if !usage.ValidRequestID(requestID) {
		s.writeError(w, http.StatusBadRequest, "請求識別碼格式不正確。")
		return
	}
	confirmed, _ := payload["confirmed"].(bool)
	ctx := r.Context()
	if g.NeedsNewAttempt && !confirmed {
		s.writeError(w, http.StatusConflict, "此段落可能再次計費，請確認後重試。")
		return
	}
	if g.State == store.ReadingSpeechStale {
		s.savedSpeechAPIError(w, store.ErrReadingSpeechChanged)
		return
	}
	if _, err := s.verifyReadingSpeechInput(ctx, g); err != nil {
		s.savedSpeechAPIError(w, err)
		return
	}
	decision, admitted := s.admitRequest(w, r, "ask", "reading-speech:"+g.Owner)
	if !admitted {
		return
	}
	defer decision.Release()
	if err := s.store.RetryReadingSpeech(ctx, g, requestID, confirmed); err != nil {
		s.savedSpeechAPIError(w, err)
		return
	}
	s.savedSpeechAccepted(w, r, g)
}

func (s *Server) savedSpeechAccepted(w http.ResponseWriter, r *http.Request, g *store.ReadingSpeechGeneration) {
	updated, err := s.store.ReadingSpeechGeneration(r.Context(), g.Owner, g.VideoID, g.ID)
	if err != nil || updated == nil {
		s.savedSpeechAPIError(w, errOrSpeechChanged(err))
		return
	}
	status := http.StatusAccepted
	if updated.State == store.ReadingSpeechActive && updated.Ready == updated.Total {
		status = http.StatusOK
	}
	writeJSON(w, status, viewSavedSpeech(updated, true))
}

func errOrSpeechChanged(err error) error {
	if err != nil {
		return err
	}
	return store.ErrReadingSpeechChanged
}

func (s *Server) savedSpeechAPIError(w http.ResponseWriter, err error) {
	var failure *readingvoice.Failure
	switch {
	case errors.Is(err, store.ErrReadingSpeechConfirm):
		s.writeError(w, http.StatusConflict, "已有朗讀音檔，請在網頁閱讀面板確認重新生成。重新生成可能增加語音用量。")
	case errors.Is(err, store.ErrReadingSpeechChanged):
		s.writeError(w, http.StatusConflict, "朗讀版本或閱讀設定已變更，請重新開啟閱讀後再試。")
	case errors.As(err, &failure):
		s.writeReadingSynthesisFailure(w, "", err, "")
	default:
		s.storeFailure(w, err)
	}
}

func (s *Server) savedSpeechBytes(ctx context.Context, g *store.ReadingSpeechGeneration, part store.ReadingSpeechPart) ([]byte, error) {
	data, err := s.verifiedSpeechBytes(ctx, part.ObjectKey, part.Size, part.SHA256)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errSavedSpeechDamaged) {
		if updateErr := s.store.DamageReadingSpeechPart(ctx, g.ID, part); updateErr != nil {
			s.logReadingSpeechError(ctx, updateErr)
		}
		return nil, errSavedSpeechDamaged
	}
	return data, err
}

func (s *Server) streamSavedSpeech(w http.ResponseWriter, r *http.Request, g *store.ReadingSpeechGeneration, index int) {
	part, err := s.store.ReadingSpeechPart(r.Context(), g.ID, index)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if part.State != "ready" {
		s.writeError(w, http.StatusConflict, "這一段朗讀音檔尚未可播放。")
		return
	}
	data, err := s.savedSpeechBytes(r.Context(), g, part)
	switch {
	case errors.Is(err, errSavedSpeechDamaged):
		s.writeError(w, http.StatusConflict, "已存朗讀音檔遺失或損壞，請選擇修復。")
	case err != nil:
		s.writeError(w, http.StatusServiceUnavailable, "目前無法讀取已存朗讀音檔。")
	default:
		s.writeSavedSpeechRange(w, r, g, index, data)
	}
}

func (s *Server) writeSavedSpeechRange(w http.ResponseWriter, r *http.Request, g *store.ReadingSpeechGeneration, index int, data []byte) {
	size := int64(len(data))
	w.Header().Set("Accept-Ranges", "bytes")
	part, ok := media.ParseRange(r.Header.Get("Range"), size)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		s.writeError(w, http.StatusRequestedRangeNotSatisfiable, "朗讀音檔範圍不正確。")
		return
	}
	var recordID string
	if r.Method != http.MethodHead {
		recordID = s.trackSavedSpeechHit(g, r.Header.Get("X-Reading-Request-Id"), index)
	}
	writeReadingAudioHeaders(w, g.Provider, g.Voice, g.Total, recordID)
	w.Header().Set("Content-Length", strconv.FormatInt(part.End-part.Start+1, 10))
	if part.Partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", part.Start, part.End, size))
		w.WriteHeader(http.StatusPartialContent)
	}
	if r.Method != http.MethodHead {
		_, _ = w.Write(data[part.Start : part.End+1])
	}
}

func (s *Server) trackSavedSpeechHit(g *store.ReadingSpeechGeneration, requestID string, part int) string {
	if requestID == g.RequestID || !usage.ValidRequestID(requestID) {
		return ""
	}
	return s.trackSavedSpeechEvent(usage.TrackEvent{
		AttemptID: speechEventID("cache", g.ID, requestID, strconv.Itoa(part)), GenerationID: g.ID,
		Owner: g.Owner, VideoID: g.VideoID, RequestID: requestID, SegmentRef: fmt.Sprintf("part:%d", part), Model: g.Model,
		Kind: "tts", ServiceID: "reading-tts-" + g.Provider, ServiceName: "朗讀 TTS / " + readingvoice.DisplayName(g.Provider),
		Operation: "reading_tts_cache", Status: usage.StatusCacheHit,
	})
}
