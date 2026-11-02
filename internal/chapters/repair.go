package chapters

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/ai"
)

// Generation runs unattended, so a reply that only misses the mechanical rules
// is snapped back into place instead of failing the whole job: quoted or
// rounded ids, boundaries off by a cue, a gap or overlap between chapters, a
// head or tail left open, evidence outside its chapter. The repaired reply then
// goes through ParseGeneration unchanged, so a repair can never smuggle in data
// the strict parser would reject, and user-submitted chapters stay strict.

// repairGeneration rewrites one model reply into the partition shape
// ParseGeneration enforces over the given chunk. It reports false when the
// reply carries nothing usable to repair.
func repairGeneration(payload any, segments []Cue) (any, bool) {
	fields, isObject := payload.(map[string]any)
	values, isList := fields["chapters"].([]any)
	if !isObject || !isList || len(values) == 0 || len(segments) == 0 {
		return nil, false
	}
	entries := make([]map[string]any, 0, len(values))
	for _, value := range values {
		if entry, ok := value.(map[string]any); ok {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return nil, false
	}
	indexes := make(map[int]int, len(segments))
	for index, segment := range segments {
		indexes[segment.SegmentID] = index
	}
	resolve := repairResolver(entries, indexes, len(segments))

	type span struct {
		first, last int
		entry       map[string]any
	}
	spans := make([]span, 0, len(entries))
	cursor := 0
	for position, entry := range entries {
		start, startOK := resolve(entry["start_segment_id"])
		end, endOK := resolve(entry["end_segment_id"])
		if len(spans) == 0 {
			// The first chapter always opens the chunk, so a reply that starts
			// late simply carries the head too.
			start, startOK = 0, true
		}
		first := cursor
		if startOK && start >= cursor {
			first = start
		}
		if first >= len(segments) {
			// No cue is left for this chapter: keep its evidence with the
			// previous one rather than dropping the model's work.
			if len(spans) > 0 {
				previous := spans[len(spans)-1].entry
				merged, _ := previous["points"].([]any)
				extra, _ := entry["points"].([]any)
				previous["points"] = append(merged, extra...)
			}
			continue
		}
		if first > cursor {
			// A gap belongs with the chapter before it, which is what the
			// boundary the model drew separates from the next topic.
			spans[len(spans)-1].last = first - 1
		}
		last := first
		if endOK && end >= first {
			last = end
		} else if position == len(entries)-1 {
			last = len(segments) - 1
		}
		if last >= len(segments) {
			last = len(segments) - 1
		}
		spans = append(spans, span{first: first, last: last, entry: entry})
		cursor = last + 1
	}
	if len(spans) == 0 {
		return nil, false
	}
	if tail := &spans[len(spans)-1]; tail.last < len(segments)-1 {
		tail.last = len(segments) - 1
	}
	chapters := make([]any, 0, len(spans))
	for _, placed := range spans {
		points := repairPoints(placed.entry["points"], segments, placed.first, placed.last, resolve)
		chapters = append(chapters, map[string]any{
			"title":            repairText(placed.entry["title"], MaxTitle, repairText(segments[placed.first].Text, MaxTitle, "章節")),
			"start_segment_id": segments[placed.first].SegmentID,
			"end_segment_id":   segments[placed.last].SegmentID,
			"points":           points,
		})
	}
	return map[string]any{"chapters": chapters}, true
}

// repairResolver decides how boundary values address cues. A reply that copied
// the real cue ids resolves them directly; a reply that numbered its cues 1..n
// instead is remapped onto positions, which nothing else in the reply can
// express. Everything unresolvable snaps to the nearest boundary later.
func repairResolver(entries []map[string]any, indexes map[int]int, count int) func(any) (int, bool) {
	coerced, known, zeroBased, inRange := 0, 0, false, true
	for _, entry := range entries {
		for _, value := range []any{entry["start_segment_id"], entry["end_segment_id"]} {
			id, ok := repairInt(value)
			if !ok {
				continue
			}
			coerced++
			if id == 0 {
				zeroBased = true
			}
			if _, found := indexes[id]; found {
				known++
			}
			if id < 0 || id > count {
				inRange = false
			}
		}
	}
	ordinal := coerced > 0 && known == 0 && inRange
	return func(value any) (int, bool) {
		id, ok := repairInt(value)
		if !ok {
			return 0, false
		}
		if ordinal {
			position := id
			if !zeroBased {
				position = id - 1
			}
			if position < 0 || position >= count {
				return 0, false
			}
			return position, true
		}
		index, found := indexes[id]
		return index, found
	}
}

// repairInt reads an id the model may have quoted or written as a rounded
// float, on top of the strict integer type ParseGeneration insists on.
func repairInt(value any) (int, bool) {
	if id, ok := ai.PyInt(value); ok {
		return id, true
	}
	switch typed := value.(type) {
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(typed)); err == nil {
			return parsed, true
		}
	case json.Number:
		text := strings.TrimSpace(typed.String())
		if parsed, err := strconv.Atoi(text); err == nil {
			return parsed, true
		}
		if parsed, err := strconv.ParseFloat(text, 64); err == nil && parsed == math.Trunc(parsed) {
			return int(parsed), true
		}
	case float64:
		if typed == math.Trunc(typed) {
			return int(typed), true
		}
	}
	return 0, false
}

// repairText sanitises one label: coerce to text, drop control characters and
// clip to the limit instead of rejecting the reply. An empty fallback drops the
// text; a non-empty one covers a missing title.
func repairText(value any, limit int, fallback string) string {
	text := strings.Map(func(character rune) rune {
		if unicode.Is(unicode.Cc, character) || unicode.Is(unicode.Cs, character) {
			return ' '
		}
		return character
	}, ai.PyStr(value))
	text = ai.PyStrip(text)
	if runes := []rune(text); len(runes) > limit {
		text = ai.PyStrip(string(runes[:limit]))
	}
	if text == "" {
		return fallback
	}
	return text
}

// repairPoints rebuilds one chapter's points: usable text only, references
// clamped to the chapter and restored from its own cues when none survive.
func repairPoints(value any, segments []Cue, first, last int, resolve func(any) (int, bool)) []any {
	items, _ := value.([]any)
	result := make([]any, 0, len(items))
	for _, item := range items {
		if len(result) >= MaxPoints {
			break
		}
		fields, ok := item.(map[string]any)
		if !ok {
			continue
		}
		text := repairText(fields["text"], MaxPoint, "")
		if text == "" {
			continue
		}
		result = append(result, map[string]any{
			"text":        text,
			"segment_ids": repairEvidence(fields["segment_ids"], segments, first, last, resolve),
		})
	}
	return result
}

// repairEvidence clamps one point's cue references to its chapter, capping the
// count and falling back to the chapter's first cue when nothing survives.
func repairEvidence(value any, segments []Cue, first, last int, resolve func(any) (int, bool)) []any {
	refs, isList := value.([]any)
	if !isList {
		refs = []any{value}
	}
	evidence := make([]any, 0, len(refs))
	for _, ref := range refs {
		position, ok := resolve(ref)
		if !ok || position < first || position > last {
			continue
		}
		id := segments[position].SegmentID
		duplicate := false
		for _, seen := range evidence {
			if seen == id {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		evidence = append(evidence, id)
		if len(evidence) >= MaxEvidence {
			break
		}
	}
	if len(evidence) == 0 {
		return []any{segments[first].SegmentID}
	}
	return evidence
}
