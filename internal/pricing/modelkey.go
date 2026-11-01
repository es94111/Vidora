// Package pricing ports vidora/pricing_catalog.py: the synchronized model
// price catalog that backs cost reporting when no exact ai_pricing row exists.
package pricing

import (
	"regexp"
	"strings"

	"github.com/es94111/vidora/internal/textlayout"
)

// maxKeyLength matches the [:160] slice in pricing_catalog.model_key.
const maxKeyLength = 160

// pySpace is Python's \s: Go's regexp \s is ASCII-only, but the patterns below
// run against Unicode text.
const pySpace = `[\t\n\v\f\r \x{1c}-\x{1f}\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`

var (
	// thresholdRe matches "(<128k)" and its neighbours in display names.
	thresholdRe = regexp.MustCompile(`(?i)\(` + pySpace + `*[<>]` + pySpace + `*\d+(?:\.\d+)?` + pySpace + `*k` + pySpace + `*\)`)
	// effortRe matches "(high)" and friends in display names.
	effortRe = regexp.MustCompile(`(?i)\((?:extra` + pySpace + `*-*high|high|medium|low|thinking)\)`)
	// effortSuffixRe matches the effort a provider appends to its model ids.
	effortSuffixRe = regexp.MustCompile(`(?i)-(?:extra-high|high|medium|low|thinking)$`)
)

// ModelKey folds display names and API IDs into one key used by the catalog.
func ModelKey(value string) string {
	text := strings.TrimFunc(foldString(value), textlayout.IsSpace)
	// Gateways namespace models by vendor (google/gemini-3.5-transcribe), but
	// the catalog prices the model itself, not the route that serves it.
	if index := strings.LastIndexByte(text, '/'); index >= 0 {
		text = strings.TrimFunc(text[index+1:], textlayout.IsSpace)
	}
	text = thresholdRe.ReplaceAllString(text, " ")
	text = effortRe.ReplaceAllString(text, " ")
	text = mapSeparators(text)
	text = mapUnknownRunes(text)
	text = collapseDashes(text)
	text = strings.Trim(text, "-")
	if runes := []rune(text); len(runes) > maxKeyLength {
		text = string(runes[:maxKeyLength])
	}
	return text
}

// foldString applies NFKC + casefold per code point. Combining sequences are
// left alone: a subtitle-grade NFKC normaliser would be needed to compose them,
// and no documented model ID uses one.
func foldString(value string) string {
	var builder strings.Builder
	builder.Grow(len(value))
	for _, value := range value {
		if value < 0x80 {
			if value >= 'A' && value <= 'Z' {
				value += 'a' - 'A'
			}
			builder.WriteRune(value)
			continue
		}
		if folded, ok := foldTable[value]; ok {
			builder.WriteString(folded)
			continue
		}
		builder.WriteRune(value)
	}
	return builder.String()
}

// mapSeparators is re.sub(r"[\s_/.:]+", "-", text) with Python's \s.
func mapSeparators(text string) string {
	var builder strings.Builder
	builder.Grow(len(text))
	for _, value := range text {
		if textlayout.IsSpace(value) || value == '_' || value == '/' || value == '.' || value == ':' {
			builder.WriteByte('-')
			continue
		}
		builder.WriteRune(value)
	}
	return builder.String()
}

// mapUnknownRunes is re.sub(r"[^0-9a-z-]+", "-", text).
func mapUnknownRunes(text string) string {
	var builder strings.Builder
	builder.Grow(len(text))
	for _, value := range text {
		if (value >= '0' && value <= '9') || (value >= 'a' && value <= 'z') || value == '-' {
			builder.WriteRune(value)
			continue
		}
		builder.WriteByte('-')
	}
	return builder.String()
}

// collapseDashes is re.sub(r"-{2,}", "-", text).
func collapseDashes(text string) string {
	if !strings.Contains(text, "--") {
		return text
	}
	var builder strings.Builder
	builder.Grow(len(text))
	previousDash := false
	for _, value := range text {
		if value == '-' {
			if previousDash {
				continue
			}
			previousDash = true
		} else {
			previousDash = false
		}
		builder.WriteRune(value)
	}
	return builder.String()
}
