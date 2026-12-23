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
		if len(ids) < 2 || len(ranges) != 0 || strings.TrimSpace(stringOf(cue["text"])) == "" {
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
	groups := TranslationGroups(segments, cues)
	if len(groups) == 0 {
		return segments
	}
	byFirst := make(map[int]TranslationGroup, len(groups))
	for _, group := range groups {
		byFirst[group.SourceStart] = group
	}
	rows := make([]map[string]any, 0, len(segments))
	for index := 0; index < len(segments); index++ {
		group, found := byFirst[index]
		if !found {
			rows = append(rows, segments[index])
			continue
		}
		row := cloneMap(segments[index])
		var words []any
		for _, member := range segments[group.SourceStart:group.SourceEnd] {
			timings, _ := member["word_timings"].([]any)
			words = append(words, timings...)
		}
		row["end_ms"] = segments[group.SourceEnd-1]["end_ms"]
		row["source_text"] = group.SourceText
		row["translated_text"] = cues[group.CueIndex]["text"]
		row["word_timings"] = words
		rows = append(rows, row)
		index = group.SourceEnd - 1
	}
	return rows
}
