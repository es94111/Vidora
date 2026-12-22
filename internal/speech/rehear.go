package speech

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// A recogniser sometimes skips a whole passage it was given, and sometimes
// writes a sentence where nobody spoke. Neither shows in the text. Both show
// when the words are held against the sound: speech without words is listened to
// again, and words without any sound are taken out.
const (
	// spokenMarginDB is how far speech rises above its room. Breath, paper and
	// footsteps mostly stay below.
	spokenMarginDB = 15.0
	// A passage counts as unheard with this much sound in it.
	unheardSeconds = 1.5
	// Where the room is as loud as the speaker, only the length of a passage
	// without words says that something may be missing.
	wordlessSeconds = 6.0
	// wordReach is how far a word may stretch. Recognisers let the last word
	// before a passage they skipped run on to its end.
	wordReach      = 1.5
	longestHearing = 120.0
	// rehearShare and rehearMinimum bound the extra audio of one recording.
	rehearShare   = 0.2
	rehearMinimum = 120.0
	// Words are added only when both hearings agree this far.
	hearingAgreement = 0.7
	// Text is taken out only with nothing to hear around it for this long.
	silenceAround = 1.0
	soundMarginDB = 6.0
	fastestSpeech = 9.0
	// Nobody speaks this many words or characters in a second.
	impossibleSpeech = 15.0
	echoSeconds      = 30.0
	leastNewLatin    = 3
	leastNewLetter   = 4
)

// Every hearing of a passage starts and ends elsewhere, because a recogniser
// that is given the same audio again repeats its mistake. Each starts in the
// quietest moment of its reach in front of the passage: some recognisers give up
// on audio that begins in the middle of a sentence.
var hearingReach = [3][2]float64{{1, 4}, {5, 9}, {9, 14}}

// creditLine is what recognisers trained on films add at the end: the credits of
// whoever made the subtitles. Nobody says that in a talk.
var creditLine = regexp.MustCompile(`(?i)^\W*(?:字幕\s*(?:by|由|志愿者|志願者|製作|制作|提供|組|组)|(?:中文)?字幕[:：]|subtitles? by|(?:transcribed|captioned) by)|amara\.org|點點欄目|点点栏目`)

// Recognisers fill silence and music with these. They may be real at the end of
// a video, but they are no reason to add words.
var stockPhrases = []string{"thanks for watching", "thank you for watching", "subscribe", "amara.org", "字幕", "訂閱", "订阅", "點贊", "点赞", "點讚"}

// RepairReport says what a comparison with the sound changed.
type RepairReport struct {
	Restored []Range // passages that now have words
	Open     []Range // speech without words that two hearings did not settle
	Invented int     // phrases removed because nobody can have said them there
}

func (r RepairReport) empty() bool { return len(r.Restored)+len(r.Open)+r.Invented == 0 }

func piecesOf(segments []any) []piece {
	pieces := make([]piece, 0, len(segments))
	for _, item := range segments {
		if p, ok := pieceOf(item); ok {
			pieces = append(pieces, p)
		}
	}
	return pieces
}

func segmentsOf(pieces []piece) []any {
	segments := make([]any, len(pieces))
	for i, p := range pieces {
		segments[i] = p.segment()
	}
	return segments
}

// tighten moves a phrase that was given the whole length of its request to where
// somebody is heard, so that a pause at the edges does not hold its subtitle.
func tighten(sound *Loudness, clip Range, segments []any) {
	if sound == nil || len(segments) != 1 {
		return
	}
	fields, ok := segments[0].(map[string]any)
	if p, _ := pieceOf(segments[0]); !ok || len(p.words) > 0 || float64(p.end-p.start)/1000 < 0.95*(clip.End-clip.Start) {
		return
	}
	if runs := sound.above(clip.Start, clip.End, pauseMarginDB, 0.1, 0.05); len(runs) > 0 {
		fields["start_ms"], fields["end_ms"] = int(runs[0].Start*1000), int(runs[len(runs)-1].End*1000)
	}
}

// withoutInvented drops phrases that cannot have been said: subtitle credits,
// words with nothing to hear anywhere near them, and a sentence from a moment
// ago squeezed into a fraction of a second.
func withoutInvented(sound *Loudness, pieces []piece) []piece {
	distinct := sound.distinct()
	kept := make([]piece, 0, len(pieces))
	for _, p := range pieces {
		start, end := float64(p.start)/1000, float64(p.end)/1000
		silent := distinct && len(sound.above(start-silenceAround, end+silenceAround, soundMarginDB, 0.1, 0.06)) == 0
		credit := utf8.RuneCountInString(p.text) <= 60 && creditLine.MatchString(p.text)
		if !silent && !credit && !squeezedEcho(kept, p) {
			kept = append(kept, p)
		}
	}
	return kept
}

func squeezedEcho(before []piece, p piece) bool {
	words := func(p piece) string {
		keys := []string{}
		for _, u := range spans(p.text, func(r rune) rune { return r }) {
			keys = append(keys, u.key)
		}
		return strings.Join(keys, " ")
	}
	said := words(p)
	count := strings.Count(said, " ") + 1
	if count < leastNewLetter || float64(count) < impossibleSpeech*float64(p.end-p.start)/1000 {
		return false
	}
	for i := len(before) - 1; i >= 0 && float64(p.start-before[i].end)/1000 <= echoSeconds; i-- {
		if words(before[i]) == said {
			return true
		}
	}
	return false
}

// unheard lists the passages in which somebody speaks and no word was written.
// It needs word times: a phrase alone does not say where its words are.
func unheard(sound *Loudness, pieces []piece) []Range {
	distinct := sound.distinct()
	holes := []Range{}
	at := 0.0
	check := func(until float64) {
		if !distinct {
			if until-at >= wordlessSeconds {
				holes = append(holes, Range{at, until})
			}
			return
		}
		runs := sound.above(at, until, spokenMarginDB, 0.2, 0.15)
		if total(runs) >= unheardSeconds {
			holes = append(holes, Range{runs[0].Start, runs[len(runs)-1].End})
		}
	}
	for _, p := range pieces {
		if len(p.words) == 0 {
			check(float64(p.start)/1000 - wordSlack)
			at = math.Max(at, float64(p.end)/1000+wordSlack)
			continue
		}
		for _, word := range p.words {
			start, end := float64(word.start)/1000, float64(word.end)/1000
			check(start - wordSlack/2)
			at = math.Max(at, math.Min(end, start+wordReach)+wordSlack/2)
		}
	}
	check(sound.Duration())
	return holes
}

// hearing is the audio of one listen to a passage.
func (l *Loudness) hearing(hole Range, attempt int) Range {
	reach := hearingReach[attempt]
	start, end := 0.0, l.Duration()
	if from := hole.Start - reach[1]; hole.Start-reach[0] > 0 {
		start = quietestMoment(l.levels, math.Max(0, from), hole.Start-reach[0])
	}
	if after := float64(attempt + 1); hole.End+after < end {
		end = quietestMoment(l.levels, hole.End+after, math.Min(end, hole.End+after+2))
	}
	return Range{start, end}
}

// newWords cuts out of one hearing what belongs into the passage: the words
// after the last one that is known already and before the next one.
func newWords(known []unit, heard []piece, hole Range, fold func(rune) rune) ([]piece, []unit) {
	units := unitsOf(heard, fold)
	first, last := 0, len(units)
	for first < len(units) && units[first].at < hole.Start-wordSlack/2 {
		first++
	}
	for last > first && units[last-1].at > hole.End+wordSlack/2 {
		last--
	}
	next := 0
	for next < len(known) && known[next].at < (hole.Start+hole.End)/2 {
		next++
	}
	// A word at the edge that is written already must not be written twice.
	repeats := func(u, k unit) bool { return u.key == k.key && math.Abs(u.at-k.at) <= 2*wordSlack }
	for i := max(0, next-3); i < next && first < last; i++ {
		if repeats(units[first], known[i]) {
			first++
		}
	}
	for i := min(len(known), next+3) - 1; i >= next && first < last; i-- {
		if repeats(units[last-1], known[i]) {
			last--
		}
	}
	if first >= last {
		return nil, nil
	}
	pieces := []piece{}
	for index := units[first].piece; index <= units[last-1].piece; index++ {
		from, to := 0, len(heard[index].text)
		if index == units[first].piece {
			from = units[first].from
		}
		if index == units[last-1].piece && last < len(units) && units[last].piece == index {
			to = units[last-1].to
		}
		pieces = append(pieces, trimmed(heard[index], from, to))
	}
	return pieces, units[first:last]
}

// agreement is the share of words two hearings have in common.
func agreement(a, b []unit) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	row := make([]int, len(b)+1)
	for _, x := range a {
		diagonal := 0
		for j, y := range b {
			above := row[j+1]
			if x.key == y.key {
				row[j+1] = diagonal + 1
			} else {
				row[j+1] = max(above, row[j])
			}
			diagonal = above
		}
	}
	return float64(row[len(b)]) / float64(max(len(a), len(b)))
}

// believable rejects what a recogniser writes over music and noise.
func believable(pieces []piece, units []unit, sound float64) bool {
	least := leastNewLatin
	letters := 0
	for _, u := range units {
		if singleUnit([]rune(u.key)[0]) {
			letters++
		}
	}
	if letters*2 > len(units) {
		least = leastNewLetter
	}
	if len(units) < least || float64(len(units)) > fastestSpeech*sound+2 {
		return false
	}
	for _, p := range pieces {
		text := strings.ToLower(p.text)
		if slices.ContainsFunc(stockPhrases, func(phrase string) bool { return strings.Contains(text, phrase) }) {
			return false
		}
	}
	return true
}

// Repair compares a transcript with its recording. listen transcribes one span
// and may fail; the transcript then simply stays as it is.
func Repair(sound *Loudness, segments []any, fold func(rune) rune, listen func([]Range) [][]any) ([]any, RepairReport) {
	report := RepairReport{}
	if sound == nil {
		return segments, report
	}
	if fold == nil {
		fold = func(r rune) rune { return r }
	}
	all := piecesOf(segments)
	pieces := withoutInvented(sound, all)
	report.Invented = len(all) - len(pieces)
	holes := unheard(sound, pieces)
	if listen != nil && len(holes) > 0 {
		pieces = fill(sound, pieces, holes, fold, listen, &report)
	} else {
		report.Open = holes
	}
	if report.empty() {
		return segments, report
	}
	settle(pieces)
	return segmentsOf(pieces), report
}

// makeRoom opens a phrase that runs across a passage: its last word may have
// been stretched over it, or the phrase goes on behind it.
func makeRoom(pieces []piece, hole Range) []piece {
	middle := (hole.Start + hole.End) / 2
	result := make([]piece, 0, len(pieces)+1)
	for _, p := range pieces {
		if float64(p.start)/1000 >= middle || float64(p.end)/1000 <= hole.Start || len(p.words) == 0 {
			result = append(result, p)
			continue
		}
		units := unitsOf([]piece{p}, func(r rune) rune { return r })
		split := 0
		for split < len(units) && units[split].at < middle {
			split++
		}
		if split > 0 {
			head := trimmed(p, 0, units[split-1].to)
			if split == len(units) {
				head = p // keeps the closing punctuation
				head.words = slices.Clone(p.words)
			}
			head.end = min(head.end, max(head.start+1, int(hole.Start*1000)))
			for i := range head.words {
				head.words[i].end = min(head.words[i].end, max(head.words[i].start+1, head.end))
			}
			result = append(result, head)
		}
		if split < len(units) {
			result = append(result, trimmed(p, units[split].from, len(p.text)))
		}
	}
	return result
}

func fill(sound *Loudness, pieces []piece, holes []Range, fold func(rune) rune, listen func([]Range) [][]any, report *RepairReport) []piece {
	type answer struct {
		pieces []piece
		units  []unit
	}
	known := unitsOf(pieces, fold)
	heard := map[Range][]answer{}
	budget := math.Max(rehearMinimum, rehearShare*sound.Duration())
	ask := func(holes []Range, attempts ...int) []Range {
		spans, asked := []Range{}, []Range{}
		for _, hole := range holes {
			listens := []Range{}
			for _, attempt := range attempts {
				listens = append(listens, sound.hearing(hole, attempt))
			}
			if cost := total(listens); cost <= budget && hole.End-hole.Start <= longestHearing {
				budget -= cost
				spans, asked = append(spans, listens...), append(asked, hole)
			}
		}
		if len(asked) == 0 {
			return nil
		}
		answers := listen(spans)
		for i, hole := range asked {
			for j := range attempts {
				found, units := newWords(known, piecesOf(answers[i*len(attempts)+j]), hole, fold)
				heard[hole] = append(heard[hole], answer{found, units})
			}
		}
		return asked
	}
	// agreed is the first hearing that another one confirms.
	agreed := func(hole Range) []piece {
		sounding := hole.End - hole.Start
		if sound.distinct() {
			sounding = total(sound.above(hole.Start, hole.End, spokenMarginDB, 0.2, 0.15))
		}
		for i, one := range heard[hole] {
			for _, other := range heard[hole][i+1:] {
				if agreement(one.units, other.units) >= hearingAgreement && believable(one.pieces, one.units, sounding) {
					return one.pieces
				}
			}
		}
		return nil
	}
	// The longest passages miss the most words.
	order := slices.Clone(holes)
	slices.SortStableFunc(order, func(a, b Range) int { return int(1000 * ((b.End - b.Start) - (a.End - a.Start))) })
	split := slices.DeleteFunc(ask(order, 0, 1), func(hole Range) bool {
		return agreed(hole) != nil || !slices.ContainsFunc(heard[hole], func(a answer) bool { return len(a.units) > 0 })
	})
	ask(split, 2)
	for _, hole := range holes {
		found := agreed(hole)
		if found == nil {
			report.Open = append(report.Open, hole)
			continue
		}
		report.Restored = append(report.Restored, hole)
		pieces = append(makeRoom(pieces, hole), found...)
	}
	slices.SortStableFunc(pieces, func(a, b piece) int { return a.start - b.start })
	return pieces
}
