package textlayout

import (
	"strings"
	"unicode"
)

// LooksChinese identifies Han text without kana or Hangul when no language
// label is available. A Han-only excerpt can be ambiguous.
func LooksChinese(text string) bool {
	han := false
	for _, r := range text {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return false
		}
		if unicode.Is(unicode.Han, r) {
			han = true
		}
	}
	return han
}

// ChineseTalk reports a recording in Chinese by its lines. English terms and the
// odd foreign line make no difference, but an interview in two languages is none.
func ChineseTalk(lines []string) bool {
	chinese, spoken := 0, 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		spoken++
		if LooksChinese(line) {
			chinese++
		}
	}
	return spoken > 0 && chinese*5 >= spoken*4
}
