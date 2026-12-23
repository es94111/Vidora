package proofread

import (
	_ "embed"
	"slices"
	"strings"
	"unicode"
)

// pinyin.txt lists toneless readings, one syllable per line followed by the
// characters that carry it. It is derived from the Unicode Character Database
// (Unihan 18.0, Unicode License v3, https://www.unicode.org/license.txt) with
// the readings used in Taiwan added, such as 和 hàn and 液 yì.
//
//go:embed pinyin.txt
var pinyinTable string

var readings = loadReadings()

func loadReadings() map[rune][]string {
	table := map[rune][]string{}
	for line := range strings.Lines(pinyinTable) {
		syllable, characters, _ := strings.Cut(strings.TrimSpace(line), " ")
		for _, r := range characters {
			table[r] = append(table[r], syllable)
		}
	}
	return table
}

// spoken is one unit of sound: a syllable with its possible readings, or a
// single letter of a word written in another script.
type spoken []string

// pronounce turns text into sound units. Digits are read the way a Chinese
// speaker says them, because a recogniser swaps 十 and 時 as readily as 10.
func pronounce(text string) []spoken {
	units := []spoken{}
	for _, item := range tokenize(text) {
		switch item.kind {
		case number:
			for _, r := range readNumber(item.key) {
				units = append(units, readings[r])
			}
		case han:
			for _, r := range item.text {
				if known := readings[r]; len(known) > 0 {
					units = append(units, known)
				} else {
					units = append(units, spoken{string(r)})
				}
			}
		case word:
			for _, r := range letterKey(item.key) {
				units = append(units, spoken{string(r)})
			}
		}
	}
	return units
}

var letterPairs = strings.NewReplacer("ph", "f", "ck", "k", "qu", "kw", "x", "ks", "wh", "w", "gh", "g")

// letterKey keeps the consonant frame of a word written in Latin letters:
// recognisers mishear vowels far more often than consonants.
func letterKey(word string) string {
	var out strings.Builder
	last := rune(0)
	for _, r := range letterPairs.Replace(word) {
		switch r {
		case 'c', 'q':
			r = 'k'
		case 'z':
			r = 's'
		case 'y':
			r = 'i'
		case 'v':
			r = 'f'
		}
		if r != last || unicode.IsDigit(r) { // 100 is not 10
			out.WriteRune(r)
		}
		last = r
	}
	return out.String()
}

// soundAlike scores how close two pieces of text sound, from 0 (unrelated) to
// 1 (homophones). One side being empty is never alike: adding or dropping
// words is not a mishearing.
func soundAlike(a, b string) float64 {
	if twins[pairKey(a, b)] {
		return 1 // no recogniser tells them apart for certain: colonel, kernel
	}
	left, right := pronounce(a), pronounce(b)
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	if usesLetters(left) || usesLetters(right) {
		// Compare a transliteration letter by letter: 拉索 against Lasso.
		left, right = spell(left), spell(right)
	}
	longest := max(len(left), len(right))
	return 1 - alignCost(left, right)/float64(longest)
}

func usesLetters(units []spoken) bool {
	return slices.ContainsFunc(units, func(u spoken) bool { return len(u) == 1 && len(u[0]) == 1 && !isVowelSyllable(u[0]) })
}

func isVowelSyllable(s string) bool { return s == "a" || s == "e" || s == "o" }

func spell(units []spoken) []spoken {
	out := []spoken{}
	for _, unit := range units {
		if len(unit) == 0 {
			continue
		}
		for _, r := range letterKey(unit[0]) {
			out = append(out, spoken{string(r)})
		}
	}
	return out
}

func alignCost(a, b []spoken) float64 {
	row := make([]float64, len(b)+1)
	for j := range row {
		row[j] = float64(j)
	}
	for i, left := range a {
		previous := row[0]
		row[0] = float64(i + 1)
		for j, right := range b {
			best := min(row[j+1]+1, row[j]+1, previous+unitCost(left, right))
			previous, row[j+1] = row[j+1], best
		}
	}
	return row[len(b)]
}

// unitCost is 0 for a shared reading, small for the pairs Mandarin speakers and
// recognisers confuse (zh/z, n/l, in/ing), and 1 for unrelated sounds.
func unitCost(a, b spoken) float64 {
	best := 1.0
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return 0
			}
			best = min(best, syllableCost(x, y))
		}
	}
	return best
}

func syllableCost(x, y string) float64 {
	if len(x) == 1 && len(y) == 1 {
		if strings.Contains("aeiou", x) && strings.Contains("aeiou", y) {
			return 0.4
		}
		return 1
	}
	xi, xf := splitSyllable(x)
	yi, yf := splitSyllable(y)
	cost := 0.0
	switch {
	case xi == yi:
	case nearInitials[xi+" "+yi], nearInitials[yi+" "+xi]:
		cost += 0.2
	default:
		cost += 0.55
	}
	switch {
	case xf == yf:
	case strings.TrimSuffix(xf, "g") == strings.TrimSuffix(yf, "g"), nearFinals[xf+" "+yf], nearFinals[yf+" "+xf]:
		cost += 0.2
	case nucleus(xf) == nucleus(yf):
		cost += 0.3
	default:
		cost += 0.55
	}
	return min(cost, 1)
}

// nucleus is the vowel a listener hears loudest in a final: ai, an and ao all
// carry a.
func nucleus(final string) string {
	for _, vowel := range []string{"a", "o", "e"} {
		if strings.Contains(final, vowel) {
			return vowel
		}
	}
	return strings.TrimRight(final, "ng")
}

var nearInitials = pairSet("z zh", "c ch", "s sh", "n l", "f h", "r l", "z j", "zh j", "ch q", "c q", "sh x", "s x", "b p", "d t", "g k", "c z", "ch zh")
var nearFinals = pairSet("i v", "u v", "o uo", "ou uo", "o ou", "e o", "e er", "ai ei", "an ian", "uan van", "un vn", "ie ve", "ao ou", "ui ei", "en un", "ang uang", "an uan")

func pairSet(pairs ...string) map[string]bool {
	set := map[string]bool{}
	for _, pair := range pairs {
		set[pair] = true
	}
	return set
}

func splitSyllable(s string) (string, string) {
	for i, r := range s {
		if strings.ContainsRune("aeiouv", r) {
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// soundMatch finds the stretch of heard that sounds most like text and returns
// how close it is. The clip usually carries words from neighbouring cues, so
// everything around the best stretch is ignored, unless the stretch has to begin
// where heard begins or end where it ends.
func soundMatch(text, heard string, first, last bool) float64 {
	want, have := pronounce(text), pronounce(heard)
	if len(want) == 0 || len(have) == 0 {
		return 0
	}
	if usesLetters(want) || usesLetters(have) {
		want, have = spell(want), spell(have)
	}
	row := make([]float64, len(have)+1) // zero: a match may start anywhere
	for j := range row {
		if first {
			row[j] = float64(j)
		}
	}
	for i, left := range want {
		previous := row[0]
		row[0] = float64(i + 1)
		for j, right := range have {
			best := min(row[j+1]+1, row[j]+1, previous+unitCost(left, right))
			previous, row[j+1] = row[j+1], best
		}
	}
	cost := slices.Min(row)
	if last {
		cost = row[len(have)]
	}
	return max(0, 1-cost/float64(len(want)))
}
