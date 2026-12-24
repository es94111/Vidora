package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/corrections"
	"github.com/es94111/vidora/internal/downloader"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/textlayout"
	"github.com/es94111/vidora/internal/usage"
)

// Synchronous per-video work: transcription, translation, re-fetching the source
// and building an embedded-caption copy. Each one is the interactive twin of a
// background job step, so they share the same store primitives and providers.

const (
	messageTranscribeNoMedia    = "請先上傳影片檔案。"
	messageTranscribeNoSpeech   = "沒有偵測到可轉錄的語音；現有字幕保持不變。"
	messageTranscribeBusy       = "影片正在背景處理，請稍後再轉錄。"
	messageTranslateNoSubtitles = "請先匯入或轉錄字幕。"
	messageTranslateBusy        = "影片正在背景處理，請稍後再翻譯。"
	messageRefetchBusy          = "影片正在背景處理，請完成後再重新取得。"
	messageRefetchNoSource      = "這部影片沒有可重新取得的原始網址。"
	messageRefetchNoFFprobe     = "讀取重新取得的影片片長需要 ffprobe。"
	messageEmbedBusy            = "影片正在背景處理，請完成後再建立內嵌字幕副本。"
	messageEmbedNoFFmpeg        = "寫入字幕需要安裝 FFmpeg。"
	messageCaptionsBadFormat    = "支援的字幕格式為 ASS、VTT、SRT 或 JSON。"
	messageBundleBadKind        = "下載內容只支援 all、text 或 captions。"
	messageBundleReadFailure    = "無法建立下載內容。"
	messageRefetchFailure       = "無法重新取得這部影片：%v"
)

// activeVideoJob reports whether the video has a queued or running job, which is
// what every interactive route refuses to race with.
func (s *Server) activeVideoJob(ctx context.Context, videoID string, owner *string) (bool, error) {
	job, err := s.store.LatestJob(ctx, videoID, owner)
	if err != nil || job == nil {
		return false, err
	}
	switch textValue(job["status"]) {
	case "queued", "running":
		return true, nil
	}
	return false, nil
}

// apiTranslateVideo is POST /api/videos/{id}/translate: one synchronous
// translation pass over the current subtitles.
func (s *Server) apiTranslateVideo(w http.ResponseWriter, r *http.Request, videoID string) {
	video, ok := s.requireOwnedVideo(w, r, videoID)
	if !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	ctx := r.Context()
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if len(segments) == 0 {
		s.writeError(w, http.StatusBadRequest, messageTranslateNoSubtitles)
		return
	}
	busy, err := s.activeVideoJob(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if busy {
		s.writeError(w, http.StatusConflict, messageTranslateBusy)
		return
	}
	if captions.ChineseTalk(segments) {
		s.writeError(w, http.StatusConflict, messageChineseNeedsNoTranslation)
		return
	}
	provider, err := s.chatProvider(ctx)
	if err != nil {
		s.writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	complete := s.jobComplete(ctx, provider, &owner, "translate")
	glossary, err := s.store.EffectiveGlossary(ctx, owner, glossaryOf(video))
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	terms := ai.GlossaryTerms(glossary)
	units := subtitleTranslationUnits(segments, translationLanguage(video, nil), nil)
	var results []map[string]any
	for offset := 0; offset < len(units); offset += transcriptBatchSize {
		batch := units[offset:min(len(units), offset+transcriptBatchSize)]
		input, preceding := translationInputs(batch, segments)
		translated, err := translateCueBatch(ctx, complete, input, terms, preceding, nil, nil)
		if err != nil {
			s.writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		results = append(results, translated...)
	}
	updates, cues, expected := translationWrites(units, results)
	baseRevision := numberOf(video["current_subtitle_revision"])
	saved, err := s.store.UpdateTranslations(ctx, videoID, updates, &owner, expected, cues, &baseRevision)
	if err != nil {
		var invalid *store.ValidationError
		if errors.As(err, &invalid) {
			s.writeError(w, http.StatusConflict, invalid.Reason)
			return
		}
		s.writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if saved == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	revision, err := s.store.SubtitleRevision(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	listed, err := s.store.ListTranslationCues(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"segments": saved, "translation_cues": captions.WithGroupedSourceText(saved, listed),
		"revision": revision, "count": len(saved),
	})
}

// apiTranscribeVideo is POST /api/videos/{id}/transcribe: one synchronous
// transcription pass that replaces the subtitles on success only.
func (s *Server) apiTranscribeVideo(w http.ResponseWriter, r *http.Request, videoID string) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	ctx := r.Context()
	video, err := s.store.GetVideo(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if video == nil || textValue(video["media_key"]) == "" {
		s.writeError(w, http.StatusNotFound, messageTranscribeNoMedia)
		return
	}
	provider, err := s.transcriptionProvider(ctx)
	if err != nil {
		s.writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if !ai.HasAPIKey(provider) {
		s.writeError(w, http.StatusServiceUnavailable, s.transcriptionKeyHint(provider))
		return
	}
	busy, err := s.activeVideoJob(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if busy {
		s.writeError(w, http.StatusConflict, messageTranscribeBusy)
		return
	}
	selection := any(nil)
	if payload, err := selectionPayload(map[string]any{}, r.URL.Query()); err == nil && payload != nil {
		selection = payload
	} else if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if selection == nil {
		selection = video["language_selection"]
	}
	request, err := store.ResolveLanguageSelection(selection)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	position, err := s.store.EnqueueSyncTranscription(ctx, videoID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if position == 0 {
		s.writeError(w, http.StatusConflict, messageTranscribeBusy)
		return
	}
	defer s.releaseSyncTranscription(position)
	if err := s.waitForSyncTranscription(ctx, position); err != nil {
		if ctx.Err() == nil {
			s.storeFailure(w, err)
		}
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.renewSyncTranscription(ctx, position, cancel)

	dir, cleanup, err := s.jobTempDir("vidora-transcribe-")
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	defer cleanup()
	suffix := filepath.Ext(textValue(video["filename"]))
	if suffix == "" {
		suffix = ".mp4"
	}
	mediaPath := filepath.Join(dir, "source"+strings.ToLower(suffix))
	if err := s.mediaStorage().DownloadTo(textValue(video["media_key"]), mediaPath); err != nil {
		s.writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	attribution, _ := usage.NewContext(owner, "transcribe", videoID, "", "", "", false)
	segments, detected, err := s.transcribeMedia(ctx, attribution, provider, mediaPath, numberOf(video["duration_ms"]),
		dir, request, nil)
	if err != nil {
		s.writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if len(segments) == 0 {
		s.writeError(w, http.StatusUnprocessableEntity, messageTranscribeNoSpeech)
		return
	}
	// New subtitles are stored one sentence per cue (一句一段); every cut in
	// the product goes through captions.SentenceSplit.
	writeTraditional(segments)
	split, _ := captions.SentenceSplit(segments, nil, captions.BudgetFromSettings(settingsOf(video)))
	lease := store.SubtitleWriteLease{SyncPosition: position}
	if request.Code == "" {
		if _, err := s.store.RecordDetectedLanguage(ctx, videoID, detected, lease); err != nil {
			s.storeFailure(w, err)
			return
		}
	}
	saved, err := s.store.ReplaceSegments(ctx, videoID, split, &owner, nil, lease)
	if err != nil {
		s.writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if saved == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	snapshot, err := s.store.CorrectionSnapshot(ctx, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	rules, err := s.store.ResolveCorrections(ctx, owner, snapshot)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	corrected, err := s.store.ApplyCorrectionRules(ctx, videoID, correctionRuleValues(rules), &owner, lease)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if corrected == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	if truthyValue(corrected["changed"]) {
		if saved, err = s.store.ListSegments(ctx, videoID, &owner); err != nil {
			s.storeFailure(w, err)
			return
		}
	}
	s.recountProofreading(ctx, videoID, owner)
	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(saved), "segments": saved, "corrections": corrected,
	})
}

func (s *Server) waitForSyncTranscription(ctx context.Context, position int64) error {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		alive, ready, err := s.store.RenewSyncTranscription(ctx, position)
		if err != nil {
			return err
		}
		if !alive {
			return errors.New("轉錄排隊已失效。")
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *Server) renewSyncTranscription(ctx context.Context, position int64, cancel context.CancelFunc) {
	ticker := time.NewTicker(store.LeaseSeconds * time.Second / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			alive, ready, err := s.store.RenewSyncTranscription(ctx, position)
			if err != nil || !alive || !ready {
				cancel()
				return
			}
		}
	}
}

func (s *Server) releaseSyncTranscription(position int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.store.ReleaseSyncTranscription(ctx, position); err != nil {
		s.logger.Warn("無法釋出同步轉錄名額", "error", store.Redact(err.Error()))
	}
	if s.jobs != nil {
		s.jobs.WakeQueued(ctx)
	}
}

// transcribeMedia runs the clip pipeline over one downloaded file. The progress
// hook is optional so the synchronous route can reuse the job's transcription.
func (s *Server) transcribeMedia(ctx context.Context, attribution *usage.Context, provider ai.Provider, mediaPath string,
	durationMS int64, dir string, request store.ResolvedSelection,
	onProgress func(done, total int)) ([]map[string]any, string, error) {
	retryCount, retryDelay := s.transcriptionRetrySettings()
	doubtful, repaired := 0, speech.RepairReport{}
	segments, detected, err := speech.TranscribeVideo(speech.TranscribeDeps{
		Duration: func() (float64, error) {
			return float64(durationMS) / 1000, nil
		},
		Plan: func(duration float64) (speech.Plan, error) {
			return speech.PlanRecording(ctx, mediaPath, duration, ai.ReportsTimes(provider), s.getenv)
		},
		Extract: func(index int, start, end float64) (string, error) {
			path := filepath.Join(dir, fmt.Sprintf("clip-%d.wav", index))
			if err := speech.ExtractClip(ctx, mediaPath, path, start, end); err != nil {
				return "", err
			}
			return path, nil
		},
		Transcribe: func(path, language string) (any, error) {
			return s.transcribeAudioTracked(ctx, attribution, provider, path, language, nil)
		},
		Getenv: s.getenv,
		Fold:   textlayout.FoldRune,
	}, speech.TranscribeOptions{
		Language:   request.Code,
		Candidates: len(request.CandidateCodes) > 0,
		MaxRetries: retryCount,
		RetryDelay: retryDelay,
		OnProgress: onProgress,
		OnJoin: func(_ float64, result speech.JoinResult) {
			if result != speech.JoinMatched {
				doubtful++
			}
		},
		OnRepair:       func(found speech.RepairReport) { repaired = found },
		CheckCancelled: func() error { return ctx.Err() },
	})
	if err != nil {
		return nil, "", err
	}
	// This route has no job log.
	s.logger.InfoContext(ctx, "同步轉錄核對", "doubtful_joins", doubtful, "restored", len(repaired.Restored),
		"unclear", len(repaired.Open), "removed", len(repaired.Invented))
	return mapsOf(segments), detected, nil
}

// transcriptionKeyHint names the variable an unconfigured speech provider needs.
func (s *Server) transcriptionKeyHint(provider ai.Provider) string {
	if hint := ai.TranscriptionNotFoundHint; hint != "" && provider.ServiceName != "" {
		return hint
	}
	return ai.TranscriptionNotFoundHint
}

// correctionRuleValues renders stored rules back into the shape the store's
// literal rule application expects.
func correctionRuleValues(rules []corrections.Rule) []any {
	values := make([]any, 0, len(rules))
	for _, rule := range rules {
		values = append(values, map[string]any{"source": rule.Source, "target": rule.Target})
	}
	return values
}

// settingsOf reads the video's settings blob, which carries the caption style
// the ASS exporter writes into its style line.
func settingsOf(video map[string]any) map[string]any {
	if video == nil {
		return nil
	}
	settings, _ := video["settings"].(map[string]any)
	return settings
}

// glossaryOf reads the per-video glossary override out of the settings column.
func glossaryOf(video map[string]any) []any {
	if video == nil {
		return nil
	}
	settings, ok := video["settings"].(map[string]any)
	if !ok {
		return nil
	}
	values, _ := settings["glossary"].([]any)
	return values
}

// apiRefetchVideo is POST /api/videos/{id}/refetch: download the source URL
// again and switch the video to the new file.
func (s *Server) apiRefetchVideo(w http.ResponseWriter, r *http.Request, videoID string) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	ctx := r.Context()
	video, err := s.store.GetVideo(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	busy, err := s.activeVideoJob(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if busy {
		s.writeError(w, http.StatusConflict, messageRefetchBusy)
		return
	}
	sourceURL := strings.TrimSpace(textValue(video["source_url"]))
	if sourceURL == "" {
		s.writeError(w, http.StatusBadRequest, messageRefetchNoSource)
		return
	}
	maxBytes := s.downloadLimitBytes()
	dir, cleanup, err := s.jobTempDir("vidora-refetch-")
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	defer cleanup()
	fetched, err := (&downloader.Fetcher{Logf: s.downloadLogf}).Download(ctx, sourceURL, dir, maxBytes, 0)
	if err != nil {
		s.refetchFailure(w, err)
		return
	}
	durationMS := fetched.DurationMS
	if durationMS == 0 {
		durationMS = int64(speech.DurationSeconds(ctx, fetched.Path, 0) * 1000)
	}
	if durationMS == 0 {
		s.writeError(w, http.StatusServiceUnavailable, messageRefetchNoFFprobe)
		return
	}
	filename := safeFilename(fetched.Title) + filepath.Ext(fetched.Path)
	updated, err := s.mediaSwitcher().Switch(ctx, videoID, fetched.Path, filename,
		contentTypeForName(filename), map[string]any{
			"title": fetched.Title, "duration_ms": durationMS, "source_url": sourceURL,
		}, &owner)
	if err != nil {
		s.refetchFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"video": updated})
}

// refetchFailure maps a download error onto the status the Python route used.
func (s *Server) refetchFailure(w http.ResponseWriter, err error) {
	var blocked *downloader.BlockedError
	var sizeLimit *downloader.SizeLimitError
	var durationLimit *downloader.DurationLimitError
	switch {
	case errors.As(err, &sizeLimit), errors.As(err, &durationLimit):
		s.writeError(w, http.StatusRequestEntityTooLarge, err.Error())
	case errors.As(err, &blocked):
		s.writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf(messageRefetchFailure, err))
	}
}

// apiEmbedCaptions is POST /api/videos/{id}/embed-captions: render a copy whose
// container carries a subtitle track.
func (s *Server) apiEmbedCaptions(w http.ResponseWriter, r *http.Request, videoID string) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	ctx := r.Context()
	video, err := s.store.GetVideo(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if video == nil || textValue(video["media_key"]) == "" {
		s.writeError(w, http.StatusNotFound, messageTranscribeNoMedia)
		return
	}
	busy, err := s.activeVideoJob(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if busy {
		s.writeError(w, http.StatusConflict, messageEmbedBusy)
		return
	}
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	query := r.URL.Query()
	subtitleFormat := strings.ToLower(strings.TrimSpace(query.Get("format")))
	if subtitleFormat == "" {
		subtitleFormat = "srt"
	}
	layout, err := s.resolveActiveLayout(ctx, videoID, owner, query.Get("layout"))
	if err != nil {
		s.writeLayoutFailure(w, err)
		return
	}
	language, err := s.resolveEffectiveLanguageMode(ctx, videoID, owner, query.Get("language"), layout)
	if err != nil {
		s.writeLayoutFailure(w, err)
		return
	}
	if status, message := embedProblem(textValue(video["filename"]), len(segments) > 0,
		subtitleFormat, language); status != 0 {
		s.writeError(w, status, message)
		return
	}
	if !speech.HasFFmpeg() {
		s.writeError(w, http.StatusServiceUnavailable, messageEmbedNoFFmpeg)
		return
	}
	extension := strings.ToLower(filepath.Ext(textValue(video["filename"])))
	dir, cleanup, err := s.jobTempDir("vidora-embed-")
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	defer cleanup()
	cues, err := s.store.ListTranslationCues(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	// Burned-in subtitles obey one sentence per cue (一句一段) like every
	// download, even for subtitles stored before segmentation existed.
	language = captions.TrackLanguage(segments, language)
	rendered := captions.ExportTrack(segments, subtitleFormat, language, cues, settingsOf(video))
	subtitle := filepath.Join(dir, "captions."+subtitleFormat)
	if err := os.WriteFile(subtitle, []byte(rendered), 0o644); err != nil {
		s.logger.Warn("字幕內嵌暫存寫入失敗", "error", store.Redact(err.Error()))
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	source := filepath.Join(dir, "source"+extension)
	if err := s.mediaStorage().DownloadTo(textValue(video["media_key"]), source); err != nil {
		s.logger.Warn("字幕內嵌媒體下載失敗", "error", store.Redact(err.Error()))
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	output := filepath.Join(dir, "output"+extension)
	codec := embedCodecFor(textValue(video["filename"]), subtitleFormat)
	if err := muxSubtitles(ctx, source, subtitle, output, codec, language, subtitleFormat,
		numberOf(video["duration_ms"])); err != nil {
		// muxSubtitles 已把暫存路徑從訊息中清除，可以安全顯示。
		s.writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	label := embedLanguageLabel(language)
	copyVideo, err := s.store.CreateVideo(ctx, textValue(video["title"])+"（含字幕·"+label+"）",
		optionalText(video["folder_id"]), optionalText(video["source_url"]), owner, "")
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	copyID := textValue(copyVideo["id"])
	mediaType := textValue(video["media_type"])
	if mediaType == "" {
		mediaType = contentTypeForName(textValue(video["filename"]))
	}
	if _, err := s.mediaSwitcher().Switch(ctx, copyID, output, textValue(video["filename"]),
		mediaType, nil, &owner); err != nil {
		s.discardVideo(ctx, copyID, owner)
		s.logger.Warn("字幕內嵌媒體寫入失敗", "error", store.Redact(err.Error()))
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if _, err := s.store.ReplaceSegments(ctx, copyID, segments, &owner, translationCueInputs(cues)); err != nil {
		s.discardVideo(ctx, copyID, owner)
		s.storeFailure(w, err)
		return
	}
	duration := numberOf(video["duration_ms"])
	updated, err := s.store.UpdateVideo(ctx, copyID, map[string]any{"duration_ms": duration}, &owner)
	if err != nil {
		s.discardVideo(ctx, copyID, owner)
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"video": updated, "embedded": true,
		"format": subtitleFormat, "language": language,
	})
}

// optionalText keeps a nullable column nullable instead of storing an empty
// string where the schema expects NULL.
func optionalText(value any) *string {
	text := textValue(value)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return &text
}

// apiGenerateReading is POST /api/videos/{id}/reading: regenerate the reading
// assets from the current subtitles.
func (s *Server) apiGenerateReading(w http.ResponseWriter, r *http.Request, videoID string) {
	video, ok := s.requireOwnedVideo(w, r, videoID)
	if !ok {
		return
	}
	options, ok := s.readProcessingOptions(w, r)
	if !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	ctx := r.Context()
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	provider, err := s.chatProvider(ctx)
	if err != nil {
		s.writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	rows, index, err := s.readingEvidence(ctx, videoID, &owner, segments)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	rounds := options.reviewRounds
	var stats ai.ReadingStats
	assets, err := ai.GenerateReadingWithStats(s.jobComplete(ctx, provider, &owner, "assets"), rows, nil, index, rounds, &stats)
	// This endpoint has no background job. Record only fixed reasons and
	// counters. Every field of a non-nil draft has passed its checks.
	reason := stats.Reason
	if err != nil && reason == "" {
		reason = "模型呼叫或回覆格式未通過"
	}
	s.logger.InfoContext(ctx, "同步閱讀核對", "model", safeModelLabel(provider.Model),
		"prompt", ai.QualityPromptVersion, "requested", rounds, "completed", stats.Completed,
		"flagged", stats.Flagged, "repaired", stats.Repaired, "reason", reason,
		"retained", err != nil && assets != nil && ctx.Err() == nil)
	if err != nil && (assets == nil || ctx.Err() != nil) {
		s.writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	converted := map[string]any{}
	for kind, body := range assets {
		converted[kind] = body
	}
	revision := numberOf(video["current_subtitle_revision"])
	saved, err := s.store.SaveReadingAssets(ctx, videoID, converted, &owner, &revision, provider.Model)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if saved == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	documents, err := s.readingDocumentsFor(ctx, videoID, &owner, segments, readingTypesOf(segments))
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	generated := ""
	for _, asset := range saved {
		entry, _ := asset.(map[string]any)
		if stamp := textValue(entry["updated_at"]); stamp > generated {
			generated = stamp
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": documents, "generated_at": generated})
}

// apiVideoCaptions is GET /api/videos/{id}/captions: one subtitle file.
func (s *Server) apiVideoCaptions(w http.ResponseWriter, r *http.Request, videoID string) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	ctx := r.Context()
	query := r.URL.Query()
	format := strings.ToLower(strings.TrimSpace(query.Get("format")))
	if format == "" {
		format = "vtt"
	}
	switch format {
	case "ass", "vtt", "srt", "json":
	default:
		s.writeError(w, http.StatusBadRequest, messageCaptionsBadFormat)
		return
	}
	video, err := s.store.GetVideo(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	cues, err := s.store.ListTranslationCues(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	settings := settingsOf(video)
	language := "bilingual"
	if format != "json" {
		layout, err := s.resolveActiveLayout(ctx, videoID, owner, query.Get("layout"))
		if err != nil {
			s.writeLayoutFailure(w, err)
			return
		}
		language, err = s.resolveEffectiveLanguageMode(ctx, videoID, owner, query.Get("language"), layout)
		if err != nil {
			s.writeLayoutFailure(w, err)
			return
		}
	}
	var body []byte
	var contentType string
	if format == "json" {
		segments, cues = captions.SentenceSplit(segments, cues, captions.BudgetFromSettings(settings))
		body, err = json.MarshalIndent(map[string]any{
			"schema_version": 2, "segments": segments, "translation_cues": cues,
		}, "", "  ")
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, MessageInternal)
			return
		}
		contentType = "application/json; charset=utf-8"
	} else {
		language = captions.TrackLanguage(segments, language)
		body = []byte(captions.ExportTrack(segments, format, language, cues, settings))
		contentType = map[string]string{
			"vtt": "text/vtt; charset=utf-8",
			"srt": "application/x-subrip; charset=utf-8",
			"ass": "text/plain; charset=utf-8",
		}[format]
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="vidora-%s.%s"`, language, format))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// apiVideoBundle is GET /api/videos/{id}/bundle: the zip of every text artefact.
func (s *Server) apiVideoBundle(w http.ResponseWriter, r *http.Request, videoID string) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	ctx := r.Context()
	query := r.URL.Query()
	kind := strings.ToLower(strings.TrimSpace(query.Get("kind")))
	if kind == "" {
		kind = "all"
	}
	switch kind {
	case "all", "text", "captions":
	default:
		s.writeError(w, http.StatusBadRequest, messageBundleBadKind)
		return
	}
	video, err := s.store.GetVideo(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	layout, err := s.resolveActiveLayout(ctx, videoID, owner, query.Get("layout"))
	if err != nil {
		s.writeLayoutFailure(w, err)
		return
	}
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	cues, err := s.store.ListTranslationCues(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	// Every artefact in the bundle carries one sentence per cue (一句一段),
	// including transcript.json, so a re-import cannot resurrect paragraph
	// cues even for subtitles stored before segmentation existed.
	settings := settingsOf(video)
	budget := captions.BudgetFromSettings(settings)
	splitSegments, splitCues := captions.PlaybackSplit(segments, cues, budget)
	buffer := &bytes.Buffer{}
	archive := zip.NewWriter(buffer)
	fail := func(err error) {
		_ = archive.Close()
		s.logger.Error("無法建立下載內容", "error", err)
		s.writeError(w, http.StatusInternalServerError, messageBundleReadFailure)
	}
	if kind == "all" || kind == "captions" {
		renderTranslated := captions.PrepareTranslatedExport(splitSegments, splitCues, settings)
		// Keep legacy bilingual paths for existing bundle consumers.
		for _, format := range []string{"vtt", "srt", "ass"} {
			variants := []struct{ suffix, language string }{{"-original", "original"}, {"-zh", "translated"}, {"-bilingual", "bilingual"}}
			if captions.ChineseTalk(segments) {
				variants = []struct{ suffix, language string }{{"", "translated"}}
			}
			for _, variant := range variants {
				suffix := variant.suffix
				if format != "vtt" && variant.language == "bilingual" {
					suffix = ""
				}
				var body string
				if variant.language == "original" {
					body = captions.ExportTrack(segments, format, "original", cues, settings)
				} else {
					body = renderTranslated(format, variant.language)
				}
				if err := writeZipEntry(archive, "captions/transcript"+suffix+"."+format, body); err != nil {
					fail(err)
					return
				}
			}
		}
		// JSON v2 is for re-import. Keep the editable timing and alignment.
		originalRows, originalCues := captions.SentenceSplit(segments, cues, budget)
		encoded, err := json.MarshalIndent(map[string]any{
			"schema_version": 2, "segments": originalRows, "translation_cues": originalCues,
		}, "", "  ")
		if err != nil {
			fail(err)
			return
		}
		if err := writeZipEntry(archive, "captions/transcript.json", string(encoded)); err != nil {
			fail(err)
			return
		}
	}
	if kind == "all" || kind == "text" {
		status, err := s.store.ReadingStatus(ctx, videoID)
		if err != nil {
			fail(err)
			return
		}
		types := readingTypesOf(segments)
		documents, err := s.renderReadingDocuments(ctx, videoID, &owner, splitSegments, splitCues, types)
		if err != nil {
			fail(err)
			return
		}
		invalid := make([]string, 0, len(documents))
		for _, document := range documents {
			if textValue(document["format_error"]) == "true" || truthyValue(document["format_error"]) {
				invalid = append(invalid, textValue(document["kind"]))
			}
		}
		revision := numberOf(status["revision"])
		if err := writeZipEntry(archive, "reading/README.txt", strings.Join([]string{
			"影片：" + textValue(video["title"]),
			fmt.Sprintf("字幕修訂：r%d", revision),
			"需更新的產物：" + joinOrNone(staleReading(status, types)),
			"格式待修復的產物：" + joinOrNone(invalid),
			"",
			"本壓縮檔由 Vidora 產生，內容忠於字幕，未經人工潤飾。",
		}, "\n")); err != nil {
			fail(err)
			return
		}
		for _, document := range documents {
			if !truthyValue(document["available"]) {
				continue
			}
			documentKind := textValue(document["kind"])
			suffix := ".txt"
			if strings.Contains(documentKind, "summary") {
				suffix = ".md"
			}
			if err := writeZipEntry(archive, "reading/"+documentKind+suffix,
				textValue(document["body"])); err != nil {
				fail(err)
				return
			}
		}
	}
	if err := archive.Close(); err != nil {
		fail(err)
		return
	}
	suffix := map[string]string{
		"all": "-reading.zip", "text": "-reading-text.zip", "captions": "-captions.zip",
	}[kind]
	name := safeFilename(textValue(video["title"])) + suffix
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(
		"attachment; filename*=UTF-8''%s", url.PathEscape(name)))
	w.Header().Set("Content-Length", strconv.Itoa(buffer.Len()))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buffer.Bytes())
	_ = layout
}

// writeZipEntry appends one text entry to an archive.
func writeZipEntry(archive *zip.Writer, name, body string) error {
	entry, err := archive.Create(name)
	if err != nil {
		return err
	}
	_, err = entry.Write([]byte(body))
	return err
}

// textList reads a stored list of strings.
func textList(value any) []string {
	values, _ := value.([]any)
	out := make([]string, 0, len(values))
	for _, entry := range values {
		if text := textValue(entry); text != "" {
			out = append(out, text)
		}
	}
	return out
}

// joinOrNone renders an empty list the way the bundle readme does.
func joinOrNone(values []string) string {
	if len(values) == 0 {
		return "無"
	}
	return strings.Join(values, "、")
}

// writeLayoutFailure maps the layout selection errors onto their statuses.
func (s *Server) writeLayoutFailure(w http.ResponseWriter, err error) {
	var selection *layoutSelectionError
	var stale layoutStaleError
	var invalid validationError
	switch {
	case errors.As(err, &stale):
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.As(err, &selection):
		s.writeError(w, http.StatusBadRequest, err.Error())
	case errors.As(err, &invalid):
		s.writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.logger.Error("字幕排版操作失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
	}
}

// apiServeExport is GET /api/videos/{id}/exports/{asset}: the rendered subtitle
// video a job produced.
func (s *Server) apiServeExport(w http.ResponseWriter, r *http.Request, videoID, assetID string) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	ctx := r.Context()
	video, err := s.store.GetVideo(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	asset, err := s.store.GetMediaAsset(ctx, videoID, assetID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if asset == nil || textValue(asset["purpose"]) != "export" || textValue(asset["retired_at"]) != "" {
		s.writeError(w, http.StatusNotFound, "找不到這個輸出檔案。")
		return
	}
	suffix := strings.ToLower(filepath.Ext(textValue(asset["storage_key"])))
	if suffix == "" {
		suffix = ".mp4"
	}
	mimeType := textValue(asset["mime_type"])
	label := "-字幕"
	switch suffix {
	case ".mp3":
		mimeType = "audio/mpeg"
		label = audioExportFilenameLabel
	case ".m4a":
		mimeType = "audio/mp4"
		label = audioExportFilenameLabel
	default:
		if mimeType == "" {
			mimeType = "video/mp4"
		}
	}
	media.ServeObject(w, r, s.mediaStorage(), media.ServeOptions{
		Key:      textValue(asset["storage_key"]),
		MimeType: mimeType,
		Filename: safeFilename(textValue(video["title"]) + label + suffix),
		ErrorWriter: func(w http.ResponseWriter, status int, message string) {
			s.writeError(w, status, message)
		},
	})
}
