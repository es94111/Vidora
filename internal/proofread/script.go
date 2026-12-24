package proofread

import (
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/textlayout"
)

// fold removes what comparison does not look at: script, case and width.
func fold(text string) string { return strings.Map(textlayout.FoldRune, text) }

func isHan(r rune) bool { return unicode.Is(unicode.Han, r) }

func isLatin(r rune) bool { return unicode.Is(unicode.Latin, r) }
