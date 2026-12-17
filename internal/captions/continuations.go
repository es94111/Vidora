package captions

import (
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/textlayout"
)

type presentationGroup struct {
	TranslationGroup
	joined              bool
	pages, translations []map[string]any
}

// Two complete adjacent mappings can straddle a noun phrase. Re-page them
// together only if the new pages fit and a real row boundary is available.
// Neither edited time spans nor word-aligned fragments may be moved.
func presentationGroups(rows, cues []map[string]any, budget *SplitBudget) []presentationGroup {
	spans := translationSpans(rows, cues, 1)
	work := newPaginationWork()
	result := make([]presentationGroup, 0, len(spans))
	for i := 0; i < len(spans); i++ {
		span := spans[i]
		group := presentationGroup{TranslationGroup: span}
		if budget != nil && i+1 < len(spans) && work.remaining > 0 {
			next := spans[i+1]
			if canBridge(rows, cues, span, next) {
				a, b := cues[span.CueIndex], cues[next.CueIndex]
				from, _ := boundsOf(a)
				_, to := boundsOf(b)
				text := JoinSourceWords([]string{stringOf(a["text"]), stringOf(b["text"])})
				members := rows[span.SourceStart:next.SourceEnd]
				group.pages, group.translations = work.phrasePages(members, cueOfPieces(members, from, to, text), *budget)
				if len(group.pages) > 0 {
					group.joined = true
					group.SourceEnd = next.SourceEnd
					result = append(result, group)
					i++
					continue
				}
			}
		}
		if span.SourceEnd-span.SourceStart < 2 {
			continue
		}
		if budget != nil {
			group.pages, group.translations = work.phrasePages(rows[span.SourceStart:span.SourceEnd], cues[span.CueIndex], *budget)
		}
		result = append(result, group)
	}
	return result
}

func canBridge(rows, cues []map[string]any, before, after TranslationGroup) bool {
	if before.CueIndex+1 != after.CueIndex || before.SourceEnd != after.SourceStart || after.SourceEnd-before.SourceStart > 8 ||
		len(before.SourceText)+len(after.SourceText) > 200 || !segmentation.WeakEnglishEnding(before.SourceText) {
		return false
	}
	left, right := cues[before.CueIndex], cues[after.CueIndex]
	leftStart, leftEnd := boundsOf(left)
	rightStart, rightEnd := boundsOf(right)
	matchesSource := func(group TranslationGroup, start, end int64) bool {
		sourceStart, _ := boundsOf(rows[group.SourceStart])
		_, sourceEnd := boundsOf(rows[group.SourceEnd-1])
		return start == sourceStart && end == sourceEnd
	}
	if !matchesSource(before, leftStart, leftEnd) || !matchesSource(after, rightStart, rightEnd) ||
		rightStart < leftEnd || rightStart-leftEnd > 500 || rightEnd-leftStart > 10000 {
		return false
	}
	leftText, rightText := stringOf(left["text"]), stringOf(right["text"])
	return len(leftText)+len(rightText) <= 512 && textlayout.LooksChinese(leftText+rightText) && !segmentation.EndsSentence(leftText) &&
		!strings.ContainsAny(before.SourceText+after.SourceText+leftText+rightText, "\r\n")
}

// A source-only download must be independent of translation mappings. Keep
// whole sentences and dangling determiners together within two display lines.
func joinEnglishRows(rows []map[string]any, budget SplitBudget) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if len(out) > 0 {
			previous := out[len(out)-1]
			a, b := boundsOf(previous)
			c, d := boundsOf(row)
			left, right := strings.TrimSpace(stringOf(previous["source_text"])), strings.TrimSpace(stringOf(row["source_text"]))
			if a >= 0 && a < b && b <= c && c-b <= 500 && c < d && d-a <= 7000 && stringOf(previous["speaker"]) == stringOf(row["speaker"]) &&
				left != "" && right != "" && len(left)+len(right) <= 240 && !strings.ContainsAny(left+right, "\r\n") &&
				!strings.ContainsFunc(left+right, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) }) && !segmentation.HasSentenceBoundary(left) && len(segmentation.InternalSentenceBreaks(right)) == 0 &&
				(segmentation.WeakEnglishEnding(left) || (len(strings.Fields(left)) >= 3 && !strings.HasSuffix(left, ",") && !strings.HasSuffix(left, ":") && segmentation.EndsSentence(right))) &&
				segmentation.DisplayWidth(left+" "+right) <= 2*budgetWidth(budget.SourceWidth) {
				joined := cloneMap(previous)
				joined["source_text"] = JoinSourceWords([]string{left, right})
				joined["end_ms"] = d
				delete(joined, "word_timings")
				out[len(out)-1] = joined
				continue
			}
		}
		out = append(out, row)
	}
	return out
}

// PlaybackSources keeps source IDs and onsets for seeking. Always compute
// translated pages against the unextended rows before displaying these.
func PlaybackSources(rows []map[string]any) ([]map[string]any, bool) {
	return holdShortLines(rows, nil, true)
}

// Keep a quick utterance visible in the silence after it. Do not invent time
// at the end of a recording, move an onset or extend a manual sub-cue.
func holdShortLines(rows, cues []map[string]any, original bool) ([]map[string]any, bool) {
	track := cues
	if original {
		track = rows
	}
	if len(track) < 2 {
		return track, false
	}
	previousEnd := int64(0)
	for _, line := range track {
		a, b := boundsOf(line)
		if a < previousEnd || b <= a {
			return track, false
		}
		previousEnd = b
	}
	var positions map[string]int
	changed := false
	for i := 0; i+1 < len(track); i++ {
		line := track[i]
		start, end := boundsOf(line)
		next, _ := boundsOf(track[i+1])
		if end-start >= 7000 || next <= end {
			continue
		}
		row := line
		if !original {
			if positions == nil {
				positions = segmentIndex(rows)
			}
			pos, ok := positions[singleSourceID(line)]
			ranges, _ := line["source_word_ranges"].([]any)
			if !ok || pos+1 >= len(rows) || len(ranges) > 0 {
				continue
			}
			row = rows[pos]
			a, b := boundsOf(row)
			if a != start || b != end {
				continue
			}
			sourceNext, _ := boundsOf(rows[pos+1])
			next = min(next, sourceNext)
		}
		source := stringOf(row["source_text"])
		if next <= end || !strings.ContainsFunc(source, func(r rune) bool { return unicode.Is(unicode.Latin, r) || unicode.Is(unicode.Han, r) }) {
			continue
		}
		// Use a brief silence only when needed. Do not move an onset or
		// cross the next source, even if its translation is missing.
		wanted := readingMS(source, stringOf(line["text"]))
		if end-start < 1000 {
			wanted = max(wanted, 1200)
		}
		until := min(next, max(start+1200, end+750), start+7000, start+wanted)
		if until <= end {
			continue
		}
		if !changed {
			track = append([]map[string]any(nil), track...)
			changed = true
		}
		copy := cloneMap(line)
		copy["end_ms"] = until
		if !original {
			copy["source_text"] = source
		}
		track[i] = copy
	}
	return track, changed
}
