package ai

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// StopWords are dropped before scoring so a question about “this video“ does
// not match every cue.
var StopWords = map[string]bool{
	"what": true, "when": true, "where": true, "which": true, "who": true, "why": true,
	"how": true, "does": true, "did": true, "are": true, "is": true, "the": true,
	"and": true, "for": true, "from": true, "with": true, "that": true, "this": true,
	"about": true, "please": true, "tell": true, "me": true, "can": true, "you": true,
	"什麼": true, "如何": true, "怎麼": true, "為什麼": true, "哪裡": true, "哪些": true,
	"這個": true, "那個": true, "影片": true, "請問": true, "告訴": true, "我": true,
	"有什麼": true,
}

// tokens splits text into the ASCII words and CJK bigrams used for matching.
func tokens(text string) []string {
	lowered := strings.ToLower(text)
	words := asciiWords(lowered)
	cjk := make([]rune, 0, len(lowered))
	for _, r := range lowered {
		if r >= 0x3400 && r <= 0x9fff {
			cjk = append(cjk, r)
		}
	}
	terms := make([]string, 0, len(cjk))
	for index := 0; index+1 < len(cjk); index++ {
		terms = append(terms, string(cjk[index:index+2]))
	}
	if len(cjk) == 1 {
		terms = append(terms, string(cjk))
	}
	out := make([]string, 0, len(words)+len(terms))
	for _, token := range append(words, terms...) {
		if StopWords[token] || len([]rune(token)) <= 1 {
			continue
		}
		out = append(out, token)
	}
	return out
}

// asciiWords mirrors the Python character class [a-z0-9_+#.-]+ after lowering.
func asciiWords(text string) []string {
	words := []string{}
	current := strings.Builder{}
	flush := func() {
		if current.Len() > 0 {
			words = append(words, current.String())
			current.Reset()
		}
	}
	for _, r := range text {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			current.WriteRune(r)
		case r == '_' || r == '+' || r == '#' || r == '.' || r == '-':
			current.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return words
}

// Retrieve scores cues against a question and returns the best matches.
func Retrieve(question string, segments []map[string]any, limit int) []map[string]any {
	query := tokens(question)
	if len(query) == 0 {
		return []map[string]any{}
	}
	querySet := map[string]bool{}
	for _, token := range query {
		querySet[token] = true
	}
	type scored struct {
		score   float64
		segment map[string]any
	}
	matches := []scored{}
	for _, segment := range segments {
		content := textOf(segment["source_text"]) + " " + textOf(segment["translated_text"])
		contentTokens := tokens(content)
		if len(contentTokens) == 0 {
			continue
		}
		frequencies := map[string]int{}
		for _, token := range contentTokens {
			frequencies[token]++
		}
		overlap := 0
		for token := range querySet {
			count := frequencies[token]
			if count > 3 {
				count = 3
			}
			overlap += count
		}
		bonus := 0.0
		if strings.Contains(strings.ToLower(content), strings.ToLower(strings.TrimSpace(question))) {
			bonus = 2
		}
		score := float64(overlap)/math.Pow(float64(len(querySet)), 0.55) + bonus
		if score > 0 {
			matches = append(matches, scored{score: score, segment: segment})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return intOf(matches[i].segment["start_ms"]) > intOf(matches[j].segment["start_ms"])
	})
	if limit < 0 {
		limit = 0
	}
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]map[string]any, 0, len(matches))
	for _, match := range matches {
		out = append(out, match.segment)
	}
	return out
}

// Nearby returns the cues around one playback moment, nearest first.
//
// A question is usually about what is on screen, which a keyword search alone
// cannot express, so the surrounding cues are added to the context too.
func Nearby(segments []map[string]any, timeMs any, limit int, radiusMs int) []map[string]any {
	moment, ok := optionalInt(timeMs)
	if !ok {
		return []map[string]any{}
	}
	if moment < 0 {
		moment = 0
	}
	if len(segments) == 0 || limit <= 0 {
		return []map[string]any{}
	}
	type scored struct {
		distance int
		start    int
		segment  map[string]any
	}
	matches := []scored{}
	for _, segment := range segments {
		start := intOf(segment["start_ms"])
		end, present := optionalInt(segment["end_ms"])
		if !present || end == 0 {
			end = start
		}
		distance := 0
		switch {
		case start <= moment && moment <= end:
			distance = 0
		case start > moment:
			distance = start - moment
		default:
			distance = moment - end
		}
		if distance <= radiusMs {
			matches = append(matches, scored{distance: distance, start: start, segment: segment})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].distance != matches[j].distance {
			return matches[i].distance < matches[j].distance
		}
		return matches[i].start < matches[j].start
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]map[string]any, 0, len(matches))
	for _, match := range matches {
		out = append(out, match.segment)
	}
	return out
}

// MergeContext puts the retrieved cues first, then the nearby ones, each cue
// appearing once.
func MergeContext(primary, extra []map[string]any) []map[string]any {
	merged := make([]map[string]any, 0, len(primary)+len(extra))
	seen := map[any]bool{}
	for _, segment := range append(append([]map[string]any{}, primary...), extra...) {
		key := any(nil)
		if id, present := segment["id"]; present {
			key = id
		} else {
			// Without an id the cue is compared by address, which keeps two
			// different cues apart instead of collapsing them into one.
			key = &segment
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		merged = append(merged, segment)
	}
	return merged
}

// Timestamp renders a playback offset as HH:MM:SS.
func Timestamp(ms any) string {
	value, ok := optionalInt(ms)
	if !ok || value < 0 {
		value = 0
	}
	seconds := value / 1000
	hours := seconds / 3600
	seconds -= hours * 3600
	minutes := seconds / 60
	seconds -= minutes * 60
	return fmt.Sprintf("%02d:%02d:%02d", hours, minutes, seconds)
}

// AnswerFromContext renders the matched cues, or asks the model when generate
// is supplied.
func AnswerFromContext(question string, matches []map[string]any, generate func(question, context string) string) string {
	if len(matches) == 0 {
		return "我在目前匯入的字幕中找不到與這個問題相關的內容。"
	}
	lines := make([]string, 0, len(matches))
	for _, item := range matches {
		lines = append(lines, fmt.Sprintf("[%s–%s] 原文：%s\n繁中：%s",
			Timestamp(item["start_ms"]), Timestamp(item["end_ms"]),
			textOf(item["source_text"]), textOf(item["translated_text"])))
	}
	context := strings.Join(lines, "\n")
	if generate != nil {
		return generate(question, context)
	}
	excerpts := matches
	if len(excerpts) > 4 {
		excerpts = excerpts[:4]
	}
	bullets := make([]string, 0, len(excerpts))
	for _, item := range excerpts {
		text := textOf(item["translated_text"])
		if text == "" {
			text = textOf(item["source_text"])
		}
		bullets = append(bullets, "• ["+Timestamp(item["start_ms"])+"] "+text)
	}
	return "根據影片字幕，相關片段如下：\n" + strings.Join(bullets, "\n")
}

func textOf(value any) string {
	if value == nil {
		return ""
	}
	text, ok := value.(string)
	if ok {
		return text
	}
	return fmt.Sprintf("%v", value)
}

// intOf coerces a decoded number the way Python's int() does, defaulting to 0.
func intOf(value any) int {
	number, _ := optionalInt(value)
	return number
}

// optionalInt reports the integer value and whether the input was coercible.
func optionalInt(value any) (int, bool) {
	switch typed := value.(type) {
	case nil:
		return 0, false
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		return int(typed), true
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return int(parsed), true
		}
		if parsed, err := typed.Float64(); err == nil {
			return int(parsed), true
		}
		return 0, false
	case string:
		var parsed float64
		if _, err := fmt.Sscanf(strings.TrimSpace(typed), "%g", &parsed); err != nil {
			return 0, false
		}
		return int(parsed), true
	default:
		return 0, false
	}
}
