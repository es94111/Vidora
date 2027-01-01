package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

// The AI proofreading stage. internal/proofread decides what to change; this
// file gives it the transcript, the model, the recording and a place to resume
// from, and stores the result with a report for the person who reads it next.

const correctionStep = "AI 轉錄校正"

// correctionWorkersEnv caps the requests one proofreading run has in flight.
// correctionListenerEnv names another model of the transcription service that
// hears doubtful places again. A model of one's own costs nothing, so correctionListenAllEnv
// lets it hear the whole recording.
const (
	correctionListenerEnv    = "VIDORA_AI_CORRECTION_LISTEN_MODEL"
	correctionListenAllEnv   = "VIDORA_AI_CORRECTION_LISTEN_ALL"
	correctionWorkersEnv     = "VIDORA_AI_CORRECTION_CONCURRENCY"
	defaultCorrectionWorkers = 4
	maxCorrectionWorkers     = 16
	// With more than one cue in misplacedLimit at a wrong time, only a new
	// transcription helps.
	misplacedLimit = 10
	// correctionShareOfJob is the progress, in percent, at which a correction of its
	// own is done and the changed sentences are translated again.
	correctionShareOfJob = 90
)

var errCorrectionPasses = errors.New(messageJobPassesRange)

// bodyCorrectionPasses is the proofreading limit a request chose, or nil when
// the job should follow the deployment default.
func bodyCorrectionPasses(body map[string]any) (*int, error) {
	raw, present := body["correction_passes"]
	if !present {
		return nil, nil
	}
	if passes, ok := bodyDigit(raw, ai.MaxCorrectionPasses); ok {
		return &passes, nil
	}
	return nil, errCorrectionPasses
}

// pinBodyCorrectionPasses keeps the choice with the job, so a retry repeats it.
func pinBodyCorrectionPasses(params, body map[string]any) error {
	passes, err := bodyCorrectionPasses(body)
	if err == nil {
		store.PinCorrectionPasses(params, passes)
	}
	return err
}

// jobStepAICorrect proofreads the transcript in up to the requested rounds.
func (s *Server) jobStepAICorrect(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "ai_correction_done") {
		return nil
	}
	standalone := job.Kind == "ai_correct"
	window := jobStepWindows["ai_correct"]
	if standalone {
		window = [2]int{0, correctionShareOfJob}
	}
	skip := func(reason string) error {
		done := map[string]any{"ai_correction_done": true, "ai_correction_skipped": reason}
		if checkpointBool(job, "prepare_transcript") {
			done[tidyKey], done["prepare_transcript"] = true, false
		}
		if _, err := job.SaveCheckpoint(ctx, done); err != nil {
			return err
		}
		_, err := job.DropCheckpoint(ctx, voteReadingsKey, voteReadKey)
		return err
	}
	provider, err := s.chatProvider(ctx)
	if err != nil {
		return err
	}
	if !ai.HasAPIKey(provider) {
		if job.Kind != "transcribe" {
			return fmt.Errorf("尚未設定 %s。", ai.ChatKeyHint)
		}
		if err := skip("no_chat_provider"); err != nil {
			return err
		}
		note(ctx, job, "轉錄已完成；未設定對話 AI，略過 AI 轉錄校正。")
		return nil
	}
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	payload, _ := job.Params["ai_correction"].(map[string]any)
	rounds := ai.CorrectionPasses(s.settings(), payload["passes"])
	if rounds > 0 && !standalone && checkpointBool(job, "prepare_transcript") {
		read, err := s.readVotes(ctx, job, video)
		if err != nil {
			return err
		}
		if err := s.applyJobCorrections(ctx, job, read); err != nil {
			return err
		}
	}
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		if standalone {
			return errors.New("沒有可校正的字幕。")
		}
		return skip("no_subtitles")
	}
	if rounds <= 0 {
		if err := skip("disabled"); err != nil {
			return err
		}
		return report(ctx, job, correctionStep, progressOf(window[1]), "本工作未啟用 AI 轉錄校正，直接沿用目前字幕。")
	}
	if err := job.UseStage(ctx, store.StageAICorrect); err != nil {
		return err
	}
	return s.proofreadTranscript(ctx, job, provider, video, segments, rounds, window)
}

func correctionCues(segments []map[string]any) []proofread.Cue {
	cues := make([]proofread.Cue, 0, len(segments))
	for _, segment := range segments {
		cues = append(cues, proofread.Cue{ID: numberOf(segment["id"]), StartMS: numberOf(segment["start_ms"]),
			EndMS: numberOf(segment["end_ms"]), Text: textValue(segment["source_text"])})
	}
	return cues
}

func (s *Server) proofreadTranscript(ctx context.Context, job *jobs.Context, provider ai.Provider,
	video map[string]any, segments []map[string]any, rounds int, window [2]int) error {
	cues := correctionCues(segments)
	sources, texts := map[string]string{}, map[int64]string{}
	for _, cue := range cues {
		sources[strconv.FormatInt(cue.ID, 10)], texts[cue.ID] = cue.Text, cue.Text
	}
	rules, err := s.store.ResolveCorrections(ctx, textOf(job.Job["owner"]), job.Params["corrections"])
	if err != nil {
		return err
	}
	advice, err := s.store.ResolveAdvice(ctx, textOf(job.Job["owner"]), job.Params["corrections"])
	if err != nil {
		return err
	}
	options := proofread.Options{
		Rounds: rounds, Language: correctionLanguage(job.Language), Theme: correctionTheme(job, video),
		Dictionary: correctionTerms(rules), Terms: ai.GlossaryTerms(job.Glossary),
	}
	for _, rule := range advice {
		options.Advice = append(options.Advice, proofread.Pair{From: rule.Source, To: rule.Target})
	}
	// What a person settled after the last run stays settled.
	previous := &proofread.Report{}
	if _, err := s.store.Proofreading(ctx, job.VideoID, previous); err != nil {
		return err
	}
	options.Decided = previous.Decided(texts)
	for _, name := range previous.Names {
		options.Terms = append(options.Terms, ai.GlossaryTerm{Source: name, Target: name})
	}
	saved, err := savedProofreading(job)
	if err != nil {
		return err
	}
	if saved != nil && saved.Digest != proofread.Digest(cues, options) {
		warn(ctx, job, "字幕已在其他流程改寫，AI 轉錄校正從第一輪重新開始。")
		saved = nil
	}
	if saved == nil {
		start := fmt.Sprintf("開始 AI 轉錄校正：最多 %d 輪，前兩輪通讀全片，之後修得少就只看有新線索的地方，沒有就提早結束。", rounds)
		if rounds == 1 {
			start = "開始 AI 轉錄校正：通讀一輪，不重聽錄音。"
		}
		if err := report(ctx, job, correctionStep, progressOf(window[0]), start); err != nil {
			return err
		}
	}
	percent := window[0]
	tools := proofread.Tools{
		Complete: s.jobCompleteForJob(ctx, provider, job, "ai_correct"),
		Workers:  s.correctionWorkers(),
		Check:    func() error { return job.Check(ctx) },
		Note:     func(text string) { note(ctx, job, text) },
		Save: func(state *proofread.State) error {
			data, err := json.Marshal(state)
			if err != nil {
				return err
			}
			_, err = job.SaveCheckpoint(ctx, map[string]any{"ai_correction_state": json.RawMessage(data)})
			return err
		},
		Progress: func(p proofread.Progress) {
			percent = max(percent, window[0]+int(float64(window[1]-window[0])*correctionShare(p)))
			_, _ = job.Report(ctx, correctionStepText(p), &percent, "")
		},
	}
	if rounds > 1 {
		done, err := s.addSecondHearing(ctx, job, video, &tools)
		if err != nil {
			return err
		}
		defer done()
		if tools.Listen != nil {
			warnMisplaced(ctx, job, cues)
		}
	}
	result, err := proofread.Run(cues, options, tools, saved)
	if err != nil {
		return err
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	updates := []any{}
	for _, cue := range cues {
		if text, ok := result.Texts[cue.ID]; ok {
			updates = append(updates, []any{cue.ID, text})
			texts[cue.ID] = text
		}
	}
	applied, err := s.store.ApplyAITranscriptCorrection(ctx, job.VideoID, updates, jobOwner(job), sources, store.ArchiveProofread, jobSubtitleLease(job))
	if err != nil {
		return err
	}
	if applied == nil {
		return errors.New("影片已不存在。")
	}
	findings := proofread.NewReport(cues, options, tools.Independent, previous.Names, result)
	open := findings.Open(texts)
	if err := s.store.SaveProofreading(ctx, job.VideoID, open, findings); err != nil {
		return err
	}
	revised, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	revision := numberOf(revised["current_subtitle_revision"])
	// Persisted before clearing the state, so a restart never recharges a
	// correction that was already merged into the live subtitles.
	done := map[string]any{"ai_correction_done": true, "ai_correction_skipped": "", "subtitle_revision": revision}
	if _, err := job.SaveCheckpoint(ctx, done); err != nil {
		return err
	}
	if _, err := job.DropCheckpoint(ctx, "ai_correction_state"); err != nil {
		return err
	}
	return report(ctx, job, correctionStep, progressOf(window[1]), correctionSummary(result, open, numberOf(applied["changed"]), revision))
}

// warnMisplaced names the passages the run cannot compare with the recording.
func warnMisplaced(ctx context.Context, job *jobs.Context, cues []proofread.Cue) {
	off := proofread.Misplaced(cues)
	if len(off) == 0 {
		return
	}
	places := []float64{}
	for i, cue := range cues {
		if off[cue.ID] && (i == 0 || !off[cues[i-1].ID]) {
			places = append(places, float64(cue.StartMS)/1000)
		}
	}
	warn(ctx, job, fmt.Sprintf("有 %d 句的時間對不上錄音（%s），這些句子只看文字校正，不重聽。要修正時間，請重新轉錄。", len(off), clockList(places)))
}

// savedProofreading is the state an interrupted run left behind, or nil.
func savedProofreading(job *jobs.Context) (*proofread.State, error) {
	stored, ok := job.Checkpoint["ai_correction_state"]
	if !ok {
		return nil, nil
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return nil, err
	}
	state := &proofread.State{}
	if err := json.Unmarshal(data, state); err != nil {
		// An earlier version kept another shape; its run starts over.
		return &proofread.State{}, nil
	}
	return state, nil
}

// addSecondHearing lets the run listen to doubtful places again. Another model
// makes different mistakes, so its answer is evidence; the one that wrote the
// transcript would mostly repeat its own.
func (s *Server) addSecondHearing(ctx context.Context, job *jobs.Context, video map[string]any, tools *proofread.Tools) (func(), error) {
	idle := func() {}
	if textValue(video["media_key"]) == "" || s.mediaStorage() == nil || !speech.HasFFmpeg() {
		return idle, nil
	}
	provider, err := s.transcriptionProvider(ctx)
	if err != nil {
		return idle, err
	}
	if ai.IsLocalMLX(provider.Model) || checkpointBool(job, "local_mlx") {
		// Keep raw audio off remote listeners. Proofreading receives text only.
		return idle, nil
	}
	duration, language := numberOf(video["duration_ms"]), hearingLanguage(video, job)
	if !ai.HasAPIKey(provider) || duration <= 0 {
		return idle, nil
	}
	cleanup := idle
	recording := sync.OnceValues(func() (string, error) {
		mediaPath, remove, err := s.jobMedia("vidora-job-proofread-", video)
		if remove != nil {
			cleanup = remove
		}
		return mediaPath, err
	})
	slots := make(chan struct{}, speech.ClipWorkers(s.getenv, tools.Workers))
	hear := func(provider ai.Provider, clip proofread.Clip) (string, error) {
		slots <- struct{}{}
		defer func() { <-slots }()
		mediaPath, err := recording()
		if err != nil {
			return "", err
		}
		audio := filepath.Join(filepath.Dir(mediaPath), fmt.Sprintf("clip-%d-%d.wav", clip.StartMS, clip.EndMS))
		defer os.Remove(audio)
		if err := speech.ExtractClip(ctx, mediaPath, audio, float64(clip.StartMS)/1000, float64(clip.EndMS)/1000); err != nil {
			return "", err
		}
		attribution, _ := usage.NewContext(ownerOrEmpty(jobOwner(job)), "transcribe", job.VideoID, job.JobID, "", "", false)
		reply, err := s.transcribeAudioTracked(ctx, attribution, provider, audio, language, nil)
		if err != nil {
			return "", err
		}
		return heardText(reply), nil
	}
	listener := provider
	for _, other := range otherRecognisers(provider, s.getenv(correctionListenerEnv)) {
		// Nobody may have called this model before, and the key may not cover it.
		_, err := hear(other, proofread.Clip{EndMS: min(duration, 6000)})
		if stopped := job.Check(ctx); stopped != nil {
			cleanup()
			return idle, stopped
		}
		if err == nil {
			listener, tools.Independent = other, true
			note(ctx, job, fmt.Sprintf("可疑的地方會用另一個辨識模型 %s 重聽核對。", safeModelLabel(other.Model)))
			break
		}
		note(ctx, job, fmt.Sprintf("辨識模型 %s 試聽失敗，不用它核對。%v", safeModelLabel(other.Model), err))
	}
	if !tools.Independent {
		note(ctx, job, "可疑的地方會用同一個辨識模型重聽。替轉錄服務加上不同模型的備援，就能互相核對，找出更多聽錯的字。")
	}
	tools.ListenMS = listeningBudget(duration, strings.TrimSpace(s.getenv(correctionListenAllEnv)) == "1")
	tools.Listen = func(clip proofread.Clip) (string, error) { return hear(listener, clip) }
	return func() { cleanup() }, nil
}

// otherRecognisers lists the models that can check what the main one heard, best
// first: the one the deployment chose, the backup services, and one the main
// service is known to have. Each stands on its own, so a failure never falls back
// to the model that wrote the transcript.
func otherRecognisers(provider ai.Provider, chosen string) []ai.Provider {
	name := func(candidate ai.Provider) string {
		return strings.ToLower(path.Base(strings.TrimSpace(candidate.Model)))
	}
	sibling := func(model string) ai.Provider {
		next := provider
		next.Model, next.ModelIsExplicit = strings.TrimSpace(model), true
		return next
	}
	candidates := append([]ai.Provider{sibling(chosen)}, provider.Fallbacks...)
	list := []ai.Provider{}
	for _, candidate := range append(candidates, sibling(ai.SecondTranscriptionModel(provider))) {
		if candidate.APIKey != "" && strings.TrimSpace(candidate.Model) != "" && name(candidate) != name(provider) {
			candidate.Fallbacks = nil
			list = append(list, candidate)
		}
	}
	return list
}

// listeningBudget is how much audio one run may send again: a short recording in
// full, a long one about a third, half an hour at most. Where it may hear everything, clips
// overlap, and one that made no sense is cut again.
func listeningBudget(durationMS int64, everything bool) int64 {
	if everything {
		return 3 * durationMS
	}
	short := min(durationMS, (5 * time.Minute).Milliseconds())
	return min(max(short, durationMS*35/100), (30 * time.Minute).Milliseconds())
}

// hearingLanguage is the language clips are transcribed in, or "" when the
// service should work it out: a recording that mixes languages, or a language
// known by a name instead of a code.
func hearingLanguage(video map[string]any, job *jobs.Context) string {
	selection, _ := video["language"].(map[string]any)
	code := translationLanguage(video, job)
	switch {
	case textValue(selection["mode"]) == store.LanguageCandidates:
		return ""
	case ai.IsChineseLanguage(code):
		return "zh"
	case len(code) > 3:
		return ""
	}
	return code
}

// heardText joins a transcription reply into one line.
func heardText(reply map[string]any) string {
	if text := strings.TrimSpace(textValue(reply["text"])); text != "" {
		return text
	}
	rows, _, err := speech.NormalizeClip(0, math.MaxInt32, reply)
	if err != nil {
		return ""
	}
	parts := []string{}
	for _, row := range mapsOf(rows) {
		parts = append(parts, textValue(row["source_text"]))
	}
	return strings.Join(parts, " ")
}

func (s *Server) correctionWorkers() int {
	workers, err := strconv.Atoi(strings.TrimSpace(s.getenv(correctionWorkersEnv)))
	if err != nil {
		workers = defaultCorrectionWorkers
	}
	return min(max(workers, 1), maxCorrectionWorkers)
}

// correctionShare estimates how much of a run is done. Most runs stop early and
// later rounds have less to do, so each round covers part of what is left.
func correctionShare(p proofread.Progress) float64 {
	const decay = 0.55
	part := map[string][2]float64{
		"brief": {0, 0.1}, "read": {0.1, 0.5}, "judge": {0.5, 0.6}, "listen": {0.6, 0.85}, "study": {0.85, 0.97}, "check": {0.97, 1},
	}[p.Step]
	within := part[0] + (part[1]-part[0])*float64(p.Done)/float64(max(p.Total, 1))
	return (1 - math.Pow(decay, float64(p.Round-1)+within)) / (1 - math.Pow(decay, float64(p.Limit)))
}

// correctionStepText tells people watching the job what is going on.
func correctionStepText(p proofread.Progress) string {
	step := map[string]string{
		"brief": "通讀全片整理主題與術語", "read": "逐段找聽錯的字", "judge": "盲審每處修改",
		"listen": "重聽可疑片段", "study": "比對重聽結果", "check": "回頭核對本輪修改",
	}[p.Step]
	return fmt.Sprintf("%s：第 %d／%d 輪，%s %d／%d", correctionStep, p.Round, p.Limit, step, min(p.Done+1, p.Total), p.Total)
}

// correctionSummary is the closing log line of a run.
func correctionSummary(result *proofread.Result, open int, changed, revision int64) string {
	text := fmt.Sprintf("%s完成，共 %d 輪", correctionStep, len(result.Rounds))
	if result.Stopped == proofread.StoppedClean && len(result.Rounds) > 1 {
		text += "，已沒有新的線索可查"
	}
	if changed == 0 {
		text += "。沒有需要修改的原文。"
	} else {
		text += fmt.Sprintf("。修正 %d 處用字，更新 %d 段原文，校正前的原文已保留為字幕版本 r%d。", len(result.Changes), changed, revision-1)
	}
	if open > 0 {
		text += fmt.Sprintf("還有 %d 處需要你聽一下再決定。", open)
	}
	if len(result.Minor) > 0 {
		text += fmt.Sprintf("另有 %d 處小疑問沒有其他證據，已保留目前寫法，有空再到校正報告看就好。", len(result.Minor))
	}
	return text
}
