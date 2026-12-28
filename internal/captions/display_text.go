package captions

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/textlayout"
)

// Costs of ending a cue at a break, compared with pageCost.
const (
	clauseCost = 2
	phraseCost = 7
	anyCost    = 14
)

// textBreak is a place where a new cue may start.
type textBreak struct {
	offset           int
	cost             float64
	clause, sentence bool
}

// textBreaks lists every legal break of one line in either script. It never
// offers one inside a word, a number and its unit, or a known term, or in front
// of a particle that belongs to the word before it.
func textBreaks(text string) []textBreak {
	sentences := segmentation.InternalSentenceBreaks(text)
	var result []textBreak
	offset, visible := 0, 0
	left, spaced := rune(0), false
	for _, cluster := range textlayout.GraphemeClusters(text, true) {
		at := offset
		offset += len(cluster)
		right, _ := utf8.DecodeRuneInString(cluster)
		if textlayout.IsSpace(right) {
			spaced = true
			continue
		}
		if left != 0 && !strings.ContainsRune(lineStartForbidden, right) && !strings.ContainsRune(lineEndForbidden, left) && right != '—' {
			next := textBreak{offset: at, cost: -1, sentence: sentences[at] || sentences[visible]}
			next.clause = strings.ContainsRune("，：；—", left) || spaced && strings.ContainsRune(",:;", left)
			switch {
			case next.sentence || next.clause:
				next.cost = 0
			case left == '、':
				next.cost = 5
			case unicode.Is(unicode.Han, left) || unicode.Is(unicode.Han, right):
				next.cost = hanBreak(text[:visible], text[at:], left, right, spaced)
			case spaced:
				next.cost = wordBreak(text[:visible], text[at:])
			}
			if next.cost >= 0 {
				result = append(result, next)
			}
		}
		// A joiner can attach punctuation to the letter before it.
		if last, _ := utf8.DecodeLastRuneInString(strings.TrimRightFunc(cluster, func(r rune) bool {
			return r == '\u200D' || textlayout.IsSpace(r) || textlayout.IsLayoutExtend(r)
		})); last != utf8.RuneError {
			left = last
		}
		visible, spaced = offset, false
	}
	return result
}

// Words that open a phrase, and common words that merely contain one of them.
var (
	phraseOpeners = []string{"將", "把", "讓", "被", "從", "在", "與", "和", "以及", "或", "並", "來", "就", "才", "也", "都", "還", "會", "能", "是", "用", "對", "跟", "去", "一個", "一種", "一些", "這個", "這種", "這些", "那個", "那種", "那些"}
	openersInside = []string{"現在", "存在", "正在", "實在", "還在", "都在", "也在", "就在", "可是", "但是", "還是", "就是", "而是", "或是", "不是", "也是", "都是", "只是", "要是", "總是", "正是", "機會", "社會", "不會", "都會", "也會", "還會", "就會", "才會", "將會", "會議", "原來", "未來", "本來", "後來", "起來", "出來", "下來", "上來", "過來", "回來", "帶來", "接下來", "看來", "將來", "過去", "出去", "下去", "回去", "失去", "使用", "應用", "利用", "作用", "採用", "運用", "有用", "不用", "通用", "實用", "好用", "絕對", "面對", "針對", "相對", "反對", "成就", "即將", "剛才", "人才", "總和", "參與", "以來", "沒有", "所有", "自從", "一來", "由來", "也就", "也都", "也沒", "都沒", "還沒", "就像", "可能", "功能", "性能", "技能", "智能", "才能", "就能", "只能", "都能", "也能", "總能", "也許", "一起", "並不", "並且", "不能", "不想", "不在", "不對", "不就", "不也", "不都", "不還", "不去", "不從", "不把", "不讓", "不被", "不和", "不跟", "不與"}
)

// Prefer a new clause to a break inside a noun, name or quantity.
func clauseStart(text string) bool {
	for _, start := range []string{"因為", "所以", "雖然", "但是", "不過", "然而", "而是", "而且", "如果", "接著", "然後", "同時", "其實", "只是", "才能", "就能", "為了", "也就是", "例如", "還是", "反而", "因此"} {
		if strings.HasPrefix(text, start) {
			return true
		}
	}
	return false
}

func hanBreak(before, after string, left, right rune, spaced bool) float64 {
	// A digit belongs to the unit or counter behind it.
	if unicode.IsDigit(left) || strings.ContainsRune("的地得了著過們嗎呢吧啊等", right) || splitChineseTerm(before, after) {
		return -1
	}
	if spaced && unicode.Is(unicode.Han, left) && unicode.Is(unicode.Han, right) {
		return 1 // the pause mark of Taiwanese subtitles
	}
	if textlayout.Together(left, right) {
		return -1
	}
	for _, word := range openersInside {
		for offset := range word {
			if offset > 0 && strings.HasSuffix(before, word[:offset]) && strings.HasPrefix(after, word[offset:]) {
				return -1
			}
		}
	}
	if clauseStart(after) {
		return clauseCost
	}
	if left == '的' {
		return 10 // still better than a cut inside a word
	}
	if textlayout.DanglingEnd[left] || strings.ContainsRune("不沒很更最太把被將讓使從對向跟給用每各這那此一兩", left) {
		return -1
	}
	for _, word := range phraseOpeners {
		if strings.HasPrefix(after, word) {
			return phraseCost
		}
	}
	return anyCost
}

func wordBreak(before, after string) float64 {
	last := before[strings.LastIndexAny(before, " \t\n")+1:]
	word, _, _ := strings.Cut(after, " ")
	switch {
	case segmentation.WeakEnglishEnding(before):
		return phraseCost
	case endsWithDigit(last), startsUpper(last) && startsUpper(word) && len(last) > 1 && len(word) > 1:
		return anyCost // a quantity or a name
	}
	switch strings.ToLower(strings.Trim(word, ",.")) {
	case "because", "so", "but", "and", "or", "which", "that", "when", "if", "who", "where", "while", "as", "than", "then", "before", "after", "until", "unless", "although", "though", "whether", "what", "how", "why":
		return 1
	case "to", "in", "on", "at", "for", "from", "with", "of", "by", "into", "about", "is", "are", "was", "were", "has", "have", "had", "will", "would", "can", "could":
		return 2
	}
	return 3.5
}

func endsWithDigit(word string) bool {
	return word != "" && word[len(word)-1] >= '0' && word[len(word)-1] <= '9'
}

func startsUpper(word string) bool {
	first, _ := utf8.DecodeRuneInString(word)
	return unicode.IsUpper(first)
}

// trimFinalMarks drops the commas and periods that Chinese subtitles leave out
// at the end of a line. Japanese keeps its own.
func trimFinalMarks(text string) string {
	line := strings.TrimRightFunc(text, unicode.IsSpace)
	trimmed := strings.TrimRightFunc(strings.TrimRight(line, "，、。；．"), unicode.IsSpace)
	if trimmed == "" || trimmed == line || strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	}) {
		return text
	}
	return trimmed
}

// clipSpeech maps offsets of a clip's joined source text to the recording.
type clipSpeech struct {
	rows  []spokenSpan // one per stored row
	words []spokenSpan // timed words found in the text, in order
}

type spokenSpan struct {
	offset     int
	start, end int64
}

// moment is when the words at an offset start and those before them stop.
type moment struct {
	start, stop int64
	exact, row  bool // measured rather than estimated; the start of a row
}

func speechOf(rows []map[string]any) (string, clipSpeech) {
	var speech clipSpeech
	joined := ""
	for _, row := range rows {
		text := strings.TrimSpace(stringOf(row["source_text"]))
		start, end := boundsOf(row)
		if joined != "" && text != "" {
			joined = JoinSourceWords([]string{joined, text})
		} else {
			joined += text
		}
		base := len(joined) - len(text)
		speech.rows = append(speech.rows, spokenSpan{base, start, end})
		timings, _ := row["word_timings"].([]any)
		cursor, latest := 0, start
		for _, raw := range timings {
			entry, _ := raw.(map[string]any)
			word := strings.TrimSpace(stringOf(entry["text"]))
			from, to := boundsOf(entry)
			at := wordOffset(text, word, cursor)
			if at < 0 || from < latest || to < from || to > end {
				continue
			}
			speech.words = append(speech.words, spokenSpan{base + at, from, to})
			cursor, latest = at+len(word), from
		}
	}
	return joined, speech
}

// wordOffset finds a timed word close behind the one before it, so a word the
// text no longer contains cannot match a later copy.
func wordOffset(text, word string, cursor int) int {
	if word == "" {
		return -1
	}
	for from := cursor; from < len(text); {
		at := strings.Index(text[from:min(len(text), cursor+80+len(word))], word)
		if at < 0 {
			return -1
		}
		at += from
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		first, size := utf8.DecodeRuneInString(word)
		if at == 0 || unicode.Is(unicode.Han, first) || !unicode.IsLetter(before) && !unicode.IsDigit(before) || unicode.Is(unicode.Han, before) {
			return at
		}
		from = at + size
	}
	return -1
}

func (speech clipSpeech) row(offset int) int {
	return max(0, sort.Search(len(speech.rows), func(i int) bool { return speech.rows[i].offset > offset })-1)
}

// at estimates by text width between the nearest timed words.
func (speech clipSpeech) at(text string, offset int) moment {
	number := speech.row(offset)
	row := speech.rows[number]
	if offset == row.offset {
		stop := row.start
		if number > 0 {
			stop = speech.rows[number-1].end
		}
		return moment{row.start, stop, true, true}
	}
	left := spokenSpan{row.offset, row.start, row.start}
	right := spokenSpan{len(text), row.end, row.end}
	if number+1 < len(speech.rows) {
		right.offset = speech.rows[number+1].offset
	}
	next := sort.Search(len(speech.words), func(i int) bool { return speech.words[i].offset >= offset })
	if next > 0 && speech.words[next-1].offset >= row.offset {
		left = speech.words[next-1]
	}
	if next < len(speech.words) && speech.words[next].offset < right.offset {
		right = speech.words[next]
	}
	if right.offset == offset {
		return moment{right.start, left.end, true, false}
	}
	share := float64(segmentation.DisplayWidth(text[left.offset:offset])) / float64(max(1, segmentation.DisplayWidth(text[left.offset:right.offset])))
	start := left.start + int64(share*float64(right.start-left.start))
	return moment{start, start, false, false}
}

// end is when the last word stops, or the end of the row when that is unknown.
func (speech clipSpeech) end(rowEnd int64) int64 {
	if count := len(speech.words); count > 0 && speech.words[count-1].offset >= speech.rows[len(speech.rows)-1].offset {
		return speech.words[count-1].end
	}
	return rowEnd
}

// width leaves out hesitations: the translation has no words for them.
func (speech clipSpeech) width(text string) int {
	width := segmentation.DisplayWidth(text)
	for _, word := range strings.Fields(text) {
		switch strings.ToLower(strings.Trim(word, ",.")) {
		case "um", "uh", "er", "erm", "hmm":
			width -= segmentation.DisplayWidth(word)
		}
	}
	return width
}

// tailLimit is the last moment a cue may still be shown.
func tailLimit(stop, next int64) int64 {
	if next <= stop {
		return stop
	}
	return min(next, stop+maxTailMS)
}

// tailEnd keeps a cue on screen for half a second after its last word, or up to
// a second and a half when reading needs it, and closes a gap too short to be
// seen as a pause. It never crosses the next onset; next is zero at the end of
// a recording, where no spare time is known.
func tailEnd(start, stop, speech, next, need int64) int64 {
	if next <= stop {
		return stop
	}
	if speech <= start || speech > stop {
		speech = stop
	}
	latest := min(next, max(stop, start+maxCueMS))
	end := max(stop, speech+500, min(start+need, speech+maxTailMS))
	if stop-start < targetCueMS {
		end = max(end, start+1200)
	}
	if next-end < joinGapMS {
		end = next
	}
	return min(end, latest)
}
