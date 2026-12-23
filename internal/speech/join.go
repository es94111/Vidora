package speech

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/segmentation"
)

// Neighbouring requests hear the same seconds around their join, so both
// transcripts contain the words spoken there. They are spliced at a word both of
// them recognised, the one nearest the cut. Deciding by time alone loses or
// repeats a word whenever two requests place it on different sides of the cut.
const (
	// joinMinPairs and joinMinShare are how much of the shared speech has to
	// agree. Unrelated texts line up by chance more loosely than that.
	joinMinPairs     = 3
	joinMinShare     = 0.45
	joinCertainShare = 0.8
	// wordSlack is how far off one word timestamp may be, in seconds.
	wordSlack = 0.5
	// segmentSlackLimit bounds the slack of words placed by the length of a
	// whole phrase; a phrase longer than untimedSeconds tells nothing about
	// where its words are.
	segmentSlackLimit = 4.0
	untimedSeconds    = 30.0
	// silenceSeconds is a pause no line of subtitles should stay up for.
	silenceSeconds = 3.0
	// frayedSeconds is how close to the edge of a request its words suffer.
	frayedSeconds = 1.0
)

// JoinResult says how two transcripts were put together.
type JoinResult string

const (
	JoinApart     JoinResult = "apart"     // nothing was heard twice
	JoinMatched   JoinResult = "matched"   // spliced at a word both heard
	JoinByTime    JoinResult = "time"      // the texts disagree; each side kept its own seconds
	JoinUncertain JoinResult = "uncertain" // no times and no agreement; both were kept
)

type spokenWord struct {
	text       string
	start, end int
}

// piece is one phrase of a transcript while it is being joined.
type piece struct {
	start, end int
	text       string
	speaker    string
	words      []spokenWord
}

// unit is what two transcripts are compared by: one Han character or kana, or
// one run of other letters and digits.
type unit struct {
	key      string
	piece    int
	from, to int
	at       float64
	slack    float64
}

func pieceOf(value any) (piece, bool) {
	fields, ok := value.(map[string]any)
	if !ok {
		return piece{}, false
	}
	number := func(value any) int {
		read, err := pyFloat(value)
		if err != nil {
			return 0
		}
		return int(read)
	}
	p := piece{start: number(fields["start_ms"]), end: number(fields["end_ms"]),
		text: pyText(fields["source_text"]), speaker: pyText(fields["speaker"])}
	for _, item := range listOfMaps(fields["word_timings"]) {
		if word, ok := item.(map[string]any); ok {
			p.words = append(p.words, spokenWord{pyText(word["text"]), number(word["start_ms"]), number(word["end_ms"])})
		}
	}
	return p, p.text != ""
}

func (p piece) segment() map[string]any {
	segment := map[string]any{"start_ms": p.start, "end_ms": max(p.end, p.start+1), "source_text": p.text, "translated_text": ""}
	if p.speaker != "" {
		segment["speaker"] = p.speaker
	}
	if len(p.words) > 0 {
		words := make([]any, len(p.words))
		for i, word := range p.words {
			words[i] = map[string]any{"text": word.text, "start_ms": word.start, "end_ms": word.end}
		}
		segment["word_timings"] = words
	}
	return segment
}

// opened cuts a phrase that is too long to be one. Some services answer a whole
// request with a single phrase, which the joins would let grow until it runs
// through the entire recording. It ends with each sentence and wherever nobody
// speaks for a while, or without any of these at the longest pause near its middle.
func opened(p piece) []piece {
	if len(p.words) < 2 || p.end-p.start <= untimedSeconds*1000 {
		return []piece{p}
	}
	units := unitsOf([]piece{p}, func(r rune) rune { return r })
	if len(units) < 2 {
		return []piece{p}
	}
	breaks := segmentation.InternalSentenceBreaks(p.text)
	maps.DeleteFunc(breaks, func(at int, _ bool) bool { return at < units[0].to || at > units[len(units)-1].from })
	longest, middle := -1.0, units[1].from
	for i := range len(units) - 1 {
		pause := units[i+1].at - units[i].at
		if pause > silenceSeconds {
			breaks[units[i+1].from] = true
		}
		if i >= len(units)/4 && i < 3*len(units)/4 && pause > longest {
			longest, middle = pause, units[i+1].from
		}
	}
	if len(breaks) == 0 {
		breaks[middle] = true
	}
	parts, from := []piece{}, 0
	for _, to := range append(slices.Sorted(maps.Keys(breaks)), len(p.text)) {
		if part := trimmed(p, from, to); part.text != "" {
			parts = append(parts, opened(part)...)
		}
		from = to
	}
	return parts
}

// singleUnit reports scripts written without spaces between words.
func singleUnit(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana)
}

// spans finds the units of a text by their byte ranges.
func spans(text string, fold func(rune) rune) []unit {
	units := []unit{}
	inWord := func(r rune) bool {
		return !singleUnit(r) && (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r))
	}
	for from := 0; from < len(text); {
		r, size := utf8.DecodeRuneInString(text[from:])
		to := from + size
		switch {
		case singleUnit(r):
		case inWord(r):
			for to < len(text) {
				next, width := utf8.DecodeRuneInString(text[to:])
				if next == '\'' || next == '’' {
					// "don't" is one word; a closing quotation mark is not part of it.
					if after, _ := utf8.DecodeRuneInString(text[to+width:]); !inWord(after) {
						break
					}
				} else if !inWord(next) {
					break
				}
				to += width
			}
		default:
			from = to
			continue
		}
		key := strings.Map(func(r rune) rune {
			if r == '\'' || r == '’' {
				return -1
			}
			return fold(unicode.ToLower(r))
		}, text[from:to])
		units = append(units, unit{key: key, from: from, to: to})
		from = to
	}
	return units
}

// unitsOf lists the units of a transcript and when each was said.
func unitsOf(pieces []piece, fold func(rune) rune) []unit {
	all := []unit{}
	for index, p := range pieces {
		units := spans(p.text, fold)
		start, end := float64(p.start)/1000, float64(p.end)/1000
		slack := max(wordSlack, min(segmentSlackLimit, (end-start)/2))
		if end-start > untimedSeconds {
			slack = math.Inf(1)
		}
		for i := range units {
			units[i].piece = index
			units[i].at = start + (end-start)*(float64(i)+0.5)/float64(len(units))
			units[i].slack = slack
		}
		at := 0
		for _, word := range p.words {
			said := spans(word.text, fold)
			for i, heard := range said {
				// The phrase may spell a number or a name differently from its words.
				for skip := at; skip < min(at+6, len(units)); skip++ {
					if units[skip].key == heard.key {
						length := float64(word.end-word.start) / 1000
						units[skip].at = float64(word.start)/1000 + length*(float64(i)+0.5)/float64(len(said))
						units[skip].slack = wordSlack
						at = skip + 1
						break
					}
				}
			}
		}
		if end-start > untimedSeconds && at > 0 {
			placeRest(units, p.words, start, end)
		}
		all = append(all, units...)
	}
	return all
}

// placeRest finds a time for the units whose word is spelled another way: 20 for
// twenty. The words left over between the same neighbours are the ones that were
// said there. Their share of the whole phrase says nothing when it is this long.
func placeRest(units []unit, words []spokenWord, start, end float64) {
	for i := 0; i < len(units); i++ {
		if !math.IsInf(units[i].slack, 1) {
			continue
		}
		last, from, to := i, start, end
		for last+1 < len(units) && math.IsInf(units[last+1].slack, 1) {
			last++
		}
		if i > 0 {
			from = units[i-1].at
		}
		if last+1 < len(units) {
			to = units[last+1].at
		}
		rest := slices.DeleteFunc(slices.Clone(words), func(word spokenWord) bool {
			middle := float64(word.start+word.end) / 2000
			return middle <= from+0.001 || middle >= to-0.001
		})
		if len(rest) > 0 {
			from, to = float64(rest[0].start)/1000, float64(rest[len(rest)-1].end)/1000
		}
		for k := i; k <= last; k++ {
			units[k].at = from + (to-from)*(float64(k-i)+0.5)/float64(last-i+1)
			if to-from <= 2*segmentSlackLimit {
				units[k].slack = max(wordSlack, (to-from)/2)
			}
		}
		i = last
	}
}

type unitPair struct{ left, right int }

// alignEnds lines up the end of one text with the beginning of the next. Words
// at the very edge of a request are often damaged, so leaving them out is cheap.
// byTime also requires the two sides to agree on when a word was said.
func alignEnds(a, b []unit, byTime bool) (pairs []unitPair, columns, shared int) {
	const (
		match, mismatch, edge = 2.0, -1.0, -0.5
		stop, both, left, up  = 0, 1, 2, 3
	)
	width := len(b) + 1
	score := make([]float64, (len(a)+1)*width)
	step := make([]uint8, len(score))
	same := func(i, j int) bool {
		x, y := a[i-1], b[j-1]
		return x.key == y.key && (!byTime || math.Abs(x.at-y.at) <= x.slack+y.slack)
	}
	best, endI, endJ := math.Inf(-1), 0, 0
	for i := 0; i <= len(a); i++ {
		for j := 0; j < width; j++ {
			value, from := edge*float64(j), stop
			if i > 0 && j > 0 {
				gain := mismatch
				if same(i, j) {
					gain = match
				}
				if v := score[(i-1)*width+j-1] + gain; v > value {
					value, from = v, both
				}
			}
			if i > 0 && score[(i-1)*width+j]+mismatch > value {
				value, from = score[(i-1)*width+j]+mismatch, up
			}
			if j > 0 && score[i*width+j-1]+mismatch > value {
				value, from = score[i*width+j-1]+mismatch, left
			}
			score[i*width+j], step[i*width+j] = value, uint8(from)
			if total := value + edge*float64(len(a)-i); total > best {
				best, endI, endJ = total, i, j
			}
		}
	}
	i, j := endI, endJ
	for step[i*width+j] != stop {
		columns++
		switch step[i*width+j] {
		case both:
			if same(i, j) {
				pairs = append(pairs, unitPair{i - 1, j - 1})
			}
			i, j = i-1, j-1
		case up:
			i--
		default:
			j--
		}
	}
	for x, y := 0, len(pairs)-1; x < y; x, y = x+1, y-1 {
		pairs[x], pairs[y] = pairs[y], pairs[x]
	}
	return pairs, columns, len(a) - i + j
}

// joinPieces puts the transcript of the next request behind what was said just
// before. Both heard shared; the requests answer for the sides of cut, in
// seconds. used holds the labels of all speakers so far.
func joinPieces(before, after []piece, shared Range, cut float64, fold func(rune) rune, used map[string]bool) ([]piece, JoinResult) {
	if len(before) == 0 || len(after) == 0 || shared.End <= shared.Start {
		return append(before, after...), JoinApart
	}
	left, right := unitsOf(before, fold), unitsOf(after, fold)
	first, last := 0, len(right)
	for last > 0 && float64(after[right[last-1].piece].start)/1000 > shared.End+segmentSlackLimit {
		last--
	}
	timed := !anyUntimed(left) && !anyUntimed(right[:last])
	if timed {
		for first < len(left) && left[first].at+left[first].slack < shared.Start {
			first++
		}
		for last > 0 && right[last-1].at-right[last-1].slack > shared.End {
			last--
		}
	} else {
		// The average rate of a talk with long pauses is far too low here.
		reach := int(math.Ceil(fastestSpeech * (shared.End - shared.Start)))
		first, last = max(0, len(left)-reach), min(last, reach)
	}
	if first == len(left) || last == 0 {
		return append(before, after...), JoinApart
	}
	a, b := left[first:], right[:last]
	expected := speakingRate(before, left, after, right) * (shared.End - shared.Start)
	agree := func(byTime bool) []unitPair {
		pairs, columns, overlap := alignEnds(a, b, byTime)
		enough := len(pairs) >= joinMinPairs && float64(len(pairs)) >= joinMinShare*float64(columns)
		if !byTime {
			// Text alone needs one word more, and a plausible length. Pauses
			// make that hard to tell, but texts that agree throughout need none.
			enough = enough && len(pairs) > joinMinPairs &&
				(timed || float64(len(pairs)) >= joinCertainShare*float64(columns) ||
					float64(overlap) >= 0.4*expected && float64(overlap) <= 1.8*expected)
		}
		if !enough {
			return nil
		}
		return pairs
	}
	var pairs []unitPair
	if timed {
		pairs = agree(true)
	}
	if pairs == nil {
		pairs = agree(false)
	}
	if pairs == nil {
		if !timed {
			return append(before, after...), JoinUncertain
		}
		return joinByTime(before, after, left, right, cut), JoinByTime
	}
	matched := map[unitPair]bool{}
	for _, pair := range pairs {
		matched[pair] = true
	}
	best, lowest := pairs[0], math.Inf(1)
	for _, pair := range pairs {
		at := (a[pair.left].at + b[pair.right].at) / 2
		away, frayed := math.Abs(at-cut), at > shared.End-frayedSeconds || at < shared.Start+frayedSeconds
		if !timed {
			away, frayed = math.Abs(float64(pair.right-(len(a)-1-pair.left)))/2, false
		}
		// A recogniser drops a word far more often than it invents one, so a
		// place that keeps more words wins, unless it is where a request begins
		// or ends and its words are unreliable.
		cost := away/10 - float64(pair.left+len(b)-pair.right)
		if frayed {
			cost += 100
		}
		if !matched[unitPair{pair.left - 1, pair.right - 1}] && !matched[unitPair{pair.left + 1, pair.right + 1}] {
			cost += 1000 // a match on its own may be a coincidence
		}
		if cost < lowest {
			best, lowest = pair, cost
		}
	}
	renameSpeakers(before, after, pairs, a, b, used)
	return splice(before, after, a[best.left], b[best.right], right[best.right+1:]), JoinMatched
}

func anyUntimed(units []unit) bool {
	for _, u := range units {
		if math.IsInf(u.slack, 1) {
			return true
		}
	}
	return false
}

// speakingRate is in units per second, from whichever transcript is longer.
func speakingRate(a []piece, left []unit, b []piece, right []unit) float64 {
	if len(right) > len(left) {
		a, left = b, right
	}
	seconds := float64(a[len(a)-1].end-a[0].start) / 1000
	return float64(len(left)) / math.Max(seconds, 1)
}

// splice keeps the first transcript through one unit and the second after its
// twin. The phrase that runs across the join becomes one phrase again, unless
// that would hide when its words were said.
func splice(before, after []piece, last, twin unit, rest []unit) []piece {
	head, tail := before[last.piece], after[twin.piece]
	goesOn := len(rest) > 0 && rest[0].piece == twin.piece
	if len(head.words) == 0 != (len(tail.words) == 0) || len(tail.words) == 0 && tail.end-head.start > untimedSeconds*1000 {
		mark := len(tail.text)
		if goesOn {
			mark = rest[0].from
		}
		kept := trimmed(head, 0, last.to)
		if strings.HasSuffix(kept.text, head.text[last.from:last.to]) {
			kept.text += strings.TrimSpace(tail.text[twin.to:mark])
		}
		result := append(slices.Clone(before[:last.piece]), kept)
		if goesOn {
			result = append(result, trimmed(tail, mark, len(tail.text)))
		}
		return append(result, after[twin.piece+1:]...)
	}
	seam := int(math.Round(last.at * 1000))
	joined := head
	joined.text = strings.TrimSpace(head.text[:last.to] + tail.text[twin.to:])
	joined.words = nil
	for _, word := range head.words {
		if (word.start+word.end)/2 <= seam+1 {
			joined.words = append(joined.words, word)
		}
	}
	joined.end = max(seam, head.start+1)
	if len(joined.words) > 0 {
		joined.end = max(joined.end, joined.words[len(joined.words)-1].end)
	}
	if goesOn {
		joined.end = max(joined.end, tail.end)
		said := int(math.Round(twin.at * 1000))
		for _, word := range tail.words {
			if (word.start+word.end)/2 > said+1 {
				joined.words = append(joined.words, word)
			}
		}
	}
	result := append(append([]piece{}, before[:last.piece]...), joined)
	return append(result, after[twin.piece+1:]...)
}

// settle makes time run forward again. Two requests place the same word a
// little differently, which would leave a phrase starting before the last ended.
// Two people may well talk at the same time.
func settle(pieces []piece) {
	clocks := map[string]int{}
	for i := range pieces {
		p := &pieces[i]
		p.start = max(p.start, clocks[p.speaker])
		at := p.start
		for j := range p.words {
			word := &p.words[j]
			word.start = max(word.start, at)
			word.end = max(word.end, word.start+1)
			at = word.end
		}
		p.end = max(p.end, at, p.start+1)
		clocks[p.speaker] = p.end
	}
}

// joinByTime gives every second to one side. A word the two sides place on
// different sides of the cut would vanish or appear twice, so the words at the
// cut are compared once more.
func joinByTime(before, after []piece, left, right []unit, cut float64) []piece {
	keep := 0
	for keep < len(left) && left[keep].at < cut {
		keep++
	}
	drop := 0
	for drop < len(right) && right[drop].at < cut {
		drop++
	}
	near := func(a, b unit) bool { return a.key == b.key && math.Abs(a.at-b.at) <= 2*wordSlack }
	switch {
	case keep > 0 && drop < len(right) && near(left[keep-1], right[drop]):
		drop++
	case keep < len(left) && drop > 0 && near(left[keep], right[drop-1]):
		keep++
	}
	result := []piece{}
	if keep > 0 {
		last := left[keep-1]
		result = append(result, before[:last.piece]...)
		result = append(result, trimmed(before[last.piece], 0, last.to))
	}
	if drop < len(right) {
		next := right[drop]
		result = append(result, trimmed(after[next.piece], next.from, len(after[next.piece].text)))
		result = append(result, after[next.piece+1:]...)
	}
	return result
}

// trimmed is the part of a phrase between two bytes, with the times of the
// words that remain.
func trimmed(p piece, from, to int) piece {
	if strings.TrimSpace(p.text[:from]) == "" && strings.IndexFunc(p.text[to:], isSpoken) < 0 {
		return p
	}
	keep := func(r rune) rune { return r }
	units := unitsOf([]piece{p}, keep)
	part := piece{text: strings.TrimSpace(p.text[from:to]), speaker: p.speaker, start: p.start, end: p.end}
	firstAt, lastAt := math.Inf(1), math.Inf(-1)
	for _, u := range units {
		if u.from >= from && u.to <= to {
			firstAt, lastAt = math.Min(firstAt, u.at), math.Max(lastAt, u.at)
		}
	}
	for _, word := range p.words {
		if middle := float64(word.start+word.end) / 2000; middle >= firstAt-0.001 && middle <= lastAt+0.001 {
			part.words = append(part.words, word)
		}
	}
	if len(part.words) > 0 {
		part.start, part.end = part.words[0].start, part.words[len(part.words)-1].end
		return part
	}
	if from > 0 && !math.IsInf(firstAt, 1) {
		part.start = int(firstAt * 1000)
	}
	if to < len(p.text) && !math.IsInf(lastAt, -1) {
		part.end = max(part.start+1, int(lastAt*1000))
	}
	return part
}

func isSpoken(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// renameSpeakers gives the speakers of the next request the labels they already
// have: every request names its speakers from the start, and the words both
// heard show who is who.
func renameSpeakers(before, after []piece, pairs []unitPair, left, right []unit, used map[string]bool) {
	votes := map[[2]string]int{}
	for _, pair := range pairs {
		known, label := before[left[pair.left].piece].speaker, after[right[pair.right].piece].speaker
		if known != "" && label != "" {
			votes[[2]string{label, known}]++
		}
	}
	if len(votes) == 0 {
		return
	}
	names, taken := map[string]string{}, map[string]bool{}
	for len(votes) > 0 {
		var top [2]string
		count := 0
		for vote, n := range votes {
			if n > count || n == count && (vote[0]+vote[1]) < top[0]+top[1] {
				top, count = vote, n
			}
		}
		delete(votes, top)
		if names[top[0]] == "" && !taken[top[1]] {
			names[top[0]], taken[top[1]] = top[1], true
		}
	}
	for i, p := range after {
		if p.speaker == "" {
			continue
		}
		if names[p.speaker] == "" {
			// Someone who was not heard at the join. A label that is already
			// somebody else's would merge two people.
			label := p.speaker
			if taken[label] {
				for n := 1; used[label] || taken[label]; n++ {
					label = strconv.Itoa(n)
				}
			}
			names[p.speaker], taken[label] = label, true
		}
		after[i].speaker = names[p.speaker]
	}
}

// JoinClips turns the transcripts of all requests into one. fold maps letters
// that count as the same, such as traditional and simplified forms.
func JoinClips(clips []Clip, transcripts [][]any, fold func(rune) rune, note func(at float64, result JoinResult)) []any {
	if fold == nil {
		fold = func(r rune) rune { return r }
	}
	all := []piece{}
	speakers := map[string]bool{}
	for i, clip := range clips {
		next := []piece{}
		for _, item := range transcripts[i] {
			if p, ok := pieceOf(item); ok {
				next = append(next, opened(p)...)
			}
		}
		if i > 0 {
			shared := Range{clip.Audio.Start, clips[i-1].Audio.End}
			near := 0
			for near < len(all) && float64(all[near].end)/1000 < shared.Start-segmentSlackLimit {
				near++
			}
			joined, result := joinPieces(slices.Clone(all[near:]), next, shared, clip.Own.Start, fold, speakers)
			if note != nil && result != JoinApart {
				note(clip.Own.Start, result)
			}
			all = all[:near]
			next = joined
		}
		all = append(all, next...)
		for _, p := range next {
			speakers[p.speaker] = true
		}
	}
	settle(all)
	segments := make([]any, len(all))
	for i, p := range all {
		segments[i] = p.segment()
	}
	return segments
}
