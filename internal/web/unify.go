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

// editedCheckpoint is set when a person changed the subtitles during the job.
const editedCheckpoint = "edited_meanwhile"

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
	// The translate step was skipped entirely (no chat AI on a transcription):
	// there is nothing new to unify, and warning about a retry that needs the
	// same missing key would be a false alarm.
	if skipped := textValue(job.Checkpoint["translate_skipped"]); skipped != "" {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"unify_terms": true, "unified_count": 0, "unify_skipped": skipped,
		}); err != nil {
			return err
		}
		return nil
	}
	progressFor := progressOf
	if job.Kind != "unify_terms" {
		if edited, err := s.editedMeanwhile(ctx, job); err != nil {
			return err
		} else if edited {
			job.Note(ctx, "翻譯期間有人修改字幕，略過全片核對與自動統一譯法；可在字幕編輯區按「統一譯法」。")
			_, err := job.SaveCheckpoint(ctx, map[string]any{"unify_terms": true, "unified_count": 0, "unify_skipped": "edited"})
			return err
		}
		// 併入翻譯工作時，進度條由該工作的進度窗口管理，這裡只發布訊息。
		progressFor = func(int) *int { return nil }
		if err := s.repairMisplacedRows(ctx, job); err != nil {
			return err
		}
	}
	return s.unifyTermsPass(ctx, job, progressFor)
}

// editedMeanwhile reports whether somebody else changed the subtitles since this
// job wrote them. A check of the whole track cannot tell such a line from the
// job's own work and would undo it.
func (s *Server) editedMeanwhile(ctx context.Context, job *jobs.Context) (bool, error) {
	if checkpointBool(job, editedCheckpoint) {
		return true, nil
	}
	video, err := s.jobVideo(ctx, job, false)
	if err != nil || video == nil {
		return false, err
	}
	written, known := job.Checkpoint["subtitle_revision"]
	return known && numberOf(written) != numberOf(video["current_subtitle_revision"]), nil
}

// repairMisplacedRows looks at the finished translation as a whole. Only here
// are the neighbours across two batches visible, and only the whole talk shows
// how its words are usually translated.
func (s *Server) repairMisplacedRows(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "placement_checked") {
		return nil
	}
	provider, err := s.requireAI(ctx, "核對譯文位置")
	if err != nil {
		return err
	}
	video, segments, cues, err := s.subtitleTrack(ctx, job)
	if err != nil {
		return err
	}
	items := unifyItems(segments, cues)
	rows, drafts := make([]map[string]any, len(items)), make([]map[string]any, len(items))
	for i, item := range items {
		rows[i] = map[string]any{"id": item.ID, "source_text": item.Source}
		drafts[i] = map[string]any{"id": item.ID, "text": item.Text}
	}
	terms, err := s.videoTerms(ctx, job, provider, segments)
	if err != nil {
		return err
	}
	complete := s.jobCompleteForJob(ctx, provider, job, "translate")
	repaired, stats, repairErr := ai.RepairTranslations(complete, rows, drafts, terms, trackRepairLimit(len(items)))
	if repairErr != nil && jobStopError(ctx, repairErr) {
		return repairErr
	}
	if stats.Flagged > 0 {
		job.Note(ctx, fmt.Sprintf("核對全片譯文位置，單獨重譯 %d 段，採用 %d 段。原因 %v。", stats.Flagged, stats.Repaired, stats.Reasons))
	}
	fixes := map[int64]string{}
	for i, row := range repaired {
		if text := textValue(row["text"]); text != items[i].Text {
			fixes[items[i].ID] = text
		}
	}
	if len(fixes) > 0 {
		if err := s.writeFixes(ctx, job, video, segments, cues, items, fixes); err != nil {
			return err
		}
	}
	_, err = job.SaveCheckpoint(ctx, map[string]any{"placement_checked": true})
	return err
}

// trackRepairLimit bounds the requests of one check over a whole track.
func trackRepairLimit(units int) int { return 8 + units/10 }

// subtitleTrack reads the live subtitles of the video of a job.
func (s *Server) subtitleTrack(ctx context.Context, job *jobs.Context) (video map[string]any, segments, cues []map[string]any, err error) {
	if video, err = s.jobVideo(ctx, job, false); err != nil {
		return nil, nil, nil, err
	}
	if video == nil {
		return nil, nil, nil, errors.New("影片已不存在。")
	}
	if segments, err = s.store.ListSegments(ctx, job.VideoID, jobOwner(job)); err != nil {
		return nil, nil, nil, err
	}
	if len(segments) == 0 {
		return nil, nil, nil, errors.New(messageTranslateNoSubtitles)
	}
	cues, err = s.store.ListTranslationCues(ctx, job.VideoID, jobOwner(job))
	return video, segments, cues, err
}

// writeFixes replaces the text of whole units as one subtitle revision.
func (s *Server) writeFixes(ctx context.Context, job *jobs.Context, video map[string]any, segments, cues []map[string]any, items []ai.UnifyItem, fixes map[int64]string) error {
	plan := unifyWrites(segments, cues, items, fixes)
	base := int64(numberOf(video["current_subtitle_revision"]))
	saved, err := s.store.UpdateJobTranslations(ctx, job.JobID, job.LeaseOwner, job.VideoID,
		plan.translations, jobOwner(job), plan.expected, plan.cues, &base)
	switch {
	case errors.Is(err, store.ErrTranslationJobLeaseLost):
		return jobs.ErrLeaseLost
	case errors.Is(err, store.ErrTranslationJobCancelled):
		return jobs.ErrCancelled
	case err != nil:
		return err
	case saved == nil:
		return errors.New("影片已不存在，修正結果未寫入。")
	}
	_, err = job.SaveCheckpoint(ctx, map[string]any{"subtitle_revision": base + 1})
	return err
}

// unifyTermsPass runs the whole consistency pass and writes one subtitle
// revision. progressFor maps a pass percentage to the job progress the caller
// wants. The caller owns the unify_terms checkpoint guard.
func (s *Server) unifyTermsPass(ctx context.Context, job *jobs.Context, progressFor func(int) *int) error {
	provider, err := s.requireAI(ctx, "統一譯法")
	if err != nil {
		return err
	}
	video, segments, cues, err := s.subtitleTrack(ctx, job)
	if err != nil {
		return err
	}
	unifyNothing := func(message string) error {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{"unify_terms": true, "unified_count": 0}); err != nil {
			return err
		}
		return report(ctx, job, "統一譯法", progressFor(100), message)
	}
	items := unifyItems(segments, cues)
	if len(items) == 0 {
		return unifyNothing("沒有已翻譯的字幕可供統一。")
	}
	if err := report(ctx, job, "統一譯法", progressFor(5),
		fmt.Sprintf("開始檢查 %d 段譯文的譯法一致性。", len(items))); err != nil {
		return err
	}
	terms, err := s.videoTerms(ctx, job, provider, segments)
	if err != nil {
		return err
	}
	complete := s.jobCompleteForJob(ctx, provider, job, "unify_terms")
	fixes, err := ai.UnifyCueTexts(complete, items, terms,
		func(stage string, done, total int) error {
			if err := job.Check(ctx); err != nil {
				return err
			}
			label, low := "檢查譯法", 5
			if stage == "fix" {
				label, low = "修正譯法", 45
			}
			return report(ctx, job, "統一譯法", progressFor(low+40*done/total),
				fmt.Sprintf("已完成第 %d／%d 批%s。", done, total, label))
		})
	if err != nil {
		return err
	}
	if err := job.Check(ctx); err != nil {
		return err
	}
	rejected := map[string]int{}
	for _, item := range items {
		if text, ok := fixes[item.ID]; ok {
			if reason := ai.UnifyFixIssue(item, text, terms); reason != "" {
				delete(fixes, item.ID)
				rejected[reason]++
			}
		}
	}
	if len(rejected) > 0 {
		job.Warn(ctx, fmt.Sprintf("統一譯法未通過複核，相關片段保留原譯。原因 %v。", rejected))
	}
	if len(fixes) == 0 {
		return unifyNothing("譯法已一致，沒有需要修正的段落。")
	}
	if err := s.writeFixes(ctx, job, video, segments, cues, items, fixes); err != nil {
		return err
	}
	if _, err := job.SaveCheckpoint(ctx, map[string]any{"unify_terms": true, "unified_count": len(fixes)}); err != nil {
		return err
	}
	return report(ctx, job, "統一譯法", progressFor(100),
		fmt.Sprintf("已統一 %d 段譯文的譯法；舊譯文已存為字幕修訂版本。", len(fixes)))
}

// unifySegmentItem is one standalone translated unit, if it has both a source
// and a translation to review.
func unifySegmentItem(id any, source, text string) (ai.UnifyItem, bool) {
	if source == "" || text == "" {
		return ai.UnifyItem{}, false
	}
	return ai.UnifyItem{ID: int64(numberOf(id)), Source: source, Text: text}, true
}

// unifyMergedCues indexes the multi-id word-aligned cues the merge feature
// (MergeTranslationCues) produces: one unit whose text every member segment
// mirrors (refreshSegmentTranslationText) and whose word ranges concatenate
// the merged cues' ranges on the cue row itself.
func unifyMergedCues(cues []map[string]any) (map[int64]map[string]any, map[int64]bool) {
	byFirst := map[int64]map[string]any{}
	members := map[int64]bool{}
	for _, cue := range cues {
		ids := unifyCueIDs(cue)
		ranges, _ := cue["source_word_ranges"].([]any)
		if len(ids) < 2 || len(ranges) == 0 || textValue(cue["text"]) == "" {
			continue
		}
		if _, exists := byFirst[ids[0]]; !exists {
			byFirst[ids[0]] = cue
		}
		for _, id := range ids {
			members[id] = true
		}
	}
	return byFirst, members
}

// unifyItems groups the live subtitles into the translated units the
// consistency pass reviews. A grouped cue is one unit whose translation lives
// on its first member (the layout translationWrites produces); a merged
// multi-id word-aligned cue is one unit whose text every member mirrors; every
// other segment with its own translation is its own unit.
func unifyItems(segments, cues []map[string]any) []ai.UnifyItem {
	groups := captions.TranslationGroups(segments, cues)
	mergedByFirst, mergedMembers := unifyMergedCues(cues)
	segmentByID := map[int64]map[string]any{}
	for _, segment := range segments {
		segmentByID[int64(numberOf(segment["id"]))] = segment
	}
	items := []ai.UnifyItem{}
	next := 0
	appendRange := func(from, to int) {
		for index := from; index < to; index++ {
			segment := segments[index]
			id := int64(numberOf(segment["id"]))
			if cue, first := mergedByFirst[id]; first {
				ids := unifyCueIDs(cue)
				parts := make([]string, 0, len(ids))
				for _, memberID := range ids {
					if member, ok := segmentByID[memberID]; ok {
						parts = append(parts, textValue(member["source_text"]))
					}
				}
				items = append(items, ai.UnifyItem{
					ID:     id,
					Source: captions.JoinSourceWords(parts),
					Text:   textValue(cue["text"]),
				})
				continue
			}
			if mergedMembers[id] {
				continue
			}
			if item, ok := unifySegmentItem(segment["id"],
				textValue(segment["source_text"]), textValue(segment["translated_text"])); ok {
				items = append(items, item)
			}
		}
	}
	for _, group := range groups {
		appendRange(next, group.SourceStart)
		first := segments[group.SourceStart]
		if item, ok := unifySegmentItem(first["id"],
			group.SourceText, textValue(first["translated_text"])); ok {
			items = append(items, item)
		}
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
	mergedByFirst, _ := unifyMergedCues(cues)
	for _, item := range items {
		text, ok := fixes[item.ID]
		if !ok {
			continue
		}
		fixed[item.ID] = true
		if cue, merged := mergedByFirst[item.ID]; merged {
			// A merged word-aligned cue is one unit: rewrite its text, keep
			// its concatenated word ranges and bounds, and let every member
			// mirror the text exactly like refreshSegmentTranslationText.
			ids := unifyCueIDs(cue)
			for _, id := range ids {
				written[id] = text
				fixed[id] = true
			}
			replacement[item.ID] = map[string]any{
				"text":               text,
				"start_ms":           cue["start_ms"],
				"end_ms":             cue["end_ms"],
				"source_segment_ids": unifyIDsAsAny(ids),
				"source_word_ranges": cue["source_word_ranges"],
			}
			continue
		}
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
	// Word-aligned fragment cues carry per-word source ranges. The rewritten
	// text can no longer split at the old cuts, but the replacement cue keeps
	// the word correspondence by concatenating the dropped cues' ranges in
	// cue order (README: 保留來源片段與字詞範圍的對應).
	for _, cue := range cues {
		ranges, _ := cue["source_word_ranges"].([]any)
		if len(ranges) == 0 {
			continue
		}
		ids := unifyCueIDs(cue)
		if len(ids) != 1 {
			continue
		}
		row, ok := replacement[ids[0]].(map[string]any)
		if !ok {
			continue
		}
		kept, _ := row["source_word_ranges"].([]any)
		row["source_word_ranges"] = append(kept, ranges...)
		start, end := numberOf(row["start_ms"]), numberOf(row["end_ms"])
		if cueStart := numberOf(cue["start_ms"]); cueStart >= 0 && cueStart < start {
			start = cueStart
		}
		if cueEnd := numberOf(cue["end_ms"]); cueEnd > end {
			end = cueEnd
		}
		row["start_ms"], row["end_ms"] = start, end
	}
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
