package web

import (
	"maps"
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/store"
)

const translationGroupGapMS = 500

// translationUnit carries the original rows alongside the prompt input. The
// input's id is the first source id, so recovery can retry a sentence intact.
type translationUnit struct {
	sources []map[string]any
	input   map[string]any
	offset  int
	target  bool
}

func translationLanguage(video map[string]any, job *jobs.Context) string {
	if job != nil {
		if request, err := store.ResolveLanguageSelection(job.Params["language"]); err == nil && request.Code != "" {
			return translationLanguageCode(request.Code)
		}
		if detected := textValue(job.Checkpoint["transcription_language"]); detected != "" {
			return translationLanguageCode(detected)
		}
	}
	language, _ := video["language"].(map[string]any)
	if fixed := textValue(language["code"]); fixed != "" {
		return translationLanguageCode(fixed)
	}
	return translationLanguageCode(textValue(language["detected"]))
}

func translationLanguageCode(value string) string {
	code := strings.ToLower(strings.TrimSpace(value))
	base, _, _ := strings.Cut(strings.ReplaceAll(code, "_", "-"), "-")
	if base == "english" {
		return "en"
	}
	return base
}

func englishTranslationSource(language, text string) bool {
	if text == "" || (language != "" && language != "en") {
		return false
	}
	if language == "en" {
		return true
	}
	latin := false
	for _, r := range text {
		if unicode.IsLetter(r) {
			if !unicode.Is(unicode.Latin, r) {
				return false
			}
			latin = true
		}
	}
	return latin
}

// Chinese STT often timestamps individual characters. Ask for a complete
// translation, using the same bounded phrase and context path as English.
func chineseTranslationSource(language, text string) bool {
	if text == "" {
		return false
	}
	if language != "" {
		return ai.IsChineseLanguage(language)
	}

	han := false
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			han = true
		} else if unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) {
			return false
		}
	}
	return han
}

func hasTimedWords(value any) bool {
	switch words := value.(type) {
	case []any:
		return len(words) > 0
	case []map[string]any:
		return len(words) > 0
	default:
		return false
	}
}

func subtitleTranslationUnits(segments []map[string]any, language string, missing map[int64]bool) []translationUnit {
	if language == "auto" {
		language = ""
	}
	units := make([]translationUnit, 0, len(segments))
	for first := 0; first < len(segments); {
		segment := segments[first]
		target := missing == nil || missing[numberOf(segment["id"])]
		source := strings.TrimSpace(textValue(segment["source_text"]))
		end := first + 1
		input := segment
		chinese := chineseTranslationSource(language, source)
		if chinese || englishTranslationSource(language, source) {
			parts := []string{source}
			startMS := numberOf(segment["start_ms"])
			last := segment
			for end < len(segments) && end-first < transcriptBatchSize {
				next := segments[end]
				nextSource := strings.TrimSpace(textValue(next["source_text"]))
				nextChinese := chineseTranslationSource(language, nextSource)
				if target != (missing == nil || missing[numberOf(next["id"])]) ||
					(!nextChinese && !englishTranslationSource(language, nextSource)) ||
					!canJoinTranslationSource(last, next, startMS, parts[len(parts)-1], chinese || nextChinese) {
					break
				}
				chinese = chinese || nextChinese
				parts = append(parts, nextSource)
				last = next
				end++
			}
			if !chinese && end < len(segments) && len(parts) > 1 {
				next := segments[end]
				if target == (missing == nil || missing[numberOf(next["id"])]) &&
					englishTranslationSource(language, strings.TrimSpace(textValue(next["source_text"]))) &&
					canJoinTranslationSource(last, next, numberOf(last["start_ms"]), parts[len(parts)-1], false) {
					end = first + englishClauseRowsToKeep(segments[first:end], numberOf(next["end_ms"]))
					parts, last = parts[:end-first], segments[end-1]
				}
			}
			input = map[string]any{
				"id":                     segment["id"],
				"source_text":            captions.JoinSourceWords(parts),
				"start_ms":               segment["start_ms"],
				"end_ms":                 last["end_ms"],
				ai.TranslationContextKey: map[string]string{},
			}
		} else if source != "" && !hasTimedWords(segment["word_timings"]) {
			// Other languages keep the recognizer's boundaries. The marker
			// allows the reviewer to check each whole cue in its own language.
			input = maps.Clone(segment)
			input[ai.TranslationContextKey] = map[string]string{}
		}
		units = append(units, translationUnit{sources: segments[first:end], input: input, offset: first, target: target})
		first = end
	}

	requested := make([]translationUnit, 0, len(units))
	for i, unit := range units {
		if !unit.target {
			continue
		}
		if context, ok := unit.input[ai.TranslationContextKey].(map[string]string); ok {
			if i > 0 {
				context["before"] = textValue(units[i-1].input["source_text"])
			}
			if i+1 < len(units) {
				context["after"] = textValue(units[i+1].input["source_text"])
			}
		}
		requested = append(requested, unit)
	}
	return requested
}

// If the time limit would cut an English clause, save it for the next
// translation unit. Only backtrack when the clause and next row fit together.
func englishClauseRowsToKeep(rows []map[string]any, nextEnd int64) int {
	start := numberOf(rows[0]["start_ms"])
	keep := len(rows)
	weakTail := segmentation.WeakEnglishEnding(textValue(rows[len(rows)-1]["source_text"]))
	for n := len(rows) - 1; n > 0; n-- {
		text := strings.TrimSpace(textValue(rows[n-1]["source_text"]))
		if numberOf(rows[n-1]["end_ms"])-start < 1500 || nextEnd-numberOf(rows[n]["start_ms"]) > segmentation.DefaultMaxSeconds*1000 {
			break
		}
		if strings.HasSuffix(text, ",") || strings.HasSuffix(text, ":") {
			return n
		}
		if weakTail && keep == len(rows) && !segmentation.WeakEnglishEnding(text) {
			keep = n
		}
	}
	return keep
}

func canJoinTranslationSource(last, next map[string]any, firstStart int64, lastText string, chinese bool) bool {
	boundary := segmentation.HasSentenceBoundary
	if chinese {
		boundary = segmentation.EndsSentence
	}
	lastStart, lastEnd := numberOf(last["start_ms"]), numberOf(last["end_ms"])
	nextStart, nextEnd := numberOf(next["start_ms"]), numberOf(next["end_ms"])
	return lastStart >= 0 && lastEnd > lastStart && nextEnd > nextStart &&
		nextStart >= lastEnd && nextStart-lastEnd <= translationGroupGapMS &&
		nextEnd-firstStart <= int64(segmentation.DefaultMaxSeconds*1000) &&
		strings.TrimSpace(textValue(last["speaker"])) == strings.TrimSpace(textValue(next["speaker"])) &&
		!boundary(lastText)
}

func translationInputs(units []translationUnit, segments []map[string]any) ([]map[string]any, string) {
	inputs := make([]map[string]any, 0, len(units))
	for _, unit := range units {
		inputs = append(inputs, unit.input)
	}
	first := units[0].offset
	contextStart := max(0, first-translateContextSegments)
	before := make([]string, 0, first-contextStart)
	for _, segment := range segments[contextStart:first] {
		before = append(before, textValue(segment["source_text"]))
	}
	return inputs, strings.Join(before, " ")
}

// translationBatchBoundaries extends a write across any live cue it would
// otherwise replace only in part. Model requests can still use smaller chunks.
func translationBatchBoundaries(units []translationUnit, existing []map[string]any) []int {
	bySource := map[string]int{}
	for i, unit := range units {
		for _, source := range unit.sources {
			bySource[segmentKey(source["id"])] = i
		}
	}
	through := make([]int, len(units))
	for _, cue := range existing {
		first, last := len(units), -1
		ids, _ := cue["source_segment_ids"].([]any)
		for _, id := range ids {
			if position, exists := bySource[segmentKey(id)]; exists {
				first, last = min(first, position), max(last, position)
			}
		}
		if first < last {
			through[first] = max(through[first], last+1)
		}
	}
	ends := []int{}
	for start := 0; start < len(units); {
		end := min(len(units), start+transcriptBatchSize)
		for i := start; i < end; i++ {
			end = max(end, through[i])
		}
		ends = append(ends, end)
		start = end
	}
	return ends
}

// protectIncompleteTranslations removes new results that would replace only
// part of a live multi-source cue after one of the new units failed.
func protectIncompleteTranslations(units []translationUnit, existing, results, unresolved []map[string]any) ([]map[string]any, []map[string]any) {
	if len(unresolved) == 0 || len(existing) == 0 {
		return results, unresolved
	}
	bySource := map[string]map[string]any{}
	for _, unit := range units {
		for _, source := range unit.sources {
			bySource[segmentKey(source["id"])] = unit.input
		}
	}
	skipped := map[int64]bool{}
	for _, item := range unresolved {
		skipped[numberOf(item["id"])] = true
	}
	for changed := true; changed; {
		changed = false
		for _, cue := range existing {
			ids, _ := cue["source_segment_ids"].([]any)
			if len(ids) < 2 {
				continue
			}
			affected := false
			for _, id := range ids {
				if unit := bySource[segmentKey(id)]; unit != nil && skipped[numberOf(unit["id"])] {
					affected = true
					break
				}
			}
			if !affected {
				continue
			}
			for _, id := range ids {
				unit := bySource[segmentKey(id)]
				if unit != nil && !skipped[numberOf(unit["id"])] {
					skipped[numberOf(unit["id"])] = true
					unresolved = append(unresolved, unit)
					changed = true
				}
			}
		}
	}
	kept := results[:0]
	for _, result := range results {
		if !skipped[numberOf(result["id"])] {
			kept = append(kept, result)
		}
	}
	return kept, unresolved
}

func translationWrites(units []translationUnit, results []map[string]any) ([]store.TranslationText, []any, map[int64]string) {
	byID := make(map[int64]map[string]any, len(results))
	for _, result := range results {
		byID[numberOf(result["id"])] = result
	}
	translations := []store.TranslationText{}
	cues := []any{}
	expected := map[int64]string{}
	for _, unit := range units {
		result, found := byID[numberOf(unit.input["id"])]
		if !found {
			continue
		}
		ids := make([]any, 0, len(unit.sources))
		for index, source := range unit.sources {
			id := numberOf(source["id"])
			text := ""
			if index == 0 {
				text = textValue(result["text"])
			}
			translations = append(translations, store.TranslationText{ID: id, Text: text})
			expected[id] = textValue(source["source_text"])
			ids = append(ids, id)
		}
		generated, _ := result["cues"].([]any)
		for _, raw := range generated {
			cue := raw.(map[string]any)
			if len(ids) > 1 {
				cue["source_segment_ids"] = ids
			}
			cues = append(cues, cue)
		}
	}
	return translations, cues, expected
}

// A candidate retains one stored item for each source id so it can be applied
// transactionally. The comparison projects those items into display rows.
func translationComparisonItems(preview *store.TranslationPreview) []map[string]any {
	rows := mapsOf(preview.Items)
	candidate := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		segment := maps.Clone(row)
		segment["translated_text"] = row["candidate_text"]
		candidate = append(candidate, segment)
	}
	groups := captions.TranslationGroups(candidate, mapsOf(preview.TranslationCues))
	if len(groups) == 0 {
		return nil
	}
	byFirst := make(map[int]captions.TranslationGroup, len(groups))
	for _, group := range groups {
		byFirst[group.SourceStart] = group
	}
	comparison := make([]map[string]any, 0, len(rows))
	for index := 0; index < len(rows); {
		group, found := byFirst[index]
		if !found {
			comparison = append(comparison, rows[index])
			index++
			continue
		}
		row := maps.Clone(rows[index])
		current := make([]string, 0, group.SourceEnd-index)
		for _, member := range rows[index:group.SourceEnd] {
			if text := strings.TrimSpace(textValue(member["current_text"])); text != "" {
				current = append(current, text)
			}
		}
		row["source_text"] = group.SourceText
		row["end_ms"] = rows[group.SourceEnd-1]["end_ms"]
		row["current_text"] = strings.Join(current, "\n")
		comparison = append(comparison, row)
		index = group.SourceEnd
	}
	return comparison
}
