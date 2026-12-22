package ai

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A model tidies up speech when it quotes it. Compare without the words it
// tidies away, then print the transcript's own words and never the model's.

type quoteToken struct {
	key string
	// Byte offsets in the text. A word said twice in a row starts at the second
	// time and ends at the first, so a quote never opens or closes with the
	// repetition. repeated is where the second one ends.
	from, to, repeated int
	paused             bool // punctuation separates it from the word before
}

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

var (
	spokenFillers = wordSet("um uh umm uhh uhm er erm ah hmm hm mm mmm mhm 嗯 呃 啊 欸 誒 唔 喔 哦")
	negations     = wordSet("no not never none nothing nobody hardly neither nor without cannot cant dont doesnt didnt isnt arent wasnt werent wont " +
		"wouldnt couldnt shouldnt mustnt neednt hasnt havent hadnt aint 不 沒 没 無 无 非 未 別 别 勿")
	limits = wordSet("only except unless until if must may might should could less more least most before after " +
		"all every always some sometimes any few " +
		"只 僅 仅 才 必 須 须 除 若 都 每 全 最 前 後 后")
	spokenNumbers = wordSet("half percent zero one two three four five six seven eight nine ten eleven twelve " +
		"thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty thirty forty fifty sixty seventy eighty ninety " +
		"hundred thousand million billion " +
		"零 〇 一 二 兩 两 三 四 五 六 七 八 九 十 百 千 萬 万 億 亿 半")
)

func isNumber(key string) bool { return spokenNumbers[key] || key[0] >= '0' && key[0] <= '9' }

// A difference in a fixed word changes what was claimed, however similar the
// rest of the sentence is.
func fixedWord(key string) bool { return negations[key] || limits[key] || isNumber(key) }

func isCJK(r rune) bool { return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) }

func asciiDigits(text string) bool {
	return strings.Trim(text, "0123456789") == ""
}

// quoteTokens reads words, numbers and single CJK characters. Fillers are left
// out and an immediate repetition of up to four tokens counts once.
func quoteTokens(text string) []quoteToken {
	const none, letters, digits = 0, 1, 2
	var out []quoteToken
	open, paused, skip := none, false, 0
	add := func(key string, from, to, kind int) {
		if open == kind && kind != none {
			last := &out[len(out)-1]
			last.key += key
			last.to, last.repeated = to, to
			return
		}
		out = append(out, quoteToken{key, from, to, to, paused})
		open, paused = kind, false
	}
	for i, r := range text {
		end := i + utf8.RuneLen(r)
		if r >= '！' && r <= '～' {
			r -= '！' - '!' // full width to half width
		}
		rest := text[min(end, len(text)):]
		if i < skip {
			continue
		}
		if strings.HasPrefix(text[i:], "然後") || strings.HasPrefix(text[i:], "然后") {
			open, skip = none, i+len("然後") // the most common filler of spoken Chinese
			continue
		}
		switch {
		case r == utf8.RuneError:
			open = none
		case r == '\'' || r == '’': // don't and dont are the same word
		case unicode.IsMark(r) && open == letters:
			add(string(r), i, end, letters)
		case r == '%':
			open = none
			add("percent", i, end, none)
		case r == '.' && open == digits && rest != "" && asciiDigits(rest[:1]):
			add(".", i, end, digits)
		case r == ',' && open == digits && len(rest) >= 3 && asciiDigits(rest[:3]) && (len(rest) == 3 || !asciiDigits(rest[3:4])):
			// 12,345 and 12345 are the same number.
		case isCJK(r):
			open = none
			add(string(r), i, end, none)
		case unicode.IsDigit(r):
			add(string(r), i, end, digits)
		case unicode.IsLetter(r):
			add(string(unicode.ToLower(r)), i, end, letters)
		default:
			open = none
			paused = paused || strings.ContainsRune(sentencePunctuation, r)
		}
	}
	return tidySpeech(out)
}

func tidySpeech(tokens []quoteToken) []quoteToken {
	var out []quoteToken
	for _, token := range tokens {
		if spokenFillers[token.key] {
			continue
		}
		out = append(out, token)
		for n := min(4, len(out)/2); n >= 1; n-- {
			first, second := out[len(out)-2*n:len(out)-n], out[len(out)-n:]
			// A number said twice can be two numbers.
			if slices.EqualFunc(first, second, func(a, b quoteToken) bool { return a.key == b.key && !isNumber(a.key) }) {
				for i := range first {
					first[i].from, first[i].repeated = second[i].from, second[i].repeated
				}
				out = out[:len(out)-n]
				break
			}
		}
	}
	return out
}

type spokenRow struct {
	text, speaker string
	sec, from     int // from is the offset in spokenText.text
}

// spokenText is one side of the transcript, prepared once for many quotes.
type spokenText struct {
	text   string
	tokens []quoteToken
	rows   []spokenRow
}

func newSpokenText(rows []spokenRow) *spokenText {
	var text strings.Builder
	for i := range rows {
		rows[i].from = text.Len()
		rows[i].text = collapseWhitespace(rows[i].text) // A quote is one line.
		text.WriteString(rows[i].text + " ")
	}
	return &spokenText{text.String(), quoteTokens(text.String()), rows}
}

func (s *spokenText) row(offset int) int {
	return sort.Search(len(s.rows), func(i int) bool { return s.rows[i].from > offset }) - 1
}

type spokenSpan struct{ from, to int }

const (
	quoteEdit      = 1 << 12 // above any count of equal words, which break ties
	quoteForbidden = 1 << 40
	// Shorter quotes must match word for word.
	fuzzyQuoteTokens = 6
)

// find returns the words of the transcript a quote stands for. One word in five
// may differ (measured on real speech), but never a number, a negation or a
// limiting word, and never the first or last word. Equal passages are resolved
// by the time nearest to near.
func (s *spokenText) find(quote string, near int) (spokenSpan, bool) {
	words := quoteTokens(quote)
	if len(words) == 0 || len(s.tokens) == 0 {
		return spokenSpan{}, false
	}
	allowed := 0
	if len(words) >= fuzzyQuoteTokens {
		allowed = len(words) / 5
	}
	cost := func(key string) int {
		if fixedWord(key) {
			return quoteForbidden
		}
		return quoteEdit
	}
	n := len(s.tokens)
	// before and now hold the cost of matching the quote so far against words
	// ending at token j; begun and begins say where that alignment starts.
	before, now := make([]int, n), make([]int, n)
	begun, begins := make([]int, n), make([]int, n)
	for i, word := range words {
		last := i == len(words)-1
		drop := cost(word.key)
		for j, token := range s.tokens {
			now[j], begins[j] = quoteForbidden, j
			equal := word.key == token.key
			if i == 0 {
				if equal && !s.negates(j-1, j) && !(last && s.negates(j+1, j)) {
					now[j] = -1
				}
				continue
			}
			if last && s.negates(j+1, j) {
				continue
			}
			if j > 0 && (equal || !last) {
				step := -1
				if !equal {
					step = max(drop, cost(token.key))
				}
				now[j], begins[j] = before[j-1]+step, begun[j-1]
			}
			if last {
				continue
			}
			if j > 0 && now[j-1]+cost(token.key) < now[j] {
				now[j], begins[j] = now[j-1]+cost(token.key), begins[j-1]
			}
			if before[j]+drop < now[j] {
				now[j], begins[j] = before[j]+drop, begun[j]
			}
		}
		before, now, begun, begins = now, before, begins, begun
	}
	best := -1
	distance := func(j int) int {
		if near < 0 {
			return 0
		}
		away := s.rows[s.row(s.tokens[begun[j]].from)].sec - near
		return max(away, -away)
	}
	for j := range s.tokens {
		if best < 0 || before[j] < before[best] || before[j] == before[best] && distance(j) < distance(best) {
			best = j
		}
	}
	if before[best] > quoteEdit*allowed {
		return spokenSpan{}, false
	}
	first := begun[best]
	rowStart := s.rows[s.row(s.tokens[first].from)].from
	clause := first
	for clause > 0 && !s.tokens[clause].paused {
		before := s.tokens[clause-1]
		if before.from < rowStart {
			if !negations[before.key] {
				break
			}
			rowStart = s.rows[s.row(before.from)].from
		}
		clause--
	}
	// "This is ready" out of "I don't think this is ready" says the reverse.
	if slices.ContainsFunc(s.tokens[clause:first], func(t quoteToken) bool { return negations[t.key] }) {
		first = clause
	}
	from, last := s.tokens[first].from, s.tokens[best]
	// Two people never say one quote.
	rows := s.rows[s.row(from) : s.row(last.from)+1]
	if slices.ContainsFunc(rows, func(row spokenRow) bool { return row.text != "" && row.speaker != rows[0].speaker }) {
		return spokenSpan{}, false
	}
	if last.to <= from {
		return spokenSpan{from, last.repeated}, true
	}
	return spokenSpan{from, last.to}, true
}

// negates reports a negation right outside the edge of a quote. A quote cut
// there is word for word and can still say the reverse.
func (s *spokenText) negates(outside, edge int) bool {
	if outside < 0 || outside >= len(s.tokens) || !negations[s.tokens[outside].key] {
		return false
	}
	return !s.tokens[max(outside, edge)].paused
}

const sentencePunctuation = ".,!?;:。，！？；：、"

// quoted renders the found words between marks. Closing punctuation is
// printed inside the marks only if the transcript has it there.
func (s *spokenText) quoted(span spokenSpan, model, open, shut string) (string, bool) {
	text, tail := s.text[span.from:span.to], ""
	if r, size := utf8.DecodeLastRuneInString(model); size > 0 && strings.ContainsRune(sentencePunctuation, r) {
		tail = string(r)
		if next, size := utf8.DecodeRuneInString(s.text[span.to:]); size > 0 && strings.ContainsRune(sentencePunctuation, next) {
			text, tail = s.text[span.from:span.to+size], ""
		}
	}
	return markText(text, open, shut, tail)
}

// markText refuses text whose own marks would make the result ambiguous.
func markText(text, open, shut, tail string) (string, bool) {
	marked := open + text + shut
	found := markedPhrases(marked)
	return marked + tail, len(found) == 1 && found[0].from == len(open) && found[0].to == len(open)+len(text)
}

// quoteMarks picks the marks of the language the words are written in.
func quoteMarks(text string) (string, string) {
	if strings.ContainsFunc(text, isCJK) {
		return "「", "」"
	}
	return "“", "”"
}

// markedPhrase is the text[from:to] between two quotation marks.
type markedPhrase struct{ start, from, to, end int }

var closingMark = map[rune]rune{'“': '”', '「': '」', '『': '』', '"': '"', '＂': '＂'}

// markedPhrases pairs the marks of one line in order, so the text between two
// quoted words is not taken for a quote. Marks inside a phrase belong to it.
func markedPhrases(line string) []markedPhrase {
	var found []markedPhrase
	var previous rune
	for i := 0; i < len(line); {
		open, size := utf8.DecodeRuneInString(line[i:])
		shut, ok := closingMark[open]
		// 5" is a length, not an opening mark.
		if ok && (open != '"' || !unicode.IsDigit(previous)) {
			if length := closingOffset(line[i+size:], open, shut); length >= 0 {
				from := i + size
				end := from + length + utf8.RuneLen(shut)
				found = append(found, markedPhrase{i, from, from + length, end})
				i, previous = end, shut
				continue
			}
		}
		i, previous = i+size, open
	}
	return found
}

func closingOffset(text string, open, shut rune) int {
	depth := 1
	for i, r := range text {
		switch r {
		case shut:
			if depth--; depth == 0 {
				return i
			}
		case open:
			depth++
		}
	}
	return -1
}

// A quotation opened on one line and closed on another leaves single marks.
var strayMarks = strings.NewReplacer("“", "", "”", "", "「", "", "」", "", "『", "", "』", "")

// checkMarks prints the transcript's words between quotation marks and removes
// the marks around words nobody said. The first text that has them wins.
func checkMarks(line string, near int, spoken ...*spokenText) string {
	var out strings.Builder
	last := 0
	for _, phrase := range markedPhrases(line) {
		out.WriteString(strayMarks.Replace(line[last:phrase.start]))
		last = phrase.end
		inner := line[phrase.from:phrase.to]
		said := ""
		for _, text := range spoken {
			if span, ok := text.find(inner, near); ok {
				if said, ok = text.quoted(span, inner, line[phrase.start:phrase.from], line[phrase.to:phrase.end]); ok {
					break
				}
				said = ""
			}
		}
		if said == "" {
			said = checkMarks(inner, near, spoken...)
		}
		out.WriteString(said)
	}
	return out.String() + strayMarks.Replace(line[last:])
}

const clockPattern = `(?:[0-9]{1,3}:)?[0-9]{1,3}:[0-9]{2}`

var (
	quoteLead = regexp.MustCompile(`^[ \t]*(?:>[ \t]*)*((?:[-*+•][ \t]+|[0-9]{1,3}[.)、][ \t]*)?)`)
	// A line opening with a time or a quotation mark starts another quote.
	quoteStart = regexp.MustCompile(`^[*_ ]*(?:[\[(（【]?` + clockPattern + `|["＂“「『])`)
	quoteStamp = regexp.MustCompile(`[\[(（【]?(` + clockPattern + `)[\])）】]?(?:[ \t]*[-–—~～至][ \t]*[\[(（【]?` + clockPattern + `[\])）】]?)?(?:[：:][ \t]*|[ \t]+)?`)
	// Behind the quote a bare 1:02 can be a ratio.
	bracketedStamp = regexp.MustCompile(`[\[(（【](` + clockPattern + `)(?:[ \t]*[-–—~～至][ \t]*` + clockPattern + `)?[\])）】]`)
)

// quoteItem is one entry of a key-quotes section: the line with the quote and
// the explanation that may follow on the same or on later lines.
type quoteItem struct {
	before, quote, after string
	open, shut           string // empty for a line without quotation marks
	more                 []string
	stated               int
}

func parseQuoteItems(section string) []quoteItem {
	var items []quoteItem
	for _, line := range strings.Split(section, "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		lead := quoteLead.FindStringSubmatch(line)
		text := strings.TrimSpace(line[len(lead[0]):])
		indented := line[0] == ' ' || line[0] == '\t'
		if len(items) > 0 && !quoteStart.MatchString(text) && (indented || lead[1] == "") {
			last := &items[len(items)-1]
			last.more = append(last.more, "  "+lead[1]+text)
			continue
		}
		// A line with only a time belongs to the quote below it.
		if item := parseQuoteLine(text); len(quoteTokens(item.quote)) > 0 {
			items = append(items, item)
		}
	}
	return items
}

func parseQuoteLine(text string) quoteItem {
	item := quoteItem{quote: text, stated: -1}
	// A short label can be in quotation marks, too. The quote is the longest.
	longest := 0
	for _, phrase := range markedPhrases(text) {
		if size := utf8.RuneCountInString(text[phrase.from:phrase.to]); size > longest {
			longest = size
			item.before, item.after = text[:phrase.start], text[phrase.end:]
			item.quote = text[phrase.from:phrase.to]
			item.open, item.shut = text[phrase.start:phrase.from], text[phrase.to:phrase.end]
		}
	}
	stamp := quoteStamp.FindStringSubmatch(item.before)
	if item.open == "" {
		stamp = quoteStamp.FindStringSubmatch(text)
		item.quote = quoteStamp.ReplaceAllString(text, "")
	}
	if stamp == nil {
		stamp = bracketedStamp.FindStringSubmatch(item.after)
		item.after = bracketedStamp.ReplaceAllString(item.after, "")
	}
	if stamp != nil {
		item.stated = clockSeconds(stamp[1])
	}
	return item
}

// render prints an item with the verified quote, already in its marks, and the
// time it was said. An empty stamp leaves the time out.
func (item quoteItem) render(quote, stamp string, check func(string) string) string {
	// Only the quote keeps its marks, so the line reads the same next time.
	before := checkMarks(item.before, -1)
	if at := quoteStamp.FindStringIndex(before); at != nil {
		space := ""
		if stamp != "" && strings.TrimRight(before[at[0]:at[1]], " \t:：") != before[at[0]:at[1]] {
			space = " "
		}
		before = before[:at[0]] + stamp + space + before[at[1]:]
	} else if stamp != "" {
		before = stamp + " " + before
	}
	line := "- " + before + quote + strings.TrimRight(checkMarks(item.after, -1), " \t")
	for _, more := range item.more {
		line += "\n" + check(more)
	}
	return line
}

// printedQuote is a verified quote of the original summary. The Chinese
// summary shows the same passage.
type printedQuote struct {
	index, stated int
	span          spokenSpan
	marked, stamp string
}

// settleQuotes prints every quotation in the transcript's own words. A quote
// nobody said is left out, and elsewhere only its quotation marks are, so a
// wrong quotation never costs the text around it. It also counts, per field,
// the quotes left out.
func (p readingProof) settleQuotes(assets map[string]string) (map[string]string, map[string]int) {
	settled, dropped := map[string]string{}, map[string]int{}
	var printed []printedQuote
	originals := 0
	for _, key := range readingAssetKeys {
		body, present := assets[key]
		if !present {
			continue
		}
		spoken := []*spokenText{p.spoken}
		if strings.HasSuffix(key, "_zh") {
			spoken = []*spokenText{p.translated, p.spoken}
		}
		check := func(text string) string {
			lines := strings.Split(text, "\n")
			for i, line := range lines {
				near := -1
				if stamp := assetTime.FindString(line); stamp != "" {
					near = clockSeconds(strings.Trim(stamp, "[]"))
				}
				lines[i] = checkMarks(line, near, spoken...)
			}
			return strings.Join(lines, "\n")
		}
		var out strings.Builder
		last := 0
		for _, heading := range scanSummaryHeadings(body) {
			if !isFullSummaryKey(key) || heading.section != "quotes" {
				continue
			}
			section := body[heading.start:heading.end]
			content := strings.TrimSpace(section)
			margin, rest, _ := strings.Cut(section, content)
			items := parseQuoteItems(content)
			var lines []string
			if key == "summary_full_zh" && assets["summary_full_original"] != "" {
				lines = p.translateQuotes(printed, originals, items, check)
			} else {
				originals = len(items)
				for i, item := range items {
					quote, ok := p.printQuote(item, spoken)
					if !ok {
						if item.quote != missingQuoteEN && item.quote != missingQuoteZH {
							dropped[key]++
						}
						continue
					}
					quote.index = i
					printed = append(printed, quote)
					lines = append(lines, item.render(quote.marked, quote.stamp, check))
				}
			}
			if len(lines) == 0 {
				lines = []string{missingQuoteEN}
				if key == "summary_full_zh" {
					lines[0] = missingQuoteZH
				}
			}
			out.WriteString(check(body[last:heading.start]) + margin + strings.Join(lines, "\n") + rest)
			last = heading.end
		}
		settled[key] = out.String() + check(body[last:])
	}
	return settled, dropped
}

func (p readingProof) printQuote(item quoteItem, spoken []*spokenText) (printedQuote, bool) {
	for _, text := range spoken {
		span, ok := text.find(item.quote, item.stated)
		if !ok {
			continue
		}
		open, shut := quoteMarks(text.text[span.from:span.to])
		if marked, ok := text.quoted(span, item.quote, open, shut); ok {
			return printedQuote{stated: item.stated, span: span, marked: marked, stamp: p.stamp(text.rows[text.row(span.from)].sec)}, true
		}
	}
	return printedQuote{}, false
}

func (p readingProof) stamp(sec int) string {
	if p.end == 0 {
		return "" // A transcript without times.
	}
	return fmt.Sprintf("[%02d:%02d:%02d]", sec/3600, sec/60%60, sec%60)
}

// translateQuotes lists the passages of the original summary with the stored
// translation of their rows, or with the original words if there is none. The
// Chinese draft only contributes its explanations.
func (p readingProof) translateQuotes(printed []printedQuote, originals int, items []quoteItem, check func(string) string) []string {
	var lines []string
	used := make([]bool, len(items))
	for _, quote := range printed {
		at := -1
		for i, item := range items {
			if !used[i] && item.stated >= 0 && item.stated == quote.stated {
				at = i
				break
			}
		}
		if at < 0 && len(items) == originals && !used[quote.index] {
			at = quote.index
		}
		item := quoteItem{}
		if at >= 0 {
			item, used[at] = items[at], true
		}
		marked := quote.marked
		if text := p.translation(quote.span); text != "" {
			if zh, ok := markText(text, "「", "」", ""); ok {
				marked = zh
			}
		}
		lines = append(lines, item.render(marked, quote.stamp, check))
	}
	return lines
}

func (p readingProof) translation(span spokenSpan) string {
	first, last := p.spoken.row(span.from), p.spoken.row(span.to-1)
	for _, row := range p.translated.rows[first : last+1] {
		if row.text == "" {
			return ""
		}
	}
	end := p.translated.rows[last]
	return p.translated.text[p.translated.rows[first].from : end.from+len(end.text)]
}
