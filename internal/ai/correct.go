package ai

import (
	"strings"
	"unicode/utf8"
)

// CorrectionUsable reports whether a reply is a correction of the text rather
// than a blank, a rewrite or a deletion.
func CorrectionUsable(text, corrected string) bool {
	text = pyStrip(text)
	if pyStrip(corrected) == "" {
		return false
	}
	length := utf8.RuneCountInString(text)
	got := utf8.RuneCountInString(corrected)
	if got*3 < length {
		return false
	}
	if got > 2*length+40 {
		return false
	}
	return true
}

// CorrectionDictionary renders the rule block and, separately, the glossary
// block so a prompt can place them in its own order.
func CorrectionDictionary(rules, terms []GlossaryTerm) (string, string) {
	lines := []string{}
	for _, term := range rules {
		source, target := pyStrip(term.Source), pyStrip(term.Target)
		if source != "" && target != "" {
			lines = append(lines, "- "+source+" → "+target)
		}
	}
	if len(lines) == 0 {
		lines = append(lines, "（未提供）")
	}
	extra := []string{}
	for _, term := range terms {
		source, target := pyStrip(term.Source), pyStrip(term.Target)
		if source != "" && target != "" {
			extra = append(extra, "- "+source+" → "+target)
		}
	}
	return strings.Join(lines, "\n"), strings.Join(extra, "\n")
}

// IsChineseLanguage recognizes locale codes and the language labels supplied by providers.
func IsChineseLanguage(language string) bool {
	for _, value := range strings.FieldsFunc(language, func(r rune) bool { return r == ',' || r == ';' }) {
		value = strings.ToLower(strings.TrimSpace(value))
		if strings.HasPrefix(value, "zh") || strings.HasPrefix(value, "cmn") || strings.Contains(value, "chinese") || strings.Contains(value, "mandarin") || strings.Contains(value, "cantonese") || strings.HasPrefix(value, "yue") || strings.Contains(value, "中文") || strings.Contains(value, "粵語") {
			return true
		}
	}
	return false
}
