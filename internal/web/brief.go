package web

import (
	"context"
	"fmt"
	"slices"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
)

const wordingCheckpoint = "translation_wording"

// videoTerms is the glossary of a job: the terms of the video and its account,
// its code identifiers, and the wording fixed for this video. The first caller
// decides that wording with one request. It is kept in the checkpoint, so every
// batch, the fill pass, the consistency pass and a resumed job share it.
func (s *Server) videoTerms(ctx context.Context, job *jobs.Context, provider ai.Provider, segments []map[string]any) ([]ai.GlossaryTerm, error) {
	terms := ai.VideoTerms(segments, ai.GlossaryTerms(job.Glossary))
	saved, decided := job.Checkpoint[wordingCheckpoint]
	if !decided {
		// Without the job id the reply is not copied into the job log.
		complete := retryingJobComplete(ctx, job, s.jobCompleteWithAttribution(ctx, provider, jobOwner(job), job.VideoID, "", "translate"))
		wording, err := ai.DecideWording(complete, segments, terms)
		if err != nil {
			if jobStopError(ctx, err) {
				return nil, err
			}
			job.Warn(ctx, "未能先決定全片用詞（"+ai.TranslationFailureReason(err)+"），翻譯照常進行。")
			if !ai.IsFormatFailure(err) {
				return terms, nil // no answer at all: a later stage or a retried job asks again
			}
		} else if len(wording) > 0 {
			job.Note(ctx, fmt.Sprintf("已先固定全片 %d 個關鍵詞的譯法。", len(wording)))
		}
		// An empty answer is kept too: the wording must not change halfway.
		entries := make([]any, 0, len(wording))
		for _, term := range wording {
			entries = append(entries, map[string]any{"source": term.Source, "target": term.Target, "kind": term.Kind})
		}
		if _, err := job.SaveCheckpoint(ctx, map[string]any{wordingCheckpoint: entries}); err != nil {
			return nil, err
		}
		saved = entries
	}
	wording := ai.WordingTerms(saved)
	if job.Kind == "unify_terms" || job.Kind == "translate" && translateScope(job) == translateScopeMissing {
		// These jobs keep the translation that is there. A wording it does not
		// use is not the wording of this video.
		wording = slices.DeleteFunc(wording, func(term ai.GlossaryTerm) bool { return !ai.WordingInUse(term, segments) })
	}
	return ai.WithWording(terms, wording), nil
}
