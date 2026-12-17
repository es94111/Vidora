package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/chapters"
	"github.com/es94111/vidora/internal/corrections"
	"github.com/es94111/vidora/internal/downloader"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

// The background video pipeline.
//
// Ported from JOB_STEPS, JOB_STEP_WINDOWS and the _job_step_* functions in
// vidora/server.py. Each step is resumable through the job checkpoint, so a
// cancelled or crashed job continues where it stopped instead of redoing work.

// jobSteps are the kinds _create_video_job accepts.
var jobSteps = map[string]bool{
	"pipeline": true, "refetch": true, "transcribe": true, "translate": true,
	"translate_preview": true, "unify_terms": true, "summarize": true, "chapters": true,
	"ai_correct": true, "export": true, "embed": true, "audio-export": true,
}

// jobStepWindows are the progress ranges JOB_STEP_WINDOWS declares.
var jobStepWindows = map[string][2]int{
	"download": {0, 15}, "transcribe": {15, 50}, "ai_correct": {48, 50},
	"translate": {50, 85}, "assets": {85, 100},
}

// pipelineChapterWindow and pipelineSummaryWindow are the progress ranges of
// the last two stages of a full pipeline: chapters come before the summary, so
// the core results are ready first and a summary failure cannot hold them up.
var (
	pipelineChapterWindow = [2]int{85, 95}
	pipelineSummaryWindow = [2]int{95, 100}
)

// transcriptBatchSize is the cue count each translation request carries.
const transcriptBatchSize = 20

// runVideoJob is _run_video_job: dispatch on the job kind, then run its steps in
// the order the kind declares.
func (s *Server) runVideoJob(ctx context.Context, job *jobs.Context) error {
	steps, ok := jobStepSequence(job.Kind)
	if !ok {
		return fmt.Errorf("不支援的工作類型：%s", job.Kind)
	}
	return s.runJobSteps(ctx, job, steps, s.jobStepHandlers())
}

// runJobSteps runs steps in order. An automatic job resumes a model stage that
// failed transiently from its checkpoint (see runStageWithResume), and a full
// pipeline whose summary still fails afterwards completes with a warning:
// transcription, translation and chapters are the results it must deliver.
func (s *Server) runJobSteps(ctx context.Context, job *jobs.Context, steps []string,
	handlers map[string]func(context.Context, *jobs.Context) error) error {
	resumes := max(0, checkpointInt(job, store.AutomaticStageResumesKey, 0))
	for index, name := range steps {
		if err := job.Check(ctx); err != nil {
			return err
		}
		step, ok := handlers[name]
		if !ok {
			return fmt.Errorf("不支援的工作類型：%s", job.Kind)
		}
		if stage := pendingMediaStage(job, name); stage != "" {
			if err := job.UseStage(ctx, stage); err != nil {
				return err
			}
		}
		if err := s.runStageWithResume(ctx, job, name, step, &resumes); err != nil {
			// The summary of a full pipeline and the automatic consistency pass
			// are polish: their failure must not lose the delivered results.
			soft := (name == "assets" && job.Kind == "pipeline") ||
				(name == "unify_terms" && job.Kind != "unify_terms")
			if !soft || jobStopError(ctx, err) {
				return err
			}
			if name == "unify_terms" {
				if err := skipFailedUnifyTerms(ctx, job, err); err != nil {
					return err
				}
				continue
			}
			if err := skipFailedSummary(ctx, job, err); err != nil {
				return err
			}
			continue
		}
		// The next correction transfers the transcription ticket only if
		// its preflight confirms that it has model work to run.
		transcribeHandoff := name == string(store.StageTranscribe) &&
			index+1 < len(steps) && steps[index+1] == string(store.StageAICorrect)
		if name == string(store.StageAICorrect) || (name == string(store.StageTranscribe) && !transcribeHandoff) {
			if err := job.UseStage(ctx, ""); err != nil {
				return err
			}
		}
		if name == "download" && job.Kind == "pipeline" && !job.AutoProcess {
			// Only the fetch was asked for, so stop before the model work.
			message := "影片已儲存，未啟用自動處理。"
			step := "影片已儲存"
			video, err := job.Video(ctx)
			if err == nil && textValue(video["media_key"]) != "" {
				message = "影片已下載完成。"
				step = "影片已下載"
			}
			progress := 100
			if _, err := job.Report(ctx, step, &progress, message); err != nil {
				return err
			}
			return nil
		}
	}
	return nil
}

func pendingMediaStage(job *jobs.Context, step string) store.JobStage {
	if store.JobStage(step) == store.StageTranscribe && !checkpointBool(job, "transcribe") {
		return store.StageTranscribe
	}
	return ""
}

// skipFailedSummary closes a pipeline whose summary could not be produced:
// the chapters, translations and subtitles are already saved, so the job
// completes and the summary can be generated again from the reading panel.
func skipFailedSummary(ctx context.Context, job *jobs.Context, failure error) error {
	if _, err := job.SaveCheckpoint(ctx, map[string]any{"assets_skipped": "failed"}); err != nil {
		return err
	}
	warn(ctx, job, fmt.Sprintf("簡介與摘要產生失敗：%s；轉錄、翻譯與小節已完成，可稍後在閱讀區重新產生摘要。",
		clipText(collapseSpaces(failure.Error()), 300)))
	return report(ctx, job, "處理完成", progressOf(100), "")
}

// skipFailedUnifyTerms lets a translation job whose automatic consistency pass
// could not finish complete anyway: the translations are already saved and the
// pass can be re-run from the 字幕編輯區.
func skipFailedUnifyTerms(ctx context.Context, job *jobs.Context, failure error) error {
	if _, err := job.SaveCheckpoint(ctx, map[string]any{
		"unify_terms": true, "unified_count": 0, "unify_skipped": "failed",
	}); err != nil {
		return err
	}
	warn(ctx, job, fmt.Sprintf("自動統一譯法未完成：%s；翻譯不受影響，可稍後在字幕編輯區按「統一譯法」重試。",
		clipText(collapseSpaces(failure.Error()), 300)))
	return nil
}

// jobStepSequence is JOB_STEPS.
func jobStepSequence(kind string) ([]string, bool) {
	switch kind {
	case "pipeline":
		return []string{"download", "transcribe", "ai_correct", "translate", "unify_terms", "automatic_chapters", "assets"}, true
	case "refetch":
		return []string{"download"}, true
	case "transcribe":
		return []string{"transcribe", "ai_correct", "translate", "unify_terms", "automatic_chapters"}, true
	case "translate":
		return []string{"translate", "unify_terms"}, true
	case "translate_preview":
		return []string{"translate_preview"}, true
	case "unify_terms":
		return []string{"unify_terms"}, true
	case "summarize":
		return []string{"assets"}, true
	case "chapters":
		return []string{"chapters"}, true
	case "ai_correct":
		return []string{"ai_correct"}, true
	case "export":
		return []string{"render"}, true
	case "embed":
		return []string{"embed"}, true
	case "audio-export":
		return []string{"audio-export"}, true
	}
	return nil, false
}

// jobStepHandlers maps a step name to its implementation.
func (s *Server) jobStepHandlers() map[string]func(context.Context, *jobs.Context) error {
	return map[string]func(context.Context, *jobs.Context) error{
		"download":           s.jobStepDownload,
		"transcribe":         s.jobStepTranscribe,
		"ai_correct":         s.jobStepAICorrect,
		"translate":          s.jobStepTranslate,
		"translate_preview":  s.jobStepTranslatePreview,
		"unify_terms":        s.jobStepUnifyTerms,
		"assets":             s.jobStepAssets,
		"render":             s.jobStepRender,
		"embed":              s.jobStepEmbed,
		"audio-export":       s.jobStepAudioExport,
		"chapters":           s.chaptersJob,
		"automatic_chapters": s.jobStepAutomaticChapters,
	}
}

// report publishes progress; a nil progress keeps the current value.
func report(ctx context.Context, job *jobs.Context, step string, progress *int, message string) error {
	_, err := job.Report(ctx, step, progress, message)
	return err
}

func progressOf(value int) *int { return &value }

// note appends a log line without failing the job.
func note(ctx context.Context, job *jobs.Context, message string) {
	job.Note(ctx, message)
}

func warn(ctx context.Context, job *jobs.Context, message string) {
	_, _ = job.Report(ctx, job.Step, nil, message)
}

// checkpointBool reports whether a stage recorded itself as finished.
func checkpointBool(job *jobs.Context, name string) bool {
	value, _ := job.Checkpoint[name].(bool)
	return value
}

// checkpointInt reads an integer checkpoint, defaulting when absent.
func checkpointInt(job *jobs.Context, name string, fallback int) int {
	switch typed := job.Checkpoint[name].(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return int(parsed)
		}
	}
	return fallback
}

// requireAI is _require_ai.
func (s *Server) requireAI(ctx context.Context, action string) (ai.Provider, error) {
	provider, err := s.chatProvider(ctx)
	if err != nil {
		return provider, err
	}
	if !ai.HasAPIKey(provider) {
		return provider, fmt.Errorf("尚未設定 %s。", ai.ChatKeyHint)
	}
	return provider, nil
}

// requireTranscription is _require_transcription.
func (s *Server) requireTranscription(ctx context.Context) (ai.Provider, error) {
	provider, err := s.transcriptionProvider(ctx)
	if err != nil {
		return provider, err
	}
	if !ai.HasAPIKey(provider) {
		return provider, fmt.Errorf("尚未設定 %s。", ai.TranscriptionKeyHint)
	}
	return provider, nil
}

// jobOwner is the owner string a job was created for.
func jobOwner(job *jobs.Context) *string {
	owner := textOf(job.Job["owner"])
	if owner == "" {
		return nil
	}
	return &owner
}

// jobScope is ownedVideo's equivalent for a job, which has no request.
func (s *Server) jobVideo(ctx context.Context, job *jobs.Context, withSegments bool) (map[string]any, error) {
	return s.store.GetVideo(ctx, job.VideoID, nil)
}

// downloadLimitBytes caps the size of URL imports and refetches.
func (s *Server) downloadLimitBytes() int64 {
	maxBytes := int64(2 * 1024 * 1024 * 1024)
	if raw := strings.TrimSpace(s.environment["VIDORA_MAX_UPLOAD_BYTES"]); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			maxBytes = parsed
		}
	}
	return maxBytes
}

// jobTempDir creates the workspace a step works in and cleans it up.
func (s *Server) jobTempDir(prefix string) (string, func(), error) {
	if err := os.MkdirAll(s.dataDir, 0o755); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(s.dataDir, prefix)
	if err != nil {
		return "", nil, err
	}
	return dir, func() { os.RemoveAll(dir) }, nil
}

// jobStepDownload is _job_step_download: fetch the source, then adopt it only
// after the download, probe and save all succeeded.
func (s *Server) jobStepDownload(ctx context.Context, job *jobs.Context) error {
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	sourceURL := strings.TrimSpace(textOf(job.Params["source_url"]))
	if sourceURL == "" && job.Kind == "refetch" {
		sourceURL = strings.TrimSpace(textOf(video["source_url"]))
	}
	if sourceURL == "" {
		if job.Kind == "refetch" {
			return errors.New("這部影片沒有可重新下載的來源網址。")
		}
		return nil
	}
	if checkpointBool(job, "download") {
		return nil
	}
	maxBytes := s.downloadLimitBytes()
	if err := report(ctx, job, "下載影片", progressOf(3), "開始從網址下載影片。"); err != nil {
		return err
	}
	dir, cleanup, err := s.jobTempDir("vidora-job-download-")
	if err != nil {
		return err
	}
	defer cleanup()
	resolution := downloader.DownloadResolution(textOf(job.Params["download_resolution"]))
	shortEdge, _ := strictInteger(job.Params["download_short_edge"])
	fetcher := &downloader.Fetcher{
		Guard: s.importGuard(),
		Check: job.Check,
		Logf:  s.downloadLogf,
		ProbeDimensions: func(ctx context.Context, path string) (int, int, error) {
			info, err := media.ProbeSource(ctx, path)
			return info.Width, info.Height, err
		},
	}
	var fetched *downloader.Result
	if shortEdge > 0 {
		fetched, err = fetcher.DownloadAtShortEdge(ctx, sourceURL, dir, maxBytes, 0, int(shortEdge))
	} else {
		fetched, err = fetcher.DownloadAtResolution(ctx, sourceURL, dir, maxBytes, 0, resolution)
	}
	if err != nil {
		return err
	}
	title, durationMS, mediaPath := fetched.Title, fetched.DurationMS, fetched.Path
	if err := job.Check(ctx); err != nil {
		return err
	}
	if shortEdge > 0 || resolution.MaxShortEdge() > 0 {
		info, err := media.ProbeSource(ctx, mediaPath)
		if err != nil || info.Width <= 0 || info.Height <= 0 {
			if shortEdge > 0 {
				return errors.New("無法確認下載影片的解析度，請重新查詢可下載的解析度。")
			}
			return errors.New("無法確認下載影片的解析度，請再試一次或選擇最高解析度。")
		}
		if shortEdge > 0 && int64(min(info.Width, info.Height)) != shortEdge {
			return errors.New(downloader.ExactResolutionUnavailableMessage)
		}
		if resolution.Exceeds(info.Width, info.Height) {
			return errors.New(downloader.ResolutionUnavailableMessage)
		}
	}
	if durationMS == 0 {
		durationMS = int64(speech.DurationSeconds(ctx, mediaPath, 0) * 1000)
	}
	if probed, ok := speech.ProbeDurationMS(ctx, mediaPath); ok {
		durationMS = probed
	} else if durationMS == 0 {
		return errors.New("讀取網址匯入影片片長需要安裝 ffprobe。")
	}
	extension := strings.ToLower(filepath.Ext(mediaPath))
	filename := safeFilename(title) + extension
	if err := job.Check(ctx); err != nil {
		return err
	}
	if _, err := s.mediaSwitcher().Switch(ctx, job.VideoID, mediaPath, filename,
		contentTypeForName(filename), map[string]any{
			"title": title, "duration_ms": durationMS, "source_url": sourceURL,
		}, jobOwner(job)); err != nil {
		if errors.Is(err, media.ErrVideoMissing) {
			return errors.New("影片已不存在。")
		}
		return err
	}
	assetID, err := s.store.LatestMediaAssetID(ctx, job.VideoID)
	if err == nil && assetID != "" {
		if _, err := job.MarkResult(ctx, &assetID); err != nil {
			return err
		}
	}
	provider, err := s.chatProvider(ctx)
	if err == nil && ai.HasAPIKey(provider) {
		if err := report(ctx, job, "翻譯標題", progressOf(13), "正在把影片標題翻譯成台灣繁體中文。"); err != nil {
			return err
		}
		s.translateVideoTitle(ctx, job, provider)
	}
	if _, err := job.DropCheckpoint(ctx, "transcribe", "translate", "translated_batches", "assets",
		"subtitle_revision", "automatic_chapters", "automatic_chapters_source",
		"automatic_chapters_skipped", "chapters_revision"); err != nil {
		return err
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{"download": true, "source_url": sourceURL}); err != nil {
		return err
	}
	return report(ctx, job, "下載完成", progressOf(14), "影片已下載並切換為新的來源版本。")
}

// translateVideoTitle translates and stores a title once; a failed translation
// never fails the job.
func (s *Server) translateVideoTitle(ctx context.Context, job *jobs.Context, provider ai.Provider) string {
	video, err := s.store.GetVideo(ctx, job.VideoID, jobOwner(job))
	if err != nil || video == nil {
		return ""
	}
	if textValue(video["translated_title"]) != "" {
		return textValue(video["translated_title"])
	}
	source := clipText(collapseSpaces(textValue(video["title"])), 160)
	if source == "" {
		return ""
	}
	translated, err := ai.TranslateTitle(s.jobCompleteForJob(ctx, provider, job, "title"), source, ai.GlossaryTerms(job.Glossary))
	if err != nil || translated == "" {
		return ""
	}
	// A title edited while the request was in flight must not inherit the old
	// translation.
	current, err := s.store.GetVideo(ctx, job.VideoID, jobOwner(job))
	if err != nil || current == nil || textValue(current["title"]) != source {
		return ""
	}
	saved, err := s.store.UpdateVideo(ctx, job.VideoID, map[string]any{"translated_title": translated}, jobOwner(job))
	if err != nil || saved == nil {
		return ""
	}
	return textValue(saved["translated_title"])
}

// collapseSpaces is Python's " ".join(text.split()).
func collapseSpaces(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// jobStepTranscribe is _job_step_transcribe.
func (s *Server) jobStepTranscribe(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "transcribe") {
		return nil
	}
	provider, err := s.requireTranscription(ctx)
	if err != nil {
		return err
	}
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil || textValue(video["media_key"]) == "" {
		return errors.New("找不到可處理的影片檔案。")
	}
	if err := report(ctx, job, "轉錄語音", progressOf(20), "開始轉錄語音。"); err != nil {
		return err
	}
	high := jobStepWindows["transcribe"][1]
	first, last := 21, high-3
	reportProgress := func(done, total int) {
		if total == 0 {
			return
		}
		_, _ = job.Report(ctx, "轉錄語音", progressOf(first+(last-first)*done/total), "")
	}
	selection := job.Params["language"]
	if selection == nil {
		selection = video["language_selection"]
	}
	request, err := store.ResolveLanguageSelection(selection)
	if err != nil {
		return err
	}
	logQualitySettings(ctx, job, "transcribe", provider.Model)
	signature := providerSignature(provider)
	metadata := map[string]any{
		"source_version":     int64(numberOf(video["current_source_version"])),
		"language":           request.Code,
		"candidates":         request.CandidateCodes,
		"verify":             request.Verify,
		"provider_signature": signature,
	}
	partial, _ := job.Checkpoint["transcription_partial"].(map[string]any)
	clips := map[string]any{}
	if partial != nil && metadataMatches(partial["metadata"], metadata) {
		if existing, ok := partial["clips"].(map[string]any); ok {
			clips = existing
		}
	} else if previous, ok := partial["clips"].(map[string]any); ok && len(previous) > 0 {
		warn(ctx, job, fmt.Sprintf(
			"影片來源版本或轉錄語言／服務設定已變更，捨棄 %d 段舊片段並重新轉錄。", len(previous)))
	}
	if len(clips) == 0 {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"transcription_partial": map[string]any{"metadata": metadata, "clips": map[string]any{}},
		}); err != nil {
			return err
		}
	}
	completed := map[int]speech.ClipResult{}
	for key, value := range clips {
		index, err := strconv.Atoi(key)
		if err != nil {
			continue
		}
		entry, _ := value.(map[string]any)
		if entry == nil {
			continue
		}
		segments, _ := entry["segments"].([]any)
		completed[index] = speech.ClipResult{Segments: segments, Detected: textValue(entry["detected"])}
	}
	saveClip := func(index int, start, end float64, result speech.ClipResult) {
		clips[strconv.Itoa(index)] = map[string]any{
			"segments": result.Segments, "detected": result.Detected,
		}
		copied := map[string]any{}
		for key, value := range clips {
			copied[key] = value
		}
		_, _ = job.SaveCheckpoint(ctx, map[string]any{
			"transcription_partial": map[string]any{"metadata": metadata, "clips": copied},
		})
	}
	logRetry := func(index int, start, end float64, attempt int, failure error, delay time.Duration) {
		warn(ctx, job, fmt.Sprintf(
			"第 %d 段音訊（%.1f–%.1f 秒）轉錄失敗；第 %d 次額外重試將於 %g 秒後進行。錯誤：%v",
			index+1, start, end, attempt, delay.Seconds(), failure))
	}
	dir, cleanup, err := s.jobTempDir("vidora-job-transcribe-")
	if err != nil {
		return err
	}
	defer cleanup()
	suffix := filepath.Ext(textValue(video["filename"]))
	if suffix == "" {
		suffix = ".mp4"
	}
	mediaPath := filepath.Join(dir, "source"+strings.ToLower(suffix))
	if err := s.mediaStorage().DownloadTo(textValue(video["media_key"]), mediaPath); err != nil {
		return err
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	retryCount, retryDelay := s.transcriptionRetrySettings()
	segments, detected, err := speech.TranscribeVideo(speech.TranscribeDeps{
		Duration: func() (float64, error) {
			return float64(numberOf(video["duration_ms"])) / 1000, nil
		},
		Ranges: func(duration float64) ([]speech.Range, error) {
			return speech.SpeechRanges(ctx, mediaPath, duration, s.getenv)
		},
		Extract: func(index int, start, end float64) (string, error) {
			path := filepath.Join(dir, fmt.Sprintf("clip-%d.wav", index))
			if err := speech.ExtractClip(ctx, mediaPath, path, start, end); err != nil {
				return "", err
			}
			return path, nil
		},
		Transcribe: func(path, language string) (any, error) {
			attribution, _ := usage.NewContext(ownerOrEmpty(jobOwner(job)), "transcribe", job.VideoID, job.JobID, "", "", false)
			return s.transcribeAudioTracked(ctx, attribution, provider, path, language, func(candidate ai.Provider, response map[string]any) {
				body, err := json.Marshal(response)
				if err != nil {
					return
				}
				job.Diagnostic(ctx, fmt.Sprintf("MAI 回應內容（%s）：%s", candidate.Model, body))
			})
		},
		Getenv: s.getenv,
	}, speech.TranscribeOptions{
		Language:       request.Code,
		Candidates:     len(request.CandidateCodes) > 0,
		MaxRetries:     retryCount,
		RetryDelay:     retryDelay,
		CompletedClips: completed,
		OnProgress:     reportProgress,
		OnClipComplete: saveClip,
		OnClipRetry:    logRetry,
		CheckCancelled: func() error { return job.Check(ctx) },
	})
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		return errors.New("沒有偵測到可轉錄的語音。")
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	if request.Code == "" {
		if _, err := s.store.RecordDetectedLanguage(ctx, job.VideoID, detected, jobSubtitleLease(job)); err != nil {
			return err
		}
		if request.Verify && detected != "" && !containsString(request.CandidateCodes, detected) {
			warn(ctx, job, fmt.Sprintf(
				"偵測到的語言（%s）不在候選清單內，字幕仍以實際偵測結果產生。", detected))
		}
	}
	// Keep semantic units independent of the viewer's font and line width.
	// Sentence boundaries and a defensive upper bound still apply to long ASR runs.
	split, _ := captions.SentenceSplit(mapsOf(segments), nil, captions.SplitBudget{SourceWidth: captions.MaxSplitWidth, TranslationWidth: captions.MaxSplitWidth})
	saved, err := s.store.ReplaceSegments(ctx, job.VideoID, split, jobOwner(job), nil, jobSubtitleLease(job))
	if err != nil {
		return err
	}
	if saved == nil {
		return errors.New("影片已不存在。")
	}
	if err := s.applyJobCorrections(ctx, job); err != nil {
		return err
	}
	refreshed, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if _, err := job.DropCheckpoint(ctx, "translate", "translated_batches", "translated_through_id", "assets",
		"automatic_chapters", "automatic_chapters_source", "automatic_chapters_skipped",
		"chapters_revision"); err != nil {
		return err
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{
		"transcribe":             true,
		"transcription_language": detected,
		"subtitle_revision":      numberOf(refreshed["current_subtitle_revision"]),
	}); err != nil {
		return err
	}
	if _, err := job.DropCheckpoint(ctx, "transcription_partial"); err != nil {
		return err
	}
	return report(ctx, job, "轉錄完成", progressOf(48), fmt.Sprintf("已產生 %d 段字幕。", len(saved)))
}

// metadataMatches reports whether a saved partial transcription describes the
// same source version, language and provider as this run.
func metadataMatches(saved any, wanted map[string]any) bool {
	existing, ok := saved.(map[string]any)
	if !ok || existing == nil {
		return false
	}
	left, err := json.Marshal(existing)
	if err != nil {
		return false
	}
	right, err := json.Marshal(wanted)
	if err != nil {
		return false
	}
	return string(left) == string(right)
}

// providerSignature fingerprints the transcription service so a settings change
// invalidates the cached clips. The 備援 chain is part of the fingerprint: clips
// produced through failover belong to that exact binding.
func providerSignature(provider ai.Provider) string {
	hasher := sha256.New()
	chain := make([]map[string]string, 0, 1+len(provider.Fallbacks))
	for _, candidate := range provider.Chain() {
		chain = append(chain, map[string]string{
			"base_url": candidate.BaseURL, "model": candidate.Model,
			"protocol": candidate.Protocol, "service_id": candidate.ServiceID,
		})
	}
	payload, _ := json.Marshal(chain)
	hasher.Write(payload)
	return hex.EncodeToString(hasher.Sum(nil))
}

// transcriptionRetrySettings is admin.transcription_retry_settings.
func (s *Server) transcriptionRetrySettings() (int, time.Duration) {
	count := 2
	if raw := strings.TrimSpace(s.environment["VIDORA_TRANSCRIPTION_RETRY_COUNT"]); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 0 {
			count = parsed
		}
	}
	delay := 5 * time.Second
	if raw := strings.TrimSpace(s.environment["VIDORA_TRANSCRIPTION_RETRY_DELAY_SECONDS"]); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 0 {
			delay = time.Duration(parsed * float64(time.Second))
		}
	}
	return count, delay
}

func jobSubtitleLease(job *jobs.Context) store.SubtitleWriteLease {
	return store.SubtitleWriteLease{JobID: job.JobID, Owner: job.LeaseOwner}
}

// applyJobCorrections is _apply_corrections.
func (s *Server) applyJobCorrections(ctx context.Context, job *jobs.Context) error {
	rules, err := s.store.ResolveCorrections(ctx, textOf(job.Job["owner"]), job.Params["corrections"])
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		return nil
	}
	converted := make([]any, 0, len(rules))
	for _, rule := range rules {
		converted = append(converted, rule)
	}
	result, err := s.store.ApplyCorrectionRules(ctx, job.VideoID, converted, jobOwner(job), jobSubtitleLease(job))
	if err != nil {
		return err
	}
	if result == nil {
		return errors.New("影片已不存在。")
	}
	if numberOf(result["changed"]) != 0 {
		snapshot, _ := job.Params["corrections"].(map[string]any)
		note(ctx, job, fmt.Sprintf("轉錄校正詞庫 r%d：%s（未校正的原文已保留為字幕版本）",
			numberOf(snapshot["revision"]), textValue(result["summary"])))
	} else {
		note(ctx, job, "轉錄校正詞庫：沒有符合規則的原文。")
	}
	return nil
}

// segmentsDigest is _segments_digest: the fingerprint a batch was produced from.
func segmentsDigest(segments []map[string]any) string {
	hasher := sha256.New()
	for _, segment := range segments {
		hasher.Write([]byte(fmt.Sprintf("%d\x1f%s\x1e",
			int64(numberOf(segment["id"])), textValue(segment["source_text"]))))
	}
	return hex.EncodeToString(hasher.Sum(nil))[:32]
}

// correctionTheme is _correction_theme.
func correctionTheme(job *jobs.Context, video map[string]any) string {
	payload, _ := job.Params["ai_correction"].(map[string]any)
	if theme := strings.TrimSpace(textValue(payload["theme"])); theme != "" {
		return clipText(theme, 200)
	}
	parts := []string{}
	translated := collapseSpaces(textValue(video["translated_title"]))
	title := collapseSpaces(textValue(video["title"]))
	if translated != "" {
		parts = append(parts, translated)
	}
	if title != "" && title != translated {
		parts = append(parts, title)
	}
	return clipText(strings.Join(parts, "，"), 200)
}

// correctionLanguage is _correction_language.
func correctionLanguage(language string) string {
	labels := []string{}
	for _, code := range strings.Split(language, ",") {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		label := store.LabelForCode(code)
		if label == "" {
			label = code
		}
		if !containsString(labels, label) {
			labels = append(labels, label)
		}
	}
	if len(labels) == 0 {
		return "未指定，依逐字稿實際語言校正"
	}
	return strings.Join(labels, "、")
}

// jobStepAICorrect is _job_step_ai_correct.
func (s *Server) jobStepAICorrect(ctx context.Context, job *jobs.Context) error {
	standalone := job.Kind == "ai_correct"
	if checkpointBool(job, "ai_correction_done") {
		return nil
	}
	low, high := jobStepWindows["ai_correct"][0], jobStepWindows["ai_correct"][1]
	if standalone {
		low, high = 0, 100
	}
	provider, err := s.chatProvider(ctx)
	if err != nil {
		return err
	}
	if !ai.HasAPIKey(provider) {
		if standalone {
			return fmt.Errorf("尚未設定 %s。", ai.ChatKeyHint)
		}
		if job.Kind == "transcribe" {
			if _, err := job.SaveCheckpoint(ctx, map[string]any{
				"ai_correction_done": true, "ai_correction_skipped": "no_chat_provider",
			}); err != nil {
				return err
			}
			note(ctx, job, "轉錄已完成；未設定對話 AI，略過 AI 轉錄校正。")
			return nil
		}
		return fmt.Errorf("尚未設定 %s。", ai.ChatKeyHint)
	}
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		if standalone {
			return errors.New("沒有可校正的字幕。")
		}
		_, err := job.SaveCheckpoint(ctx, map[string]any{
			"ai_correction_done": true, "ai_correction_skipped": "no_subtitles",
		})
		return err
	}
	payload, _ := job.Params["ai_correction"].(map[string]any)
	passes := ai.CorrectionPasses(s.environment, payload["passes"])
	if passes <= 0 {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"ai_correction_done": true, "ai_correction_skipped": "disabled",
		}); err != nil {
			return err
		}
		return report(ctx, job, "AI 轉錄校正", progressOf(high), "本工作未啟用 AI 轉錄校正，直接沿用目前字幕。")
	}
	if err := job.UseStage(ctx, store.StageAICorrect); err != nil {
		return err
	}
	theme := correctionTheme(job, video)
	rules, err := s.store.ResolveCorrections(ctx, textOf(job.Job["owner"]), job.Params["corrections"])
	if err != nil {
		return err
	}
	language := correctionLanguage(job.Language)
	originals := map[int64]string{}
	for _, segment := range segments {
		originals[int64(numberOf(segment["id"]))] = textValue(segment["source_text"])
	}
	digest := segmentsDigest(segments)
	revision := int64(numberOf(video["current_subtitle_revision"]))
	state, _ := job.Checkpoint["ai_correction_state"].(map[string]any)
	if state == nil || textOf(state["digest"]) != digest ||
		int64(numberOf(state["revision"])) != revision || int(numberOf(state["passes"])) != passes {
		if state != nil {
			warn(ctx, job, "字幕已在其他流程改寫，AI 轉錄校正從第一層重新開始。")
		}
		texts := map[string]any{}
		for _, segment := range segments {
			texts[strconv.FormatInt(int64(numberOf(segment["id"])), 10)] = textValue(segment["source_text"])
		}
		state = map[string]any{
			"done": 0, "digest": digest, "revision": revision, "passes": passes, "texts": texts,
		}
	} else {
		texts := map[string]any{}
		if existing, ok := state["texts"].(map[string]any); ok {
			for key, value := range existing {
				texts[key] = textValue(value)
			}
		}
		state = map[string]any{
			"done": numberOf(state["done"]), "digest": digest, "revision": revision,
			"passes": passes, "texts": texts,
		}
	}
	textsOf := func() map[string]any {
		value, _ := state["texts"].(map[string]any)
		return value
	}
	batches := [][]map[string]any{}
	for index := 0; index < len(segments); index += ai.CorrectionBatch {
		end := index + ai.CorrectionBatch
		if end > len(segments) {
			end = len(segments)
		}
		batches = append(batches, segments[index:end])
	}
	totalBatches := passes * len(batches)
	if totalBatches < 1 {
		totalBatches = 1
	}
	done := int(numberOf(state["done"]))
	var startProgress *int
	if done == 0 {
		startProgress = progressOf(low)
	}
	if err := report(ctx, job, "AI 轉錄校正", startProgress, "開始以 AI 多層校正原文。"); err != nil {
		return err
	}
	complete := s.jobCompleteForJob(ctx, provider, job, "ai_correct")
	for passIndex := 1; passIndex <= passes; passIndex++ {
		review := passIndex > 1
		for offset, batch := range batches {
			batchIndex := (passIndex-1)*len(batches) + offset
			if batchIndex < done {
				continue
			}
			if err := job.Check(ctx); err != nil {
				return err
			}
			items := []ai.CorrectionItem{}
			for _, segment := range batch {
				key := strconv.FormatInt(int64(numberOf(segment["id"])), 10)
				text := textValue(textsOf()[key])
				if text == "" {
					text = originals[int64(numberOf(segment["id"]))]
				}
				if strings.TrimSpace(text) == "" {
					continue
				}
				items = append(items, ai.CorrectionItem{ID: int(int64(numberOf(segment["id"]))), Text: text})
			}
			previous := ""
			accepted := map[int]string{}
			corrected := []ai.CorrectionItem{}
			if len(items) > 0 {
				start := offset*ai.CorrectionBatch - 4
				if start < 0 {
					start = 0
				}
				precedent := segments[start : offset*ai.CorrectionBatch]
				parts := []string{}
				for _, segment := range precedent {
					parts = append(parts, textValue(textsOf()[strconv.FormatInt(int64(numberOf(segment["id"])), 10)]))
				}
				previous = strings.TrimSpace(strings.Join(parts, " "))
				request := ai.CorrectionRequest{
					Dictionary: correctionTerms(rules), Terms: ai.GlossaryTerms(job.Glossary), Theme: theme,
					Language: language, PrecedingContext: previous,
				}
				request.Evidence = map[int]ai.CorrectionEvidence{}
				rawAt := func(i int) string {
					if i < 0 || i >= len(segments) {
						return ""
					}
					return originals[numberOf(segments[i]["id"])]
				}
				for i, row := range batch {
					id := numberOf(row["id"])
					pos := offset*ai.CorrectionBatch + i
					request.Evidence[int(id)] = ai.CorrectionEvidence{StartMS: numberOf(row["start_ms"]), EndMS: numberOf(row["end_ms"]), Raw: originals[id], Before: rawAt(pos - 1), After: rawAt(pos + 1)}
				}
				end := offset*ai.CorrectionBatch + len(batch)
				for _, row := range segments[end:min(end+3, len(segments))] {
					request.FollowingContext += originals[numberOf(row["id"])] + " "
				}
				if review {
					reviewOriginals := map[int]string{}
					for _, item := range items {
						reviewOriginals[item.ID] = originals[int64(item.ID)]
					}
					request.Originals = reviewOriginals
				}
				corrected, err = correctTranscriptBatch(ctx, complete, items, request,
					func(attempt, replyRunes int, retryErr error) {
						warn(ctx, job, correctRetryMessage(batchIndex+1, totalBatches, attempt, replyRunes, retryErr))
					},
					func(leftSize, rightSize int) {
						warn(ctx, job, correctSplitMessage(batchIndex+1, totalBatches, leftSize, rightSize))
					})
				if err != nil {
					// Correction only polishes the transcript: a batch the model
					// still answers unusably after its retries and split keeps
					// its current text instead of failing the whole job.
					var format *ai.TranscriptCorrectionFormatError
					if !errors.As(err, &format) || ctx.Err() != nil {
						return err
					}
					corrected = nil
					warn(ctx, job, correctSkipMessage(batchIndex+1, totalBatches, err))
				}
				if err := job.Check(ctx); err != nil {
					return err
				}
				var stats ai.ReviewStats
				accepted, stats = ai.CheckCorrections(complete, corrected, request, checkpointBool(job, "repair_corrections"))
				if stats.Flagged > 0 {
					job.Warn(ctx, fmt.Sprintf("校正第 %d 批標記 %d 段，補修 %d 段，沿用前稿 %d 段。原因 %v。", batchIndex+1, stats.Flagged, stats.Repaired, stats.Flagged-stats.Repaired, stats.Reasons))
				}
			}
			for _, segment := range batch {
				id := numberOf(segment["id"])
				key := strconv.FormatInt(id, 10)
				if text, ok := accepted[int(id)]; ok {
					textsOf()[key] = text
				} else if strings.TrimSpace(textValue(textsOf()[key])) == "" {
					textsOf()[key] = originals[id]
				}
			}
			state["done"] = batchIndex + 1
			done = batchIndex + 1
			if _, err := job.SaveCheckpoint(ctx, map[string]any{"ai_correction_state": state}); err != nil {
				return err
			}
			if err := report(ctx, job, "AI 轉錄校正",
				progressOf(low+(high-low)*done/totalBatches),
				fmt.Sprintf("第 %d 層校正：已完成第 %d/%d 批。", passIndex, done, totalBatches)); err != nil {
				return err
			}
		}
	}
	updates := []any{}
	for _, segment := range segments {
		key := strconv.FormatInt(int64(numberOf(segment["id"])), 10)
		text := textValue(textsOf()[key])
		if strings.TrimSpace(text) == "" {
			continue
		}
		if text == originals[int64(numberOf(segment["id"]))] {
			continue
		}
		updates = append(updates, []any{int64(numberOf(segment["id"])), text})
	}
	converted := map[string]string{}
	for id, text := range originals {
		converted[strconv.FormatInt(id, 10)] = text
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	result, err := s.store.ApplyAITranscriptCorrection(ctx, job.VideoID, updates, jobOwner(job),
		converted, "ai_correct", jobSubtitleLease(job))
	if err != nil {
		return err
	}
	if result == nil {
		return errors.New("影片已不存在。")
	}
	revised, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	newRevision := int64(numberOf(revised["current_subtitle_revision"]))
	var doneNote string
	if numberOf(result["changed"]) != 0 {
		doneNote = fmt.Sprintf("AI 轉錄校正完成：修正 %d 段原文，未校正的原文已保留為字幕版本 r%d。",
			numberOf(result["changed"]), newRevision-1)
	} else {
		doneNote = "AI 轉錄校正完成：沒有需要修改的原文。"
	}
	// Persisted before clearing the state, so a restart never recharges a
	// correction that was already merged into the live subtitles.
	if _, err := job.SaveCheckpoint(ctx, map[string]any{
		"ai_correction_done": true, "ai_correction_skipped": "",
		"subtitle_revision": newRevision,
	}); err != nil {
		return err
	}
	if _, err := job.DropCheckpoint(ctx, "ai_correction_state"); err != nil {
		return err
	}
	return report(ctx, job, "AI 轉錄校正", progressOf(high), doneNote)
}

// jobStepTranslate is _job_step_translate. The default scope retranslates
// every batch; the "missing" scope (the transcribe job and the automatic fill)
// only translates the segments that still have no translation. A segment the
// model cannot translate after every retry is skipped instead of failing the
// job, and a full pass ends with one fill sweep over whatever is still missing.
func (s *Server) jobStepTranslate(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "translate") {
		return nil
	}
	provider, err := s.chatProvider(ctx)
	if err != nil {
		return err
	}
	if !ai.HasAPIKey(provider) {
		if job.Kind == "transcribe" {
			if _, err := job.SaveCheckpoint(ctx, map[string]any{
				"translate": true, "translate_skipped": "no_chat_provider",
			}); err != nil {
				return err
			}
			note(ctx, job, "轉錄已完成；未設定對話 AI，略過翻譯。")
			return nil
		}
		return fmt.Errorf("尚未設定 %s。", ai.ChatKeyHint)
	}
	low, high := jobStepWindows["translate"][0], jobStepWindows["translate"][1]
	if translateScope(job) == translateScopeMissing {
		if job.Kind == "translate" {
			low, high = 0, 100
		}
		if err := s.fillMissingTranslations(ctx, job, provider, low, high, false); err != nil {
			return err
		}
	} else {
		if err := s.translateAllBatches(ctx, job, provider, low, high); err != nil {
			return err
		}
		if err := s.fillMissingTranslations(ctx, job, provider, high, high, true); err != nil {
			return err
		}
	}
	if rows, readErr := s.store.ListSegments(ctx, job.VideoID, jobOwner(job)); readErr == nil {
		if cues, cueErr := s.store.ListTranslationCues(ctx, job.VideoID, jobOwner(job)); cueErr == nil {
			video, _ := s.jobVideo(ctx, job, false)
			stats := captions.MeasureReading(rows, cues, captions.BudgetFromSettings(settingsOf(video)))
			job.Note(ctx, fmt.Sprintf("雙語排版共 %d 段，短於一秒 %d 段，超過七秒 %d 段，超出閱讀速度 %d 段。短答及快速語音保留原音同步。", stats.Total, stats.Short, stats.Long, stats.Fast))
		}
	}
	_, err = job.SaveCheckpoint(ctx, map[string]any{"translate": true})
	return err
}

// translateAllBatches checkpoints the last source of each completed write.
// Live multi-source cues can change the write sizes without moving that cursor.
func (s *Server) translateAllBatches(ctx context.Context, job *jobs.Context, provider ai.Provider, low, high int) error {
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	revision := int64(numberOf(video["current_subtitle_revision"]))
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		return errors.New("沒有可翻譯的字幕。")
	}
	existing, err := s.store.ListTranslationCues(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	language := translationLanguage(video, job)
	units := subtitleTranslationUnits(segments, language, nil)
	digest := segmentsDigest(segments)
	cursor := numberOf(job.Checkpoint["translated_through_id"])
	resumeFrom := 0
	if cursor != 0 && textOf(job.Checkpoint["segments_digest"]) == digest &&
		numberOf(job.Checkpoint["subtitle_revision"]) == revision &&
		textValue(job.Checkpoint["translation_language"]) == language {
		for i, unit := range units {
			if last := unit.sources[len(unit.sources)-1]; numberOf(last["id"]) == cursor {
				resumeFrom = i + 1
				break
			}
		}
	}
	if resumeFrom == 0 {
		if cursor != 0 || checkpointInt(job, "translated_batches", 0) != 0 {
			warn(ctx, job, "字幕已在其他流程改寫，翻譯從第一個批次重新開始。")
		}
		if _, err := job.DropCheckpoint(ctx, "translate", "translated_batches", "translated_through_id", "assets",
			"automatic_chapters", "automatic_chapters_source", "automatic_chapters_skipped",
			"chapters_revision"); err != nil {
			return err
		}
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{
		"segments_digest": digest, "subtitle_revision": revision, "translation_language": language,
	}); err != nil {
		return err
	}
	if resumeFrom != 0 {
		if err := report(ctx, job, "翻譯字幕", progressOf(low+(high-low)*resumeFrom/len(units)),
			"從上次完成的字幕接續翻譯。"); err != nil {
			return err
		}
	}
	remaining := units[resumeFrom:]
	boundaries := translationBatchBoundaries(remaining, existing)
	complete := s.jobCompleteForJob(ctx, provider, job, "translate")
	terms := ai.VideoTerms(segments, ai.GlossaryTerms(job.Glossary))
	start := 0
	var progress translationBatchProgress
	for index, end := range boundaries {
		batch := remaining[start:end]
		var translated, unresolved []map[string]any
		var batchErr error
		for offset := 0; offset < len(batch); offset += transcriptBatchSize {
			if err := job.Check(ctx); err != nil {
				return err
			}
			chunkEnd := min(len(batch), offset+transcriptBatchSize)
			input, preceding := translationInputs(batch[offset:chunkEnd], segments)
			outcome, err := translateBackgroundBatch(ctx, job, complete, input, terms, preceding, index+1, len(boundaries))
			if err != nil && jobStopError(ctx, err) {
				return err
			}
			translated = append(translated, outcome.translated...)
			unresolved = append(unresolved, outcome.unresolved...)
			batchErr = err
			if batchErr == nil {
				batchErr = progress.observe(outcome)
			}
			if batchErr != nil {
				// A live cue may link an answered source to a pending one.
				for _, unit := range batch[chunkEnd:] {
					unresolved = append(unresolved, unit.input)
				}
				break
			}
		}
		translated, unresolved = protectIncompleteTranslations(batch, existing, translated, unresolved)
		saved, err := s.saveTranslatedBatch(ctx, job, batch, translated, &revision)
		if err != nil {
			return err
		}
		translateBatchProblems(ctx, job, "翻譯", index+1, len(boundaries), batch, unresolved, saved, batchErr == nil)
		if batchErr != nil {
			if saved && len(translated) > 0 {
				if _, err := job.SaveCheckpoint(ctx, map[string]any{"subtitle_revision": revision}); err != nil {
					return err
				}
			}
			return batchErr
		}
		if !saved {
			return nil
		}
		if len(translated) > 0 {
			last := batch[len(batch)-1].sources
			if _, err := job.SaveCheckpoint(ctx, map[string]any{
				"translated_through_id": numberOf(last[len(last)-1]["id"]), "subtitle_revision": revision,
			}); err != nil {
				return err
			}
		}
		if err := report(ctx, job, "翻譯字幕", progressOf(low+(high-low)*(resumeFrom+end)/len(units)),
			fmt.Sprintf("已完成第 %d／%d 批翻譯。", index+1, len(boundaries))); err != nil {
			return err
		}
		start = end
	}
	if resumeFrom == 0 {
		return progress.noTranslationsError()
	}
	return nil
}

// jobStepTranslatePreview is _job_step_translate_preview: build a full candidate
// without touching the live subtitle data.
func (s *Server) jobStepTranslatePreview(ctx context.Context, job *jobs.Context) error {
	if previewID := textOf(job.Checkpoint["translation_preview_id"]); previewID != "" {
		existing, err := s.store.GetTranslationPreview(ctx, job.VideoID, previewID, jobOwner(job))
		if err != nil {
			return err
		}
		if existing != nil && !existing.Stale {
			return nil
		}
		if existing != nil && existing.Stale {
			return errors.New("字幕修訂已變更，請重新啟動候選翻譯；沒有字幕被覆蓋。")
		}
		if _, err := job.DropCheckpoint(ctx, "translation_preview_id", "base_subtitle_revision"); err != nil {
			return err
		}
	}
	provider, err := s.requireAI(ctx, "產生候選字幕翻譯")
	if err != nil {
		return err
	}
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	revision := int64(numberOf(video["current_subtitle_revision"]))
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		return errors.New("沒有可翻譯的字幕。")
	}
	digest := segmentsDigest(segments)
	units := subtitleTranslationUnits(segments, translationLanguage(video, job), nil)
	total := (len(units) + transcriptBatchSize - 1) / transcriptBatchSize
	complete := s.jobCompleteForJob(ctx, provider, job, "translate_preview")
	terms := ai.VideoTerms(segments, ai.GlossaryTerms(job.Glossary))
	translations := []store.TranslationText{}
	cues := []any{}
	if err := report(ctx, job, "產生候選翻譯", progressOf(1), "開始產生候選譯文；目前字幕不會變更。"); err != nil {
		return err
	}
	for index := 0; index < total; index++ {
		if err := job.Check(ctx); err != nil {
			return err
		}
		offset := index * transcriptBatchSize
		batch := units[offset:min(len(units), offset+transcriptBatchSize)]
		input, preceding := translationInputs(batch, segments)
		translated, err := translateCueBatch(ctx, complete, input, terms, preceding, func(attempt, replyRunes int, retryErr error) {
			warn(ctx, job, translateRetryMessage(index+1, total, attempt, replyRunes, retryErr))
		}, func(leftSize, rightSize int) {
			warn(ctx, job, translateSplitMessage(index+1, total, leftSize, rightSize))
		})
		if err != nil {
			return err
		}
		translated, err = reviewTranslations(ctx, job, complete, input, translated, terms)
		if err != nil {
			return err
		}
		if len(translated) != len(batch) {
			return errors.New("翻譯結果不完整，候選譯文未套用。")
		}
		batchTranslations, batchCues, _ := translationWrites(batch, translated)
		translations = append(translations, batchTranslations...)
		cues = append(cues, batchCues...)
		if err := report(ctx, job, "產生候選翻譯", progressOf(85*(index+1)/total),
			fmt.Sprintf("已完成第 %d／%d 批；目前字幕仍保持不變。", index+1, total)); err != nil {
			return err
		}
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	preview, err := s.store.SaveTranslationPreview(ctx, job.VideoID, translations, cues, jobOwner(job), revision, digest)
	if err != nil {
		return err
	}
	if preview == nil {
		return errors.New("影片已不存在，候選譯文未儲存。")
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{
		"translation_preview_id": preview.ID, "base_subtitle_revision": revision,
	}); err != nil {
		return err
	}
	return report(ctx, job, "候選翻譯已就緒", progressOf(100), "請檢視候選譯文，再決定是否套用。")
}

// jobStepAssets is _job_step_assets.
func (s *Server) jobStepAssets(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "assets") {
		return nil
	}
	provider, err := s.requireAI(ctx, "生成簡介與摘要")
	if err != nil {
		return err
	}
	s.translateVideoTitle(ctx, job, provider)
	low, high := jobStepWindows["assets"][0], jobStepWindows["assets"][1]
	if job.Kind == "pipeline" {
		low, high = pipelineSummaryWindow[0], pipelineSummaryWindow[1]
	}
	if err := report(ctx, job, "生成簡介與摘要", progressOf(low), "開始生成簡介與摘要。"); err != nil {
		return err
	}
	refreshed, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if refreshed == nil {
		return errors.New("影片已不存在。")
	}
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		return errors.New("沒有字幕資料，無法生成簡介與摘要。")
	}
	noteChunk := func(index, total int) {
		if total <= 1 {
			return
		}
		_, _ = job.Report(ctx, "分段整理逐字稿", progressOf(low+(high-low)*(index-1)/total),
			fmt.Sprintf("已完成第 %d／%d 段逐字稿整理。", index, total))
	}
	rows, index, err := s.readingEvidence(ctx, job.VideoID, jobOwner(job), segments)
	if err != nil {
		return err
	}
	complete := s.jobCompleteForJob(ctx, provider, job, "assets")
	checked := func(messages []ai.Message, jsonMode bool) (string, error) {
		if err := job.Check(ctx); err != nil {
			return "", err
		}
		return complete(messages, jsonMode)
	}
	var stats ai.ReadingStats
	var assets map[string]string
	if _, pinned := job.Params["review_rounds"]; pinned {
		assets, err = ai.GenerateReadingWithStats(checked, rows, noteChunk, index, reviewRounds(job), &stats)
	} else {
		assets, err = ai.GenerateLegacyReading(checked, rows, noteChunk, index, &stats)
	}
	message := fmt.Sprintf("閱讀內容完成 %d 輪複審，累計標記 %d 欄，補修 %d 欄。%s", stats.Completed, stats.Flagged, stats.Repaired, stats.Reason)
	if stats.Flagged > stats.Repaired || err != nil {
		job.Warn(ctx, message)
	} else {
		job.Note(ctx, message)
	}
	if err != nil {
		if assets == nil || jobStopError(ctx, err) {
			return err
		}
		job.Warn(ctx, "摘要複審未完成，未通過的欄位沿用先前已核對的版本。")
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	converted := map[string]any{}
	for key, value := range assets {
		converted[key] = value
	}
	revision := int64(numberOf(refreshed["current_subtitle_revision"]))
	saved, err := s.store.SaveReadingAssets(ctx, job.VideoID, converted, jobOwner(job), &revision, provider.Model)
	if err != nil {
		return err
	}
	if saved == nil {
		return errors.New("影片已不存在。")
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{"assets": true}); err != nil {
		return err
	}
	return report(ctx, job, "處理完成", progressOf(high), fmt.Sprintf("已生成 %d 份閱讀素材。", len(saved)))
}

// jobStepRender is _job_step_render: write a subtitle video and keep it as a
// downloadable asset.
func (s *Server) jobStepRender(ctx context.Context, job *jobs.Context) error {
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	if textValue(video["media_key"]) == "" {
		return errors.New("請先上傳影片檔案。")
	}
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		return errors.New("請先匯入或轉錄字幕。")
	}
	extension := strings.ToLower(filepath.Ext(textValue(video["filename"])))
	if _, ok := embedCodecsByContainer[extension]; !ok {
		return errors.New(messageRenderBadContainer)
	}
	subtitleFormat := strings.ToLower(textValue(job.Params["subtitle_format"]))
	if subtitleFormat == "" {
		subtitleFormat = "srt"
	}
	language := strings.ToLower(textValue(job.Params["language"]))
	if language == "" {
		language = "bilingual"
	}
	if _, err := s.pinnedJobLayout(ctx, job.VideoID, textOf(job.Job["owner"]), job.Params); err != nil {
		return err
	}
	if !embedFormatSet[subtitleFormat] {
		return errors.New(messageRenderBadFormat)
	}
	if !embedLanguages[language] {
		return errors.New(messageRenderBadLanguage)
	}
	if extension != ".mkv" && subtitleFormat != "srt" {
		return errors.New(messageRenderFormatContainer)
	}
	if !speech.HasFFmpeg() {
		return errors.New(messageOutputNeedsFFmpeg)
	}
	if err := report(ctx, job, "輸出字幕影片", progressOf(10), "開始將字幕寫入影片副本。"); err != nil {
		return err
	}
	dir, cleanup, err := s.jobTempDir("vidora-export-")
	if err != nil {
		return err
	}
	defer cleanup()
	source := filepath.Join(dir, "source"+extension)
	subtitle := filepath.Join(dir, "captions."+subtitleFormat)
	output := filepath.Join(dir, "export"+extension)
	if err := s.mediaStorage().DownloadTo(textValue(video["media_key"]), source); err != nil {
		return err
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	translationCues := translationCuesOf(video)
	// Every rendered subtitle is one sentence per cue, even for subtitles that
	// were stored before sentence segmentation existed.
	rendered := captions.ExportTrack(segments, subtitleFormat, language, translationCues, settingsOf(video))
	if err := os.WriteFile(subtitle, []byte(rendered), 0o644); err != nil {
		return err
	}
	codec := embedCodecFor(textValue(video["filename"]), subtitleFormat)
	if err := muxSubtitles(ctx, source, subtitle, output, codec, language, subtitleFormat,
		numberOf(video["duration_ms"])); err != nil {
		return err
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	label := embedLanguageLabel(language)
	info, err := os.Stat(output)
	if err != nil {
		return err
	}
	filename := safeFilename(textValue(video["title"])) + "（字幕·" + label + "）" + extension
	key, err := media.NewKey(job.VideoID, filepath.Base("export"+extension))
	if err != nil {
		return err
	}
	mediaType := textValue(video["media_type"])
	if mediaType == "" {
		mediaType = "video/mp4"
	}
	asset, err := s.store.AddMediaAsset(ctx, store.MediaAssetInput{
		VideoID: job.VideoID, StorageKey: "export/" + key, Purpose: "export",
		MimeType: mediaType, SizeBytes: info.Size(),
		DurationMs: numberOf(video["duration_ms"]), Codec: codec, Owner: jobOwner(job),
	})
	if err != nil {
		return err
	}
	if asset == nil {
		return errors.New("影片已不存在。")
	}
	if _, err := s.mediaStorage().Save(textValue(asset["storage_key"]), output, mediaType); err != nil {
		return errors.New("無法儲存輸出檔案。")
	}
	assetID := textValue(asset["id"])
	if _, err := job.MarkResult(ctx, &assetID); err != nil {
		return err
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{"render": true, "export_asset": assetID}); err != nil {
		return err
	}
	return report(ctx, job, "輸出完成", progressOf(100), fmt.Sprintf("已產生「%s」。", filename))
}

// muxSubtitles is the ffmpeg invocation that writes a subtitle track into a copy
// of the source video. The source is never modified.
func muxSubtitles(ctx context.Context, source, subtitle, output, codec, language, format string,
	durationMS int64) error {
	timeout := 120 * time.Second
	if scaled := time.Duration(durationMS/1000*2) * time.Second; scaled > timeout {
		timeout = scaled
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(runCtx, "ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", source, "-i", subtitle,
		"-map", "0", "-map", "1:0", "-c", "copy",
		"-c:s", codec,
		"-metadata:s:s:0", "language=und",
		"-metadata:s:s:0", fmt.Sprintf("title=Vidora %s captions (%s)", language, format),
		output)
	output_ := &strings.Builder{}
	command.Stdout = output_
	command.Stderr = output_
	if err := command.Run(); err != nil {
		return fmt.Errorf("FFmpeg 無法寫入字幕：%s", muxDetail(output_.String(), source, subtitle, output))
	}
	if _, err := os.Stat(output); err != nil {
		return fmt.Errorf("FFmpeg 無法寫入字幕：%s", muxDetail(output_.String(), source, subtitle, output))
	}
	return nil
}

// muxDetail keeps the tail of the FFmpeg output with server-side paths
// scrubbed, like the audio export's detail handling: a viewer must never see
// /.../vidora-embed-* temp paths.
func muxDetail(raw, source, subtitle, output string) string {
	detail := strings.ReplaceAll(raw, source, "影片檔")
	detail = strings.ReplaceAll(detail, subtitle, "字幕檔")
	detail = strings.ReplaceAll(detail, output, "輸出檔")
	return tailOfText(detail, 500)
}

// tailOfText keeps the last limit runes, like Python's text[-limit:] (a
// character slice): a byte cut can start mid-rune and garble the message
// with invalid UTF-8.
func tailOfText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[len(runes)-limit:])
}

// jobStepEmbed is _job_step_embed: render a caption video copy as its own video.
func (s *Server) jobStepEmbed(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "embed") {
		return nil
	}
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	if textValue(video["media_key"]) == "" {
		return errors.New("請先上傳影片檔案。")
	}
	subtitleFormat := strings.ToLower(textValue(job.Params["subtitle_format"]))
	if subtitleFormat == "" {
		subtitleFormat = "srt"
	}
	language := strings.ToLower(textValue(job.Params["language"]))
	if language == "" {
		language = "bilingual"
	}
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	status, message := embedProblem(textValue(video["filename"]), len(segments) > 0, subtitleFormat, language)
	if status != 0 {
		return errors.New(message)
	}
	// The copy carries the same one-sentence-per-cue subtitles (一句一段) as
	// every download, so the burned-in track never stacks sentences on screen.
	cues, settings := translationCuesOf(video), settingsOf(video)
	splitSegments, splitCues := captions.PlaybackSplit(segments, cues, captions.BudgetFromSettings(settings))
	owner := textOf(job.Job["owner"])
	if _, err := s.pinnedJobLayout(ctx, job.VideoID, owner, job.Params); err != nil {
		return err
	}
	label := embedLanguageLabel(language)
	extension := strings.ToLower(filepath.Ext(textValue(video["filename"])))
	copyID := textOf(job.Checkpoint["embed_video"])
	dir, cleanup, err := s.jobTempDir("vidora-embed-")
	if err != nil {
		return err
	}
	defer cleanup()
	cleanupCopy := func() {
		if copyID == "" {
			return
		}
		s.discardVideo(ctx, copyID, owner)
		_, _ = job.SaveCheckpoint(ctx, map[string]any{"embed_video": nil})
	}
	if copyID == "" {
		var folderID *string
		if value := textValue(video["folder_id"]); value != "" {
			folderID = &value
		}
		var sourceURL *string
		if value := textValue(video["source_url"]); value != "" {
			sourceURL = &value
		}
		created, err := s.store.CreateVideo(ctx,
			textValue(video["title"])+"（含字幕·"+label+"）", folderID, sourceURL, owner, "")
		if err != nil {
			return err
		}
		if created == nil {
			return errors.New("無法建立字幕副本影片。")
		}
		copyID = textValue(created["id"])
		if _, err := job.SaveCheckpoint(ctx, map[string]any{"embed_video": copyID}); err != nil {
			return err
		}
	}
	if err := report(ctx, job, "輸出字幕影片", progressOf(10),
		fmt.Sprintf("開始建立「%s」字幕副本。", label)); err != nil {
		cleanupCopy()
		return err
	}
	source := filepath.Join(dir, "source"+extension)
	subtitle := filepath.Join(dir, "captions."+subtitleFormat)
	output := filepath.Join(dir, "embed"+extension)
	if err := s.mediaStorage().DownloadTo(textValue(video["media_key"]), source); err != nil {
		cleanupCopy()
		return err
	}
	var rendered string
	if language == "original" {
		rendered = captions.ExportTrack(segments, subtitleFormat, language, cues, settings)
	} else {
		rendered = captions.Export(splitSegments, subtitleFormat, language, splitCues, settings)
	}
	if err := os.WriteFile(subtitle, []byte(rendered), 0o644); err != nil {
		cleanupCopy()
		return err
	}
	codec := embedCodecFor(textValue(video["filename"]), subtitleFormat)
	if err := muxSubtitles(ctx, source, subtitle, output, codec, language, subtitleFormat,
		numberOf(video["duration_ms"])); err != nil {
		cleanupCopy()
		return err
	}
	if err := job.Check(ctx); err != nil {
		cleanupCopy()
		return err
	}
	mediaType := textValue(video["media_type"])
	filename := textValue(video["filename"])
	if _, err := s.mediaSwitcher().Switch(ctx, copyID, output, filename, mediaType, map[string]any{
		"duration_ms": numberOf(video["duration_ms"]),
	}, jobOwner(job)); err != nil {
		cleanupCopy()
		return err
	}
	if _, err := s.store.ReplaceSegments(ctx, copyID, splitSegments, jobOwner(job), translationCueInputs(splitCues)); err != nil {
		cleanupCopy()
		return err
	}
	if _, err := s.store.UpdateVideo(ctx, copyID,
		map[string]any{"duration_ms": numberOf(video["duration_ms"])}, jobOwner(job)); err != nil {
		cleanupCopy()
		return err
	}
	// The copy is complete here, so a lease loss from now on leaves a usable
	// video and the checkpoint stops a retry from rendering it twice.
	if _, err := job.SaveCheckpoint(ctx, map[string]any{"embed": true, "embed_video": copyID}); err != nil {
		return err
	}
	return report(ctx, job, "輸出完成", progressOf(100),
		fmt.Sprintf("已建立「%s」字幕副本影片，可在工作紀錄開啟。", label))
}

// discardVideo is _discard_video: remove a half-built video and its objects,
// ignoring failures because the caller is already unwinding.
func (s *Server) discardVideo(ctx context.Context, videoID, owner string) {
	var scope *string
	if owner != "" {
		scope = &owner
	}
	keys, err := s.store.DeleteVideo(ctx, videoID, scope)
	if err != nil {
		return
	}
	s.discardMedia(ctx, keys)
}

// jobStepAutomaticChapters is _job_step_automatic_chapters.
func (s *Server) jobStepAutomaticChapters(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "automatic_chapters") {
		return nil
	}
	low, high := 50, 99
	if job.Kind == "pipeline" {
		low, high = pipelineChapterWindow[0], pipelineChapterWindow[1]
	}
	// The pipeline still produces its summary after the chapters, so only a
	// job whose last stage this is reports the whole job as done.
	doneStep, doneProgress := "處理完成", 100
	if job.Kind == "pipeline" {
		doneStep, doneProgress = "小節已完成", high
	}
	skip := func(reason, message string) error {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"automatic_chapters": true, "automatic_chapters_skipped": reason,
		}); err != nil {
			return err
		}
		return report(ctx, job, doneStep, progressOf(doneProgress), message)
	}
	provider, err := s.chatProvider(ctx)
	if err != nil {
		return err
	}
	if !ai.HasAPIKey(provider) {
		return skip("no_chat_provider", "轉錄已完成；未設定對話 AI，略過自動產生小節。")
	}
	saved, err := s.store.GetChapters(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return chapterJobError(err)
	}
	if saved == nil {
		return errors.New("影片已不存在。")
	}
	if truthyValue(saved["manually_edited"]) {
		return skip("manually_edited", "已保留人工編修的小節，未自動覆寫。")
	}
	params, _ := job.Checkpoint["automatic_chapters_source"].(map[string]any)
	if params == nil {
		existing, _ := saved["chapters"].([]any)
		if len(existing) > 0 && !truthyValue(saved["needs_update"]) {
			return skip("up_to_date", "目前 AI 小節已是最新版本，無需重複生成。")
		}
		params = map[string]any{
			"expected_revision": numberOf(saved["revision"]), "overwrite_confirmed": true,
		}
	}
	source, err := s.store.ChapterGenerationSource(ctx, job.VideoID, params, jobOwner(job))
	if err != nil {
		var conflict *chapters.Conflict
		if errors.As(err, &conflict) {
			current, currentErr := s.store.GetChapters(ctx, job.VideoID, jobOwner(job))
			if currentErr == nil && current != nil && truthyValue(current["manually_edited"]) {
				return skip("manually_edited", "已保留人工編修的小節，未自動覆寫。")
			}
		}
		return chapterJobError(err)
	}
	if source == nil {
		return errors.New("影片已不存在。")
	}
	if _, present := job.Checkpoint["automatic_chapters_source"]; !present {
		// Kept across restarts so a retry regenerates from the same transcript.
		frozen := map[string]any{}
		for key, value := range params {
			frozen[key] = value
		}
		frozen["source_revision"] = source.SourceRevision
		frozen["source_version"] = source.SourceVersion
		frozen["source_hash"] = source.SourceHash
		frozen["duration_ms"] = source.DurationMS
		if _, err := job.SaveCheckpoint(ctx, map[string]any{"automatic_chapters_source": frozen}); err != nil {
			return err
		}
	}
	if err := s.generateChaptersRange(ctx, job, provider, source, low, high); err != nil {
		return err
	}
	// PublishChapters already stored automatic_chapters and the revision in
	// the checkpoint the job context adopted, under the same write lock.
	message := "已自動產生影片小節。"
	if textValue(job.Checkpoint["automatic_chapters_skipped"]) == "manually_edited" {
		message = "生成期間小節已被人工編修，已保留編修內容。"
	}
	return report(ctx, job, doneStep, progressOf(doneProgress), message)
}

// mapsOf narrows a []any of decoded cues to the []map[string]any the store wants.
func mapsOf(values []any) []map[string]any {
	converted := make([]map[string]any, 0, len(values))
	for _, value := range values {
		if mapping, ok := value.(map[string]any); ok {
			converted = append(converted, mapping)
		}
	}
	return converted
}

// translationCuesOf reads the live word-level translations off a video payload.
func translationCuesOf(video map[string]any) []map[string]any {
	list, _ := video["translation_cues"].([]any)
	return mapsOf(list)
}

// containsString reports whether values holds wanted.
func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// truthyValue reads a stored boolean that may be a JSON number.
func truthyValue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case nil:
		return false
	}
	return numberOf(value) != 0
}

// downloadLogf is the level adapter between Fetcher's failure-only Logf (no
// level parameter) and the server's levelled logger: extractor runs only log
// failures, so every diagnostic is an error. Operator-facing only and already
// redacted by the global slog mask.
func (s *Server) downloadLogf(format string, args ...any) {
	s.logger.Error(fmt.Sprintf(format, args...))
}

// mediaSwitcher is the storage-plus-record pair every media replacement needs.
// Every replacement — upload, URL import, refetch and subtitled copies — also
// starts the MP4 playback copy of a file that cannot play as it is.
func (s *Server) mediaSwitcher() *media.Switcher {
	return &media.Switcher{
		Storage:    s.mediaStorage(),
		Store:      s.store,
		OnSwitched: s.preparePlaybackCopy,
		Logf:       logging.Forward(s.logger),
	}
}

// preparePlaybackCopy starts the MP4 copy of a newly stored file in the
// background, so it is usually ready before anyone opens the video on iPhone.
//
// It goes through StartBackground — the low-priority path — rather than
// Describe's eager encode: an upload must not jump the queue ahead of a
// viewer who is already waiting for a copy, and StartBackground refuses
// to start a second encode for a source that is already pending, so
// repeated uploads of the same file cannot pile up duplicate work. When
// it declines because another encode is running, the copy is not lost:
// the periodic PlaybackBackfill starts it later, and a viewer opening the
// video still triggers Describe's lazy path as the final fallback.
func (s *Server) preparePlaybackCopy(video map[string]any) {
	if s.playback == nil || video == nil || video["media_web_playable"] == true {
		return
	}
	key := textOf(video["media_key"])
	if key == "" {
		return
	}
	s.playback.StartBackground(key, sourceVersion(video))
}

// contentTypeForName is content_type_for: the declared type of a media filename.
func contentTypeForName(filename string) string {
	extension := strings.ToLower(filepath.Ext(filename))
	if guessed := mime.TypeByExtension(extension); guessed != "" {
		return guessed
	}
	return "application/octet-stream"
}

// getenv reads one deployment setting, matching os.getenv for a wired map.
func (s *Server) getenv(name string) string { return s.settings()[name] }

// transcriptionClient is the HTTP client the speech provider is called with.
func (s *Server) transcriptionClient() *http.Client {
	return &http.Client{Timeout: ai.ChatTimeoutSeconds * time.Second}
}

// jobComplete is a chat call attributed to a job stage, so the ledger charges a
// background job exactly like an interactive request.
func (s *Server) jobComplete(ctx context.Context, provider ai.Provider, owner *string, operation string) ai.CompleteFunc {
	return s.jobCompleteWithAttribution(ctx, provider, owner, "", "", operation)
}

// jobCompleteForJob is the chat call a background job stage makes: attributed
// to the job, and repeated after a transient service failure (see
// retryingJobComplete) so one dropped answer does not fail the whole job.
func (s *Server) jobCompleteForJob(ctx context.Context, provider ai.Provider, job *jobs.Context, operation string) ai.CompleteFunc {
	logQualitySettings(ctx, job, operation, provider.Model)
	return retryingJobComplete(ctx, job,
		s.jobCompleteWithAttribution(ctx, provider, jobOwner(job), job.VideoID, job.JobID, operation))
}

func (s *Server) jobCompleteWithAttribution(ctx context.Context, provider ai.Provider, owner *string,
	videoID, jobID, operation string) ai.CompleteFunc {
	attribution, err := usage.NewContext(ownerOrEmpty(owner), operation, videoID, jobID, "", "", false)
	if err != nil {
		attribution = nil
	}
	return func(messages []ai.Message, jsonMode bool) (string, error) {
		return s.complete(ctx, attribution, provider, messages, jsonMode)
	}
}

// ownerOrEmpty dereferences an optional owner.
func ownerOrEmpty(owner *string) string {
	if owner == nil {
		return ""
	}
	return *owner
}

// correctionTerms converts stored rules into the dictionary shape the correction
// prompt takes.
func correctionTerms(rules []corrections.Rule) []ai.GlossaryTerm {
	terms := make([]ai.GlossaryTerm, 0, len(rules))
	for _, rule := range rules {
		terms = append(terms, ai.GlossaryTerm{Source: rule.Source, Target: rule.Target})
	}
	return terms
}

// generateChaptersRange is _generate_job_chapters: run the chapter model over a
// frozen source and publish the result onto the job.
func (s *Server) generateChaptersRange(ctx context.Context, job *jobs.Context, provider ai.Provider,
	source *store.ChapterSource, low, high int) error {
	start := low
	if err := report(ctx, job, "分析字幕主題", &start, "依完整字幕產生小節；原影片不會裁切。"); err != nil {
		return err
	}
	attribution, err := usage.NewContext(textOf(job.Job["owner"]), "chapters", job.VideoID, job.JobID, "", "", false)
	if err != nil {
		return err
	}
	direct, err := s.completeFunc(ctx, attribution)
	if err != nil {
		return err
	}
	complete := retryingJobComplete(ctx, job, direct)
	values, err := chapters.Generate(source.Segments, source.DurationMS, complete, ai.ParseJSONReply,
		newRequestUUID, func() error { return job.Check(ctx) },
		func(done, total int) {
			if total <= 0 {
				return
			}
			percent := low + (high-low)*done/total
			_, _ = job.Report(ctx, "分析字幕主題", &percent, "")
		})
	if err != nil {
		return chapterJobError(err)
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	_, written, err := s.store.PublishChapters(ctx, job.JobID, job.LeaseOwner, values, provider.Model)
	if err != nil {
		return chapterJobError(err)
	}
	if written == nil {
		return nil
	}
	if job.Kind == "chapters" {
		// A chapters job was completed in the publishing transaction.
		job.CompletedJob = written
		return nil
	}
	if checkpoint, ok := written["checkpoint"].(map[string]any); ok {
		job.ReplaceCheckpoint(checkpoint)
	}
	return nil
}
