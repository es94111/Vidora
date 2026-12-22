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
	rehearMinimum = 600.0
	// Words are added only when both hearings agree this far.
	hearingAgreement = 0.7
	// Text is taken out only with nothing to hear around it for this long.
	silenceAround = 1.0
	soundMarginDB = 6.0
	fastestSpeech = 9.0
	shortestWord  = 0.1
	// Nobody speaks this many words or characters in a second.
	impossibleSpeech = 15.0
	echoSeconds      = 30.0
	leastNewLatin    = 3
	leastNewLetter   = 4
)

// Every hearing of a passage starts and ends elsewhere, because a recogniser
// that is given the same audio again repeats its mistake. Each edge lies in the
// quietest moment between two distances from the passage: some recognisers give
// up on audio that begins in the middle of a sentence. Requests that have to be
// shorter than roomyLimit get less context.
var hearings = [3]struct{ before, after Range }{
	{Range{1, 4}, Range{1, 3}},
	{Range{5, 9}, Range{2, 4}},
	{Range{9, 14}, Range{3, 5}},
}

const roomyLimit = 60.0

// creditLine is what recognisers trained on films add at the end: the credits of
// whoever made the subtitles. The whole phrase has to be one, because a talk may
// be about subtitles.
var creditLine = regexp.MustCompile(`(?i)^[\s\p{P}]*(?:` + strings.Join([]string{
	`(?:中文)?字幕\s*(?:by\s*|[:：]).{1,20}`,
	`(?:中文)?字幕\s*(?:志愿者|志願者|製作|制作|提供)\s*(?:[:：].{1,20}|\s\p{Han}{2,4})`,
	`(?:中文)?字幕由.{1,20}(?:社區|社群|社区|字幕組|字幕组)\s*提供`,
	`由.{1,20}(?:社區|社群|社区)\s*提供的?字幕`,
	`.{0,30}(?:點點欄目|点点栏目)`,
	`(?:subtitles|captions|captioned|transcribed|transcription|transcripts?) by (?:the )?(?:amara\.org.{0,20}|https?://\S+|castingwords|steamteamextra|dimatorzok)`,
}, "|") + `)[\s\p{P}]*$`)

// Recognisers fill silence and music with these. They may be real at the end of
// a video, but a short phrase with one of them is no reason to add words.
var stockPhrases = []string{"thanks for watching", "thank you for watching", "subscribe", "訂閱", "订阅", "點贊", "点赞", "點讚"}

const stockPhraseRunes = 40

// RepairReport says what a comparison with the sound changed.
type RepairReport struct {
	Restored []Range // passages that now have words
	Open     []Range // speech without words that two hearings did not settle
	Invented []Range // phrases removed because nobody can have said them there
}

func (r RepairReport) empty() bool { return len(r.Restored)+len(r.Open)+len(r.Invented) == 0 }

// passage is speech without words. A long one is heard in parts, and each part
// answers for the words between from and to only.
type passage struct {
	Range
	from, to float64
}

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
// somebody is heard, so that a pause at the edges does not hold its subtitle. It
// reports whether the segments are such a phrase.
func tighten(sound *Loudness, clip Range, segments []any) bool {
	if len(segments) != 1 {
		return false
	}
	fields, ok := segments[0].(map[string]any)
	if p, _ := pieceOf(segments[0]); !ok || len(p.words) > 0 || float64(p.end-p.start)/1000 < 0.95*(clip.End-clip.Start) {
		return false
	}
	if sound == nil {
		return true
	}
	if runs := sound.above(clip.Start, clip.End, pauseMarginDB, 0.2, 0.15); len(runs) > 0 {
		fields["start_ms"], fields["end_ms"] = int(runs[0].Start*1000), int(runs[len(runs)-1].End*1000)
	}
	return true
}

// speaks reports whether somebody clearly talks within a span.
func (l *Loudness) speaks(span Range) bool {
	return l != nil && total(l.above(span.Start, span.End, spokenMarginDB, 0.2, 0.15)) >= unheardSeconds
}

// withoutInvented drops phrases that cannot have been said: subtitle credits,
// words with nothing to hear anywhere near them, and a sentence from a moment
// ago squeezed into a fraction of a second.
func withoutInvented(sound *Loudness, pieces []piece) (kept []piece, removed []Range) {
	for _, p := range pieces {
		start, end := float64(p.start)/1000, float64(p.end)/1000
		silent := sound.distinct && len(sound.above(start-silenceAround, end+silenceAround, soundMarginDB, 0.1, 0.06)) == 0
		if silent || creditLine.MatchString(p.text) || squeezedEcho(kept, p) {
			removed = append(removed, Range{start, end})
		} else {
			kept = append(kept, p)
		}
	}
	return kept, removed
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
	holes := []Range{}
	at := 0.0
	check := func(until float64) {
		if !sound.distinct {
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

// hearing is the audio of one listen to a passage. scale shrinks its context.
func (l *Loudness) hearing(p passage, attempt int, scale float64) Range {
	context := hearings[attempt]
	heard := Range{0, l.Duration()}
	if nearest := p.Start - context.before.Start*scale; nearest > 0 {
		heard.Start = quietestMoment(l.levels, math.Max(0, p.Start-context.before.End*scale), nearest)
	}
	if nearest := p.End + context.after.Start*scale; nearest < heard.End {
		heard.End = quietestMoment(l.levels, nearest, math.Min(heard.End, p.End+context.after.End*scale))
	}
	return heard
}

// passages cuts holes that are too long for one request at quiet moments.
func (l *Loudness) passages(holes []Range, longest float64) []passage {
	parts := []passage{}
	for _, hole := range holes {
		from := math.Inf(-1)
		for _, clip := range planSpan(l.levels, hole, longest) {
			parts = append(parts, passage{clip.Own, from, clip.Own.End})
			from = clip.Own.End
		}
		parts[len(parts)-1].to = math.Inf(1)
	}
	return parts
}

// pairNear finds two known words side by side, close to when they were said.
func pairNear(units []unit, one, two unit) int {
	found, nearest := -1, one.slack+wordSlack
	for i := 0; i+1 < len(units); i++ {
		if away := math.Abs(units[i].at - one.at); units[i].key == one.key && units[i+1].key == two.key &&
			away <= math.Min(nearest, segmentSlackLimit) {
			found, nearest = i, away
		}
	}
	return found
}

// newWords cuts out of one hearing what belongs into the passage: the words
// between the two that are known already.
func newWords(known []unit, heard []piece, hole passage, fold func(rune) rune) ([]piece, []unit) {
	units := unitsOf(heard, fold)
	next := 0
	for next < len(known) && known[next].at < (hole.Start+hole.End)/2 {
		next++
	}
	from, to := hole.Start-wordSlack/2, hole.End+wordSlack/2
	if next > 0 {
		from = math.Min(from, known[next-1].at+shortestWord)
	}
	if next < len(known) {
		to = math.Max(to, known[next].at-shortestWord)
	}
	from, to = math.Max(from, hole.from), math.Min(to, hole.to)
	first, last := 0, len(units)
	for first < len(units) && units[first].at <= from {
		first++
	}
	for last > first && units[last-1].at >= to {
		last--
	}
	// Two known words in a row show the edge better than any clock.
	if math.IsInf(hole.from, -1) && next > 1 {
		if at := pairNear(units, known[next-2], known[next-1]); at >= 0 {
			first = at + 2
		}
	}
	if math.IsInf(hole.to, 1) && next+1 < len(known) {
		if at := pairNear(units, known[next], known[next+1]); at >= 0 {
			last = at
		}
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
		if creditLine.MatchString(text) || utf8.RuneCountInString(text) <= stockPhraseRunes &&
			slices.ContainsFunc(stockPhrases, func(phrase string) bool { return strings.Contains(text, phrase) }) {
			return false
		}
	}
	return true
}

// Repair compares a transcript with its recording. listen transcribes spans of
// at most limit seconds and may fail; the transcript then simply stays as it is.
func Repair(sound *Loudness, limit float64, segments []any, fold func(rune) rune, listen func([]Range) [][]any) ([]any, RepairReport) {
	report := RepairReport{}
	if sound == nil {
		return segments, report
	}
	if fold == nil {
		fold = func(r rune) rune { return r }
	}
	pieces, invented := withoutInvented(sound, piecesOf(segments))
	report.Invented = invented
	holes := unheard(sound, pieces)
	if listen != nil && len(holes) > 0 {
		pieces = fill(sound, limit, pieces, holes, fold, listen, &report)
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

// speakerAt is who talks on both sides of a passage, or nobody if that is not
// one person: the labels of another request mean nothing here.
func speakerAt(pieces []piece, hole Range) string {
	next := slices.IndexFunc(pieces, func(p piece) bool { return float64(p.start)/1000 >= (hole.Start+hole.End)/2 })
	switch {
	case next == 0:
		return pieces[0].speaker
	case next < 0 && len(pieces) > 0:
		return pieces[len(pieces)-1].speaker
	case next > 0 && pieces[next-1].speaker == pieces[next].speaker:
		return pieces[next].speaker
	}
	return ""
}

func fill(sound *Loudness, limit float64, pieces []piece, holes []Range, fold func(rune) rune, listen func([]Range) [][]any, report *RepairReport) []piece {
	type answer struct {
		pieces []piece
		units  []unit
	}
	scale := math.Min(1, limit/roomyLimit)
	widest := hearings[len(hearings)-1]
	parts := sound.passages(holes, math.Min(limit, longestHearing)-scale*(widest.before.End+widest.after.End))
	known := unitsOf(pieces, fold)
	heard := map[passage][]answer{}
	budget := math.Max(rehearMinimum, rehearShare*sound.Duration())
	ask := func(parts []passage, attempts ...int) []passage {
		spans, asked := []Range{}, []passage{}
		for _, part := range parts {
			listens := []Range{}
			for _, attempt := range attempts {
				listens = append(listens, sound.hearing(part, attempt, scale))
			}
			if cost := total(listens); cost <= budget {
				budget -= cost
				spans, asked = append(spans, listens...), append(asked, part)
			}
		}
		if len(asked) == 0 {
			return nil
		}
		answers := listen(spans)
		for i, part := range asked {
			for j := range attempts {
				found, units := newWords(known, piecesOf(answers[i*len(attempts)+j]), part, fold)
				heard[part] = append(heard[part], answer{found, units})
			}
		}
		return asked
	}
	// agreed is the first hearing that another one confirms.
	agreed := func(part passage) []piece {
		sounding := part.End - part.Start
		if sound.distinct {
			sounding = total(sound.above(part.Start, part.End, spokenMarginDB, 0.2, 0.15))
		}
		for i, one := range heard[part] {
			for _, other := range heard[part][i+1:] {
				if agreement(one.units, other.units) >= hearingAgreement && believable(one.pieces, one.units, sounding) {
					return one.pieces
				}
			}
		}
		return nil
	}
	// The longest passages miss the most words.
	order := slices.Clone(parts)
	slices.SortStableFunc(order, func(a, b passage) int { return int(1000 * ((b.End - b.Start) - (a.End - a.Start))) })
	split := slices.DeleteFunc(ask(order, 0, 1), func(part passage) bool {
		return agreed(part) != nil || !slices.ContainsFunc(heard[part], func(a answer) bool { return len(a.units) > 0 })
	})
	ask(split, 2)
	for _, part := range parts {
		found := agreed(part)
		if found == nil {
			report.Open = append(report.Open, part.Range)
			continue
		}
		report.Restored = append(report.Restored, part.Range)
		speaker := speakerAt(pieces, part.Range)
		for i := range found {
			found[i].speaker = speaker
		}
		pieces = append(makeRoom(pieces, part.Range), found...)
		slices.SortStableFunc(pieces, func(a, b piece) int { return a.start - b.start })
	}
	return pieces
}
