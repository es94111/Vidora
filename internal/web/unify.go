package web

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
)

// The 統一譯法 pass: review every translated unit of a video against the
// glossary and the video's own wording, then rewrite only the inconsistent
// renderings as one subtitle revision (the previous text is archived).

// jobStepUnifyTerms is the 統一譯法 step. As the standalone unify_terms kind it
// runs on demand and fails loudly; as the polish step of a translation job it
// only warns on failure (runJobSteps), because the translations are already
// saved. The 補翻缺漏 scope promises to keep every existing translation, so the
// pass never runs there.
func (s *Server) jobStepUnifyTerms(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "unify_terms") {
		return nil
	}
	if job.Kind == "translate" && translateScope(job) == translateScopeMissing {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"unify_terms": true, "unified_count": 0, "unify_skipped": "fill_scope",
		}); err != nil {
			return err
		}
		return nil
	}
	at := progressOf
	if job.Kind != "unify_terms" {
		// 併入翻譯工作時，進度條由該工作的進度窗口管理，這裡只發布訊息。
		at = func(int) *int { return nil }
	}
	return s.unifyTermsPass(ctx, job, at)
}

// unifyTermsPass runs the whole consistency pass and writes one subtitle
// revision. at maps a pass percentage to the job progress the caller wants.
func (s *Server) unifyTermsPass(ctx context.Context, job *jobs.Context, at func(int) *int) error {
	if checkpointBool(job, "unify_terms") {
		return nil
	}
	provider, err := s.requireAI(ctx, "統一譯法")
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
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	if len(segments) == 0 {
		return errors.New(messageTranslateNoSubtitles)
	}
	cues, err := s.store.ListTranslationCues(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	items := unifyItems(segments, cues)
	if len(items) == 0 {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{"unify_terms": true, "unified_count": 0}); err != nil {
			return err
		}
		return report(ctx, job, "統一譯法", at(100), "沒有已翻譯的字幕可供統一。")
	}
	if err := report(ctx, job, "統一譯法", at(5),
		fmt.Sprintf("開始檢查 %d 段譯文的譯法一致性。", len(items))); err != nil {
		return err
	}
	complete := s.jobCompleteForJob(ctx, provider, job, "unify_terms")
	fixes, err := ai.UnifyCueTexts(complete, items, ai.GlossaryTerms(job.Glossary),
		func(stage string, done, total int) error {
			if err := job.Check(ctx); err != nil {
				return err
			}
			label, low := "檢查譯法", 5
			if stage == "fix" {
				label, low = "修正譯法", 45
			}
			return report(ctx, job, "統一譯法", at(low+40*done/total),
				fmt.Sprintf("已完成第 %d／%d 批%s。", done, total, label))
		})
	if err != nil {
		return err
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	if len(fixes) == 0 {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{"unify_terms": true, "unified_count": 0}); err != nil {
			return err
		}
		return report(ctx, job, "統一譯法", at(100), "譯法已一致，沒有需要修正的段落。")
	}
	plan := unifyWrites(segments, cues, items, fixes)
	base := int64(numberOf(video["current_subtitle_revision"]))
	saved, err := s.store.UpdateJobTranslations(ctx, job.JobID, job.LeaseOwner, job.VideoID,
		plan.translations, jobOwner(job), plan.expected, plan.cues, &base)
	if err != nil {
		if errors.Is(err, store.ErrTranslationJobLeaseLost) {
			return jobs.ErrLeaseLost
		}
		if errors.Is(err, store.ErrTranslationJobCancelled) {
			return jobs.ErrCancelled
		}
		return err
	}
	if saved == nil {
		return errors.New("影片已不存在，統一結果未寫入。")
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{"unify_terms": true, "unified_count": len(fixes)}); err != nil {
		return err
	}
	return report(ctx, job, "統一譯法", at(100),
		fmt.Sprintf("已統一 %d 段譯文的譯法；舊譯文已存為字幕修訂版本。", len(fixes)))
}

// unifySegmentItem is one standalone translated segment, if it has both a
// source and a translation to review.
func unifySegmentItem(segment map[string]any) (ai.UnifyItem, bool) {
	source := textValue(segment["source_text"])
	text := textValue(segment["translated_text"])
	if source == "" || text == "" {
		return ai.UnifyItem{}, false
	}
	return ai.UnifyItem{ID: int64(numberOf(segment["id"])), Source: source, Text: text}, true
}

// unifyItems groups the live subtitles into the translated units the
// consistency pass reviews. A grouped cue is one unit whose translation lives
// on its first member (the layout translationWrites produces); every other
// segment with its own translation is its own unit.
func unifyItems(segments, cues []map[string]any) []ai.UnifyItem {
	groups := captions.TranslationGroups(segments, cues)
	items := []ai.UnifyItem{}
	next := 0
	appendRange := func(from, to int) {
		for index := from; index < to; index++ {
			if item, ok := unifySegmentItem(segments[index]); ok {
				items = append(items, item)
			}
		}
	}
	for _, group := range groups {
		appendRange(next, group.SourceStart)
		first := segments[group.SourceStart]
		items = append(items, ai.UnifyItem{
			ID:     int64(numberOf(first["id"])),
			Source: group.SourceText,
			Text:   textValue(first["translated_text"]),
		})
		next = group.SourceEnd
	}
	appendRange(next, len(segments))
	return items
}

// unifyWritePlan is one UpdateJobTranslations call: the segment texts, the
// replacement cue rows and the source texts the write is conditioned on.
type unifyWritePlan struct {
	translations []store.TranslationText
	cues         []any
	expected     map[int64]string
}

// unifyCueIDs decodes the segment ids one cue covers. Stored cue sources are
// stringified ids, so they are parsed through the canonical segment key.
func unifyCueIDs(cue map[string]any) []int64 {
	ids := []int64{}
	values, _ := cue["source_segment_ids"].([]any)
	for _, raw := range values {
		if parsed, err := strconv.ParseInt(segmentKey(raw), 10, 64); err == nil {
			ids = append(ids, parsed)
		}
	}
	return ids
}

// unifyIDsAsAny renders ids the way the store's cue insert decodes them.
func unifyIDsAsAny(ids []int64) []any {
	values := make([]any, 0, len(ids))
	for _, id := range ids {
		values = append(values, id)
	}
	return values
}

// unifyWrites turns the fixes into one write: segment texts plus the cue rows
// that replace the ones the store's retranslation rules delete. A cue touching
// a written segment is deleted and must be provided again — cloned untouched
// when its unit did not change, replaced by one whole cue when it did.
func unifyWrites(segments, cues []map[string]any, items []ai.UnifyItem, fixes map[int64]string) unifyWritePlan {
	indexOf := map[int64]int{}
	groupsByFirst := map[int64]captions.TranslationGroup{}
	for index, segment := range segments {
		indexOf[int64(numberOf(segment["id"]))] = index
	}
	for _, group := range captions.TranslationGroups(segments, cues) {
		groupsByFirst[int64(numberOf(segments[group.SourceStart]["id"]))] = group
	}
	currentText := func(id int64) string {
		if index, ok := indexOf[id]; ok {
			return textValue(segments[index]["translated_text"])
		}
		return ""
	}

	written := map[int64]string{}
	fixed := map[int64]bool{}
	replacement := map[int64]any{} // first segment id → the one cue row to insert
	for _, item := range items {
		text, ok := fixes[item.ID]
		if !ok {
			continue
		}
		fixed[item.ID] = true
		if group, grouped := groupsByFirst[item.ID]; grouped {
			cue := cues[group.CueIndex]
			memberIDs := unifyCueIDs(cue)
			for _, id := range memberIDs {
				if id == item.ID {
					written[id] = text
				} else {
					written[id] = currentText(id)
				}
				fixed[id] = true
			}
			replacement[item.ID] = map[string]any{
				"text":               text,
				"start_ms":           cue["start_ms"],
				"end_ms":             cue["end_ms"],
				"source_segment_ids": unifyIDsAsAny(memberIDs),
			}
			continue
		}
		written[item.ID] = text
		index := indexOf[item.ID]
		replacement[item.ID] = map[string]any{
			"text":               text,
			"start_ms":           segments[index]["start_ms"],
			"end_ms":             segments[index]["end_ms"],
			"source_segment_ids": []any{item.ID},
		}
	}

	// Every cue touching a written segment is deleted by the write, so each
	// one must be provided again; touching a cue also writes its other
	// members (unchanged) so the store's coverage rule is satisfied.
	handled := make([]bool, len(cues))
	touchesFixed := make([]bool, len(cues))
	for changed := true; changed; {
		changed = false
		for index, cue := range cues {
			if handled[index] {
				continue
			}
			ids := unifyCueIDs(cue)
			touches := false
			for _, id := range ids {
				if _, ok := written[id]; ok {
					touches = true
				}
			}
			if !touches {
				continue
			}
			for _, id := range ids {
				if _, ok := written[id]; !ok {
					written[id] = currentText(id)
					changed = true
				}
				if fixed[id] {
					touchesFixed[index] = true
				}
			}
			handled[index] = true
		}
	}

	plan := unifyWritePlan{expected: map[int64]string{}}
	// A cue touching a fixed unit is dropped: either it is the unit's stale
	// pre-fix cue or a member fragment, and the unit's replacement row covers
	// the display again. Cues of unchanged units are cloned as they are.
	for index, cue := range cues {
		if !handled[index] || touchesFixed[index] {
			continue
		}
		plan.cues = append(plan.cues, map[string]any{
			"text":               textValue(cue["text"]),
			"start_ms":           cue["start_ms"],
			"end_ms":             cue["end_ms"],
			"source_segment_ids": unifyIDsAsAny(unifyCueIDs(cue)),
			"source_word_ranges": cue["source_word_ranges"],
		})
	}
	for _, row := range replacement {
		plan.cues = append(plan.cues, row)
	}
	for _, segment := range segments {
		id := int64(numberOf(segment["id"]))
		text, ok := written[id]
		if !ok {
			continue
		}
		plan.translations = append(plan.translations, store.TranslationText{ID: id, Text: text})
		plan.expected[id] = textValue(segment["source_text"])
	}
	return plan
}
