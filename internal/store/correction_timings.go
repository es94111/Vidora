package store

import (
	"encoding/json"
	"strings"
	"unicode"
)

// Preserve the index and time of every verified word. When the transcript
// changes, a match must also be unique. Do not guess which repeated word
// was edited or reuse a time for a different number or identifier.
func correctedTimings(row map[string]any, next string) string {
	raw := textOf(row["word_timings_json"])
	old := textOf(row["source_text"])
	if raw == "" || raw == "[]" {
		return "[]"
	}
	if old == next {
		return raw
	}
	words := NormalizedWordTimings(jsonLoads(raw, []any{}), toInt(row["start_ms"]), toInt(row["end_ms"]))
	if len(words) == 0 || len(words) > 2048 || len(next) > 32768 {
		return "[]"
	}
	fold := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_%+#", r) {
				return unicode.ToLower(r)
			}
			return -1
		}, s)
	}
	changed := fold(old) != fold(next)
	text := []rune(next)
	var offsets []int
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_%+#", r) {
			offsets = append(offsets, i)
		}
	}
	key := fold(next)
	cursor, offset := 0, 0
	latin := func(r rune) bool { return unicode.Is(unicode.Latin, r) || unicode.IsDigit(r) || r == '_' }
	for _, item := range words {
		word := item.(map[string]any)
		token := fold(textOf(word["text"]))
		at := strings.Index(key[cursor:], token)
		if token == "" || at < 0 || changed && strings.Count(key, token) != 1 {
			return "[]"
		}
		at += cursor
		offset += len([]rune(key[cursor:at]))
		start := offsets[offset]
		offset += len([]rune(token))
		end := offsets[offset-1] + 1
		if changed && (start > 0 && latin(text[start-1]) && latin(text[start]) || end < len(text) && latin(text[end-1]) && latin(text[end])) {
			return "[]"
		}
		word["text"] = string(text[start:end])
		cursor = at + len(token)
	}
	data, err := json.Marshal(words)
	if err != nil {
		return "[]"
	}
	return string(data)
}
