package readingvoice

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/captions"
)

// Keep each request inside the input limit even when Unicode text tokenizes
// densely. Splitting by UTF-8 boundaries preserves every readable character.
const maxPartBytes = 1800

var (
	timestampPrefix = regexp.MustCompile(`(?m)^\[\d{2,}:\d{2}:\d{2}\.\d{3}\][ \t]+`)
	markdownPrefix  = regexp.MustCompile(`^(?:#{1,6}[ \t]+|[ \t]*(?:(?:[-+*]|\d+[.)])[ \t]+|>[ \t]?))`)
	markdownRule    = regexp.MustCompile(`^[ \t]*(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	markdownFence   = regexp.MustCompile("^[ \t]*```[ \t]*(?:[A-Za-z0-9_+-]+)?[ \t]*$")
	markdownInline  = regexp.MustCompile("`[^`]+`|\\*\\*[^*]+\\*\\*|__[^_]+__|\\*[^*]+\\*|_[^_]+_|\\[[^\\]]+\\]\\([^\\s)]+\\)")
)

// Revision identifies the exact document displayed in a client.
func Revision(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// HasText keeps the speech control disabled for placeholder-only documents.
func HasText(body string, transcript bool) bool {
	return spokenText(body, transcript) != ""
}

func spokenText(body string, transcript bool) string {
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	if transcript {
		body = timestampPrefix.ReplaceAllString(body, "")
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			if strings.TrimSpace(line) == captions.MissingTranslation {
				lines[i] = ""
			}
		}
		return strings.TrimSpace(strings.Join(lines, "\n"))
	}
	lines := strings.Split(body, "\n")
	inCode := false
	for i, line := range lines {
		switch {
		case inCode:
			if strings.TrimSpace(line) == "```" {
				inCode = false
				lines[i] = ""
			}
		case markdownFence.MatchString(line):
			inCode = true
			lines[i] = ""
		case markdownRule.MatchString(line):
			lines[i] = ""
		default:
			line = markdownPrefix.ReplaceAllString(line, "")
			lines[i] = markdownInline.ReplaceAllStringFunc(line, inlineText)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func inlineText(marked string) string {
	switch {
	case strings.HasPrefix(marked, "["):
		label, target, _ := strings.Cut(marked[1:len(marked)-1], "](")
		scheme, address, found := strings.Cut(strings.ToLower(target), "://")
		if found && address != "" && (scheme == "https" || scheme == "http") {
			return label
		}
		return marked
	case strings.HasPrefix(marked, "**") || strings.HasPrefix(marked, "__"):
		return marked[2 : len(marked)-2]
	default:
		return marked[1 : len(marked)-1]
	}
}

// Parts converts reading text into bounded synthesis requests, favoring
// sentence and word boundaries while allowing uninterrupted CJK text.
func Parts(body string, transcript bool) []string {
	text := spokenText(body, transcript)
	var parts []string
	for len(text) > maxPartBytes {
		cut := partBoundary(text)
		parts = append(parts, strings.TrimSpace(text[:cut]))
		text = strings.TrimSpace(text[cut:])
	}
	if text != "" {
		parts = append(parts, text)
	}
	return parts
}

func partBoundary(text string) int {
	end := maxPartBytes
	for !utf8.RuneStart(text[end]) {
		end--
	}
	var sentence, word int
	for index, char := range text[:end] {
		cut := index + utf8.RuneLen(char)
		if cut < end/2 {
			continue
		}
		switch {
		case strings.ContainsRune("。！？!?\n", char),
			char == '.' && (cut == len(text) || text[cut] == ' '):
			sentence = cut
		case unicode.IsSpace(char):
			word = cut
		}
	}
	switch {
	case sentence > 0:
		return sentence
	case word > 0:
		return word
	default:
		return end
	}
}
