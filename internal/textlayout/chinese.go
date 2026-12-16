package textlayout

import "unicode"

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
