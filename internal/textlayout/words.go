package textlayout

import (
	_ "embed"
	"strings"
)

//go:embed words.txt
var wordFile string

var words = loadWords(wordFile)

func loadWords(file string) map[[2]rune]bool {
	found := make(map[[2]rune]bool, 42_000)
	for line := range strings.Lines(file) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		pair := []rune(strings.TrimSpace(line))
		for i := 0; i+1 < len(pair); i += 2 {
			found[[2]rune{FoldRune(pair[i]), FoldRune(pair[i+1])}] = true
		}
	}
	return found
}

// IsWord reports whether two characters are a common Chinese word, in either script.
func IsWord(first, second rune) bool {
	return words[[2]rune{FoldRune(first), FoldRune(second)}]
}

const (
	numerals = "一二兩三四五六七八九十百千萬億幾半"
	counters = "個位次種條張支隻件年月日天週歲元塊點分秒度倍層步句段篇頁章集場期屆名家間台項組批份顆"
)

// Together reports two characters that no line may part: those of a common word, a number
// with what it counts, 三個 or 第一, and what cannot end a line, 很 or 把.
func Together(left, right rune) bool {
	return IsWord(left, right) || strings.ContainsRune("第不沒很更最太把被將讓使從對向跟給", left) ||
		strings.ContainsRune(numerals+"每這那哪", left) && strings.ContainsRune(numerals+counters, right)
}
