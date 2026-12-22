package web

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
)

// Filling missing translations: the segments a viewer would see as
// 「（尚未翻譯）」are translated on their own, leaving every existing
// translation untouched.

const (
	// translateScopeAll retranslates every segment (the default).
	translateScopeAll = "all"
	// translateScopeMissing only translates the segments without a translation.
	translateScopeMissing = "missing"

	messageTranslateScopeInvalid = "翻譯範圍只支援 all 或 missing。"
	translateFillStep            = "補翻缺漏字幕"
	translateContextSegments     = 4
)

// translateScope is the scope a translate step runs with. The transcribe job
// always fills: its fresh subtitles have no translation yet.
func translateScope(job *jobs.Context) string {
	if job.Kind == "transcribe" {
		return translateScopeMissing
	}
	if strings.EqualFold(strings.TrimSpace(textValue(job.Params["scope"])), translateScopeMissing) {
		return translateScopeMissing
	}
	return translateScopeAll
}

// segmentKey normalises a segment id, which a cue may store as text or number.
func segmentKey(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(typed)
	}
	return strconv.FormatInt(numberOf(value), 10)
}

// missingTranslationSegments lists, in order, the segments that still show
// 「（尚未翻譯）」: a non-blank source with a blank translation, no cue that
// names the segment as its source, and no cue without sources overlapping it
// in time. The frontend's missingTranslationSegments applies the same rule.
func missingTranslationSegments(segments, cues []map[string]any) []map[string]any {
	covered := map[string]bool{}
	type span struct{ start, end int64 }
	unlinked := []span{}
	for _, cue := range cues {
		if strings.TrimSpace(textValue(cue["text"])) == "" {
			continue
		}
		ids, _ := cue["source_segment_ids"].([]any)
		linked := false
		for _, id := range ids {
			if key := segmentKey(id); key != "" {
				covered[key] = true
				linked = true
			}
		}
		if !linked {
			unlinked = append(unlinked, span{numberOf(cue["start_ms"]), numberOf(cue["end_ms"])})
		}
	}
	missing := []map[string]any{}
	for _, segment := range segments {
		if strings.TrimSpace(textValue(segment["source_text"])) == "" ||
			strings.TrimSpace(textValue(segment["translated_text"])) != "" ||
			covered[segmentKey(segment["id"])] {
			continue
		}
		start, end := numberOf(segment["start_ms"]), numberOf(segment["end_ms"])
		overlapped := false
		for _, cue := range unlinked {
			if cue.start < end && cue.end > start {
				overlapped = true
				break
			}
		}
		if !overlapped {
			missing = append(missing, segment)
		}
	}
	return missing
}

// clockText renders a millisecond offset as HH:MM:SS for a job-log line.
func clockText(milliseconds int64) string {
	if milliseconds < 0 {
		milliseconds = 0
	}
	seconds := milliseconds / 1000
	return fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

// saveTranslatedBatch writes the translations one batch obtained, matched to
// the batch by segment id, and records the new subtitle revision. It reports
// false when the store refused the batch because the subtitles changed while
// it was translated; those segments are left to the fill pass instead of
// failing the job.
func (s *Server) saveTranslatedBatch(ctx context.Context, job *jobs.Context, batch []translationUnit, translated []map[string]any, revision *int64) (bool, error) {
	if err := job.Check(ctx); err != nil {
		return false, err
	}
	translated, err := s.keepExistingOverDoubts(ctx, job, batch, translated)
	if err != nil {
		return false, err
	}
	translations, cues, expected := translationWrites(batch, translated)
	if len(translations) == 0 {
		return true, nil
	}
	saved, err := s.store.UpdateJobTranslations(ctx, job.JobID, job.LeaseOwner, job.VideoID, translations, jobOwner(job), expected, cues, revision)
	if err != nil {
		if errors.Is(err, store.ErrTranslationJobLeaseLost) {
			return false, jobs.ErrLeaseLost
		}
		if errors.Is(err, store.ErrTranslationJobCancelled) {
			return false, jobs.ErrCancelled
		}
		var invalid *store.ValidationError
		if errors.As(err, &invalid) {
			// Somebody saved a line meanwhile. The passes over the whole track
			// cannot tell that line from the job's own work.
			_, err := job.SaveCheckpoint(ctx, map[string]any{editedCheckpoint: true})
			return false, err
		}
		return false, err
	}
	if saved == nil {
		return false, errors.New("影片已不存在。")
	}
	*revision = *revision + 1
	return true, nil
}

// keepExistingOverDoubts drops a new translation with an open finding when the
// viewer already has text there. That text may be a person's edit or have
// passed the checks before. Without existing text the new one is always used.
func (s *Server) keepExistingOverDoubts(ctx context.Context, job *jobs.Context, batch []translationUnit, translated []map[string]any) ([]map[string]any, error) {
	doubted := func(row map[string]any) bool { return row[translationDoubt] != nil }
	if !slices.ContainsFunc(translated, doubted) {
		return translated, nil
	}
	cues, err := s.store.ListTranslationCues(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return nil, err
	}
	results := rowsByID(translated)
	var kept []map[string]any
	for _, unit := range batch {
		row := results[numberOf(unit.input["id"])]
		if row != nil && doubted(row) && hasTranslation(unit.sources, cues) {
			kept = append(kept, unit.input)
		}
	}
	if len(kept) == 0 {
		return translated, nil
	}
	held := rowsByID(kept)
	accepted := slices.DeleteFunc(slices.Clone(translated), func(row map[string]any) bool { return held[numberOf(row["id"])] != nil })
	accepted, kept = protectIncompleteTranslations(batch, cues, accepted, kept)
	job.Warn(ctx, fmt.Sprintf("新譯文未通過核對，保留 %d 段原有字幕。", len(kept)))
	return accepted, nil
}

// hasTranslation reports whether any of the segments already shows text.
func hasTranslation(segments, cues []map[string]any) bool {
	return slices.ContainsFunc(segments, func(segment map[string]any) bool {
		return strings.TrimSpace(textValue(segment["source_text"])) != "" &&
			len(missingTranslationSegments([]map[string]any{segment}, cues)) == 0
	})
}

// translateBatchProblems logs what a batch left behind: segments the model
// could not translate and batches the store refused because the subtitles
// changed meanwhile.
func translateBatchProblems(ctx context.Context, job *jobs.Context, label string, batch, total int, units []translationUnit, unresolved []map[string]any, saved, willSweep bool) {
	if !saved {
		job.Warn(ctx, fmt.Sprintf("第 %d／%d 批%s時字幕已變更，略過寫入。", batch, total, label))
		return
	}
	if len(unresolved) > 0 {
		missing := make(map[int64]bool, len(unresolved))
		for _, segment := range unresolved {
			missing[numberOf(segment["id"])] = true
		}
		ids := make([]int, 0, len(unresolved))
		earliest := numberOf(unresolved[0]["start_ms"])
		for _, unit := range units {
			if missing[numberOf(unit.input["id"])] {
				for _, source := range unit.sources {
					ids = append(ids, int(numberOf(source["id"])))
					earliest = min(earliest, numberOf(source["start_ms"]))
				}
			}
		}
		action := "將略過這些字幕。"
		if willSweep {
			action = "將在補翻時再試一次。"
		}
		job.Warn(ctx, fmt.Sprintf("第 %d／%d 批%s有 %d 段字幕暫時無法取得譯文（最早位於 %s，字幕 ID：%s）。%s",
			batch, total, label, len(ids), clockText(earliest), ai.IDList(ids), action))
		if len(ids) > ai.TranslationIDLimit {
			for chunk := range slices.Chunk(ids[ai.TranslationIDLimit:], ai.TranslationIDLimit) {
				job.Warn(ctx, fmt.Sprintf("第 %d／%d 批%s的其餘缺漏字幕 ID：%s。", batch, total, label, ai.IDList(chunk)))
			}
		}
	}
}

type translationBatchProgress struct {
	empty   int
	any     bool
	lastErr error
}

func (p *translationBatchProgress) observe(result backgroundTranslationResult) error {
	switch {
	case len(result.translated) > 0:
		p.any = true
		p.empty = 0
	case len(result.unresolved) > 0:
		p.empty++
		p.lastErr = result.lastErr
		if p.empty >= 2 {
			return p.failure("連續兩批字幕未取得任何可用譯文，停止翻譯。")
		}
	}
	return nil
}

func (p *translationBatchProgress) noTranslationsError() error {
	if !p.any && p.empty > 0 {
		return p.failure("這次翻譯未取得任何可用譯文。")
	}
	return nil
}

func (p *translationBatchProgress) failure(message string) error {
	return &translationExhaustedError{message: message, cause: p.lastErr}
}

// translationExhaustedError means the job has spent its recovery budget.
type translationExhaustedError struct {
	message string
	cause   error
}

func (e *translationExhaustedError) Error() string {
	if e.cause == nil {
		return e.message
	}
	return e.message + " " + e.cause.Error()
}

func (e *translationExhaustedError) Unwrap() error { return e.cause }

func translateBackgroundBatch(ctx context.Context, job *jobs.Context, complete ai.CompleteFunc,
	input []map[string]any, terms []ai.GlossaryTerm, preceding string, batch, total int) (backgroundTranslationResult, error) {
	checked := func(messages []ai.Message, jsonMode bool) (string, error) {
		if err := job.Check(ctx); err != nil {
			return "", err
		}
		return complete(messages, jsonMode)
	}
	outcome, err := translateCueBatchTolerant(ctx, checked, input, terms, preceding, func(count int) {
		job.Note(ctx, fmt.Sprintf("第 %d／%d 批改用精簡提示補送 %d 段缺漏字幕。", batch, total, count))
	}, func(leftSize, rightSize int) {
		job.Warn(ctx, translateSplitMessage(batch, total, leftSize, rightSize))
	})
	if len(outcome.translated) > 0 {
		if err == nil {
			outcome.translated, err = reviewTranslations(ctx, job, checked, input, outcome.translated, terms)
		} else if !jobStopError(ctx, err) {
			outcome.translated = markDoubtedTranslations(ctx, job, input, outcome.translated, terms)
		}
		if len(outcome.translated)+len(outcome.unresolved) != len(input) {
			accepted := make(map[int64]bool, len(outcome.translated))
			for _, row := range outcome.translated {
				accepted[numberOf(row["id"])] = true
			}
			outcome.unresolved = nil
			for _, row := range input {
				if !accepted[numberOf(row["id"])] {
					outcome.unresolved = append(outcome.unresolved, row)
				}
			}
		}
	}
	return outcome, err
}

// fillMissingTranslations translates the segments that still have no
// translation, in one pass using the surrounding source as context. Segments still
// missing afterwards are reported, not fatal. A sweep (the end of a full
// translation) stays quiet when nothing is missing.
func (s *Server) fillMissingTranslations(ctx context.Context, job *jobs.Context, provider ai.Provider, low, high int, sweep bool) error {
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	revision := numberOf(video["current_subtitle_revision"])
	if edited, err := s.editedMeanwhile(ctx, job); err != nil {
		return err
	} else if edited { // from here on their revision counts as the one of this job
		if _, err := job.SaveCheckpoint(ctx, map[string]any{editedCheckpoint: true}); err != nil {
			return err
		}
	}
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		if job.Kind == "translate" {
			return errors.New("沒有可翻譯的字幕。")
		}
		return nil
	}
	cues, err := s.store.ListTranslationCues(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	missing := missingTranslationSegments(segments, cues)
	if len(missing) == 0 {
		if sweep {
			return nil
		}
		return report(ctx, job, translateFillStep, progressOf(high), "所有字幕都已有譯文，不需補翻。")
	}
	wanted := make(map[int64]bool, len(missing))
	for _, segment := range missing {
		wanted[numberOf(segment["id"])] = true
	}
	units := subtitleTranslationUnits(segments, translationLanguage(video, job), wanted)
	total := (len(units) + transcriptBatchSize - 1) / transcriptBatchSize
	if err := report(ctx, job, translateFillStep, progressOf(low),
		fmt.Sprintf("共有 %d 段字幕尚未翻譯，開始補翻。", len(missing))); err != nil {
		return err
	}
	complete := s.jobCompleteForJob(ctx, provider, job, "translate")
	terms, err := s.videoTerms(ctx, job, provider, segments)
	if err != nil {
		return err
	}
	var progress translationBatchProgress
	var stopped error
	for index := 0; index < total; index++ {
		if err := job.Check(ctx); err != nil {
			return err
		}
		offset := index * transcriptBatchSize
		end := min(len(units), offset+transcriptBatchSize)
		batch := units[offset:end]
		input, preceding := translationInputs(batch, segments)
		outcome, batchErr := translateBackgroundBatch(ctx, job, complete, input, terms, preceding, index+1, total)
		if batchErr != nil && jobStopError(ctx, batchErr) {
			return batchErr
		}
		saved, err := s.saveTranslatedBatch(ctx, job, batch, outcome.translated, &revision)
		if err != nil {
			return err
		}
		translateBatchProblems(ctx, job, "補翻", index+1, total, batch, outcome.unresolved, saved, false)
		if saved && len(outcome.translated) > 0 {
			if _, err := job.SaveCheckpoint(ctx, map[string]any{"subtitle_revision": revision}); err != nil {
				return err
			}
		}
		if batchErr != nil {
			var providerErr *ai.PlainError
			if sweep && (errors.As(batchErr, &providerErr) || isReservationRefusal(batchErr)) {
				job.Warn(ctx, "補翻已停止。"+batchErr.Error())
				break
			}
			return batchErr
		}
		if err := progress.observe(outcome); err != nil {
			if sweep {
				job.Warn(ctx, err.Error())
			} else {
				stopped = err
			}
			break
		}
		if !saved {
			break
		}
		if err := report(ctx, job, translateFillStep, progressOf(low+(high-low)*(index+1)/total),
			fmt.Sprintf("已完成第 %d／%d 批補翻。", index+1, total)); err != nil {
			return err
		}
	}
	segments, err = s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	cues, err = s.store.ListTranslationCues(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if remaining := missingTranslationSegments(segments, cues); len(remaining) > 0 {
		job.Warn(ctx, fmt.Sprintf("仍有 %d 段字幕未取得譯文（最早位於 %s），播放時會顯示「（尚未翻譯）」；可在字幕區按「補翻缺漏」重試。",
			len(remaining), clockText(numberOf(remaining[0]["start_ms"]))))
		if !sweep && stopped == nil {
			stopped = progress.noTranslationsError()
		}
	}
	return stopped
}
