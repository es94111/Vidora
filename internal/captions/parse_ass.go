package captions

import (
	"regexp"
	"strconv"
	"strings"
)

// ASS transcript import. The parser is deliberately lenient: it reads the
// [Events] Dialogue rows of any SSA/ASS generation, maps columns through the
// file's own Format line, and reduces the text to what the caption model can
// represent — \N and \n become line breaks, \h becomes a space, the literal
// \{ \} escapes become braces, a {\fs...} font run stays as authored text,
// and every other {...} override block is dropped because the model has no
// place for positioning, animation or karaoke.

// assImportTime matches an h:mm:ss.cc timestamp. Broken files write the
// fraction with a comma or one to three digits; it is always centiseconds.
var assImportTime = regexp.MustCompile(`^(\d+):(\d{1,2}):(\d{2})(?:[.,](\d{1,3}))?$`)

// assFontRun matches the one override block the caption model keeps as
// authored text: a {\fs} font-size run.
var assFontRun = regexp.MustCompile(`^\{\\fs\d*(?:\.\d+)?\}$`)

// looksLikeAss sniffs an SSA/SSA document from its first meaningful line, so
// a renamed file still imports as ASS and a JSON array is never mistaken for
// one.
func looksLikeAss(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if trimmed == "" || strings.HasPrefix(trimmed, ";") {
			continue
		}
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "[script info]"),
			strings.HasPrefix(lower, "[v4+ styles]"),
			strings.HasPrefix(lower, "[v4 styles]"),
			strings.HasPrefix(lower, "[events]"),
			strings.HasPrefix(lower, "dialogue:") && strings.Contains(trimmed, ","):
			return true
		}
		return false
	}
	return false
}

// parseAssTime reads one h:mm:ss.cc timestamp into milliseconds. The fraction
// is centiseconds and is padded on the right, so "0:00:00.5" is half a second.
func parseAssTime(value string) (int64, bool) {
	match := assImportTime.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return 0, false
	}
	hours, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		return 0, false
	}
	minutes, err := strconv.ParseInt(match[2], 10, 64)
	if err != nil {
		return 0, false
	}
	seconds, err := strconv.ParseInt(match[3], 10, 64)
	if err != nil {
		return 0, false
	}
	fraction := match[4] + "00"
	centiseconds, err := strconv.ParseInt(fraction[:2], 10, 64)
	if err != nil {
		return 0, false
	}
	return ((hours*60+minutes)*60+seconds)*1000 + centiseconds*10, true
}

// unescapeAssText reduces one Dialogue text field to caption text.
func unescapeAssText(text string) string {
	var builder strings.Builder
	runes := []rune(text)
	index := 0
	for index < len(runes) {
		char := runes[index]
		if char == '\\' && index+1 < len(runes) {
			switch runes[index+1] {
			case 'N', 'n':
				builder.WriteRune('\n')
				index += 2
				continue
			case 'h':
				builder.WriteRune(' ')
				index += 2
				continue
			case '{', '}':
				builder.WriteRune(runes[index+1])
				index += 2
				continue
			}
		}
		if char == '{' {
			if end := strings.IndexRune(string(runes[index:]), '}'); end > 0 {
				block := string(runes[index : index+end+1])
				if assFontRun.MatchString(block) {
					builder.WriteString(block)
				}
				index += end + 1
				continue
			}
		}
		builder.WriteRune(char)
		index++
	}
	return builder.String()
}

// parseAssTranscript reads the Dialogue rows of an SSA/SSA file into
// segments. Rows with too few columns or unreadable timestamps are skipped,
// Comment rows and every section but [Events] are ignored.
func parseAssTranscript(text string) ([]map[string]any, error) {
	normalised := strings.ReplaceAll(text, "\r\n", "\n")
	normalised = strings.ReplaceAll(normalised, "\r", "\n")
	// The v4+ default; a file's own [Events] Format line replaces it.
	columns := []string{"layer", "start", "end", "style", "name", "marginl", "marginr", "marginv", "effect", "text"}
	startIndex, endIndex, textIndex := 1, 2, 9
	readColumns := func(line string) {
		parsed := strings.Split(line, ",")
		names := make([]string, 0, len(parsed))
		for _, name := range parsed {
			names = append(names, strings.ToLower(strings.TrimSpace(name)))
		}
		if len(names) < 3 {
			return
		}
		columns = names
		startIndex, endIndex, textIndex = 1, 2, len(names)-1
		for index, name := range names {
			switch name {
			case "start":
				startIndex = index
			case "end":
				endIndex = index
			case "text":
				textIndex = index
			}
		}
	}

	section := ""
	segments := make([]map[string]any, 0, 32)
	for _, line := range strings.Split(normalised, "\n") {
		trimmed := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			section = strings.ToLower(trimmed)
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "format:") {
			if section == "[events]" {
				readColumns(trimmed[len("format:"):])
			}
			continue
		}
		if !strings.HasPrefix(lower, "dialogue:") {
			continue
		}
		fields := strings.SplitN(trimmed[len("dialogue:"):], ",", len(columns))
		if len(fields) != len(columns) {
			continue
		}
		start, okStart := parseAssTime(fields[startIndex])
		end, okEnd := parseAssTime(fields[endIndex])
		if !okStart || !okEnd {
			continue
		}
		content := strings.TrimSpace(unescapeAssText(fields[textIndex]))
		if content == "" {
			continue
		}
		segments = append(segments, map[string]any{
			"start_ms": start, "end_ms": end, "source_text": content,
		})
	}
	return NormaliseParsedSegments(segments)
}
