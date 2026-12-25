// Package corrections implements the transcript correction rule engine.
//
// It is not the translation glossary: the glossary maps a term to its
// translation, while a correction maps a misheard word to the spelling that
// should have been heard. Rules are literal text, applied once, after the
// transcript exists and before translation and summarising.
package corrections

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Limits mirrored from vidora/corrections.py.
const (
	MaxRules       = 2000
	MaxFieldLength = 120
	MaxNoteLength  = 160
)

// RuleError reports a rule that cannot be used as written.
type RuleError struct{ Message string }

func (e *RuleError) Error() string { return e.Message }

// Rule is one normalised correction.
type Rule struct {
	Source string
	Target string
	Note   string
}

// FieldLength counts a field the way the interface does.
//
// JavaScript's String.length counts UTF-16 code units, so an emoji or a rare
// Han character outside the BMP counts as two. The limit is enforced on the
// same number on both sides, so the interface never claims a rule was kept when
// the server dropped it.
func FieldLength(value string) int {
	return len(utf16.Encode([]rune(value)))
}

// Trim collapses whitespace so a pasted value matches what the user sees.
func Trim(value string) string {
	return strings.Join(pythonFields(value), " ")
}

// pythonFields splits on the characters Python's str.split() treats as
// whitespace. Go's unicode.IsSpace omits the ASCII separators U+001C..U+001F,
// which Python accepts.
func pythonFields(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool {
		return (r >= 0x1c && r <= 0x1f) || unicode.IsSpace(r)
	})
}

// Clean normalises rules: trimmed, length-limited, duplicates dropped.
//
// Two rules with the same source are duplicates even when they differ in case,
// because the engine is case-sensitive: “cat“ and “Cat“ may coexist. Text
// longer than the field limit is refused rather than truncated, so the
// interface can tell the user a rule was not accepted.
func Clean(entries []any) ([]Rule, error) {
	cleaned := make([]Rule, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		source := Trim(PythonString(item["source"]))
		target := Trim(PythonString(item["target"]))
		note := truncateRunes(Trim(PythonString(item["note"])), MaxNoteLength)
		if source == "" || target == "" {
			continue
		}
		if FieldLength(source) > MaxFieldLength {
			return nil, &RuleError{fmt.Sprintf("「%s…」超過每個欄位 %d 個字元的上限。", head(source, 20), MaxFieldLength)}
		}
		if FieldLength(target) > MaxFieldLength {
			return nil, &RuleError{fmt.Sprintf("「%s…」的校正結果超過 %d 個字元的上限。", head(target, 20), MaxFieldLength)}
		}
		if seen[source] {
			continue
		}
		seen[source] = true
		cleaned = append(cleaned, Rule{Source: source, Target: target, Note: note})
		if len(cleaned) >= MaxRules {
			break
		}
	}
	return cleaned, nil
}

// ApplyText returns the corrected text and how often each rule fired.
//
// At one position the longest matching rule wins, so “台北市“ is not eaten by
// “台北“; between positions the leftmost wins. The replacement is never
// rescanned, so “A → B“ and “B → C“ cannot chain into “C“.
func ApplyText(text string, rules []Rule) (string, map[string]int) { return Compile(rules).Apply(text) }

// Book is a set of rules, ready to be applied to many texts.
type Book struct{ byFirst map[rune][]compiledRule }

type compiledRule struct {
	Rule
	source []rune
}

// Compile sorts the rules by their first character, longest first.
func Compile(rules []Rule) Book {
	book := Book{byFirst: map[rune][]compiledRule{}}
	for _, rule := range rules {
		if source := []rune(rule.Source); len(source) > 0 {
			book.byFirst[source[0]] = append(book.byFirst[source[0]], compiledRule{rule, source})
		}
	}
	for _, list := range book.byFirst {
		slices.SortStableFunc(list, func(a, b compiledRule) int { return len(b.source) - len(a.source) })
	}
	return book
}

// Apply is ApplyText for a compiled book.
func (b Book) Apply(text string) (string, map[string]int) {
	counts := map[string]int{}
	if text == "" || len(b.byFirst) == 0 {
		return text, counts
	}
	runes := []rune(text)
	pieces := make([]rune, 0, len(runes))
	for cursor := 0; cursor < len(runes); {
		list := b.byFirst[runes[cursor]]
		at := slices.IndexFunc(list, func(rule compiledRule) bool {
			end := cursor + len(rule.source)
			return end <= len(runes) && slices.Equal(runes[cursor:end], rule.source) && hasWordBoundary(runes, cursor, len(rule.source))
		})
		if at < 0 {
			pieces = append(pieces, runes[cursor])
			cursor++
			continue
		}
		pieces = append(pieces, []rune(list[at].Target)...)
		counts[list[at].Source]++
		cursor += len(list[at].source)
	}
	return string(pieces), counts
}

// ApplyToSegments corrects the original text of every cue.
//
// Only “source_text“ is corrected. An existing translation is cleared when its
// cue changes, because it no longer describes the corrected source and has to
// be produced again.
func ApplyToSegments(segments []map[string]any, rules []Rule) ([]map[string]any, map[string]int, int) {
	corrected := make([]map[string]any, 0, len(segments))
	totals := map[string]int{}
	changed, book := 0, Compile(rules)
	for _, segment := range segments {
		updated := make(map[string]any, len(segment)+1)
		for key, value := range segment {
			updated[key] = value
		}
		original := PythonString(updated["source_text"])
		text, counts := book.Apply(original)
		if text != original {
			updated["source_text"] = text
			updated["translated_text"] = ""
			changed++
			for key, value := range counts {
				totals[key] += value
			}
		}
		corrected = append(corrected, updated)
	}
	return corrected, totals, changed
}

// Summarise is the short Traditional Chinese description of a correction pass.
func Summarise(counts map[string]int, changedCues int) string {
	if changedCues == 0 {
		return "沒有符合校正規則的原文。"
	}
	occurrences := 0
	for _, value := range counts {
		occurrences += value
	}
	return fmt.Sprintf("校正 %d 段、共 %d 處。", changedCues, occurrences)
}

// PythonString renders a decoded JSON value the way Python's str() does, so a
// numeric field is compared by its text rather than rejected outright.
func PythonString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return fmt.Sprintf("%v", typed)
	}
}

func isWordCharacter(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_'
}

// hasWordBoundary reports whether both ends of the match sit on a usable
// boundary. CJK characters are deliberately not word characters, so a Chinese
// rule keeps matching inside a Chinese sentence.
func hasWordBoundary(text []rune, start, length int) bool {
	end := start + length
	if isWordCharacter(text[start]) && start > 0 && isWordCharacter(text[start-1]) {
		return false
	}
	if isWordCharacter(text[end-1]) && end < len(text) && isWordCharacter(text[end]) {
		return false
	}
	return true
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func head(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
