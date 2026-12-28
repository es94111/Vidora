// Package segmentation ports vidora/segmentation.py: it splits a bilingual cue
// into sentence-sized pieces with monotonic timing.
package segmentation

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/textlayout"
)

// Constants mirrored from vidora/segmentation.py.
const (
	DefaultMaxSeconds = 7.0
	DefaultMaxWidth   = 68
	MinPieceMS        = 200
	MaxPiecesPerCue   = 200
	// MinPairedWidth is the narrowest source cut PairedWidth hands out, so a
	// wordy translation never shreds its source into one-word pieces.
	MinPairedWidth = 16
)

// PairedWidth returns the cut width for one cue whose source and translation
// travel together. SplitCue cuts the source and divides the translation over
// the same number of pieces, so the source is cut narrower whenever its
// translation is relatively wider: each translation piece then lands inside
// translationWidth. A cue with only one language uses that language's width.
func PairedWidth(sourceWidth, translationWidth int, source, translated string) int {
	source = strings.TrimSpace(source)
	translated = strings.TrimSpace(translated)
	if source == "" {
		return translationWidth
	}
	if translated == "" {
		return sourceWidth
	}
	sourceTotal := DisplayWidth(source)
	translationTotal := DisplayWidth(translated)
	if sourceTotal <= 0 || translationTotal <= 0 {
		return sourceWidth
	}
	scaled := translationWidth * sourceTotal / translationTotal
	return maxInt(MinPairedWidth, minInt(sourceWidth, scaled))
}

// rankPenalty is _RANK_PENALTY.
var rankPenalty = map[int]int{0: 0, 1: 18, 2: 26, 3: 40}

var sentenceMarks = makeSet("。！？!?…；;．")
var clauseMarks = makeSet("，,、：:—–")
var closers = makeSet("”’」』】〕〉》〗〙〞\"')]}）］｝")

var abbreviations = makeWordSet([]string{
	"mr", "mrs", "ms", "dr", "prof", "sr", "jr", "st", "mt", "vs", "etc",
	"e.g", "i.e", "a.m", "p.m", "no", "fig", "al", "inc", "ltd", "co",
	"dept", "est", "approx", "jan", "feb", "mar", "apr", "jun", "jul",
	"aug", "sep", "sept", "oct", "nov", "dec",
})

func makeSet(text string) map[rune]bool {
	set := make(map[rune]bool, len(text))
	for _, value := range text {
		set[value] = true
	}
	return set
}

func makeWordSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}

// DisplayWidth estimates the visible width with full-width characters
// counting as two.
func DisplayWidth(text string) int {
	total := 0
	for _, cluster := range textlayout.GraphemeClusters(text, true) {
		if cluster == "\n" || cluster == "\r" || cluster == "\r\n" || clusterSpace(cluster) {
			continue
		}
		base := clusterBase(cluster)
		if textlayout.EastAsianWide(base) {
			total += 2
		} else {
			total++
		}
	}
	return total
}

// clusterSpace mirrors cluster.isspace(): true only when every rune is
// whitespace and the cluster is not empty.
func clusterSpace(cluster string) bool {
	if cluster == "" {
		return false
	}
	for _, value := range cluster {
		if !textlayout.IsSpace(value) {
			return false
		}
	}
	return true
}

// clusterBase is the first rune that is neither an extension nor a ZWJ.
func clusterBase(cluster string) rune {
	runes := []rune(cluster)
	for _, value := range runes {
		if !textlayout.IsSplitterExtend(value) && value != 0x200D {
			return value
		}
	}
	return runes[0]
}

func isWideRune(value rune) bool {
	code := int(value)
	return (code >= 0x2E80 && code <= 0x9FFF) ||
		(code >= 0xF900 && code <= 0xFAFF) ||
		(code >= 0xFE30 && code <= 0xFE4F) ||
		(code >= 0xFF00 && code <= 0xFFEF) ||
		code >= 0x20000
}

func isPeriodBoundary(runes []rune, index int) bool {
	var previous rune
	if index > 0 {
		previous = runes[index-1]
	}
	var following rune
	if index+1 < len(runes) {
		following = runes[index+1]
	}
	if unicode.IsDigit(previous) && unicode.IsDigit(following) {
		return false
	}
	if following != 0 && !textlayout.IsSpace(following) && !closers[following] &&
		!sentenceMarks[following] && !isWideRune(following) {
		return false
	}
	start := index
	for start > 0 && (unicode.IsLetter(runes[start-1]) || strings.ContainsRune(".'’-", runes[start-1])) {
		start--
	}
	token := strings.Trim(strings.ToLower(string(runes[start:index])), ".")
	if token != "" {
		parts := strings.Split(token, ".")
		last := parts[len(parts)-1]
		if abbreviations[token] || (isAlphaWord(last) && len([]rune(last)) == 1) {
			return false
		}
	}
	return true
}

func isAlphaWord(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if !unicode.IsLetter(char) {
			return false
		}
	}
	return true
}

const sentenceBoundaryRank = 0

// boundaryRanks maps a code point offset to 0 (sentence), 1 (clause) or 2
// (whitespace).
func boundaryRanks(runes []rune) map[int]int {
	ranks := make(map[int]int, len(runes)/2+1)
	length := len(runes)
	index := 0
	for index < length {
		char := runes[index]
		if char == '\n' {
			ranks[index+1] = sentenceBoundaryRank
			index++
			continue
		}
		// An ASCII ellipsis after an initial is not an abbreviation.
		ellipsis := char == '.' && index+2 < length && runes[index+1] == '.' && runes[index+2] == '.'
		if sentenceMarks[char] || ellipsis || (char == '.' && isPeriodBoundary(runes, index)) {
			end := index + 1
			for end < length && (sentenceMarks[runes[end]] || runes[end] == '.') {
				end++
			}
			// A mark or variation selector belongs to the punctuation or
			// closing quote. Never put the sentence boundary before it.
			for end < length && (closers[runes[end]] || textlayout.IsLayoutExtend(runes[end])) {
				end++
			}
			ranks[end] = sentenceBoundaryRank
			index = end
			continue
		}
		if (char == ',' || char == ':' || char == '，') && index > 0 && index+1 < length && unicode.IsDigit(runes[index-1]) && unicode.IsDigit(runes[index+1]) {
			index++
			continue
		}
		if clauseMarks[char] {
			end := index + 1
			for end < length && clauseMarks[runes[end]] {
				end++
			}
			for end < length && closers[runes[end]] {
				end++
			}
			if current, present := ranks[end]; !present || current > 1 {
				ranks[end] = 1
			}
			index = end
			continue
		}
		if textlayout.IsSpace(char) {
			end := index + 1
			for end < length && textlayout.IsSpace(runes[end]) && runes[end] != '\n' {
				end++
			}
			if _, present := ranks[end]; !present {
				ranks[end] = 2
			}
			index = end
			continue
		}
		index++
	}
	return ranks
}

// pauses leaves out the spaces that only set a number or a foreign word apart from the
// Chinese around it: 37 度.
func pauses(ranks map[int]int, runes []rune) map[int]int {
	foreign := func(r rune) bool { return r < 128 && wordChar(r) }
	for at, rank := range ranks {
		if rank != 2 || at <= 0 || at >= len(runes) {
			continue
		}
		left, right := neighbours(runes, at)
		if unicode.Is(unicode.Han, left) && foreign(right) || foreign(left) && unicode.Is(unicode.Han, right) {
			delete(ranks, at)
		}
	}
	return ranks
}

// InternalSentenceBreaks returns byte offsets after complete sentences
// followed by more text. Keep closing quotes attached to their sentence.
func InternalSentenceBreaks(text string) map[int]bool {
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	ranks := boundaryRanks([]rune(text))
	breaks := make(map[int]bool)
	index := 0
	for offset := range text {
		if rank, ok := ranks[index]; ok && rank == sentenceBoundaryRank {
			breaks[offset] = true
		}
		index++
	}
	return breaks
}

// EndsSentence distinguishes final punctuation from an earlier complete sentence.
func EndsSentence(text string) bool {
	runes := []rune(strings.TrimSpace(text))
	rank, ok := boundaryRanks(runes)[len(runes)]
	return ok && rank == sentenceBoundaryRank
}

// HasSentenceBoundary uses the same sentence marks and abbreviations as SplitCue.
func HasSentenceBoundary(text string) bool {
	for _, rank := range boundaryRanks([]rune(strings.TrimSpace(text))) {
		if rank == sentenceBoundaryRank {
			return true
		}
	}
	return false
}

// textLayout is the _TextLayout helper: grapheme bounds, cumulative widths and
// split candidates for one text field.
type textLayout struct {
	chinese   bool
	text      string
	runes     []rune
	bounds    []int
	widths    []int
	ranks     map[int]int
	positions map[int]int
	protected []bool
}

// Protect terms from both width-driven cuts and proportional bilingual
// splits. Keep rune offsets compatible with grapheme and timing boundaries.
var protectedTokens = func() *regexp.Regexp {
	terms := []string{"[0-9]+(?:[.，,:][0-9]+)*(?: ?(?:[%％]|[kmµμn]?g\\b|[kmµμn]?m\\b|[mkMGT]?Hz\\b|[KMGT]?B\\b|ms\\b|°C))?", "[\\p{Latin}_][\\p{Latin}_0-9]*(?:[-./][\\p{Latin}_0-9]+)*"}
	for _, word := range textlayout.NormaliseTerms(textlayout.CaptionPhrases, textlayout.DefaultCJKPhrases) {
		terms = append(terms, regexp.QuoteMeta(word))
	}
	return regexp.MustCompile(strings.Join(terms, "|"))
}()

func protectedCuts(text string, length int) []bool {
	result := make([]bool, length+1)
	bytePos, pos := 0, 0
	for _, span := range protectedTokens.FindAllStringIndex(text, -1) {
		pos += utf8.RuneCountInString(text[bytePos:span[0]])
		size := utf8.RuneCountInString(text[span[0]:span[1]])
		if size <= 80 {
			for i := pos + 1; i < pos+size; i++ {
				result[i] = true
			}
		}
		pos += size
		bytePos = span[1]
	}
	return result
}

func newTextLayout(text string) *textLayout {
	clusters := textlayout.GraphemeClusters(text, true)
	bounds := make([]int, 1, len(clusters)+1)
	widths := make([]int, 1, len(clusters)+1)
	position := 0
	for _, cluster := range clusters {
		position += len([]rune(cluster))
		bounds = append(bounds, position)
		widths = append(widths, widths[len(widths)-1]+DisplayWidth(cluster))
	}
	runes := []rune(text)
	positions := make(map[int]int, len(bounds))
	for index, offset := range bounds {
		positions[offset] = index
	}
	return &textLayout{
		chinese:   textlayout.LooksChinese(text),
		text:      text,
		runes:     runes,
		bounds:    bounds,
		widths:    widths,
		ranks:     pauses(boundaryRanks(runes), runes),
		positions: positions,
		protected: protectedCuts(text, len(runes)),
	}
}

func (item *textLayout) index(offset int) int {
	if found, present := item.positions[offset]; present {
		return found
	}
	return bisectLeft(item.bounds, offset)
}

func (item *textLayout) width(start, end int) int {
	return item.widths[item.index(end)] - item.widths[item.index(start)]
}

func (item *textLayout) trim(start, end int) (int, int) {
	for start < end && textlayout.IsSpace(item.runes[start]) {
		start++
	}
	for end > start && textlayout.IsSpace(item.runes[end-1]) {
		end--
	}
	return start, end
}

func bisectLeft(values []int, target int) int {
	return sort.SearchInts(values, target)
}

func bisectRight(values []int, target, lo, hi int) int {
	for lo < hi {
		middle := (lo + hi) / 2
		if target < values[middle] {
			hi = middle
		} else {
			lo = middle + 1
		}
	}
	return lo
}

func trimmedText(layout *textLayout, span [2]int) string {
	return strings.TrimSpace(layout.slice(span[0], span[1]))
}

func (item *textLayout) slice(start, end int) string {
	return string(item.runes[start:end])
}

func (item *textLayout) strip(start, end int) string {
	return strings.TrimSpace(item.slice(start, end))
}

func sentenceSpans(layout *textLayout) [][2]int {
	cuts := make([]int, 0, len(layout.ranks))
	for offset, rank := range layout.ranks {
		if rank == sentenceBoundaryRank && offset > 0 && offset < len(layout.runes) {
			cuts = append(cuts, offset)
		}
	}
	sort.Ints(cuts)
	spans := make([][2]int, 0, len(cuts)+1)
	start := 0
	for _, cut := range cuts {
		if cut <= start {
			continue
		}
		left, right := layout.trim(start, cut)
		if left < right {
			spans = append(spans, [2]int{left, right})
		}
		start = cut
	}
	left, right := layout.trim(start, len(layout.runes))
	if left < right {
		spans = append(spans, [2]int{left, right})
	}
	if len(spans) == 0 {
		left, right = layout.trim(0, len(layout.runes))
		return [][2]int{{left, right}}
	}
	return spans
}

func widthLimit(layout *textLayout, span [2]int, startMS, endMS int,
	maxSeconds float64, maxWidth int) int {
	totalWidth := layout.width(span[0], span[1])
	duration := endMS - startMS
	if duration < 1 {
		duration = 1
	}
	if totalWidth <= 0 {
		return maxWidth
	}
	proportional := int(roundHalfEven(float64(totalWidth) * maxSeconds * 1000.0 / float64(duration)))
	minimum := maxWidth
	if half := maxInt(16, maxWidth/2); half < minimum {
		minimum = half
	}
	if proportional < minimum {
		return minimum
	}
	if proportional > maxWidth {
		return maxWidth
	}
	return proportional
}

func roundHalfEven(value float64) float64 {
	return math.RoundToEven(value)
}

// When a Chinese run has no punctuation or spaces, prefer a clause
// introducer to an arbitrary character cut. Keep a Latin term intact.
func chineseCut(layout *textLayout, start, limit, end, minWidth int) int {
	if !layout.chinese || !strings.ContainsFunc(layout.slice(start, limit), func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		return limit
	}
	for i := layout.index(limit); i > layout.index(start); i-- {
		at := layout.bounds[i]
		if layout.width(start, at) < minWidth {
			break
		}
		rest := layout.slice(at, min(end, at+3))
		for _, word := range []string{"我們", "我们", "因為", "因为", "所以", "如果", "但是", "然後", "然后", "可以", "就是", "這個", "这个", "如何", "長時間", "长时间", "或者", "接下來", "接下来"} {
			if strings.HasPrefix(rest, word) {
				return at
			}
		}
	}
	for limit > start+1 && layout.runes[limit] < 128 && layout.runes[limit-1] < 128 && wordChar(layout.runes[limit]) && wordChar(layout.runes[limit-1]) {
		limit--
	}
	return limit
}

// neighbours are the characters on both sides of a cut, without the space in between.
func neighbours(runes []rune, at int) (rune, rune) {
	left, right := at-1, at
	for left > 0 && textlayout.IsSpace(runes[left]) {
		left--
	}
	for right < len(runes)-1 && textlayout.IsSpace(runes[right]) {
		right++
	}
	return runes[left], runes[right]
}

// wordCut moves a cut at the width limit back to the end of a word: 研究, not 研 and 究.
func wordCut(layout *textLayout, start, limit, minWidth int) int {
	for i := layout.index(limit); i > layout.index(start) && layout.width(start, layout.bounds[i]) >= minWidth; i-- {
		at := layout.bounds[i]
		left, right := neighbours(layout.runes, at)
		if !layout.protected[at] && !(unicode.IsDigit(left) && unicode.Is(unicode.Han, right)) && !textlayout.Together(left, right) && !textlayout.LineEndForbidden[left] &&
			!textlayout.LineStartForbidden[right] && !strings.ContainsRune("的地得了著過們嗎呢吧啊等", right) {
			return at
		}
	}
	return limit
}

func splitSpan(layout *textLayout, span [2]int, limit int) [][2]int {
	start, end := span[0], span[1]
	if limit <= 0 || layout.width(start, end) <= limit {
		return [][2]int{span}
	}
	pieces := make([][2]int, 0, 4)
	for layout.width(start, end) > limit {
		startIndex := layout.index(start)
		endIndex := layout.index(end)
		allowed := layout.widths[startIndex] + limit
		maxIndex := bisectRight(layout.widths, allowed, startIndex+1, endIndex+1) - 1
		maxIndex = maxInt(startIndex+1, minInt(maxIndex, endIndex-1))
		maxOffset := layout.bounds[maxIndex]
		minWidth := maxInt(1, int(float64(limit)*0.35))
		bestOffset := -1
		bestRank := 0
		for offset, rank := range layout.ranks {
			if offset <= start || offset > maxOffset || layout.protected[offset] {
				continue
			}
			if layout.width(start, offset) < minWidth {
				continue
			}
			if rank == 2 && !layout.chinese && WeakEnglishEnding(layout.slice(max(start, offset-24), offset)) {
				rank++
			}
			if bestOffset < 0 || rank < bestRank || (rank == bestRank && offset > bestOffset) {
				bestOffset, bestRank = offset, rank
			}
		}
		cut := maxOffset
		if bestOffset >= 0 {
			cut = bestOffset
		} else if preferred := chineseCut(layout, start, maxOffset, end, minWidth); layout.width(start, preferred) >= minWidth {
			cut = preferred
		}
		if layout.width(cut, end) < minWidth && layout.width(start, end) <= int(float64(limit)*1.35) {
			cut = end
		} else if layout.chinese && cut == maxOffset && bestOffset < 0 {
			cut = wordCut(layout, start, cut, minWidth)
		}
		cut = maxInt(cut, layout.bounds[startIndex+1])
		if cut < end && layout.protected[cut] {
			j := layout.index(cut)
			for j > startIndex && layout.protected[layout.bounds[j]] {
				j--
			}
			if j == startIndex {
				j = layout.index(cut)
				for j < endIndex && layout.protected[layout.bounds[j]] {
					j++
				}
			}
			cut = layout.bounds[j]
		}
		left, right := layout.trim(start, cut)
		if left < right {
			pieces = append(pieces, [2]int{left, right})
		}
		start = cut
	}
	left, right := layout.trim(start, end)
	if left < right {
		pieces = append(pieces, [2]int{left, right})
	}
	if len(pieces) == 0 {
		return [][2]int{span}
	}
	return pieces
}

// capSpans keeps every piece long enough to be read. What is over the limit stays in
// the last piece, so a cue of many minutes gets one more for every second.
func capSpans(spans [][2]int, durationMS int) [][2]int {
	maximum := maxInt(1, minInt(maxInt(MaxPiecesPerCue, durationMS/1000), durationMS/MinPieceMS))
	if len(spans) <= maximum {
		return spans
	}
	merged := append([][2]int(nil), spans[:maximum-1]...)
	merged = append(merged, [2]int{spans[maximum-1][0], spans[len(spans)-1][1]})
	return merged
}

func proportionalTimes(layout *textLayout, spans [][2]int, startMS, endMS int) [][2]int {
	count := len(spans)
	if count <= 1 {
		return [][2]int{{startMS, endMS}}
	}
	widths := make([]int, count)
	total := 0
	for index, span := range spans {
		widths[index] = layout.width(span[0], span[1])
		if widths[index] < 1 {
			widths[index] = 1
		}
		total += widths[index]
	}
	times := make([][2]int, 0, count)
	previous := startMS
	cumulative := 0
	for index, width := range widths {
		cumulative += width
		var boundary int
		if index == count-1 {
			boundary = endMS
		} else {
			boundary = startMS + int(roundHalfEven(float64(endMS-startMS)*float64(cumulative)/float64(total)))
			minimum := 1
			if layout.chinese {
				minimum = min(MinPieceMS, max(1, (endMS-startMS)/count))
			}
			boundary = maxInt(previous+minimum, minInt(boundary, endMS-minimum*(count-index-1)))
		}
		times = append(times, [2]int{previous, boundary})
		previous = boundary
	}
	times[count-1] = [2]int{times[count-1][0], endMS}
	return times
}

// wordChar reports what a word in Latin letters is made of. Such a word ends where
// another script begins: Chinese sets AI between its own characters without spaces.
func wordChar(value rune) bool {
	return unicode.Is(unicode.Latin, value) || unicode.IsNumber(value)
}

// findWord locates needle inside text at or after cursor and reports the
// offset in runes — the unit the split spans use. Callers place words against
// rune-indexed spans, so byte offsets must never leak in here: a CJK text
// makes the two units diverge and a byte offset would index past the end of
// the rune slice. ASCII needles must land on a word boundary so "or" never
// matches inside "world".
func findWord(text, needle string, cursor int) int {
	textRunes := []rune(text)
	needleRunes := []rune(needle)
	if len(needleRunes) == 0 || cursor < 0 {
		return -1
	}
	ascii := true
	for _, char := range needle {
		if char >= 128 {
			ascii = false
			break
		}
	}
	for start := cursor; start+len(needleRunes) <= len(textRunes); start++ {
		match := true
		for offset, char := range needleRunes {
			if unicode.ToLower(textRunes[start+offset]) != unicode.ToLower(char) {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		if !ascii {
			return start
		}
		before := ' '
		if start > 0 {
			before = textRunes[start-1]
		}
		after := ' '
		if start+len(needleRunes) < len(textRunes) {
			after = textRunes[start+len(needleRunes)]
		}
		if !(wordChar(before) && wordChar(needleRunes[0])) &&
			!(wordChar(after) && wordChar(needleRunes[len(needleRunes)-1])) {
			return start
		}
	}
	return -1
}

type wordTiming struct {
	Text    string
	StartMS int
	EndMS   int
}

func coerceWords(raw any) []wordTiming {
	words := make([]wordTiming, 0, 4)
	items, ok := raw.([]any)
	if !ok {
		if typed, direct := raw.([]map[string]any); direct {
			items = make([]any, 0, len(typed))
			for _, item := range typed {
				items = append(items, item)
			}
		} else {
			return words
		}
	}
	for _, entry := range items {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		text := strings.TrimSpace(stringOr(item["text"], ""))
		if text == "" {
			continue
		}
		startValue, startOK := item["start_ms"]
		endValue, endOK := item["end_ms"]
		if !startOK || !endOK {
			continue
		}
		start, startOK := pyInt(startValue)
		end, endOK := pyInt(endValue)
		if !startOK || !endOK {
			continue
		}
		if end > start {
			words = append(words, wordTiming{Text: text, StartMS: start, EndMS: end})
		}
	}
	sort.SliceStable(words, func(left, right int) bool {
		if words[left].StartMS != words[right].StartMS {
			return words[left].StartMS < words[right].StartMS
		}
		return words[left].EndMS < words[right].EndMS
	})
	return words
}

// The text between two timed words was said in the time between them, so it is no
// longer than a very fast talker manages, give or take a few letters.
const (
	reachRunes     = 12
	reachPerSecond = 30
)

// partitionWords gives every piece the words that were said in it. A word the text
// spells another way is left out: the same word much later on is not the one, and
// taking it would cost all words in between their time.
func partitionWords(words []wordTiming, layout *textLayout, spans [][2]int, startMS int) [][]wordTiming {
	groups := make([][]wordTiming, len(spans))
	cursor, said := 0, startMS
	for _, word := range words {
		position := findWord(layout.text, word.Text, cursor)
		if position < 0 || position-cursor > reachRunes+max(0, word.StartMS-said)*reachPerSecond/1000 {
			continue
		}
		cursor, said = position+len([]rune(word.Text)), word.EndMS
		placed := false
		for index, span := range spans {
			if span[0] <= position && position < span[1] {
				groups[index] = append(groups[index], word)
				placed = true
				break
			}
		}
		if placed {
			continue
		}
		for index, span := range spans {
			if position < span[0] {
				groups[index] = append(groups[index], word)
				break
			}
		}
	}
	return groups
}

func pieceTimes(layout *textLayout, spans [][2]int, groups [][]wordTiming,
	startMS, endMS int) [][2]int {
	count := len(spans)
	if count <= 1 {
		return [][2]int{{startMS, endMS}}
	}
	fallback := proportionalTimes(layout, spans, startMS, endMS)
	anyWords := false
	for _, group := range groups {
		if len(group) > 0 {
			anyWords = true
			break
		}
	}
	if !anyWords {
		return fallback
	}
	boundaries := make([]int, 1, count+1)
	boundaries[0] = startMS
	for index := 1; index < count; index++ {
		found := false
		candidate := 0
		for later := index; later < count; later++ {
			if len(groups[later]) == 0 {
				continue
			}
			candidate = groups[later][0].StartMS
			for _, word := range groups[later][1:] {
				if word.StartMS < candidate {
					candidate = word.StartMS
				}
			}
			found = true
			break
		}
		if !found {
			for earlier := index - 1; earlier >= 0; earlier-- {
				if len(groups[earlier]) == 0 {
					continue
				}
				candidate = groups[earlier][0].EndMS
				for _, word := range groups[earlier][1:] {
					if word.EndMS > candidate {
						candidate = word.EndMS
					}
				}
				found = true
				break
			}
		}
		if !found {
			return fallback
		}
		candidate = maxInt(candidate, boundaries[len(boundaries)-1]+1)
		candidate = minInt(candidate, endMS-(count-index))
		if candidate <= boundaries[len(boundaries)-1] {
			return fallback
		}
		boundaries = append(boundaries, candidate)
	}
	boundaries = append(boundaries, endMS)
	for index := 1; index < len(boundaries); index++ {
		if boundaries[index] <= boundaries[index-1] {
			return fallback
		}
	}
	times := make([][2]int, 0, count)
	for index := 0; index+1 < len(boundaries); index++ {
		times = append(times, [2]int{boundaries[index], boundaries[index+1]})
	}
	times[0] = [2]int{startMS, times[0][1]}
	times[len(times)-1] = [2]int{times[len(times)-1][0], endMS}
	return times
}

func chinesePieceTimes(layout *textLayout, spans [][2]int, groups [][]wordTiming,
	startMS, endMS int) [][2]int {
	count := len(spans)
	if count <= 1 {
		return [][2]int{{startMS, endMS}}
	}
	// Only a real boundary can anchor a cut. Reusing the next (or last)
	// word for every unaligned sentence used to leave them just 1 ms each.
	// Interpolate within each gap, preserving the surrounding timed speech.
	times := make([][2]int, 0, count)
	first, from := 0, startMS
	for index := 1; index < count; index++ {
		var at int
		switch {
		case len(groups[index]) > 0:
			at = groups[index][0].StartMS
		case len(groups[index-1]) > 0:
			for _, word := range groups[index-1] {
				at = max(at, word.EndMS)
			}
		default:
			continue
		}
		// A measured, non-overlapping transition can be shorter than the
		// estimated reading budget. Reserve that budget only for unaligned gaps.
		aligned := index-first == 1 && len(groups[index-1]) > 0 && len(groups[index]) > 0
		if aligned {
			for _, word := range groups[index-1] {
				if word.EndMS > at {
					aligned = false
					break
				}
			}
		}
		if at <= from || endMS-at < count-index {
			continue
		}
		if !aligned && (at-from < (index-first)*MinPieceMS || endMS-at < (count-index)*MinPieceMS) {
			continue
		}
		times = append(times, proportionalTimes(layout, spans[first:index], from, at)...)
		first, from = index, at
	}
	return append(times, proportionalTimes(layout, spans[first:], from, endMS)...)
}

func segment(layout *textLayout, words []wordTiming, startMS, endMS int,
	maxSeconds float64, maxWidth int) ([][2]int, [][2]int, [][]wordTiming) {
	limit := widthLimit(layout, [2]int{0, len(layout.runes)}, startMS, endMS, maxSeconds, maxWidth)
	spans := make([][2]int, 0, 4)
	for _, span := range sentenceSpans(layout) {
		spans = append(spans, splitSpan(layout, span, limit)...)
	}
	spans = capSpans(spans, endMS-startMS)
	groups := partitionWords(words, layout, spans, startMS)
	timing := pieceTimes
	if layout.chinese {
		timing = chinesePieceTimes
	}
	times := timing(layout, spans, groups, startMS, endMS)
	return spans, times, groups
}

func splitToCount(layout *textLayout, count int, weights []int) []string {
	text := layout.text
	if count <= 1 {
		return []string{strings.TrimSpace(text)}
	}
	if strings.TrimSpace(text) == "" {
		return repeatEmpty(count)
	}
	// When each display slot needs one Latin word, reserve the final
	// word together with its punctuation instead of orphaning a period.
	if fields := strings.Fields(text); len(fields) == count && !layout.chinese {
		valid := true
		for i, r := range layout.runes {
			if unicode.IsSpace(r) && layout.protected[i] {
				valid = false
				break
			}
		}
		if valid {
			return fields
		}
	}
	bounds := layout.bounds
	totalWidth := layout.widths[len(layout.widths)-1]
	if totalWidth <= 0 || len(bounds)-1 < count {
		return prependEmpty(strings.TrimSpace(text), count)
	}
	normalized := make([]int, 0, count)
	for index := 0; index < count && index < len(weights); index++ {
		normalized = append(normalized, maxInt(1, weights[index]))
	}
	for len(normalized) < count {
		normalized = append(normalized, 1)
	}
	weightTotal := 0
	for _, value := range normalized {
		weightTotal += value
	}
	cuts := make([]int, 1, count+1)
	cuts[0] = 0
	previousIndex := 0
	cumulative := 0
	for piece := 1; piece < count; piece++ {
		cumulative += normalized[piece-1]
		target := float64(totalWidth) * float64(cumulative) / float64(weightTotal)
		minIndex := previousIndex + 1
		maxIndex := len(bounds) - 1 - (count - piece)
		if minIndex > maxIndex {
			return prependEmpty(strings.TrimSpace(text), count)
		}
		bestIndex := minIndex
		bestScore := 0.0
		scored := false
		for index := minIndex; index <= maxIndex; index++ {
			if strings.TrimSpace(layout.slice(bounds[previousIndex], bounds[index])) == "" {
				continue
			}
			rank, present := layout.ranks[bounds[index]]
			if !present {
				rank = 3
			}
			score := math.Abs(float64(layout.widths[index])-target) + float64(rankPenalty[rank])
			if layout.protected[bounds[index]] {
				score += float64(totalWidth + 1)
			}
			if !scored || score < bestScore || (score == bestScore && index > bestIndex) {
				bestIndex, bestScore = index, score
				scored = true
			}
		}
		cuts = append(cuts, bestIndex)
		previousIndex = bestIndex
	}
	cuts = append(cuts, len(bounds)-1)
	result := make([]string, 0, count)
	for index := 0; index+1 < len(cuts); index++ {
		result = append(result, layout.strip(bounds[cuts[index]], bounds[cuts[index+1]]))
	}
	return result
}

func repeatEmpty(count int) []string {
	result := make([]string, count)
	return result
}

func prependEmpty(value string, count int) []string {
	result := make([]string, 0, count)
	result = append(result, value)
	for len(result) < count {
		result = append(result, "")
	}
	return result
}

// SplitText splits already translated text into count pieces of similar width.
func SplitText(text string, count int, weights []int) []string {
	value := strings.TrimSpace(text)
	if count < 1 {
		count = 1
	}
	if count == 1 || value == "" {
		return prependEmpty(value, count)
	}
	return splitToCount(newTextLayout(value), count, weights)
}

// SplitCue returns one or more cues with sentence-sized text and monotonic
// timing.
func SplitCue(cue map[string]any, maxSeconds float64, maxWidth int) ([]map[string]any, error) {
	if cue == nil {
		return nil, &typeError{"cue must be a mapping"}
	}
	original := make(map[string]any, len(cue)+4)
	for key, value := range cue {
		original[key] = value
	}
	source := strings.TrimSpace(stringOr(cue["source_text"], ""))
	translated := strings.TrimSpace(stringOr(cue["translated_text"], ""))
	if source == "" && translated == "" {
		return []map[string]any{original}, nil
	}
	startMS, endMS, timingOK := cueTiming(cue)
	if !timingOK {
		startMS, endMS = 0, 1
	}
	if endMS <= startMS {
		endMS = startMS + 1
	}
	if maxSeconds == 0 {
		maxSeconds = DefaultMaxSeconds
	}
	maxSeconds = math.Max(1.0, math.Min(maxSeconds, 30.0))
	if maxWidth == 0 {
		maxWidth = DefaultMaxWidth
	}
	maxWidth = maxInt(8, minInt(maxWidth, 200))

	sourceLayout := newTextLayout(source)
	var sourceSpans [][2]int
	var sourceTimes [][2]int
	var wordGroups [][]wordTiming
	sourceTexts := make([]string, 0, 4)
	if source != "" {
		sourceSpans, sourceTimes, wordGroups = segment(
			sourceLayout, coerceWords(cue["word_timings"]), startMS, endMS, maxSeconds, maxWidth,
		)
		for _, span := range sourceSpans {
			sourceTexts = append(sourceTexts, trimmedText(sourceLayout, span))
		}
	}

	translationLayout := newTextLayout(translated)
	translationTexts := make([]string, 0, 4)
	translationTimes := make([][2]int, 0, 4)
	var times [][2]int
	switch {
	case translated == "":
		count := maxInt(1, len(sourceTexts))
		for index := 0; index < count; index++ {
			translationTexts = append(translationTexts, "")
		}
		if len(sourceTimes) > 0 {
			translationTimes = append(translationTimes, sourceTimes...)
		} else {
			translationTimes = append(translationTimes, [2]int{startMS, endMS})
		}
	case len(sourceTexts) > 0:
		if len(sourceTexts) == 1 {
			translationTexts = append(translationTexts, translated)
		} else if translated == source {
			translationTexts = append(translationTexts, sourceTexts...) // a line that is its own translation
		} else {
			weights := make([]int, 0, len(sourceSpans))
			for _, span := range sourceSpans {
				weights = append(weights, maxInt(1, sourceLayout.width(span[0], span[1])))
			}
			translationTexts = splitToCount(translationLayout, len(sourceTexts), weights)
		}
		translationTimes = append(translationTimes, sourceTimes...)
	default:
		var translationSpans [][2]int
		translationSpans, times, _ = segment(
			translationLayout, nil, startMS, endMS, maxSeconds, maxWidth,
		)
		for _, span := range translationSpans {
			translationTexts = append(translationTexts, trimmedText(translationLayout, span))
		}
		translationTimes = append(translationTimes, times...)
		for range translationTexts {
			sourceTexts = append(sourceTexts, "")
		}
		sourceTimes = append([][2]int(nil), times...)
		wordGroups = make([][]wordTiming, len(translationTexts))
	}

	count := maxInt(len(sourceTexts), len(translationTexts))
	if count <= 1 {
		return []map[string]any{original}, nil
	}
	for len(sourceTexts) < count {
		sourceTexts = append(sourceTexts, "")
	}
	for len(translationTexts) < count {
		translationTexts = append(translationTexts, "")
	}
	for len(sourceTimes) < count {
		sourceTimes = append(sourceTimes, [2]int{startMS, endMS})
	}
	sourceTimes = sourceTimes[:count]
	for len(wordGroups) < count {
		wordGroups = append(wordGroups, nil)
	}
	wordGroups = wordGroups[:count]

	pieces := make([]map[string]any, 0, count)
	for index := 0; index < count; index++ {
		piece := make(map[string]any, len(original)+2)
		for key, value := range original {
			piece[key] = value
		}
		piece["start_ms"] = sourceTimes[index][0]
		piece["end_ms"] = sourceTimes[index][1]
		piece["source_text"] = sourceTexts[index]
		piece["translated_text"] = translationTexts[index]
		// An ignored time anchor must not leak words outside the new cue.
		words := wordGroups[index]
		if sourceLayout.chinese {
			for _, word := range words {
				if word.StartMS < sourceTimes[index][0] || word.EndMS > sourceTimes[index][1] {
					words = nil
					break
				}
			}
		}
		piece["word_timings"] = wordsToAny(words)
		if index > 0 {
			piece["id"] = nil
		}
		pieces = append(pieces, piece)
	}
	return pieces, nil
}

func wordsToAny(words []wordTiming) []any {
	result := make([]any, 0, len(words))
	for _, word := range words {
		result = append(result, map[string]any{
			"text":     word.Text,
			"start_ms": word.StartMS,
			"end_ms":   word.EndMS,
		})
	}
	return result
}

func cueTiming(cue map[string]any) (int, int, bool) {
	startValue, ok := pyInt(ofDefault(cue["start_ms"], 0))
	if !ok {
		return 0, 0, false
	}
	endValue, ok := pyInt(ofDefault(cue["end_ms"], 0))
	if !ok {
		return 0, 0, false
	}
	if startValue < 0 {
		startValue = 0
	}
	return startValue, endValue, true
}

// SplitSegments splits every cue and renumbers the result.
func SplitSegments(segments []map[string]any, maxSeconds float64, maxWidth int) ([]map[string]any, error) {
	result := make([]map[string]any, 0, len(segments))
	for _, segment := range segments {
		pieces, err := SplitCue(segment, maxSeconds, maxWidth)
		if err != nil {
			return nil, err
		}
		result = append(result, pieces...)
	}
	for ordinal, cue := range result {
		cue["ordinal"] = ordinal
	}
	return result, nil
}

type typeError struct{ message string }

func (item *typeError) Error() string { return item.message }

// ErrorKind reports "TypeError" for the coercion failures this package can
// raise and "" otherwise.
func ErrorKind(err error) string {
	if _, ok := err.(*typeError); ok {
		return "TypeError"
	}
	return ""
}

func ofDefault(value, fallback any) any {
	if truthy(value) {
		return value
	}
	return fallback
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case []any:
		return len(typed) > 0
	}
	return true
}

func stringOr(value any, fallback string) string {
	if value == nil {
		return fallback
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fallback
}

func pyInt(value any) (int, bool) {
	switch typed := value.(type) {
	case nil:
		return 0, false
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		return int(typed), true
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0, false
		}
		parsed, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return 0, false
		}
		return int(parsed), true
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return int(parsed), true
		}
		parsed, err := typed.Float64()
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			return 0, false
		}
		return int(parsed), true
	}
	return 0, false
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}
