package web

import (
	"context"
	"errors"
	"fmt"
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
func (s *Server) saveTranslatedBatch(ctx context.Context, job *jobs.Context, batch, translated []map[string]any) (bool, error) {
	byID := make(map[int64]map[string]any, len(translated))
	for _, result := range translated {
		byID[numberOf(result["id"])] = result
	}
	translations := make([]store.TranslationText, 0, len(batch))
	expected := map[int64]string{}
	cues := []any{}
	for _, item := range batch {
		id := numberOf(item["id"])
		result, ok := byID[id]
		if !ok {
			continue
		}
		translations = append(translations, store.TranslationText{ID: id, Text: textValue(result["text"])})
		expected[id] = textValue(item["source_text"])
		if list, ok := result["cues"].([]any); ok {
			cues = append(cues, list...)
		}
	}
	if len(translations) == 0 {
		return true, nil
	}
	if _, err := s.store.UpdateTranslations(ctx, job.VideoID, translations, jobOwner(job), expected, cues, nil); err != nil {
		var invalid *store.ValidationError
		if errors.As(err, &invalid) {
			return false, nil
		}
		return false, err
	}
	written, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return false, err
	}
	if written == nil {
		return false, errors.New("影片已不存在。")
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{
		"subtitle_revision": numberOf(written["current_subtitle_revision"]),
	}); err != nil {
		return false, err
	}
	return true, nil
}

// translateBatchProblems logs what a batch left behind: segments the model
// could not translate and batches the store refused because the subtitles
// changed meanwhile.
func translateBatchProblems(ctx context.Context, job *jobs.Context, label string, batch, total int, unresolved []map[string]any, saved bool) {
	if !saved {
		warn(ctx, job, fmt.Sprintf("第 %d／%d 批%s時字幕已變更，略過寫入；變更的段落會在補翻時處理。", batch, total, label))
		return
	}
	if len(unresolved) > 0 {
		warn(ctx, job, fmt.Sprintf("第 %d／%d 批有 %d 段字幕暫時無法取得譯文（最早位於 %s），將略過並在補翻時再試一次。",
			batch, total, len(unresolved), clockText(numberOf(unresolved[0]["start_ms"]))))
	}
}

// fillMissingTranslations translates the segments that still have no
// translation, in batches of transcriptBatchSize with the four preceding
// segments of the whole transcript as context, in one pass. Segments still
// missing afterwards are reported, not fatal. A sweep (the end of a full
// translation) stays quiet when nothing is missing.
func (s *Server) fillMissingTranslations(ctx context.Context, job *jobs.Context, provider ai.Provider, low, high int, sweep bool) error {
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
	positions := make(map[int64]int, len(segments))
	for index, segment := range segments {
		positions[numberOf(segment["id"])] = index
	}
	total := (len(missing) + transcriptBatchSize - 1) / transcriptBatchSize
	if err := report(ctx, job, translateFillStep, progressOf(low),
		fmt.Sprintf("共有 %d 段字幕尚未翻譯，開始補翻。", len(missing))); err != nil {
		return err
	}
	complete := s.jobCompleteForJob(ctx, provider, job, "translate")
	terms := ai.GlossaryTerms(job.Glossary)
	for index := 0; index < total; index++ {
		if err := job.Check(ctx); err != nil {
			return err
		}
		offset := index * transcriptBatchSize
		end := offset + transcriptBatchSize
		if end > len(missing) {
			end = len(missing)
		}
		batch := missing[offset:end]
		first := positions[numberOf(batch[0]["id"])]
		contextStart := first - translateContextSegments
		if contextStart < 0 {
			contextStart = 0
		}
		parts := []string{}
		for _, item := range segments[contextStart:first] {
			parts = append(parts, textValue(item["source_text"]))
		}
		translated, unresolved, err := translateCueBatchTolerant(ctx, complete, batch, terms, strings.Join(parts, " "),
			func(attempt, replyRunes int, retryErr error) {
				warn(ctx, job, translateRetryMessage(index+1, total, attempt, replyRunes, retryErr))
			}, func(leftSize, rightSize int) {
				warn(ctx, job, translateSplitMessage(index+1, total, leftSize, rightSize))
			})
		if err != nil {
			return err
		}
		saved, err := s.saveTranslatedBatch(ctx, job, batch, translated)
		if err != nil {
			return err
		}
		translateBatchProblems(ctx, job, "補翻", index+1, total, unresolved, saved)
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
		warn(ctx, job, fmt.Sprintf("仍有 %d 段字幕未取得譯文（最早位於 %s），播放時會顯示「（尚未翻譯）」；可在字幕區按「補翻缺漏」重試。",
			len(remaining), clockText(numberOf(remaining[0]["start_ms"]))))
	}
	return nil
}
