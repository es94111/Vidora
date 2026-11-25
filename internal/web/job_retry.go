package web

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/chapters"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
)

// Background jobs retry at two levels, so one dropped answer from a model
// service does not leave an upload without subtitles, translations or
// chapters.
//
//   - Each model call a job stage makes is repeated after a failure the HTTP
//     layer does not already retry: no answer at all (a reset connection, a
//     timeout after the request was sent) or a 500/502/504/529.
//   - An automatic job (pipeline, transcribe) whose model stage still fails
//     transiently waits and runs the stage again. Every stage resumes from its
//     checkpoint, so finished clips, batches and passes are not redone.
//
// Every attempt is its own model request, so each one is recorded in the
// usage ledger and counts against the owner's quota.

// jobCallRetryDelays are the waits before each extra attempt of one model call.
var jobCallRetryDelays = []time.Duration{10 * time.Second, 30 * time.Second}

// jobResumeDelays are the waits before an automatic job resumes a failed stage.
var jobResumeDelays = []time.Duration{60 * time.Second, 180 * time.Second}

// jobRetryJitter spreads a call retry over [0.75, 1.25) of its delay, so jobs
// throttled together do not retry in lockstep. Tests replace it.
var jobRetryJitter = rand.Float64

// jobRetrySleep waits for at most delay, returning early when ctx ends.
var jobRetrySleep = func(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// autoResumeKinds are the automatic jobs that resume a failed stage by
// themselves; the user is not watching them start.
var autoResumeKinds = map[string]bool{"pipeline": true, "transcribe": true}

// resumableStages are the model stages an automatic job resumes. The download
// keeps the downloader's own retries and fails as before.
var resumableStages = map[string]bool{
	"transcribe": true, "ai_correct": true, "translate": true,
	"unify_terms": true, "automatic_chapters": true, "assets": true,
}

// stageLabels name a stage in the job log.
var stageLabels = map[string]string{
	"transcribe": "轉錄語音", "ai_correct": "AI 轉錄校正", "translate": "翻譯字幕",
	"unify_terms": "統一譯法", "automatic_chapters": "產生小節", "assets": "生成簡介與摘要",
}

// jitteredJobDelay applies jobRetryJitter to a call retry delay.
func jitteredJobDelay(delay time.Duration) time.Duration {
	if delay <= 0 {
		return 0
	}
	return time.Duration(float64(delay) * (0.75 + 0.5*jobRetryJitter()))
}

// secondsText renders a wait for the job log.
func secondsText(delay time.Duration) string {
	return fmt.Sprintf("%.0f 秒", delay.Seconds())
}

// waitForJob sleeps for delay, checking every second whether the job was
// stopped or lost its lease, so a cancel is honoured during a long wait.
func waitForJob(ctx context.Context, job *jobs.Context, delay time.Duration) error {
	deadline := time.Now().Add(delay)
	for {
		if job != nil {
			if err := job.Check(ctx); err != nil {
				return err
			}
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		if err := jobRetrySleep(ctx, min(time.Second, remaining)); err != nil {
			return err
		}
	}
}

// jobStopError reports a failure that ends the job on purpose — a cancel, a
// lost lease or a shutdown — which is never retried or worked around.
func jobStopError(ctx context.Context, err error) bool {
	return ctx.Err() != nil ||
		errors.Is(err, jobs.ErrCancelled) ||
		errors.Is(err, jobs.ErrLeaseLost) ||
		errors.Is(err, jobs.ErrLeaseLostCheckpoint) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded)
}

// transientAIFailure reports a model-call failure worth repeating on the same
// service: no answer arrived (status 0: a reset connection, a timeout after
// the request was sent, an empty reply) or the service failed with 500, 502,
// 504 or 529. 408, 429 and 503 are already retried by the HTTP layer and are
// left to the job-level resume. A request-side refusal, a prompt past the
// model's window, a usage-ledger refusal and a stop are never repeated.
func transientAIFailure(ctx context.Context, err error) bool {
	if err == nil || jobStopError(ctx, err) || isReservationRefusal(err) || ai.IsContextOverflow(err) {
		return false
	}
	var plain *ai.PlainError
	if !errors.As(err, &plain) || plain.RequestSide {
		return false
	}
	switch plain.Status {
	case 0, 500, 502, 504, 529:
		return true
	}
	return false
}

// retryingJobComplete repeats one model call of a background job after a
// transient failure, waiting jobCallRetryDelays between attempts and stopping
// as soon as the job is cancelled.
func retryingJobComplete(ctx context.Context, job *jobs.Context, complete ai.CompleteFunc) ai.CompleteFunc {
	return func(messages []ai.Message, jsonMode bool) (string, error) {
		for attempt := 0; ; attempt++ {
			reply, err := complete(messages, jsonMode)
			if err == nil || attempt >= len(jobCallRetryDelays) || !transientAIFailure(ctx, err) {
				return reply, err
			}
			delay := jitteredJobDelay(jobCallRetryDelays[attempt])
			if job != nil {
				warn(ctx, job, fmt.Sprintf("AI 服務暫時沒有回應（%s）；%s後重送同一個請求（第 %d／%d 次重試）。",
					clipText(collapseSpaces(err.Error()), 200), secondsText(delay), attempt+1, len(jobCallRetryDelays)))
			}
			if waitErr := waitForJob(ctx, job, delay); waitErr != nil {
				return "", waitErr
			}
		}
	}
}

// resumableStageError reports a stage failure an automatic job may resume
// from its checkpoint: a transient service failure (including the throttling
// statuses), a transcription clip that kept failing for such a reason, or a
// model reply that stayed unusable. Configuration, missing videos, silent
// recordings, chapter conflicts, quota refusals and stops end the job.
func resumableStageError(ctx context.Context, err error) bool {
	if err == nil || jobStopError(ctx, err) || isReservationRefusal(err) {
		return false
	}
	var exhausted *translationExhaustedError
	if errors.As(err, &exhausted) {
		return false
	}
	var clip *speech.TranscriptionClipError
	if errors.As(err, &clip) {
		var plain *ai.PlainError
		if errors.As(clip.Cause, &plain) && (plain.RequestSide || plain.Overflow) {
			return false
		}
		return !jobStopError(ctx, clip.Cause) && !isReservationRefusal(clip.Cause)
	}
	var translation *ai.TranslationFormatError
	var correction *ai.TranscriptCorrectionFormatError
	var generation *chapters.GenerationError
	if errors.As(err, &translation) || errors.As(err, &correction) || errors.As(err, &generation) {
		return true
	}
	if ai.IsContextOverflow(err) {
		return false
	}
	var plain *ai.PlainError
	if !errors.As(err, &plain) || plain.RequestSide {
		return false
	}
	switch plain.Status {
	case 0, 408, 429, 500, 502, 503, 504, 529:
		return true
	}
	return false
}

// runStageWithResume runs one job stage. An automatic job whose model stage
// fails with a resumable error waits jobResumeDelays and runs the stage again
// from its checkpoint; resumes counts the resumes the whole job has used.
func (s *Server) runStageWithResume(ctx context.Context, job *jobs.Context, name string,
	step func(context.Context, *jobs.Context) error, resumes *int) error {
	for {
		err := step(ctx, job)
		if err == nil {
			return nil
		}
		if !autoResumeKinds[job.Kind] || !resumableStages[name] ||
			*resumes >= len(jobResumeDelays) || !resumableStageError(ctx, err) {
			return err
		}
		delay := jobResumeDelays[*resumes]
		*resumes++
		if _, err := job.SaveCheckpoint(ctx, map[string]any{store.AutomaticStageResumesKey: *resumes}); err != nil {
			return err
		}
		label := stageLabels[name]
		if label == "" {
			label = name
		}
		if reportErr := report(ctx, job, "等待自動重試", nil, fmt.Sprintf(
			"「%s」暫時失敗：%s；%s後自動從中斷處繼續（第 %d／%d 次）。",
			label, clipText(collapseSpaces(err.Error()), 300), secondsText(delay),
			*resumes, len(jobResumeDelays))); reportErr != nil {
			return reportErr
		}
		if waitErr := waitForJob(ctx, job, delay); waitErr != nil {
			return waitErr
		}
	}
}
