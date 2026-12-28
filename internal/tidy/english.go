package tidy

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	englishTokens = regexp.MustCompile(`\p{L}[\p{L}'’]*`)
	// UM is a university, and 5 um is a length.
	englishSound = regexp.MustCompile(`(^|[^0-9]\s|[,.…])([Uu]mm*|[Uu]hh*|[Ee]rm|[Hh]mm+)($|[\s,.…?!])`)

	// English words that the languages around it do not have. A line with one of them is English.
	// Others have okay, yes, look and know-how, and These is a German word.
	englishWords = wordSet("the and that you it it's this with they what your there here would could should because think which when from were their our them " +
		"those very really that's i'm don't we're let's you're they're there's now then i've i'll if can't isn't doesn't didn't won't")

	englishOnly = wordSet("the and that you it this are for have with they what not")

	// Nobody says these twice on purpose.
	joining = wordSet("a an the and or but my our their his if")
	// Neither a subject at the start of a clause. But I may be a numeral: World War I I think.
	subjects = wordSet("we they he she i")
	leading  = wordSet("and but or so that if when because what as than think said know yeah well then which where how where's like")
	// These also end a clause: I told you you have to go, log in in the morning. They are
	// repeated by accident only at the start of a sentence, or three times.
	starting = wordSet("you it what so there in on at of to for from with by as")
	// Somebody may talk about the sound itself, or about a length.
	quoting = wordSet("say says said saying go goes going went word words write writes every each")
	numbers = wordSet("one two three four five six seven eight nine ten twenty thirty forty fifty hundred thousand few several many some")
	// After these no comma is meant, so what follows it begins the phrase again.
	unended = wordSet("a an the and or but my our their his if")
)

func lower(word string) string { return strings.ToLower(strings.ReplaceAll(word, "’", "'")) }

// isEnglish reports a line with an English word and without any letter that English has not.
func isEnglish(text string) bool {
	if strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII && unicode.IsLetter(r) }) {
		return false
	}
	for _, word := range englishTokens.FindAllString(text, -1) {
		if englishWords[lower(word)] && word != strings.ToUpper(word) { // the IT department is international
			return true
		}
	}
	return false
}

// speaksEnglish reports a transcript of which every tenth foreign word is one of these. In
// English it is every fourth.
func speaksEnglish(lines []Line) bool {
	latin, words, known := 0, 0, 0
	for _, line := range lines {
		if strings.ContainsFunc(line.Text, isHan) {
			continue
		}
		latin++
		for _, word := range englishTokens.FindAllString(line.Text, -1) {
			words++
			if englishOnly[lower(word)] {
				known++
			}
		}
	}
	return latin*5 >= len(lines) && words > 0 && known*10 >= words
}

func englishText(text string) string {
	sure := isEnglish(text) // it may be German, where um is a word
	left := strings.TrimSpace(englishSounds(text, sure))
	if !sure {
		return spoken(left)
	}
	for range 5 {
		next := englishRepeats(left)
		if next == left {
			break
		}
		left = next
	}
	return spoken(left)
}

// englishSounds takes um and uh out together with the commas that set them apart. Without
// other signs of English it takes these commas for one.
func englishSounds(text string, sure bool) string {
	quoted := -1 // where a sound somebody talks about ends
	for from := 0; from < len(text); {
		at := englishSound.FindStringSubmatchIndex(text[from:])
		if at == nil {
			break
		}
		start, end := from+at[4], from+at[5]
		before, after := text[:start], text[end:]
		rest := strings.TrimLeft(after, " ,-")
		first, _ := utf8.DecodeRuneInString(text[start:])
		switch next, _ := utf8.DecodeRuneInString(rest); {
		case strings.HasPrefix(strings.ToLower(rest), "huh"), first|0x20 == 'u' && strings.HasPrefix(strings.ToLower(after), " oh"), // a yes, a mishap
			strings.TrimSpace(text) == text[start:end]+"?",
			unicode.IsUpper(first) && strings.HasPrefix(after, " ") && (unicode.IsUpper(next) && !strings.HasPrefix(rest, "I ") && !strings.HasPrefix(rest, "I'") ||
				strings.HasPrefix(rest, "al-") || strings.HasPrefix(rest, "el-")): // Um Ahmad, Umm al-Quwain
			from = end
			continue
		}
		last := lower(before[strings.LastIndexByte(strings.TrimRight(before, " "), ' ')+1:])
		if last = strings.TrimSpace(last); quoting[last] || numbers[last] || last == "a" && first|0x20 == 'h' || quoted >= 0 && (last == "and" || last == "or") && len(before)-quoted <= 5 {
			from, quoted = end, end // people say um and uh, ten um wide, a hmm moment
			continue
		}
		clause := strings.TrimRight(before, " ")
		if apart := clause == "" || strings.ContainsRune(",.…?!", lastRune(clause)); !sure && !(apart && (after == "" || after[0] != ' ')) {
			from = end
			continue
		}
		opens := clause == "" || strings.HasSuffix(clause, ".") || strings.HasSuffix(clause, "?") || strings.HasSuffix(clause, "!")
		if opens {
			after = strings.TrimLeft(after, ",.… ")
			if point := len(text) - len(after); point > end && after != "" && text[point-1] == '.' {
				after = text[point-1:] // the point of .NET
			}
			if unicode.IsUpper(first) {
				after = capital(after)
			}
		} else {
			after = strings.TrimPrefix(after, ",")
			switch rest := strings.TrimLeft(after, " "); {
			case rest == "" || strings.ContainsRune(".?!", rune(rest[0])) && (len(rest) == 1 || rest[1] == ' '):
				before, after = strings.TrimRight(before, " ,"), rest // It works, uh.
			case strings.HasSuffix(before, " "):
				after = rest
			}
		}
		text, from = before+after, len(before)
	}
	return text
}

func lastRune(text string) rune {
	last, _ := utf8.DecodeLastRuneInString(text)
	return last
}

// capital starts a sentence with its first letter, behind a quotation mark.
func capital(text string) string {
	for at, r := range text {
		if unicode.IsLetter(r) {
			rest := text[at+utf8.RuneLen(r):]
			if next, _ := utf8.DecodeRuneInString(rest); unicode.IsUpper(next) {
				break // eBay
			}
			return text[:at] + string(unicode.ToUpper(r)) + rest
		}
		if !strings.ContainsRune("“‘\"'(", r) {
			break
		}
	}
	return text
}

// englishRepeats drops the first of two small words, the the, or of two pairs of them, in the
// in the. That that and very very stay, because both are English.
func englishRepeats(text string) string {
	for size := 2; size >= 1; size-- {
		for from, to := englishRepeat(text, size); to > 0; from, to = englishRepeat(text, size) {
			rest := text[to:]
			if first, _ := utf8.DecodeRuneInString(text[from:]); unicode.IsUpper(first) {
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
	word := func(i int) string { return text[tokens[i][0]:tokens[i][1]] }
	between := func(i int) string { return text[tokens[i][1]:tokens[i+1][0]] }
	for i := 0; i+2*size < len(tokens); i++ { // a word follows, so nothing ends with them
		if low := strings.ToLower(word(i)); size == 1 && i+3 < len(tokens) && (joining[low] || subjects[low] || starting[low] && low != "so") && low == word(i+1) && low == word(i+2) &&
			between(i) == " " && between(i+1) == " " && between(i+2) == " " {
			return tokens[i][0], tokens[i+2][0]
		}
		starts := strings.TrimSpace(text[:tokens[i][0]]) == "" || i > 0 && strings.ContainsAny(between(i-1), ".?!")
		opens := starts || i > 0 && strings.ContainsAny(between(i-1), ",;:")
		same := between(i+2*size-1) == " " && !strings.EqualFold(word(i+2*size), word(i)) // on and on and on
		joins := false
		for k := range size {
			a, b := word(i+k), word(i+size+k)
			low := lower(a)
			// In the middle of a sentence, A is a letter and a is an article.
			led := i == 0 || opens || leading[lower(word(i-1))]
			same = same && low == lower(b) && (a == b || i+k == 0) && (joining[low] || starting[low] || subjects[low] && (led || k > 0)) &&
				(size == 1 || low != "and" && low != "or") // on and on it goes
			joins = joins || joining[low] || subjects[low]
			if k > 0 {
				same = same && between(i+k-1) == " " && between(i+size+k-1) == " "
			}
		}
		if next := lower(word(i + 2*size)); !same || next == "or" || next == "and" { // write and and or
			continue
		}
		switch strings.TrimSpace(between(i + size - 1)) {
		case "":
			if joins || starts {
				return tokens[i][0], tokens[i+size][0]
			}
		case ",", "-", "...", "…":
			if starts || joins && opens || unended[lower(word(i+size-1))] {
				return tokens[i][0], tokens[i+size][0]
			}
		}
	}
	return 0, 0
}
