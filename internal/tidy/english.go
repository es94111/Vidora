package tidy

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	englishTokens = regexp.MustCompile(`[A-Za-z][A-Za-z']*`)
	englishSound  = regexp.MustCompile(`(?i)(^|[^0-9]\s|[,.…])(um+|uh+|erm|hmm+)(?:$|[\s,.…?!])`)

	// Nobody means to say these twice in a row.
	joining = wordSet("a an the and or but of to for from with at by in on my our their his if as we they he she i")
	// These end a clause as well: I told you you have to go. Only at the start of one are
	// they repeated by accident.
	starting = wordSet("you it this that what so there")
	// After these no comma is meant, so what follows it begins the phrase again.
	unended = wordSet("a an the and or but my our their his if as")

	spaceMark = regexp.MustCompile(`\s+([,.?!]+)(\s|$)`)
	commaMark = regexp.MustCompile(`,(?:\s*,)*\s*([,.?!])`)
	leadMark  = regexp.MustCompile(`^(?:[,;:\s]|\.(?:\s|$))+`)
)

func englishText(text string) string {
	for range 5 {
		next := englishRepeats(englishSounds(text))
		next = commaMark.ReplaceAllString(spaceMark.ReplaceAllString(next, "$1$2"), "$1")
		if next != text { // only what was changed may need another start
			next = leadMark.ReplaceAllString(next, "")
		}
		if next = said(strings.TrimSpace(manySpace.ReplaceAllString(next, " "))); next == text {
			break
		}
		text = next
	}
	return text
}

func englishSounds(text string) string {
	for from := 0; from < len(text); {
		at := englishSound.FindStringSubmatchIndex(text[from:])
		if at == nil {
			break
		}
		start, end := from+at[4], from+at[5]
		rest := strings.TrimLeft(text[end:], " ,")
		if strings.HasPrefix(strings.ToLower(rest), "huh") {
			from = end // uh huh is a yes
			continue
		}
		if unicode.IsUpper(rune(text[start])) {
			rest = capital(strings.TrimLeft(rest, " .…")) // the sentence starts with the next word
		}
		text, from = text[:start]+rest, start
	}
	return text
}

func capital(text string) string {
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// englishRepeats drops the first of two small words, in in the, or of two pairs of them,
// in the in the. That that and very very stay, because both are English.
func englishRepeats(text string) string {
	for size := 2; size >= 1; size-- {
		for from, to := englishRepeat(text, size); to > 0; from, to = englishRepeat(text, size) {
			rest := text[to:]
			if unicode.IsUpper(rune(text[from])) {
				rest = capital(rest)
			}
			text = text[:from] + rest
		}
	}
	return text
}

// englishRepeat finds words said twice and returns where the first and the second begin.
func englishRepeat(text string, size int) (int, int) {
	tokens := englishTokens.FindAllStringIndex(text, -1)
	between := func(i int) string { return text[tokens[i][1]:tokens[i+1][0]] }
	for i := 0; i+2*size < len(tokens); i++ { // a word follows, so nothing ends with them
		opens := strings.TrimSpace(text[:tokens[i][0]]) == "" || i > 0 && strings.ContainsAny(between(i-1), ",.;:?!")
		same := strings.TrimSpace(between(i+2*size-1)) == ""
		for k := range size {
			a, b := tokens[i+k], tokens[i+size+k]
			word := strings.ToLower(text[a[0]:a[1]])
			same = same && word == strings.ToLower(text[b[0]:b[1]]) && (joining[word] || starting[word] && (opens || k > 0))
			if k > 0 {
				same = same && between(i+k-1) == " " && between(i+size+k-1) == " "
			}
		}
		if !same {
			continue
		}
		last := strings.ToLower(text[tokens[i+size-1][0]:tokens[i+size-1][1]])
		switch pause := between(i + size - 1); strings.TrimSpace(pause) {
		case "":
			return tokens[i][0], tokens[i+size][0]
		case ",", "-", "...", "…":
			if opens || unended[last] {
				return tokens[i][0], tokens[i+size][0]
			}
		}
	}
	return 0, 0
}
