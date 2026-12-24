package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/subtitles"
)

// Transcript and translated-cue edits, mirrored from vidora/store.py.
//
// Both are revisions: a segment edit invalidates the cues that pointed at it,
// and a cue edit rewrites the translated text of the segments it covers, so the
// two tables cannot drift apart.

// segmentEditCoalesceSeconds folds rapid edits into one snapshot.
const segmentEditCoalesceSeconds = 600

// ownedContextTx reports the video's bookkeeping row only when the caller owns
// it, mirroring store._owned_context.
func ownedContextTx(tx *sql.Tx, videoID string, owner *string) (map[string]any, error) {
	state, err := videoContextTx(tx, videoID)
	if err != nil || state == nil {
		return nil, err
	}
	if owner != nil && textOf(state["owner"]) != *owner {
		return nil, nil
	}
	return state, nil
}

// cueRow reads one cue with its JSON columns decoded.
func cueRow(tx *sql.Tx, query string, args ...any) (map[string]any, error) {
	cue := map[string]any{}
	var id, ordinal, start, end int64
	var text, segmentsJSON, rangesJSON string
	err := tx.QueryRow(query, args...).Scan(
		&id, &ordinal, &start, &end, &text, &segmentsJSON, &rangesJSON)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cue["id"] = id
	cue["ordinal"] = ordinal
	cue["start_ms"] = start
	cue["end_ms"] = end
	cue["text"] = text
	cue["source_segment_ids"] = jsonLoads(segmentsJSON, []any{})
	cue["source_word_ranges"] = jsonLoads(rangesJSON, []any{})
	return cue, nil
}

const cueColumns = "id, ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json"

// refreshSegmentTranslationText rebuilds a segment's translated text from the
// cues that cover it, because a cue may span several segments.
func refreshSegmentTranslationText(tx *sql.Tx, videoID string, sourceIDs []int64) error {
	cues, err := translationCuesTx(tx, videoID)
	if err != nil {
		return err
	}
	segments, err := readBatchCues(tx, videoID)
	if err != nil {
		return err
	}
	grouped := map[int]bool{}
	for _, group := range captions.TranslationGroups(segments, cues) {
		grouped[group.CueIndex] = true
	}
	// One pass over the cues builds each segment's text in cue order; the
	// previous nested scan walked every cue for every segment.
	wanted := make(map[int64]bool, len(sourceIDs))
	for _, segmentID := range sourceIDs {
		wanted[segmentID] = true
	}
	parts := make(map[int64][]string, len(sourceIDs))
	for index, cue := range cues {
		ids := cueIDsOf(cue)
		if grouped[index] {
			ids = ids[:1]
		}
		covered := make(map[int64]bool, len(ids))
		for _, id := range ids {
			if covered[id] || !wanted[id] {
				continue
			}
			covered[id] = true
			parts[id] = append(parts[id], textOf(cue["text"]))
		}
	}
	update, err := tx.Prepare(
		"UPDATE transcript_segments SET translated_text = ? WHERE video_id = ? AND id = ?")
	if err != nil {
		return err
	}
	defer update.Close()
	for _, segmentID := range sourceIDs {
		text := clipRunes(strings.Join(parts[segmentID], ""), 10000)
		if _, err := update.Exec(text, videoID, segmentID); err != nil {
			return err
		}
	}
	return nil
}

// UpdateSegment saves one edited transcript segment.
//
// A new source text drops the old translation unless the client sent a
// different one, so an edit never leaves a translation of the wrong words. New
// times leave the words alone, so the translation stays and moves with them.
func (s *Store) UpdateSegment(ctx context.Context, videoID string, segmentID int64, values map[string]any, owner *string) (map[string]any, error) {
	if _, present := values["start_ms"]; !present {
		if _, present := values["end_ms"]; !present {
			if _, present := values["source_text"]; !present {
				if _, present := values["translated_text"]; !present {
					return nil, nil
				}
			}
		}
	}
	var saved map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil {
			return err
		}
		if state == nil {
			return nil
		}
		var currentStart, currentEnd int64
		var currentSource, currentTranslated, timings string
		err = tx.QueryRow(
			"SELECT start_ms, end_ms, source_text, translated_text, word_timings_json FROM transcript_segments "+
				"WHERE id = ? AND video_id = ?", segmentID, videoID).Scan(
			&currentStart, &currentEnd, &currentSource, &currentTranslated, &timings)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		start := currentStart
		if raw, present := values["start_ms"]; present {
			start = toInt(raw)
		}
		if start < 0 {
			start = 0
		}
		end := currentEnd
		if raw, present := values["end_ms"]; present {
			end = toInt(raw)
		}
		if end < start+1 {
			end = start + 1
		}
		if end-start > 3_600_000 {
			return validationf("字幕片段不可超過一小時。")
		}
		var source, translated *string
		if raw, present := values["source_text"]; present {
			text := clipRunes(textOf(raw), 10000)
			source = &text
		}
		if raw, present := values["translated_text"]; present && !subtitles.ShownAsItself(currentSource, currentTranslated, textOf(raw)) {
			text := clipRunes(textOf(raw), 10000)
			translated = &text
		}
		sourceChanged := source != nil && *source != currentSource
		timeChanged := start != currentStart || end != currentEnd
		translationChanged := translated != nil && *translated != currentTranslated
		if sourceChanged {
			if translated == nil || *translated == currentTranslated {
				empty := ""
				translated = &empty
			}
		}
		if _, err := s.archiveSubtitles(tx, videoID, "edit", segmentEditCoalesceSeconds); err != nil {
			return err
		}
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		if err := bumpSubtitleRevision(tx, videoID); err != nil {
			return err
		}
		var moving []movingCue
		if timeChanged && !sourceChanged && !translationChanged {
			if moving, err = cuesMovingWith(tx, videoID, segmentID); err != nil {
				return err
			}
		}
		replaced := (sourceChanged || timeChanged || translationChanged) && len(moving) == 0
		if replaced {
			grouped, err := dropCuesCovering(tx, videoID, segmentID)
			if err != nil {
				return err
			}
			if grouped && !translationChanged {
				empty := ""
				translated = &empty
			}
		}
		var sourceArg, translatedArg any
		if source != nil {
			sourceArg = *source
		}
		if translated != nil {
			translatedArg = *translated
		}
		switch {
		case timeChanged:
			timings = "[]" // edges set by hand are meant exactly
		case sourceChanged:
			timings = correctedTimings(map[string]any{"source_text": currentSource, "word_timings_json": timings,
				"start_ms": currentStart, "end_ms": currentEnd}, *source)
		}
		if _, err := tx.Exec(
			"UPDATE transcript_segments SET start_ms = ?, end_ms = ?, "+
				"source_text = COALESCE(?, source_text), translated_text = COALESCE(?, translated_text), "+
				"word_timings_json = ? WHERE id = ? AND video_id = ?",
			start, end, sourceArg, translatedArg, timings, segmentID, videoID); err != nil {
			return err
		}
		for _, cue := range moving {
			if err := cue.follow(tx, videoID); err != nil {
				return err
			}
		}
		if replaced {
			newText := currentTranslated
			if translated != nil {
				newText = *translated
			}
			if newText != "" {
				startMs, endMs := start, end
				cue := TranslationCueInput{
					StartMs: &startMs, EndMs: &endMs, Text: clipRunes(newText, 10000),
					SourceSegmentIDs: []string{intString(segmentID)},
				}
				if err := insertTranslationCue(tx, videoID, 0, cue); err != nil {
					return err
				}
				if err := normalizeCueOrdinals(tx, videoID); err != nil {
					return err
				}
			}
		}
		saved, err = segmentRow(tx, videoID, segmentID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// movingCue is a cue with the edges of its source rows before one of them moved.
type movingCue struct {
	id, start, end, lower, upper int64
	sources                      []int64
}

// cuesMovingWith lists the cues that translate a row, alone or with others.
func cuesMovingWith(tx *sql.Tx, videoID string, segmentID int64) ([]movingCue, error) {
	cues, err := translationCuesTx(tx, videoID)
	if err != nil {
		return nil, err
	}
	var moving []movingCue
	for _, cue := range cues {
		ids := cueIDsOf(cue)
		if !slices.Contains(ids, segmentID) {
			continue
		}
		lower, upper, found, err := sourceBounds(tx, videoID, ids)
		if err != nil {
			return nil, err
		}
		if found {
			moving = append(moving, movingCue{toInt(cue["id"]), toInt(cue["start_ms"]), toInt(cue["end_ms"]), lower, upper, ids})
		}
	}
	return moving, nil
}

// follow moves the edges a cue shared with its rows to where these are now. Times
// of its own only change as far as the rows no longer reach them.
func (c movingCue) follow(tx *sql.Tx, videoID string) error {
	lower, upper, _, err := sourceBounds(tx, videoID, c.sources)
	if err != nil {
		return err
	}
	start, end := max(c.start, lower), min(c.end, upper)
	if c.start == c.lower {
		start = lower
	}
	if c.end == c.upper {
		end = upper
	}
	start = min(start, upper-1)
	_, err = tx.Exec("UPDATE translation_cues SET start_ms = ?, end_ms = ? WHERE id = ?", start, max(end, start+1), c.id)
	return err
}

// dropCuesCovering removes the cues that translated a segment whose text just
// changed.
func dropCuesCovering(tx *sql.Tx, videoID string, segmentID int64) (bool, error) {
	cues, err := translationCuesTx(tx, videoID)
	if err != nil {
		return false, err
	}
	dropped := map[int]bool{}
	hasMultiSource := false
	for index, cue := range cues {
		ids := cueIDsOf(cue)
		for _, id := range ids {
			if id == segmentID {
				dropped[index] = true
				hasMultiSource = hasMultiSource || len(ids) > 1
				break
			}
		}
	}
	inGroup := false
	if hasMultiSource {
		segments, err := readBatchCues(tx, videoID)
		if err != nil {
			return false, err
		}
		for _, group := range captions.TranslationGroups(segments, cues) {
			if dropped[group.CueIndex] {
				anchor := toInt(segments[group.SourceStart]["id"])
				if _, err := tx.Exec("UPDATE transcript_segments SET translated_text = '' WHERE id = ?", anchor); err != nil {
					return false, err
				}
				inGroup = true
			}
		}
	}
	for index := range dropped {
		if _, err := tx.Exec("DELETE FROM translation_cues WHERE id = ?", toInt(cues[index]["id"])); err != nil {
			return false, err
		}
	}
	return inGroup, nil
}

// segmentRow reads one segment with its word timings decoded.
func segmentRow(tx *sql.Tx, videoID string, segmentID int64) (map[string]any, error) {
	segment := map[string]any{}
	var id, ordinal, start, end int64
	var source, translated, timings string
	var speaker sql.NullString
	err := tx.QueryRow(
		"SELECT id, ordinal, start_ms, end_ms, source_text, translated_text, "+
			"word_timings_json, speaker FROM transcript_segments WHERE id = ? AND video_id = ?",
		segmentID, videoID).Scan(&id, &ordinal, &start, &end, &source, &translated, &timings, &speaker)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	segment["id"] = id
	segment["ordinal"] = ordinal
	segment["start_ms"] = start
	segment["end_ms"] = end
	segment["source_text"] = source
	segment["translated_text"] = translated
	segment["word_timings"] = jsonLoads(timings, []any{})
	segment["speaker"] = nullableString(pointerOf(speaker))
	return segment, nil
}

// sourceBounds returns the earliest start and latest end of a cue's sources.
func sourceBounds(tx *sql.Tx, videoID string, sourceIDs []int64) (int64, int64, bool, error) {
	var lower, upper int64
	for index, id := range sourceIDs {
		var start, end int64
		err := tx.QueryRow(
			"SELECT start_ms, end_ms FROM transcript_segments WHERE id = ? AND video_id = ?",
			id, videoID).Scan(&start, &end)
		if err == sql.ErrNoRows {
			return 0, 0, false, nil
		}
		if err != nil {
			return 0, 0, false, err
		}
		if index == 0 || start < lower {
			lower = start
		}
		if index == 0 || end > upper {
			upper = end
		}
	}
	return lower, upper, true, nil
}

// cueIDsOf decodes the segment ids a cue covers.
func cueIDsOf(cue map[string]any) []int64 {
	ids := make([]int64, 0, 4)
	for _, raw := range cue["source_segment_ids"].([]any) {
		ids = append(ids, toInt(raw))
	}
	return ids
}

// UpdateTranslationCue saves one edited translated cue.
//
// The cue is not allowed to drift outside the subtitles it translates: a cue
// that could start before its source would silently desynchronise the export.
func (s *Store) UpdateTranslationCue(ctx context.Context, videoID string, cueID int64, values map[string]any, owner *string) (map[string]any, error) {
	allowed := map[string]bool{"start_ms": true, "end_ms": true, "text": true}
	updates := map[string]any{}
	for key := range allowed {
		if raw, present := values[key]; present {
			updates[key] = raw
		}
	}
	if len(updates) == 0 {
		return nil, nil
	}
	var saved map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil {
			return err
		}
		if state == nil {
			return nil
		}
		cue, err := cueRow(tx, "SELECT "+cueColumns+" FROM translation_cues WHERE id = ? AND video_id = ?",
			cueID, videoID)
		if err != nil || cue == nil {
			return err
		}
		sourceIDs := cueIDsOf(cue)
		lower, upper, found, err := sourceBounds(tx, videoID, sourceIDs)
		if err != nil {
			return err
		}
		if len(sourceIDs) == 0 || !found {
			return validationf("譯文片段的原文來源已不存在，請重新翻譯。")
		}
		start := toInt(cue["start_ms"])
		if raw, present := updates["start_ms"]; present {
			start = toInt(raw)
		}
		if start < 0 {
			start = 0
		}
		end := toInt(cue["end_ms"])
		if raw, present := updates["end_ms"]; present {
			end = toInt(raw)
		}
		if end < start+1 {
			end = start + 1
		}
		if end-start > 3_600_000 {
			return validationf("譯文片段不可超過一小時。")
		}
		if start < lower || end > upper {
			return validationf("譯文片段時間必須位於來源字幕範圍內。")
		}
		text := textOf(cue["text"])
		if raw, present := updates["text"]; present {
			text = strings.TrimSpace(textOf(raw))
		}
		text = clipRunes(text, 10000)
		if text == "" {
			return validationf("譯文片段不可空白。")
		}
		if _, err := s.archiveSubtitles(tx, videoID, "translation_edit", segmentEditCoalesceSeconds); err != nil {
			return err
		}
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		if _, err := tx.Exec(
			"UPDATE translation_cues SET start_ms = ?, end_ms = ?, text = ? WHERE id = ?",
			start, end, text, cueID); err != nil {
			return err
		}
		if err := normalizeCueOrdinals(tx, videoID); err != nil {
			return err
		}
		if err := refreshSegmentTranslationText(tx, videoID, sourceIDs); err != nil {
			return err
		}
		if err := bumpSubtitleRevision(tx, videoID); err != nil {
			return err
		}
		saved, err = cueRow(tx, "SELECT "+cueColumns+" FROM translation_cues WHERE id = ?", cueID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// MergeTranslationCues joins adjacent cues into one, keeping their text order.
func (s *Store) MergeTranslationCues(ctx context.Context, videoID string, ids []int64, owner *string) (map[string]any, error) {
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			return nil, validationf("請選取至少兩個不同的譯文片段。")
		}
		seen[id] = true
	}
	if len(ids) < 2 {
		return nil, validationf("請選取至少兩個不同的譯文片段。")
	}
	var saved map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil {
			return err
		}
		if state == nil {
			return nil
		}
		placeholders := placeholders(len(ids))
		args := append([]any{videoID}, intArgs(ids)...)
		rows, err := tx.Query(
			"SELECT "+cueColumns+" FROM translation_cues WHERE video_id = ? AND id IN ("+
				placeholders+") ORDER BY ordinal, id", args...)
		if err != nil {
			return err
		}
		cues := make([]map[string]any, 0, len(ids))
		for rows.Next() {
			cue, err := scanCue(rows)
			if err != nil {
				rows.Close()
				return err
			}
			cues = append(cues, cue)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(cues) != len(ids) {
			return nil
		}
		firstOrdinal := toInt(cues[0]["ordinal"])
		for index, cue := range cues {
			if toInt(cue["ordinal"]) != firstOrdinal+int64(index) {
				return validationf("只能合併相鄰的譯文片段。")
			}
		}
		sourceIDs := make([]int64, 0, 8)
		seenSource := map[int64]bool{}
		for _, cue := range cues {
			for _, id := range cueIDsOf(cue) {
				if !seenSource[id] {
					seenSource[id] = true
					sourceIDs = append(sourceIDs, id)
				}
			}
		}
		ranges := make([]any, 0, 8)
		var builder strings.Builder
		for _, cue := range cues {
			ranges = append(ranges, cue["source_word_ranges"].([]any)...)
			builder.WriteString(textOf(cue["text"]))
		}
		text := clipRunes(builder.String(), 10000)
		start, end := toInt(cues[0]["start_ms"]), toInt(cues[0]["end_ms"])
		for _, cue := range cues {
			if value := toInt(cue["start_ms"]); value < start {
				start = value
			}
			if value := toInt(cue["end_ms"]); value > end {
				end = value
			}
		}
		if _, err := s.archiveSubtitles(tx, videoID, "translation_merge", 0); err != nil {
			return err
		}
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		deleteArgs := intArgs(ids)
		if _, err := tx.Exec(
			"DELETE FROM translation_cues WHERE id IN ("+placeholders+")", deleteArgs...); err != nil {
			return err
		}
		startMs, endMs := start, end
		cue := TranslationCueInput{
			StartMs: &startMs, EndMs: &endMs, Text: text,
			SourceSegmentIDs: intStrings(sourceIDs), SourceWordRanges: ranges,
		}
		if err := insertTranslationCue(tx, videoID, int(firstOrdinal), cue); err != nil {
			return err
		}
		if err := normalizeCueOrdinals(tx, videoID); err != nil {
			return err
		}
		if err := refreshSegmentTranslationText(tx, videoID, sourceIDs); err != nil {
			return err
		}
		if err := bumpSubtitleRevision(tx, videoID); err != nil {
			return err
		}
		saved, err = cueRow(tx, "SELECT "+cueColumns+" FROM translation_cues WHERE video_id = ? "+
			"ORDER BY id DESC LIMIT 1", videoID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// SplitTranslationCue divides one cue into two at a word boundary or a time.
func (s *Store) SplitTranslationCue(ctx context.Context, videoID string, cueID int64, values map[string]any, owner *string) ([]map[string]any, error) {
	firstText := clipRunes(strings.TrimSpace(textOf(values["first_text"])), 10000)
	secondText := clipRunes(strings.TrimSpace(textOf(values["second_text"])), 10000)
	if firstText == "" || secondText == "" {
		return nil, validationf("拆分後的兩段譯文都必須有文字。")
	}
	var saved []map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil {
			return err
		}
		if state == nil {
			return nil
		}
		cue, err := cueRow(tx, "SELECT "+cueColumns+" FROM translation_cues WHERE id = ? AND video_id = ?",
			cueID, videoID)
		if err != nil || cue == nil {
			return err
		}
		sourceIDs := cueIDsOf(cue)
		if len(sourceIDs) != 1 {
			return validationf("目前只能拆分映射到單一原文字幕的譯文片段。")
		}
		var segmentStart, segmentEnd int64
		var timingsJSON string
		err = tx.QueryRow(
			"SELECT start_ms, end_ms, word_timings_json FROM transcript_segments "+
				"WHERE id = ? AND video_id = ?", sourceIDs[0], videoID).Scan(
			&segmentStart, &segmentEnd, &timingsJSON)
		if err == sql.ErrNoRows {
			return validationf("譯文片段的原文來源已不存在。")
		}
		if err != nil {
			return err
		}
		ranges := cue["source_word_ranges"].([]any)
		var rangeForSegment map[string]any
		for _, raw := range ranges {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if toInt(item["segment_id"]) == sourceIDs[0] {
				rangeForSegment = item
				break
			}
		}
		timings := []any{}
		if decoded, ok := jsonLoads(timingsJSON, []any{}).([]any); ok {
			timings = decoded
		}
		var firstStart, firstEnd, secondStart, secondEnd int64
		var firstRange, secondRange map[string]any
		if rangeForSegment != nil && len(timings) > 0 && values["word_boundary"] != nil {
			boundary := toInt(values["word_boundary"])
			wordStart := toInt(rangeForSegment["word_start"])
			wordEnd := toInt(rangeForSegment["word_end"])
			// word_end = -1 是 ReplaceSegments 的「直到段尾」開放式範圍；
			// 驗證與時間取值都以該段最後一個詞序為準。
			if wordEnd < 0 || wordEnd >= int64(len(timings)) {
				wordEnd = int64(len(timings)) - 1
			}
			if !(wordStart < boundary && boundary <= wordEnd) {
				return validationf("分割詞序必須介於 %d 到 %d。", wordStart+1, wordEnd)
			}
			firstEnd = timingEnd(timings, boundary-1)
			secondStart = timingStart(timings, boundary)
			firstStart = timingStart(timings, wordStart)
			secondEnd = timingEnd(timings, wordEnd)
			firstRange = map[string]any{
				"segment_id": sourceIDs[0], "word_start": wordStart, "word_end": boundary - 1,
			}
			secondRange = map[string]any{
				"segment_id": sourceIDs[0], "word_start": boundary, "word_end": wordEnd,
			}
		} else {
			splitAt := toInt(values["split_at_ms"])
			if !(toInt(cue["start_ms"]) < splitAt && splitAt < toInt(cue["end_ms"])) {
				return validationf("分割時間必須在譯文片段的起訖時間之間。")
			}
			firstStart, firstEnd = toInt(cue["start_ms"]), splitAt
			secondStart, secondEnd = splitAt+1, toInt(cue["end_ms"])
		}
		if _, err := s.archiveSubtitles(tx, videoID, "translation_split", 0); err != nil {
			return err
		}
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM translation_cues WHERE id = ?", cueID); err != nil {
			return err
		}
		ordinal := toInt(cue["ordinal"])
		first := TranslationCueInput{
			StartMs: &firstStart, EndMs: &firstEnd, Text: firstText,
			SourceSegmentIDs: intStrings(sourceIDs), SourceWordRanges: rangeList(firstRange),
		}
		if err := insertTranslationCue(tx, videoID, int(ordinal), first); err != nil {
			return err
		}
		second := TranslationCueInput{
			StartMs: &secondStart, EndMs: &secondEnd, Text: secondText,
			SourceSegmentIDs: intStrings(sourceIDs), SourceWordRanges: rangeList(secondRange),
		}
		if err := insertTranslationCue(tx, videoID, int(ordinal)+1, second); err != nil {
			return err
		}
		if err := normalizeCueOrdinals(tx, videoID); err != nil {
			return err
		}
		if err := refreshSegmentTranslationText(tx, videoID, sourceIDs); err != nil {
			return err
		}
		if err := bumpSubtitleRevision(tx, videoID); err != nil {
			return err
		}
		saved, err = cuesForSource(tx, videoID, sourceIDs)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// cuesForSource reads the two newest cues covering a segment, oldest first.
func cuesForSource(tx *sql.Tx, videoID string, sourceIDs []int64) ([]map[string]any, error) {
	rows, err := tx.Query(
		"SELECT "+cueColumns+" FROM translation_cues WHERE video_id = ? ORDER BY id DESC",
		videoID)
	if err != nil {
		return nil, err
	}
	cues := make([]map[string]any, 0, 2)
	for rows.Next() {
		cue, err := scanCue(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if !sameIDs(cueIDsOf(cue), sourceIDs) {
			continue
		}
		cues = append(cues, cue)
		if len(cues) == 2 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for left, right := 0, len(cues)-1; left < right; left, right = left+1, right-1 {
		cues[left], cues[right] = cues[right], cues[left]
	}
	return cues, nil
}

// rangeList wraps a word range the way the insert path expects it.
func rangeList(item map[string]any) []any {
	if item == nil {
		return nil
	}
	return []any{item}
}

// timingStart reads a word timing's start in milliseconds.
func timingStart(timings []any, index int64) int64 {
	return timingBound(timings, index, "start_ms")
}

// timingEnd reads a word timing's end in milliseconds.
func timingEnd(timings []any, index int64) int64 {
	return timingBound(timings, index, "end_ms")
}

func timingBound(timings []any, index int64, key string) int64 {
	if index < 0 || index >= int64(len(timings)) {
		return 0
	}
	item, ok := timings[index].(map[string]any)
	if !ok {
		return 0
	}
	return toInt(item[key])
}

// scanCue decodes one cue row read through cueColumns.
func scanCue(rows *sql.Rows) (map[string]any, error) {
	cue := map[string]any{}
	var id, ordinal, start, end int64
	var text, segmentsJSON, rangesJSON string
	if err := rows.Scan(&id, &ordinal, &start, &end, &text, &segmentsJSON, &rangesJSON); err != nil {
		return nil, err
	}
	cue["id"] = id
	cue["ordinal"] = ordinal
	cue["start_ms"] = start
	cue["end_ms"] = end
	cue["text"] = text
	cue["source_segment_ids"] = jsonLoads(segmentsJSON, []any{})
	cue["source_word_ranges"] = jsonLoads(rangesJSON, []any{})
	return cue, nil
}

// intArgs renders ids as query arguments.
func intArgs(ids []int64) []any {
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}

// sameIDs reports whether two id lists are equal, in order.
func sameIDs(left, right []int64) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
