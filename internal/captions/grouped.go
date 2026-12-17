package captions

import (
	"slices"
	"strings"
)

// TranslationGroup is one full-span translation anchored to the first of
// several consecutive source segments.
type TranslationGroup struct {
	CueIndex    int
	SourceStart int
	SourceEnd   int // exclusive
	SourceText  string
}

func TranslationGroups(segments, cues []map[string]any) []TranslationGroup {
	return translationSpans(segments, cues, 2)
}

func translationSpans(segments, cues []map[string]any, minimum int) []TranslationGroup {
	if len(segments) < 2 || len(cues) == 0 {
		return nil
	}
	positions := segmentIndex(segments)
	coverage := make(map[string]int, len(segments))
	for _, cue := range cues {
		ids, _ := cue["source_segment_ids"].([]any)
		for _, id := range ids {
			coverage[stringOf(id)]++
		}
	}
	var groups []TranslationGroup
	for cueIndex, cue := range cues {
		ids, _ := cue["source_segment_ids"].([]any)
		ranges, _ := cue["source_word_ranges"].([]any)
		if len(ids) < minimum || len(ranges) != 0 || strings.TrimSpace(stringOf(cue["text"])) == "" {
			continue
		}
		first, found := positions[stringOf(ids[0])]
		last := first + len(ids) - 1
		if !found || last >= len(segments) || strings.TrimSpace(stringOf(segments[first]["translated_text"])) == "" {
			continue
		}
		start, end := boundsOf(cue)
		sourceStart, _ := boundsOf(segments[first])
		_, sourceEnd := boundsOf(segments[last])
		if start < 0 || end <= start || start < sourceStart || end > sourceEnd {
			continue
		}
		parts := make([]string, 0, len(ids))
		previousEnd := sourceStart
		for offset, rawID := range ids {
			id := stringOf(rawID)
			segment := segments[first+offset]
			text := strings.TrimSpace(stringOf(segment["source_text"]))
			from, to := boundsOf(segment)
			if id != stringOf(segment["id"]) || coverage[id] != 1 || text == "" || from < previousEnd || to <= from ||
				(offset > 0 && strings.TrimSpace(stringOf(segment["translated_text"])) != "") {
				break
			}
			parts = append(parts, text)
			previousEnd = to
		}
		if len(parts) == len(ids) {
			groups = append(groups, TranslationGroup{
				CueIndex: cueIndex, SourceStart: first, SourceEnd: last + 1, SourceText: JoinSourceWords(parts),
			})
		}
	}
	return groups
}

// WithGroupedSourceText adds display text without changing the original track
// or exposing the source mappings to a shared player.
func WithGroupedSourceText(segments, cues []map[string]any) []map[string]any {
	groups := TranslationGroups(segments, cues)
	if len(groups) == 0 {
		return cues
	}
	cues = slices.Clone(cues)
	for _, group := range groups {
		cue := cloneMap(cues[group.CueIndex])
		cue["source_text"] = group.SourceText
		cues[group.CueIndex] = cue
	}
	return cues
}

// GroupedTranscript gives the reading view one row per translated sentence.
func GroupedTranscript(segments, cues []map[string]any) []map[string]any {
	grouped, _ := mergeTranslationGroups(segments, cues, nil)
	return grouped
}

// mergeTranslationGroups prepares a separate presentation timeline. A group
// can then be laid out as one pair, with both languages paged as needed.
func mergeTranslationGroups(segments, cues []map[string]any, budget *SplitBudget) ([]map[string]any, []map[string]any) {
	if budget != nil {
		cues, _ = foldLayoutCuts(segments, cues)
	}
	groups := presentationGroups(segments, cues, budget)
	if budget != nil {
		cues, _ = holdShortLines(segments, cues, false)
	}
	if len(groups) == 0 {
		return segments, cues
	}
	byFirst := make(map[int]presentationGroup, len(groups))
	used := make(map[int]bool, len(groups))
	for _, group := range groups {
		byFirst[group.SourceStart] = group
		used[group.CueIndex] = true
		if group.joined {
			used[group.CueIndex+1] = true
		}
	}
	outSegments := make([]map[string]any, 0, len(segments))
	outCues := make([]map[string]any, 0, len(cues))
	for index, cue := range cues {
		if !used[index] {
			outCues = append(outCues, cue)
		}
	}
	for index := 0; index < len(segments); {
		group, found := byFirst[index]
		if !found {
			outSegments = append(outSegments, segments[index])
			index++
			continue
		}
		if pages, translations := group.pages, group.translations; len(pages) > 0 {
			// Each exported page uses its own merged source row.
			for i, page := range translations {
				page["source_segment_ids"] = []any{pages[i]["id"]}
			}
			outSegments = append(outSegments, pages...)
			outCues = append(outCues, translations...)
			index = group.SourceEnd
			continue
		}
		source := cloneMap(segments[index])
		cue := cloneMap(cues[group.CueIndex])
		var words []any
		for _, member := range segments[group.SourceStart:group.SourceEnd] {
			timings, _ := member["word_timings"].([]any)
			words = append(words, timings...)
		}
		source["end_ms"] = segments[group.SourceEnd-1]["end_ms"]
		source["source_text"] = group.SourceText
		source["translated_text"] = cue["text"]
		source["word_timings"] = words
		cue["source_segment_ids"] = []any{source["id"]}
		parts, translations := []map[string]any{source}, []map[string]any{cue}
		if budget != nil {
			source["start_ms"], source["end_ms"] = cue["start_ms"], cue["end_ms"]
			start, end := boundsOf(cue)
			if !keepReadingPair(group.SourceText, stringOf(cue["text"]), start, end) {
				parts, translations = SentenceSplit(parts, translations, *budget)
			}
			positions := segmentIndex(parts)
			for _, page := range translations {
				var sourceLines []string
				for _, position := range mappedSegments(parts, positions, page) {
					sourceLines = append(sourceLines, stringOf(parts[position]["source_text"]))
				}
				page["source_text"] = strings.Join(sourceLines, "\n")
			}
		}
		outSegments = append(outSegments, parts...)
		outCues = append(outCues, translations...)
		index = group.SourceEnd
	}
	return outSegments, outCues
}
