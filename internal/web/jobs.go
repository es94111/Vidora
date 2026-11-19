package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
)

// startJob hands a freshly created job to the worker pool, exactly like
// _start_processing_job. A server without a pool leaves the job queued: the
// reclaim sweep adopts queued rows, so a later start or another instance still
// picks the job up.
func (s *Server) startJob(job map[string]any) bool {
	if job == nil || s.jobs == nil {
		return false
	}
	return s.jobs.Submit(textOf(job["id"]))
}

// registerJobs installs the handlers for the job kinds the ported routes create.
func (s *Server) registerJobs() {
	if s.jobs == nil {
		return
	}
	for kind := range jobSteps {
		s.jobs.Register(kind, s.runVideoJob)
	}
	if s.push != nil {
		s.jobs.SetOnFinished(s.notifyJobFinished)
	}
}

// chaptersJob is _job_step_chapters: generate against the frozen source, then
// publish under the job's lease.
func (s *Server) chaptersJob(ctx context.Context, job *jobs.Context) error {
	owner := textOf(job.Job["owner"])
	var scope *string
	if owner != "" {
		scope = &owner
	}
	provider, err := s.chatProvider(ctx)
	if err != nil {
		return err
	}
	if !ai.HasAPIKey(provider) {
		return fmt.Errorf(messageChapterNoAIKey, ai.ChatKeyHint)
	}
	source, err := s.store.ChapterGenerationSource(ctx, job.VideoID, job.Params, scope)
	if err != nil {
		return chapterJobError(err)
	}
	if source == nil {
		return errors.New("找不到影片。")
	}
	return s.generateChapters(ctx, job, provider, source)
}

// generateChapters is _generate_job_chapters.
func (s *Server) generateChapters(ctx context.Context, job *jobs.Context, provider ai.Provider,
	source *store.ChapterSource) error {
	return s.generateChaptersRange(ctx, job, provider, source, 5, 95)
}

// chapterJobError maps the store's publish aborts back onto the workers'
// sentinels: the store cannot import this package's job kinds for them.
func chapterJobError(err error) error {
	var abort *store.JobAbortError
	if errors.As(err, &abort) {
		if abort.Kind == store.JobAbortCancelled {
			return jobs.ErrCancelled
		}
		return jobs.ErrLeaseLost
	}
	return err
}

// newRequestUUID is a random v4-shaped identifier for generated chapters, which
// only needs to be unique, not version-exact.
func newRequestUUID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(raw[:])
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:32]
}
