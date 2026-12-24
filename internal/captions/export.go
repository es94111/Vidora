package captions

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The subtitle exporter half of vidora/captions.py: WebVTT, SRT and ASS.
// Cue layouts are not consumed yet, so the approved-layout branch of the
// original exporter never applies.

// MissingTranslation is the placeholder written where a cue has no translation.
const MissingTranslation = "（尚未翻譯）"

var (
	cjkCharacter      = regexp.MustCompile(`[\x{3000}-\x{30ff}\x{3400}-\x{9fff}\x{f900}-\x{faff}\x{ff00}-\x{ffef}\x{ac00}-\x{d7af}]`)
	punctuationBefore = regexp.MustCompile(`^[,.;:!?%…—–、。，；：！？）】」』)\]}]`)
	punctuationAfter  = regexp.MustCompile(`[(\[{（「『【]$`)
)

// Cue is one exported subtitle record.
type Cue struct {
	StartMS int64
	EndMS   int64
	Text    string
}

// FormatTimestamp renders milliseconds as HH:MM:SS.mmm (or ,mmm for SRT).
func FormatTimestamp(ms int64, srt bool) string {
	if ms < 0 {
		ms = 0
	}
	hours := ms / 3600000
	minutes := (ms % 3600000) / 60000
	seconds := (ms % 60000) / 1000
	millis := ms % 1000
	separator := "."
	if srt {
		separator = ","
	}
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", hours, minutes, seconds, separator, millis)
}

// ExportTrack prepares stored captions for export using the video's caption budget.
// In an original-only track, the source text alone determines the cue boundaries.
func ExportTrack(segments []map[string]any, format, language string, translationCues []map[string]any, style map[string]any) string {
	segments, translationCues, _ = ReadableTimeline(segments, translationCues)
	language = TrackLanguage(segments, language)
	if language == "original" {
		source := make([]map[string]any, len(segments))
		for i, segment := range segments {
			source[i] = cloneMap(segment)
			delete(source[i], "translated_text")
		}
		segments, translationCues = source, nil
	}
	segments, translationCues = cutForDisplay(segments, translationCues, BudgetFromSettings(style))
	if language == "original" {
		segments = joinEnglishRows(segments, BudgetFromSettings(style))
		segments, _ = PlaybackSources(segments)
	}
	return Export(segments, format, language, translationCues, style)
}

// Export renders prepared captions as VTT, SRT or ASS. The video style controls
// how grouped translations are paged and supplies the ASS styles.
func Export(segments []map[string]any, format, language string, translationCues []map[string]any, style map[string]any) string {
	if language != "original" {
		return PrepareTranslatedExport(segments, translationCues, style)(format, language)
	}
	return renderExport(segments, format, language, translationCues, style)
}

// PrepareTranslatedExport pages an already split track once for all translated
// and bilingual files in a download. Original-only files use ExportTrack.
func PrepareTranslatedExport(segments, translationCues []map[string]any, style map[string]any) func(format, language string) string {
	budget := BudgetFromSettings(style)
	segments, translationCues = displayTrack(segments, translationCues, budget)
	return func(format, language string) string {
		return renderExport(segments, format, language, translationCues, style)
	}
}

func renderExport(segments []map[string]any, format, language string, translationCues []map[string]any, style map[string]any) string {
	if strings.ToLower(format) == "ass" {
		return exportAss(segments, language, style, translationCues)
	}
	srt := strings.ToLower(format) == "srt"
	cues := buildCues(segments, language, translationCues)

	rendered := make([]string, 0, len(cues))
	for index, cue := range cues {
		times := FormatTimestamp(cue.StartMS, srt) + " --> " + FormatTimestamp(cue.EndMS, srt)
		if srt {
			rendered = append(rendered, strings.TrimSpace(fmt.Sprintf("%d\n%s\n%s", index+1, times, cue.Text)))
			continue
		}
		rendered = append(rendered, times+"\n"+escapeVttCueText(cue.Text))
	}
	if srt {
		return strings.Join(rendered, "\n\n") + "\n"
	}
	return "WEBVTT\n\n" + strings.Join(rendered, "\n\n") + "\n"
}

// escapeVttCueText renders cue text for a WebVTT payload the way the
// player's native track builder does: markup characters become character
// references so author text is never parsed as cue markup, and a blank line —
// which would end the cue block — is hidden behind a zero-width space.
func escapeVttCueText(value string) string {
	text := strings.ReplaceAll(value, "\x00", "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "&", "&amp;")
	text = strings.ReplaceAll(text, "<", "&lt;")
	text = strings.ReplaceAll(text, ">", "&gt;")
	var builder strings.Builder
	previous := ' '
	for _, char := range text {
		if char == '\n' && previous == '\n' {
			builder.WriteRune('\u200b')
		}
		builder.WriteRune(char)
		previous = char
	}
	return builder.String()
}

// buildCues resolves the exported cue list for one language mode: independent
// translation cues win over the segment translations they replace, and
// untranslated segments keep the placeholder.
func buildCues(segments []map[string]any, language string, translationCues []map[string]any) []Cue {
	records, independent := independentTranslationRecords(segments, translationCues, language)
	if independent && language != "original" {
		return records
	}
	var cues []Cue
	for _, segment := range segments {
		source := strings.TrimSpace(stringOf(segment["source_text"]))
		translated := trimFinalMarks(strings.TrimSpace(stringOf(segment["translated_text"])))
		var content string
		switch language {
		case "original":
			content = source
		case "translated":
			content = translated
			if content == "" && source != "" {
				content = MissingTranslation
			}
		default:
			if translated == "" && source != "" {
				translated = MissingTranslation
			}
			content = joinNonEmpty(source, translated)
		}
		if content == "" {
			continue
		}
		start, _ := toInt64(segment["start_ms"])
		end, _ := toInt64(segment["end_ms"])
		cues = append(cues, Cue{StartMS: start, EndMS: end, Text: content})
	}
	return cues
}

// independentTranslationRecords is _independent_translation_records: a cue list
// rebuilt from the translation cues. The second result reports whether the
// rebuild applies at all (Python returns None when there are no cues).
func independentTranslationRecords(segments []map[string]any, translationCues []map[string]any, language string) ([]Cue, bool) {
	if len(translationCues) == 0 {
		return nil, false
	}
	byID := make(map[string]int, len(segments))
	for index, segment := range segments {
		if id, ok := segment["id"]; ok && id != nil {
			byID[stringOf(id)] = index
		}
	}
	represented := map[string]bool{}
	fallbackKeys := map[string]bool{}
	type cueSource struct {
		key         string
		sourceText  string
		matchedText string
	}
	type pendingCue struct {
		cue     map[string]any
		sources []cueSource
	}
	pending := make([]pendingCue, 0, len(translationCues))

	for _, cue := range translationCues {
		var sources []int
		if ids, ok := cue["source_segment_ids"].([]any); ok {
			for _, raw := range ids {
				if index, known := byID[stringOf(raw)]; known {
					sources = append(sources, index)
				}
			}
		}
		if len(sources) == 0 {
			cueStart, _ := toInt64(cue["start_ms"])
			cueEnd, _ := toInt64(cue["end_ms"])
			for index, segment := range segments {
				start, _ := toInt64(defaultValue(segment["start_ms"], 0))
				end, _ := toInt64(defaultValue(segment["end_ms"], 0))
				if start < cueEnd && end > cueStart {
					sources = append(sources, index)
				}
			}
		}
		for _, index := range sources {
			if id, ok := segments[index]["id"]; ok && id != nil {
				represented[stringOf(id)] = true
			}
		}

		rangesByID := map[string][]any{}
		if ranges, ok := cue["source_word_ranges"].([]any); ok {
			for _, item := range ranges {
				entry, ok := item.(map[string]any)
				if !ok || entry["segment_id"] == nil {
					continue
				}
				key := stringOf(entry["segment_id"])
				rangesByID[key] = append(rangesByID[key], entry)
			}
		}
		resolved := make([]cueSource, 0, len(sources))
		for _, index := range sources {
			source := segments[index]
			key := "index:" + strconv.Itoa(index)
			sourceText := strings.TrimSpace(stringOf(source["source_text"]))
			matched := ""
			if id, ok := source["id"]; ok && id != nil {
				key = "segment:" + stringOf(id)
				if text := sourceTextForWordRanges(source, rangesByID[stringOf(id)]); text != nil {
					matched = *text
				}
			}
			if matched == "" {
				fallbackKeys[key] = true
			}
			resolved = append(resolved, cueSource{key: key, sourceText: sourceText, matchedText: matched})
		}
		pending = append(pending, pendingCue{cue: cue, sources: resolved})
	}

	emitted := map[string]bool{}
	records := make([]Cue, 0, len(pending))
	for _, entry := range pending {
		translated := strings.TrimSpace(stringOf(entry.cue["text"]))
		groupSource := strings.TrimSpace(stringOf(entry.cue["source_text"]))
		var text string
		switch {
		case language == "translated":
			text = translated
		case groupSource != "":
			text = joinNonEmpty(groupSource, translated)
		default:
			parts := make([]string, 0, len(entry.sources)+1)
			for _, source := range entry.sources {
				if fallbackKeys[source.key] {
					if !emitted[source.key] {
						if source.sourceText != "" {
							parts = append(parts, source.sourceText)
						}
						emitted[source.key] = true
					}
					continue
				}
				if source.matchedText != "" {
					parts = append(parts, source.matchedText)
				}
			}
			text = joinNonEmpty(strings.Join(parts, "\n"), translated)
		}
		if text == "" {
			continue
		}
		start, _ := toInt64(entry.cue["start_ms"])
		end, _ := toInt64(entry.cue["end_ms"])
		records = append(records, Cue{StartMS: start, EndMS: end, Text: text})
	}

	if language != "translated" {
		for _, segment := range segments {
			id, hasID := segment["id"]
			if hasID && id != nil && represented[stringOf(id)] {
				continue
			}
			source := stringOf(segment["source_text"])
			translated := strings.TrimSpace(stringOf(segment["translated_text"]))
			if translated == "" {
				translated = MissingTranslation
			}
			text := source
			if language != "original" {
				text = joinNonEmpty(source, translated)
			}
			if text == "" {
				continue
			}
			start, _ := toInt64(segment["start_ms"])
			end, _ := toInt64(segment["end_ms"])
			records = append(records, Cue{StartMS: start, EndMS: end, Text: text})
		}
	} else if len(represented) < len(segments) {
		for _, segment := range segments {
			id, hasID := segment["id"]
			if !hasID || id == nil || represented[stringOf(id)] {
				continue
			}
			source := strings.TrimSpace(stringOf(segment["source_text"]))
			if source == "" {
				continue
			}
			start, _ := toInt64(segment["start_ms"])
			end, _ := toInt64(segment["end_ms"])
			records = append(records, Cue{StartMS: start, EndMS: end, Text: MissingTranslation})
		}
	}
	sort.SliceStable(records, func(left, right int) bool {
		if records[left].StartMS != records[right].StartMS {
			return records[left].StartMS < records[right].StartMS
		}
		return records[left].EndMS < records[right].EndMS
	})
	return records, true
}

// sourceTextForWordRanges is _source_text_for_word_ranges: the exact source
// words a translated cue covers, or nil when the ranges do not line up.
func sourceTextForWordRanges(segment map[string]any, ranges []any) *string {
	wordTimings, ok := segment["word_timings"].([]any)
	if len(ranges) == 0 || !ok {
		return nil
	}
	type interval struct{ start, end int64 }
	intervals := make([]interval, 0, len(ranges))
	for _, item := range ranges {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil
		}
		start, okStart := toInt64(entry["word_start"])
		end, okEnd := toInt64(entry["word_end"])
		if !okStart || !okEnd {
			return nil
		}
		if start < 0 || end < start || end >= int64(len(wordTimings)) {
			return nil
		}
		intervals = append(intervals, interval{start: start, end: end})
	}
	sort.Slice(intervals, func(left, right int) bool {
		if intervals[left].start != intervals[right].start {
			return intervals[left].start < intervals[right].start
		}
		return intervals[left].end < intervals[right].end
	})
	merged := make([]interval, 0, len(intervals))
	for _, current := range intervals {
		if len(merged) > 0 && current.start <= merged[len(merged)-1].end+1 {
			if current.end > merged[len(merged)-1].end {
				merged[len(merged)-1].end = current.end
			}
			continue
		}
		merged = append(merged, current)
	}
	words := make([]string, 0, len(merged))
	for _, span := range merged {
		for _, item := range wordTimings[span.start : span.end+1] {
			entry, ok := item.(map[string]any)
			if !ok {
				return nil
			}
			word := strings.TrimSpace(stringOf(entry["text"]))
			if word == "" {
				return nil
			}
			words = append(words, word)
		}
	}
	text := JoinSourceWords(words)
	// Some recognizers omit Latin words or numbers in a timed CJK stream.
	// Partition the actual transcript at the next verified word, so gaps are
	// retained on exactly one side without inventing a new time anchor.
	source := stringOf(segment["source_text"])
	if len(source) > 0 && len(source) <= 16384 && len(wordTimings) <= 1024 && len(merged) > 0 {
		offsets := make([]int, len(wordTimings)+1)
		cursor := 0
		for i, raw := range wordTimings {
			entry, _ := raw.(map[string]any)
			word := strings.TrimSpace(stringOf(entry["text"]))
			at := strings.Index(source[cursor:], word)
			if word == "" || at < 0 {
				offsets = nil
				break
			}
			if i > 0 {
				offsets[i] = cursor + at
			}
			cursor += at + len(word)
		}
		if offsets != nil {
			offsets[len(wordTimings)] = len(source)
			parts := make([]string, 0, len(merged))
			for _, span := range merged {
				parts = append(parts, strings.TrimSpace(source[offsets[span.start]:offsets[span.end+1]]))
			}
			text = JoinSourceWords(parts)
		}
	}
	if text == "" {
		return nil
	}
	return &text
}

// JoinSourceWords is _join_source_words: it re-joins sliced words without
// adding spaces in front of CJK characters or closing punctuation.
func JoinSourceWords(words []string) string {
	var builder strings.Builder
	for _, word := range words {
		if builder.Len() > 0 && !(punctuationAfter.MatchString(builder.String()) ||
			punctuationBefore.MatchString(word) ||
			(endsWithCJK(builder.String()) && cjkCharacter.MatchString(string([]rune(word)[0])))) {
			builder.WriteByte(' ')
		}
		builder.WriteString(word)
	}
	return builder.String()
}

// endsWithCJK walks backwards over trailing punctuation to decide whether the
// next word may follow without a space.
func endsWithCJK(text string) bool {
	runes := []rune(text)
	for index := len(runes) - 1; index >= 0; index-- {
		character := string(runes[index])
		if cjkCharacter.MatchString(character) {
			return true
		}
		if !punctuationBefore.MatchString(character) {
			return false
		}
	}
	return false
}

func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "\n")
}

func defaultValue(value, fallback any) any {
	if value == nil {
		return fallback
	}
	return value
}

// stringOf renders a decoded JSON/SQL value the way str() does for the scalar
// types captions compare.
func stringOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []byte:
		return string(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return fmt.Sprint(typed)
	}
}

// toInt64 reads an integer column or JSON number.
func toInt64(value any) (int64, bool) {
	switch typed := value.(type) {
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	case float64:
		return int64(typed), true
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}
