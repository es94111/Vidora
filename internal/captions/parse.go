package captions

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Transcript parsing, mirrored from vidora/captions.py.
//
// The importer accepts the five things people actually have: a Vidora JSON
// export, ASS/SSA, WebVTT, SRT, or a plain text file. Anything that yields no
// text is rejected rather than imported as an empty transcript.

// timecode matches an SRT/WebVTT cue header.
var timecode = regexp.MustCompile(
	`(?:(\d{1,2}):)?(\d{1,2}):(\d{2})[,.](\d{1,3})\s*-->\s*` +
		`(?:(\d{1,2}):)?(\d{1,2}):(\d{2})[,.](\d{1,3})`)

// blankLine splits plain text into paragraphs.
var blankLine = regexp.MustCompile(`\n\s*\n`)

// maxParsedSegments caps how much of a file is kept.
const maxParsedSegments = 20000

// ParseTranscript reads JSON segments, ASS/SSA, WebVTT, SRT, or plain text.
func ParseTranscript(text, mediaFormat string, durationMS int64) ([]map[string]any, error) {
	extension := ""
	if index := strings.LastIndex(mediaFormat, "."); index >= 0 {
		extension = strings.ToLower(mediaFormat[index+1:])
	} else {
		extension = strings.ToLower(mediaFormat)
	}
	stripped := strings.TrimLeft(text, "\ufeff\n\r \t")
	if extension == "ass" || extension == "ssa" || looksLikeAss(stripped) {
		return parseAssTranscript(stripped)
	}
	if extension == "json" || strings.HasPrefix(stripped, "[") || strings.HasPrefix(stripped, "{") {
		return parseJSONTranscript(stripped)
	}
	decodeEntities := extension == "vtt" || strings.HasPrefix(stripped, "WEBVTT")
	if segments, ok := parseTimecodedTranscript(stripped, decodeEntities); ok {
		return NormaliseParsedSegments(segments)
	}
	paragraphs := make([]string, 0, 8)
	for _, part := range blankLine.Split(stripped, -1) {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			paragraphs = append(paragraphs, trimmed)
		}
	}
	if len(paragraphs) == 0 && strings.TrimSpace(stripped) != "" {
		paragraphs = append(paragraphs, strings.TrimSpace(stripped))
	}
	if len(paragraphs) == 0 {
		return nil, fmt.Errorf("找不到字幕內容。請使用 ASS、SRT、VTT、JSON 或文字檔。")
	}
	end := durationMS
	if end == 0 {
		end = 60000
	}
	if end < 1000 {
		end = 1000
	}
	return NormaliseParsedSegments([]map[string]any{{
		"start_ms": int64(0), "end_ms": end, "source_text": strings.Join(paragraphs, "\n"),
	}})
}

// parseJSONTranscript reads a Vidora JSON export or a bare segment array.
func parseJSONTranscript(text string) ([]map[string]any, error) {
	var payload any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return nil, err
	}
	if fields, ok := payload.(map[string]any); ok {
		if value, present := fields["segments"]; present {
			payload = value
		} else if value, present := fields["transcript"]; present {
			payload = value
		} else {
			payload = []any{}
		}
	}
	items, ok := payload.([]any)
	if !ok {
		return nil, fmt.Errorf("JSON 字幕必須是 segments 陣列。")
	}
	segments := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		start, hasStart := item["start_ms"]
		if !hasStart || start == nil {
			start = int64(0)
			if seconds, present := item["start"]; present {
				start = int64(numberOf(seconds) * 1000)
			}
		}
		end, hasEnd := item["end_ms"]
		if !hasEnd || end == nil {
			if seconds, present := item["end"]; present {
				end = int64(numberOf(seconds) * 1000)
			} else {
				end = int64(numberOf(start)/1000+2) * 1000
			}
		}
		segment := map[string]any{
			"start_ms":        toInt64Value(start),
			"end_ms":          toInt64Value(end),
			"source_text":     pyText(firstOf(item, "source_text", "original_text", "text")),
			"translated_text": pyText(firstOf(item, "translated_text", "translation")),
		}
		for _, key := range []string{"id", "ordinal", "word_timings", "speaker"} {
			if value, present := item[key]; present {
				segment[key] = value
			}
		}
		segments = append(segments, segment)
	}
	return NormaliseParsedSegments(segments)
}

// parseTimecodedTranscript reads the SRT/WebVTT form. The boolean reports
// whether any cue was found at all, which is what decides the fallback.
// WebVTT input additionally has its character references decoded.
func parseTimecodedTranscript(text string, decodeEntities bool) ([]map[string]any, bool) {
	type cue struct {
		Start, End int64
		Lines      []string
	}
	cues := make([]cue, 0, 32)
	current := (*cue)(nil)
	normalised := strings.ReplaceAll(text, "\r\n", "\n")
	normalised = strings.ReplaceAll(normalised, "\r", "\n")
	for _, line := range strings.Split(normalised, "\n") {
		match := timecode.FindStringSubmatch(line)
		if match != nil {
			if current != nil && len(current.Lines) > 0 {
				cues = append(cues, *current)
			}
			current = &cue{
				Start: timecodeMillis(match[1], match[2], match[3], match[4]),
				End:   timecodeMillis(match[5], match[6], match[7], match[8]),
			}
			continue
		}
		if current == nil {
			continue
		}
		value := strings.TrimSpace(line)
		switch {
		case value == "":
			if len(current.Lines) > 0 {
				cues = append(cues, *current)
				current = nil
			}
		case isDigits(value), strings.HasPrefix(value, "NOTE"), strings.HasPrefix(value, "STYLE"):
		default:
			line := value
			if decodeEntities {
				if line == "\u200b" {
					// The zero-width space that keeps a blank line inside a cue
					// block is an export artefact, not text.
					line = ""
				} else {
					line = decodeVttEntities(line)
				}
			}
			current.Lines = append(current.Lines, line)
		}
	}
	if current != nil && len(current.Lines) > 0 {
		cues = append(cues, *current)
	}
	if len(cues) == 0 {
		return nil, false
	}
	segments := make([]map[string]any, 0, len(cues))
	for _, item := range cues {
		segments = append(segments, map[string]any{
			"start_ms": item.Start, "end_ms": item.End,
			"source_text": strings.Join(item.Lines, "\n"),
		})
	}
	return segments, true
}

// timecodeMillis converts one cue timestamp to milliseconds.
func timecodeMillis(hours, minutes, seconds, fraction string) int64 {
	millis := int64(0)
	if fraction != "" {
		padded := (fraction + "000")[:3]
		millis, _ = strconv.ParseInt(padded, 10, 64)
	}
	total := int64(0)
	if hours != "" {
		total, _ = strconv.ParseInt(hours, 10, 64)
	}
	minutesValue, _ := strconv.ParseInt(minutes, 10, 64)
	secondsValue, _ := strconv.ParseInt(seconds, 10, 64)
	return ((total*60+minutesValue)*60+secondsValue)*1000 + millis
}

// vttReference matches the character references WebVTT cue text allows.
var vttReference = regexp.MustCompile(`&(?:amp|lt|gt|nbsp|lrm|rlm|#\d+|#x[0-9a-fA-F]+);`)

// decodeVttEntities resolves one layer of WebVTT character references — the
// import-side inverse of escapeVttCueText. Unknown references stay as typed.
func decodeVttEntities(text string) string {
	return vttReference.ReplaceAllStringFunc(text, func(match string) string {
		body := match[1 : len(match)-1]
		switch body {
		case "amp":
			return "&"
		case "lt":
			return "<"
		case "gt":
			return ">"
		case "nbsp":
			return "\u00a0"
		case "lrm":
			return "\u200e"
		case "rlm":
			return "\u200f"
		}
		number := body[1:]
		base := 10
		if strings.HasPrefix(number, "x") || strings.HasPrefix(number, "X") {
			number, base = number[1:], 16
		}
		value, err := strconv.ParseInt(number, base, 32)
		if err != nil || value <= 0 || value > 0x10FFFF {
			return match
		}
		return string(rune(value))
	})
}

// isDigits reports whether the line is a pure cue number.
func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

// NormaliseParsedSegments drops empty rows and clamps times, like _normalize.
func NormaliseParsedSegments(segments []map[string]any) ([]map[string]any, error) {
	limit := len(segments)
	if limit > maxParsedSegments {
		limit = maxParsedSegments
	}
	result := make([]map[string]any, 0, limit)
	for _, item := range segments[:limit] {
		start := toInt64Value(item["start_ms"])
		if start < 0 {
			start = 0
		}
		end := start + 2000
		if raw, present := item["end_ms"]; present {
			end = toInt64Value(raw)
		}
		if end < start+1 {
			end = start + 1
		}
		source := strings.TrimSpace(pyText(defaultValue(item["source_text"], "")))
		translated := strings.TrimSpace(pyText(defaultValue(item["translated_text"], "")))
		speaker := strings.TrimSpace(pyTruthyText(item["speaker"]))
		if source == "" && translated == "" {
			continue
		}
		segment := map[string]any{
			"start_ms": start, "end_ms": end,
			"source_text": source, "translated_text": translated,
		}
		if speaker != "" {
			if runes := []rune(speaker); len(runes) > 40 {
				speaker = string(runes[:40])
			}
			segment["speaker"] = speaker
		}
		if raw, present := item["id"]; present && raw != nil {
			segment["id"] = raw
		}
		if raw, present := item["ordinal"]; present && raw != nil {
			if parsed, err := strconv.ParseInt(strings.TrimSpace(pyText(raw)), 10, 64); err == nil {
				segment["ordinal"] = parsed
			}
		}
		if raw, present := item["word_timings"]; present {
			if list, ok := raw.([]any); ok {
				segment["word_timings"] = list
			}
		}
		result = append(result, segment)
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("字幕檔沒有可匯入的文字片段。")
	}
	return result, nil
}

// firstOf is Python's dict.get chaining: the first key that exists wins, and
// the chain's own default is an empty string.
func firstOf(item map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, present := item[key]; present {
			return value
		}
	}
	return ""
}

// pyText renders a JSON value the way str() does, because imported text must
// never turn a missing field into the word "None".
func pyText(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case json.Number:
		return typed.String()
	case float64:
		return trimFloat(typed)
	default:
		return fmt.Sprint(typed)
	}
}

// pyTruthyText is Python's `str(value or "")`.
func pyTruthyText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return ""
	case json.Number:
		if typed.String() == "0" {
			return ""
		}
		return typed.String()
	case float64:
		if typed == 0 {
			return ""
		}
		return trimFloat(typed)
	case int64:
		if typed == 0 {
			return ""
		}
		return strconv.FormatInt(typed, 10)
	default:
		return fmt.Sprint(typed)
	}
}

// trimFloat prints a whole number without the trailing ".0".
func trimFloat(value float64) string {
	if value == float64(int64(value)) {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'f', -1, 64)
}

// numberOf converts a JSON number to float64 for second-based timings.
func numberOf(value any) float64 {
	switch typed := value.(type) {
	case nil:
		return 0
	case float64:
		return typed
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0
		}
		return parsed
	case int64:
		return float64(typed)
	case int:
		return float64(typed)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0
		}
		return parsed
	case bool:
		if typed {
			return 1
		}
		return 0
	default:
		return 0
	}
}

// toInt64Value truncates a JSON value to an integer, keeping a numeric string.
func toInt64Value(value any) int64 {
	switch typed := value.(type) {
	case nil:
		return 0
	case int:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return parsed
		}
		asFloat, _ := typed.Float64()
		return int64(asFloat)
	case string:
		trimmed := strings.TrimSpace(typed)
		if parsed, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return parsed
		}
		if parsed, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return int64(parsed)
		}
		return 0
	case bool:
		if typed {
			return 1
		}
		return 0
	default:
		return 0
	}
}
