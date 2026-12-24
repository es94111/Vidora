package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/downloader"
	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
)

// Job creation and the output-caption choices a render or embed job pins.
//
// Ported from `_create_video_job`, `_process`, `_selection_payload` and the
// `_layout_*` / `_resolve_*` / `_embed_problem` helpers in vidora/server.py.

const (
	messageJobKindUnsupported     = "不支援的工作類型。"
	messageJobMediaRequired       = "請先上傳影片，再啟動背景處理。"
	messageJobNoSourceURL         = "這部影片沒有可重新下載的來源網址。"
	messageJobNoRefetchURL        = "這部影片沒有可重新取得的原始網址。"
	messageJobThemeTooLong        = "影片主題最多 200 個字元。"
	messageJobPassesInteger       = "校正輪數必須是整數。"
	messageJobPassesRange         = "校正輪數必須在 0 到 7 之間。"
	messageJobTimesOff            = "這份字幕有 %d 句的時間對不上錄音，無法重聽核對。請先重新轉錄這部影片。"
	messageJobLayoutOnlyActive    = "字幕排版選項只支援 active。"
	messageJobLanguageUnsupported = "不支援的語言代碼：%s"
	messageJobProcessMedia        = "請先上傳影片，再啟動自動處理。"
	messageOutputNeedsFFmpeg      = "輸出字幕影片需要安裝 FFmpeg。"
	messageEmbedNeedsFFmpeg       = "寫入字幕需要安裝 FFmpeg。"
	messageEmbedNoSubtitles       = "請先匯入或轉錄字幕。"
	messageEmbedBadFormat         = "內嵌字幕格式只支援 SRT、WebVTT 或 ASS。"
	messageEmbedBadLanguage       = "內嵌字幕語言只支援雙語、原文或中文。"
	messageEmbedBadContainer      = "目前支援將字幕寫入 MP4、M4V、MOV 或 MKV 影片。"
	messageEmbedFormatContainer   = "MP4、M4V 與 MOV 的內嵌字幕目前只支援 SRT；MKV 可選 WebVTT 或 ASS。"
	messageRenderBadFormat        = "輸出字幕格式只支援 SRT、WebVTT 或 ASS。"
	messageRenderBadLanguage      = "輸出字幕語言只支援雙語、原文或中文。"
	messageRenderBadContainer     = "目前支援將字幕寫入 MP4、M4V、MOV 或 MKV 影片。"
	messageRenderFormatContainer  = "MP4、M4V 與 MOV 的字幕輸出目前只支援 SRT。"
)

// embedCodecsByContainer maps a container to the subtitle codec ffmpeg writes.
var embedCodecsByContainer = map[string]map[string]string{
	".mp4": {"srt": "mov_text"},
	".m4v": {"srt": "mov_text"},
	".mov": {"srt": "mov_text"},
	".mkv": {"srt": "srt", "vtt": "webvtt", "ass": "ass"},
}

// embedFormatSet is EMBED_FORMATS from vidora/server.py.
var embedFormatSet = map[string]bool{"srt": true, "vtt": true, "ass": true}

// layoutSelectionError is _SubtitleLayoutSelectionError: the selector itself is
// not one the server supports.
type layoutSelectionError struct{ Message string }

func (e *layoutSelectionError) Error() string { return e.Message }

// layoutStaleError is _SubtitleLayoutStaleError: an approved layout no longer
// describes the live subtitles.
type layoutStaleError struct{}

func (layoutStaleError) Error() string { return messageLayoutConflict }

// normaliseLayoutSelection is _normalise_layout_selection.
func normaliseLayoutSelection(value any) (string, error) {
	normalised := strings.ToLower(strings.TrimSpace(textValue(value)))
	if normalised == "" {
		return "", nil
	}
	if normalised != "active" {
		return "", &layoutSelectionError{Message: messageJobLayoutOnlyActive}
	}
	return normalised, nil
}

// validateLayoutCurrent is _validate_layout_current. A saved layout passes only
// while its base revision and content hash still describe the live subtitles.
func (s *Server) validateLayoutCurrent(ctx context.Context, videoID, owner string,
	layout map[string]any) (map[string]any, error) {
	if layout == nil {
		return nil, layoutStaleError{}
	}
	revision, ok := layoutRevisionValue(layout["base_subtitle_revision"])
	if !ok {
		return nil, layoutStaleError{}
	}
	contentHash := strings.TrimSpace(textValue(layout["content_hash"]))
	current, err := s.store.SubtitleRevision(ctx, videoID, &owner)
	if err != nil {
		return nil, err
	}
	if revision != current || contentHash == "" {
		return nil, layoutStaleError{}
	}
	matches, err := s.store.SubtitleLayoutHashMatches(ctx, videoID, layout)
	if err != nil {
		return nil, err
	}
	if !matches {
		return nil, layoutStaleError{}
	}
	return layout, nil
}

// resolveActiveLayout is _resolve_active_layout: layout=active, or nothing when
// the request did not ask for a layout at all.
func (s *Server) resolveActiveLayout(ctx context.Context, videoID, owner string, selection any) (map[string]any, error) {
	normalised, err := normaliseLayoutSelection(selection)
	if err != nil || normalised == "" {
		return nil, err
	}
	layout, err := s.store.GetActiveSubtitleLayout(ctx, videoID, &owner)
	if err != nil || layout == nil {
		return nil, err
	}
	return s.validateLayoutCurrent(ctx, videoID, owner, layout)
}

// resolveJobLayoutParams is _resolve_job_layout_params: pin the layout choice and
// the effective output language into a job's serialisable params.
func (s *Server) resolveJobLayoutParams(ctx context.Context, videoID, owner string,
	selection, explicitLanguage any) (map[string]any, error) {
	selected, err := normaliseLayoutSelection(selection)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"layout": selected}
	var active map[string]any
	if selected == "active" {
		active, err = s.store.GetActiveSubtitleLayout(ctx, videoID, &owner)
		if err != nil {
			return nil, err
		}
		if active != nil {
			active, err = s.validateLayoutCurrent(ctx, videoID, owner, active)
			if err != nil {
				return nil, err
			}
			params["layout_snapshot"] = active
		} else {
			params["layout_snapshot"] = nil
		}
	}
	mode, err := s.resolveEffectiveLanguageMode(ctx, videoID, owner, explicitLanguage, active)
	if err != nil {
		return nil, err
	}
	params["language"] = mode
	return params, nil
}

// pinnedJobLayout is _pinned_job_layout: a job's layout snapshot, rejected when
// the subtitles it described have changed since.
func (s *Server) pinnedJobLayout(ctx context.Context, videoID, owner string, params map[string]any) (map[string]any, error) {
	selected, err := normaliseLayoutSelection(params["layout"])
	if err != nil || selected != "active" {
		return nil, err
	}
	snapshot, _ := params["layout_snapshot"].(map[string]any)
	if snapshot == nil {
		// layout=active was pinned when no active layout existed. That decision
		// is kept instead of quietly using a layout activated later.
		return nil, nil
	}
	return s.validateLayoutCurrent(ctx, videoID, owner, snapshot)
}

// embedProblem is _embed_problem: the status and message for a caption copy that
// cannot be rendered, or zero when it can.
func embedProblem(filename string, hasSegments bool, subtitleFormat, subtitleLanguage string) (int, string) {
	if !hasSegments {
		return http.StatusBadRequest, messageEmbedNoSubtitles
	}
	if !embedFormatSet[subtitleFormat] {
		return http.StatusUnsupportedMediaType, messageEmbedBadFormat
	}
	if !embedLanguages[subtitleLanguage] {
		return http.StatusUnsupportedMediaType, messageEmbedBadLanguage
	}
	extension := strings.ToLower(path.Ext(filename))
	if _, ok := embedCodecsByContainer[extension]; !ok {
		return http.StatusUnsupportedMediaType, messageEmbedBadContainer
	}
	if extension != ".mkv" && subtitleFormat != "srt" {
		return http.StatusUnsupportedMediaType, messageEmbedFormatContainer
	}
	return 0, ""
}

// renderProblem is the render step's own wording for the same checks; the two
// stages report the same decisions with different nouns.
func renderProblem(filename string, hasSegments bool, subtitleFormat, subtitleLanguage string) (int, string) {
	if !hasSegments {
		return http.StatusBadRequest, messageEmbedNoSubtitles
	}
	if !embedFormatSet[subtitleFormat] {
		return http.StatusUnsupportedMediaType, messageRenderBadFormat
	}
	if !embedLanguages[subtitleLanguage] {
		return http.StatusUnsupportedMediaType, messageRenderBadLanguage
	}
	extension := strings.ToLower(path.Ext(filename))
	if _, ok := embedCodecsByContainer[extension]; !ok {
		return http.StatusUnsupportedMediaType, messageRenderBadContainer
	}
	if extension != ".mkv" && subtitleFormat != "srt" {
		return http.StatusUnsupportedMediaType, messageRenderFormatContainer
	}
	return 0, ""
}

// embedCodecFor is EMBED_CODECS[(extension, format)].
func embedCodecFor(filename, subtitleFormat string) string {
	extension := strings.ToLower(path.Ext(filename))
	return embedCodecsByContainer[extension][subtitleFormat]
}

// embedLanguageLabel is EMBED_LANGUAGE_LABELS.
func embedLanguageLabel(language string) string {
	switch language {
	case "original":
		return "原文"
	case "translated":
		return "中文"
	default:
		return "雙語"
	}
}

// selectionPayload is _selection_payload: the normalised language selection, or
// nil when the request did not ask for one. The older `language` string is still
// accepted and means "force this one language", which is what it always meant.
func selectionPayload(body map[string]any, query url.Values) (map[string]any, error) {
	first := func(name string) any {
		if value, present := body[name]; present && value != nil && textValue(value) != "" {
			return value
		}
		if values := query[name]; len(values) > 0 {
			return values[0]
		}
		return nil
	}
	raw := first("language_selection")
	if text, ok := raw.(string); ok && strings.TrimSpace(text) != "" {
		var decoded any
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			raw = nil
		} else {
			raw = decoded
		}
	}
	if mapping, ok := raw.(map[string]any); ok {
		selection, err := store.NormaliseSelectionValue(mapping)
		if err != nil {
			return nil, validationError(err.Error())
		}
		return map[string]any{"mode": selection.Mode, "ids": selection.IDs}, nil
	}
	legacy := strings.TrimSpace(textValue(first("language")))
	if legacy == "" || legacy == store.LanguageAuto {
		return nil, nil
	}
	if !store.IsKnownLanguage(legacy) {
		return nil, validationError(fmt.Sprintf(messageJobLanguageUnsupported, legacy))
	}
	return map[string]any{"mode": store.LanguageFixed, "ids": []string{legacy}}, nil
}

// apiCreateVideoJob serves POST /api/videos/{id}/jobs and is the shared entry
// point for the process, export and embed job creators.
func (s *Server) apiCreateVideoJob(w http.ResponseWriter, r *http.Request, videoID string) {
	body, ok := readJSONBody(w, r, 65536)
	if !ok {
		return
	}
	query := r.URL.Query()
	option := func(name string) string {
		if value, present := body[name]; present && value != nil && textValue(value) != "" {
			return strings.TrimSpace(textValue(value))
		}
		return strings.TrimSpace(query.Get(name))
	}
	kind := strings.ToLower(option("kind"))
	if kind == "" {
		kind = "pipeline"
	}
	if kind == "chapters" {
		for key := range body {
			if key != "kind" && !chapterBodyKeys[key] {
				s.writeError(w, http.StatusBadRequest, messageChapterFields)
				return
			}
		}
		owner, ok := s.videoOwner(w, r, videoID)
		if !ok {
			return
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
		rest := map[string]any{}
		for key, value := range body {
			if key != "kind" {
				rest[key] = value
			}
		}
		s.createChaptersJob(w, r, videoID, owner, rest)
		return
	}
	if !jobSteps[kind] {
		s.writeError(w, http.StatusBadRequest, messageJobKindUnsupported)
		return
	}
	video, ok := s.requireOwnedVideo(w, r, videoID)
	if !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if kind != "refetch" && kind != "ai_correct" && textValue(video["media_key"]) == "" {
		s.writeError(w, http.StatusBadRequest, messageJobMediaRequired)
		return
	}
	ctx := r.Context()
	params := map[string]any{}
	if kind == "translate" {
		switch strings.ToLower(option("scope")) {
		case "", translateScopeAll:
		case translateScopeMissing:
			params["scope"] = translateScopeMissing
		default:
			s.writeError(w, http.StatusBadRequest, messageTranslateScopeInvalid)
			return
		}
	}
	if kind == "audio-export" {
		for key := range body {
			if key != "kind" && key != "format" {
				s.writeError(w, http.StatusBadRequest, messageAudioExportBadFields)
				return
			}
		}
		if _, hasQueryFormat := query["format"]; hasQueryFormat {
			s.writeError(w, http.StatusBadRequest, messageAudioExportBadFields)
			return
		}
		rawFormat, present := body["format"]
		if !present || rawFormat == nil || textValue(rawFormat) == "" {
			s.writeError(w, http.StatusBadRequest, messageAudioExportFormatMissing)
			return
		}
		format, ok := rawFormat.(string)
		if !ok {
			s.writeError(w, http.StatusBadRequest, messageAudioExportBadFormat)
			return
		}
		if _, ok := audioExportFormatFor(format); !ok {
			s.writeError(w, http.StatusBadRequest, messageAudioExportBadFormat)
			return
		}
		if !speech.HasFFmpeg() {
			s.writeError(w, http.StatusServiceUnavailable, messageAudioExportNeedsFFmpeg)
			return
		}
		if !speech.HasFFprobe() {
			s.writeError(w, http.StatusServiceUnavailable, messageAudioExportNeedsFFprobe)
			return
		}
		params["format"] = format
	}
	if err := pinBodyReviewRounds(params, body); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch kind {
	case "pipeline", "transcribe", "translate", "translate_preview", "summarize":
		// Only jobs with translation or summary stages use this option.
	default:
		delete(params, "review_rounds")
	}
	if kind == "pipeline" || kind == "transcribe" {
		if err := pinBodyCorrectionPasses(params, body); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if kind == "export" || kind == "embed" {
		segments, err := s.store.ListSegments(ctx, videoID, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		subtitleFormat := strings.ToLower(option("subtitle_format"))
		if subtitleFormat == "" {
			subtitleFormat = "srt"
		}
		resolved, err := s.resolveJobLayoutParams(ctx, videoID, owner, option("layout"), option("language"))
		if err != nil {
			var selection *layoutSelectionError
			var stale layoutStaleError
			var invalid validationError
			switch {
			case errors.As(err, &selection):
				s.writeError(w, http.StatusBadRequest, selection.Message)
			case errors.As(err, &stale):
				s.writeError(w, http.StatusConflict, messageLayoutConflict)
			case errors.As(err, &invalid):
				s.writeError(w, http.StatusUnsupportedMediaType, invalid.Error())
			default:
				s.storeFailure(w, err)
			}
			return
		}
		params = resolved
		params["subtitle_format"] = subtitleFormat
		language := textValue(params["language"])
		hasSegments := len(segments) > 0
		filename := textValue(video["filename"])
		var status int
		var message string
		if kind == "export" {
			status, message = renderProblem(filename, hasSegments, subtitleFormat, language)
		} else {
			status, message = embedProblem(filename, hasSegments, subtitleFormat, language)
		}
		if status != 0 {
			s.writeError(w, status, message)
			return
		}
		if !speech.HasFFmpeg() {
			s.writeError(w, http.StatusServiceUnavailable, messageOutputNeedsFFmpeg)
			return
		}
	}
	if kind == "refetch" {
		raw := strings.TrimSpace(textValue(body["url"]))
		if raw != "" {
			validated, err := downloader.NewGuard().Validate(ctx, raw)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			params["source_url"] = validated
		} else if textValue(video["source_url"]) == "" {
			s.writeError(w, http.StatusBadRequest, messageJobNoSourceURL)
			return
		}
	}
	autoProcess := kind == "pipeline"
	if value, present := body["auto_process"]; present {
		autoProcess = layoutTruthy(value)
	}
	if kind == "pipeline" || kind == "transcribe" {
		provider, err := s.transcriptionProvider(ctx)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, MessageInternal)
			return
		}
		if !ai.HasAPIKey(provider) {
			s.writeError(w, http.StatusServiceUnavailable,
				fmt.Sprintf(messageChapterNoAIKey, ai.TranscriptionKeyHint))
			return
		}
	}
	if kind == "pipeline" || kind == "translate" || kind == "translate_preview" ||
		kind == "summarize" || kind == "ai_correct" {
		provider, err := s.chatProvider(ctx)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, MessageInternal)
			return
		}
		if !ai.HasAPIKey(provider) {
			s.writeError(w, http.StatusServiceUnavailable, fmt.Sprintf(messageChapterNoAIKey, ai.ChatKeyHint))
			return
		}
	}
	language := clipText(option("language"), 20)
	if language == "" {
		language = clipText(textValue(video["language_selection"]), 20)
	}
	var snapshot any
	if kind == "pipeline" || kind == "transcribe" || kind == "ai_correct" {
		snapshot, err = s.store.CorrectionSnapshot(ctx, owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
	}
	if kind == "translate_preview" || kind == "unify_terms" {
		segments, err := s.store.ListSegments(ctx, videoID, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		if captions.ChineseTalk(segments) {
			s.writeError(w, http.StatusConflict, messageChineseNeedsNoTranslation)
			return
		}
	}
	if kind == "ai_correct" {
		correction := map[string]any{}
		if theme := option("theme"); theme != "" {
			if len([]rune(theme)) > 200 {
				s.writeError(w, http.StatusBadRequest, messageJobThemeTooLong)
				return
			}
			correction["theme"] = theme
		}
		if raw := option("passes"); raw != "" {
			passes, err := strconvAtoi(raw)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, messageJobPassesInteger)
				return
			}
			if passes < 0 || passes > ai.MaxCorrectionPasses {
				s.writeError(w, http.StatusBadRequest, messageJobPassesRange)
				return
			}
			correction["passes"] = passes
		}
		if len(correction) > 0 {
			params["ai_correction"] = correction
		}
		// Only a run of several rounds goes back to the recording.
		if ai.CorrectionPasses(s.settings(), correction["passes"]) > 1 && textValue(video["media_key"]) != "" {
			segments, err := s.store.ListSegments(ctx, videoID, &owner)
			if err != nil {
				s.storeFailure(w, err)
				return
			}
			if off := len(proofread.Misplaced(correctionCues(segments))); off*misplacedLimit > len(segments) {
				s.writeError(w, http.StatusConflict, fmt.Sprintf(messageJobTimesOff, off))
				return
			}
		}
	}
	if kind == "pipeline" || kind == "transcribe" {
		// The job pins the selection it was started with, so retrying it asks
		// for the same thing even after the video setting changed.
		selection, err := selectionPayload(body, query)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if selection != nil {
			params["language"] = selection
			language, err = store.SummaryLanguageSelection(selection)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	job, err := s.store.CreateJob(ctx, store.JobOptions{
		VideoID: videoID, Language: language, AutoProcess: autoProcess, Owner: &owner,
		Kind: kind, Params: params, Corrections: snapshot,
	})
	if err != nil {
		var rule *store.JobRuleError
		if errors.As(err, &rule) {
			active, latestErr := s.store.LatestJob(ctx, videoID, &owner)
			if latestErr == nil && active != nil {
				status := textValue(active["status"])
				if status == "queued" || status == "running" {
					writeJSON(w, http.StatusConflict, map[string]any{"error": rule.Message, "job": active})
					return
				}
			}
			s.writeError(w, http.StatusConflict, rule.Message)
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

// apiProcessVideo serves POST /api/videos/{id}/process: the catalogue's one-click
// pipeline, which differs from a jobs request only in what it defaults.
func (s *Server) apiProcessVideo(w http.ResponseWriter, r *http.Request, videoID string) {
	body, ok := readJSONBody(w, r, 65536)
	if !ok {
		return
	}
	video, ok := s.requireOwnedVideo(w, r, videoID)
	if !ok {
		return
	}
	ctx := r.Context()
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if textValue(video["media_key"]) == "" {
		s.writeError(w, http.StatusBadRequest, messageJobProcessMedia)
		return
	}
	transcription, err := s.transcriptionProvider(ctx)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !ai.HasAPIKey(transcription) {
		s.writeError(w, http.StatusServiceUnavailable,
			fmt.Sprintf(messageChapterNoAIKey, ai.TranscriptionKeyHint))
		return
	}
	chat, err := s.chatProvider(ctx)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !ai.HasAPIKey(chat) {
		s.writeError(w, http.StatusServiceUnavailable, fmt.Sprintf(messageChapterNoAIKey, ai.ChatKeyHint))
		return
	}
	selection, err := selectionPayload(body, r.URL.Query())
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	language := ""
	params := map[string]any{}
	if err := pinBodyReviewRounds(params, body); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := pinBodyCorrectionPasses(params, body); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if selection != nil {
		updated, err := s.store.UpdateLanguage(ctx, videoID, selection, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		if updated != nil {
			video = updated
		}
		language = textValue(video["language"])
		if summary, summaryErr := store.SummaryLanguageSelection(selection); summaryErr == nil {
			language = summary
		}
		params["language"] = selection
	}
	snapshot, err := s.store.CorrectionSnapshot(ctx, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	job, err := s.store.CreateJob(ctx, store.JobOptions{
		VideoID: videoID, Language: language, AutoProcess: true, Owner: &owner,
		Kind: "pipeline", Params: params, Corrections: snapshot,
	})
	if err != nil {
		var rule *store.JobRuleError
		if errors.As(err, &rule) {
			s.writeError(w, http.StatusConflict, rule.Message)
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

// layoutRevisionValue reads a layout's base revision as an integer, reporting
// whether it was one at all.
func layoutRevisionValue(value any) (int64, bool) {
	switch typed := value.(type) {
	case nil:
		return 0, false
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	case float64:
		return int64(typed), true
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

// clipText keeps the first limit runes, like Python's [:limit] on a string.
func clipText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// strconvAtoi is Python's int() for a trimmed string.
func strconvAtoi(value string) (int, error) {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, err
	}
	return parsed, nil
}
