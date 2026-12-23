package captions

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/textlayout"
)

// The display timeline: what the player and every translated file show. Stored
// rows and cues are never changed. Each stored cue that covers its rows
// completely is a clip whose text may be cut at a clause, beside the English
// spoken at that moment, or joined to its neighbour in the same sentence. One
// cost decides both, so a cut never leaves a cue that a merge has to repair.

const (
	maxCueMS     = 7000
	targetCueMS  = 1000
	minCueMS     = 833
	joinGapMS    = 500
	maxTailMS    = 1500 // after the last word
	maxDisplayZH = 64   // two lines of 16 full-width characters

	// Bounds on the work for one run of clips. Ordinary runs hold a few dozen
	// cuts; only malformed input reaches these.
	maxRunCuts  = 600
	maxRunClips = 24
)

// clip is one stored translation and the rows it covers.
type clip struct {
	cues        []map[string]any // as SentenceSplit left them
	first, last int              // rows, both inclusive
	start, end  int64
	pinned      bool // a person set the times
	speech      clipSpeech
	source      string
	text        string
}

// cutPoint is a possible cue boundary: the same moment in both languages.
type cutPoint struct {
	clip         int // clip that starts here or is cut here
	source, text int // byte offsets in that clip, zero at its start
	at           int64
	stop         int64 // when the words before the cut stop being shown
	cost         float64
	// Totals of the run before this point.
	sourceWidth, textWidth, sourceRunes int
	breaksBefore, breaksThrough         int
}

// displayPages lays out an already cut track. Cues without source_text keep
// showing their stored rows.
func displayPages(rows, cues []map[string]any, budget SplitBudget) []map[string]any {
	clips, loose := clipsOf(rows, cues)
	out := make([]map[string]any, 0, len(cues))
	for _, cue := range loose {
		out = append(out, trimmedCue(cue))
	}
	onsets := make([]int64, 0, len(rows)+len(loose))
	for _, items := range [][]map[string]any{rows, loose} {
		for _, item := range items {
			start, _ := boundsOf(item)
			onsets = append(onsets, start)
		}
	}
	slices.Sort(onsets)
	for from := 0; from < len(clips); {
		to := from + 1
		for to < len(clips) && to-from < maxRunClips && continues(rows, clips[to-1], clips[to]) {
			to++
		}
		out = append(out, layoutRun(rows, clips[from:to], onsets, budget)...)
		from = to
	}
	sort.SliceStable(out, func(left, right int) bool {
		return lessTiming(out[left]["start_ms"], out[right]["start_ms"])
	})
	out = sharedPages(rows, out)
	for ordinal, page := range out {
		page["ordinal"] = ordinal
		if page["id"] == nil {
			page["id"] = -ordinal - 1
		}
	}
	return out
}

// sharedPages handles two people talking at once. Every player shows one cue at
// a time, so a short overlap ends the first page and a longer one puts both
// speakers into one page, each on a line of their own.
func sharedPages(rows, pages []map[string]any) []map[string]any {
	index := segmentIndex(rows)
	source := func(page map[string]any) string {
		if text := stringOf(page["source_text"]); text != "" {
			return text
		}
		var parts []string
		ids, _ := page["source_segment_ids"].([]any)
		for _, id := range ids {
			if position, ok := index[stringOf(id)]; ok {
				parts = append(parts, strings.TrimSpace(stringOf(rows[position]["source_text"])))
			}
		}
		return JoinSourceWords(parts)
	}
	speaker := func(page map[string]any) string {
		ids, _ := page["source_segment_ids"].([]any)
		if len(ids) > 0 {
			if position, ok := index[stringOf(ids[len(ids)-1])]; ok {
				return stringOf(rows[position]["speaker"])
			}
		}
		return ""
	}
	out := make([]map[string]any, 0, len(pages))
	for _, page := range pages {
		if len(out) > 0 {
			last := out[len(out)-1]
			from, to := boundsOf(last)
			start, end := boundsOf(page)
			switch {
			case to-start < 100 || speaker(last) == speaker(page): // imported rows may overlap themselves
			case to-start <= 1000 && start-from >= minCueMS && end > to:
				last["end_ms"] = start
			default:
				ids, _ := last["source_segment_ids"].([]any)
				more, _ := page["source_segment_ids"].([]any)
				last["source_text"] = joinNonEmpty(source(last), source(page))
				last["text"] = joinNonEmpty(stringOf(last["text"]), stringOf(page["text"]))
				last["source_segment_ids"] = append(slices.Clone(ids), more...)
				last["end_ms"] = max(to, end)
				continue
			}
		}
		out = append(out, cloneMap(page))
	}
	return out
}

// clipsOf finds the translations that cover whole rows on their own. All other
// cues were aligned or divided by hand and are returned as they are.
func clipsOf(rows, cues []map[string]any) ([]clip, []map[string]any) {
	index := segmentIndex(rows)
	base := func(position int) string { return baseID(rows[position]["id"]) }
	// SentenceSplit leaves the id on the first piece of a cue only.
	var groups [][]map[string]any
	latest := map[string]int{} // the group of a row's last cue
	for _, cue := range cues {
		origin := ""
		ids, _ := cue["source_segment_ids"].([]any)
		for i, id := range ids {
			key := baseID(id)
			if i > 0 && key != origin {
				origin = ""
				break
			}
			origin = key
		}
		if group, ok := latest[origin]; ok && cue["id"] == nil && origin != "" {
			groups[group] = append(groups[group], cue)
			continue
		}
		latest[origin] = len(groups)
		groups = append(groups, []map[string]any{cue})
	}
	covering := make([]int, len(rows))
	covered := make([][]int, len(groups))
	for number, group := range groups {
		seen := map[int]bool{}
		for _, cue := range group {
			ids, _ := cue["source_segment_ids"].([]any)
			for _, id := range ids {
				if position, ok := index[stringOf(id)]; ok && !seen[position] {
					seen[position] = true
					covered[number] = append(covered[number], position)
					covering[position]++
				}
			}
		}
	}
	edited := editedRows(rows)
	var clips []clip
	var loose []map[string]any
	for number, group := range groups {
		positions := covered[number]
		slices.Sort(positions)
		complete := len(positions) > 0
		for i, position := range positions {
			start, end := boundsOf(rows[position])
			complete = complete && covering[position] == 1 && position == positions[0]+i && end > start && start >= 0
			if complete && i > 0 {
				_, before := boundsOf(rows[position-1])
				complete = start >= before
			}
		}
		if complete {
			first, last := positions[0], positions[len(positions)-1]
			complete = (first == 0 || base(first-1) != base(first)) && (last+1 == len(rows) || base(last+1) != base(last))
		}
		if complete {
			if item, ok := newClip(rows, group, positions[0], positions[len(positions)-1]); ok {
				for _, position := range positions {
					item.pinned = item.pinned || edited[base(position)]
				}
				clips = append(clips, item)
				continue
			}
		}
		loose = append(loose, group...)
	}
	return clips, loose
}

func newClip(rows, cues []map[string]any, first, last int) (clip, bool) {
	item := clip{cues: cues, first: first, last: last}
	for i, cue := range cues {
		start, end := boundsOf(cue)
		text := strings.TrimSpace(stringOf(cue["text"]))
		ranges, _ := cue["source_word_ranges"].([]any)
		if text == "" || end <= start || len(ranges) > 0 || (i > 0 && start < item.end) {
			return item, false
		}
		if i == 0 {
			item.start = start
		}
		item.end = end
		if joint, exact := cue["joint"].(string); exact {
			item.text += joint + text
		} else if i > 0 {
			item.text = JoinSourceWords([]string{item.text, text})
		} else {
			item.text = text
		}
	}
	rowStart, _ := boundsOf(rows[first])
	_, rowEnd := boundsOf(rows[last])
	if item.start < rowStart || item.end > rowEnd {
		return item, false
	}
	item.pinned = item.start != rowStart || item.end != rowEnd
	item.source, item.speech = speechOf(rows[first : last+1])
	return item, item.source != ""
}

// continues reports whether two clips are parts of one spoken sentence.
func continues(rows []map[string]any, left, right clip) bool {
	return !left.pinned && !right.pinned && right.first == left.last+1 &&
		right.start >= left.end && right.start-left.end < joinGapMS &&
		stringOf(rows[left.last]["speaker"]) == stringOf(rows[right.first]["speaker"]) &&
		!segmentation.EndsSentence(left.source) && !segmentation.EndsSentence(left.text)
}

// layoutRun picks the cuts with the lowest total cost.
func layoutRun(rows []map[string]any, clips []clip, onsets []int64, budget SplitBudget) []map[string]any {
	final := clips[len(clips)-1]
	next := int64(0) // zero: nothing follows, and a recording has no spare time
	lastRow, _ := boundsOf(rows[final.last])
	if at := sort.Search(len(onsets), func(i int) bool { return onsets[i] > lastRow }); at < len(onsets) && !final.pinned {
		next = onsets[at]
	}
	points := cutPoints(clips)
	best := make([]float64, len(points))
	from := make([]int, len(points))
	for j := 1; j < len(points); j++ {
		best[j] = math.Inf(1)
		for i := j - 1; i >= 0; i-- {
			a, b := points[i], points[j]
			if a.clip == b.clip && (a.source >= b.source || a.text >= b.text) || math.IsInf(best[i], 1) {
				continue
			}
			until := next
			if j+1 < len(points) {
				until = b.at
			}
			cost := best[i] + b.cost + pageCost(a, b, until, budget)
			if cost < best[j] {
				best[j], from[j] = cost, i
			}
			// Going further back only makes a cue longer.
			if b.at-a.at > 2*maxCueMS && !math.IsInf(best[j], 1) {
				break
			}
		}
	}
	chosen := []int{len(points) - 1}
	for chosen[0] > 0 {
		chosen = append([]int{from[chosen[0]]}, chosen...)
	}
	pages := make([]map[string]any, 0, len(chosen)-1)
	for k := 1; k < len(chosen); k++ {
		a, b := points[chosen[k-1]], points[chosen[k]]
		if b.breaksBefore > a.breaksThrough {
			// The English offers no boundary for a second sentence. The cut
			// that shares the time between the sentences is the better one.
			pages = pages[:0]
			for i, item := range clips {
				for _, cue := range item.cues {
					pages = append(pages, trimmedCue(cue))
				}
				until := next
				if i+1 < len(clips) {
					until = clips[i+1].start
				}
				if until > item.end {
					pages[len(pages)-1]["end_ms"] = sourceEnd(rows, item.last, until)
				}
			}
			return pages
		}
		until := next
		if k+1 < len(chosen) {
			until = b.at
		}
		pages = append(pages, pageBetween(rows, clips, a, b, until))
	}
	return pages
}

// cutPoints lists the possible boundaries of a run in time order, including
// both of its ends and every boundary between two clips.
func cutPoints(clips []clip) []cutPoint {
	var points []cutPoint
	total := cutPoint{}
	for number, item := range clips {
		start := total
		start.clip, start.at = number, item.start
		if number > 0 {
			start.stop = clips[number-1].end
			if segmentation.WeakEnglishEnding(clips[number-1].source) {
				start.cost = phraseCost
			}
		}
		points = append(points, start)
		inside := item.cuts(maxRunCuts)
		for i := range inside {
			inside[i].clip = number
			inside[i].sourceWidth += total.sourceWidth
			inside[i].textWidth += total.textWidth
			inside[i].sourceRunes += total.sourceRunes
			inside[i].breaksBefore += total.breaksThrough
			inside[i].breaksThrough += total.breaksThrough
		}
		points = append(points, inside...)
		total.sourceWidth += segmentation.DisplayWidth(item.source)
		total.textWidth += segmentation.DisplayWidth(item.text)
		total.sourceRunes += len([]rune(item.source)) + 1
		for _, at := range textBreaks(item.text) {
			if at.sentence {
				total.breaksThrough++
			}
		}
		total.breaksBefore = total.breaksThrough
	}
	total.clip, total.at, total.stop = len(clips), clips[len(clips)-1].end, clips[len(clips)-1].end
	return append(points, total)
}

// cuts pairs every usable break of the translation with the source words that
// have the closest share of the content.
func (item clip) cuts(limit int) []cutPoint {
	sources, targets := textBreaks(item.source), withoutFragments(item.text, textBreaks(item.text))
	if len(sources) == 0 || len(targets) == 0 {
		return nil
	}
	sourceTotal, textTotal := item.speech.width(item.source), segmentation.DisplayWidth(item.text)
	shares := make([]float64, len(sources))
	runes := make([]int, len(sources))
	widths := make([]int, len(sources))
	previous := 0
	for i, at := range sources {
		part := item.source[previous:at.offset]
		if i > 0 {
			runes[i], widths[i] = runes[i-1], widths[i-1]
			shares[i] = shares[i-1]
		}
		runes[i] += len([]rune(part))
		widths[i] += segmentation.DisplayWidth(part)
		shares[i] += float64(item.speech.width(part)) / float64(max(1, sourceTotal))
		previous = at.offset
	}
	// Rare breaks first when there are too many: sentences, then clauses.
	for _, most := range []float64{20, phraseCost, clauseCost, 0} {
		if len(targets)*breaksPerCut <= limit {
			break
		}
		targets = slices.DeleteFunc(targets, func(at textBreak) bool { return at.cost > most })
	}
	targets = targets[:min(len(targets), max(1, limit/breaksPerCut))]
	// A sentence ends beside the end of a sentence, however long that makes a
	// cue, unless the source has too few of them.
	sentences := func(items []textBreak) (count int) {
		for _, at := range items {
			if at.sentence {
				count++
			}
		}
		return count
	}
	whole := sentences(sources) >= sentences(targets)
	moments := make([]*moment, len(sources)) // measured when first needed
	var points []cutPoint
	previous, width := 0, 0
	breaks := 0
	for _, target := range targets {
		width += segmentation.DisplayWidth(item.text[previous:target.offset])
		previous = target.offset
		if width == 0 || width == textTotal {
			continue
		}
		before := breaks
		if target.sentence {
			breaks++
		}
		share := float64(width) / float64(textTotal)
		near := sort.SearchFloat64s(shares, share)
		low, high := max(0, near-12), min(len(sources), near+12)
		if target.sentence && whole {
			low, high = 0, len(sources)
		}
		var found []cutPoint
		for i := low; i < high; i++ {
			if target.sentence && whole && !sources[i].sentence {
				continue
			}
			if moments[i] == nil {
				at := item.speech.at(item.source, sources[i].offset)
				moments[i] = &at
			}
			moment := moments[i]
			if moment.start <= item.start || moment.start >= item.end {
				continue
			}
			cost := target.cost + sources[i].cost + math.Abs(shares[i]-share)*float64(textTotal)/2
			if moment.start-moment.stop >= 300 {
				cost -= 1.5
			}
			if !moment.exact {
				cost++
			}
			if target.clause && sources[i].clause {
				cost -= 1.5
			}
			if target.sentence && sources[i].sentence {
				cost -= 3
			}
			stop := moment.start
			if moment.row {
				stop = moment.stop
			}
			found = append(found, cutPoint{source: sources[i].offset, text: target.offset, at: moment.start, stop: stop, cost: cost,
				sourceWidth: widths[i], textWidth: width, sourceRunes: runes[i], breaksBefore: before, breaksThrough: breaks})
		}
		slices.SortStableFunc(found, func(a, b cutPoint) int {
			if a.cost < b.cost {
				return -1
			}
			if a.cost > b.cost {
				return 1
			}
			return 0
		})
		found = found[:min(len(found), breaksPerCut)]
		slices.SortFunc(found, func(a, b cutPoint) int { return a.source - b.source })
		points = append(points, found...)
	}
	slices.SortStableFunc(points, func(a, b cutPoint) int { return a.source - b.source })
	return points
}

const breaksPerCut = 4

// withoutFragments drops the breaks inside a clause that would leave two or
// three characters on one side: that is not a phrase of its own.
func withoutFragments(text string, breaks []textBreak) []textBreak {
	kept := breaks[:0:0]
	from := 0
	for i, at := range breaks {
		if at.cost < phraseCost {
			from = at.offset
			kept = append(kept, at)
			continue
		}
		to := len(text)
		if next := slices.IndexFunc(breaks[i:], func(later textBreak) bool { return later.cost < phraseCost }); next >= 0 {
			to = breaks[i+next].offset
		}
		least := 8
		if at.cost >= anyCost {
			least = 12 // this may be inside a word, so only a long clause earns it
		}
		if min(segmentation.DisplayWidth(text[from:at.offset]), segmentation.DisplayWidth(trimFinalMarks(text[at.offset:to]))) >= least {
			kept = append(kept, at)
		}
	}
	return kept
}

// pageCost rates one cue. A plain cue costs 4, so cutting for its own sake
// never pays; joining stored cues costs 5, so that needs a reason too.
func pageCost(a, b cutPoint, next int64, budget SplitBudget) float64 {
	shown := b.stop - a.at
	available := max(shown, min(tailLimit(b.stop, next)-a.at, maxCueMS))
	width := b.textWidth - a.textWidth
	source := b.sourceWidth - a.sourceWidth
	cost := 4.0
	if shown > maxCueMS {
		cost += 40 + float64(shown-maxCueMS)/100
	}
	joins := b.clip - a.clip
	if b.source == 0 {
		joins--
	}
	if joins > 0 {
		cost += 5 * float64(joins)
		if shown > maxCueMS || next > b.stop && shown > maxCueMS-maxTailMS {
			cost += 1000 // never joined into a long cue, nor without its tail
		}
	}
	switch {
	case available < minCueMS:
		cost += 30
	case available < targetCueMS:
		cost += 15
	}
	speed := float64(width) * 500 / float64(max(1, available))
	if speed > 9 {
		cost += 12 + 6*(speed-9)
	} else if speed > 7 {
		cost += 1.5 * (speed - 7)
	}
	if spoken := float64(b.sourceRunes-a.sourceRunes) * 1000 / float64(max(1, available)); spoken > 20 {
		cost += 1 + 0.3*(spoken-20)
	}
	line := budget.translation()
	switch {
	case width > max(maxDisplayZH, line*9/8):
		cost += 40
	case width > line*9/8:
		cost += 6 * float64((width-1)/line)
	case width > line:
		cost += 2 // up to 18 characters rather than a broken phrase
	}
	if width < 6 {
		cost += 4
	}
	if line := budgetWidth(budget.SourceWidth); source > 2*line {
		cost += 2 + 10*float64((source-1)/line-1)
	} else if source > line {
		cost += 2
	}
	return cost + 200*float64(max(0, b.breaksBefore-a.breaksThrough))
}

// pageBetween builds the cue between two chosen points.
func pageBetween(rows []map[string]any, clips []clip, a, b cutPoint, next int64) map[string]any {
	var sources, texts []string
	first, last := -1, -1
	var id any
	for number := a.clip; number < len(clips) && (number < b.clip || number == b.clip && b.source > 0); number++ {
		item := clips[number]
		sourceFrom, textFrom, sourceTo, textTo := 0, 0, len(item.source), len(item.text)
		if number == a.clip {
			sourceFrom, textFrom = a.source, a.text
		}
		if number == b.clip {
			sourceTo, textTo = b.source, b.text
		}
		if sourceFrom == 0 && id == nil {
			id = item.cues[0]["id"]
		}
		if first < 0 {
			first = item.first + item.speech.row(sourceFrom)
		}
		last = item.first + item.speech.row(sourceTo-1)
		source, text := strings.TrimSpace(item.source[sourceFrom:sourceTo]), strings.TrimSpace(item.text[textFrom:textTo])
		if len(sources) > 0 && strings.HasSuffix(sources[len(sources)-1], ",") {
			// The translator ends a cue without its comma. Inside a longer cue
			// the pause has to be visible again.
			left := texts[len(texts)-1]
			if last, _ := utf8.DecodeLastRuneInString(left); unicode.Is(unicode.Han, last) {
				texts[len(texts)-1] = left + "，"
			}
		}
		sources, texts = append(sources, source), append(texts, text)
	}
	source, text := JoinSourceWords(sources), trimFinalMarks(JoinSourceWords(texts))
	speech := b.stop
	if b.source == 0 {
		speech = clips[b.clip-1].speech.end(b.stop)
	}
	end := tailEnd(a.at, b.stop, speech, next, readingMS(source, text))
	if b.stop < next {
		// The player shows the source row that long, so its translation stays.
		end = max(end, min(sourceEnd(rows, last, next), max(b.stop, a.at+maxCueMS)))
	}
	if b.clip-a.clip == 1 && a.source == 0 && b.source == 0 && first == last {
		if only := clips[a.clip].cues; len(only) == 1 {
			page := trimmedCue(only[0])
			if end != b.stop {
				page["end_ms"], page["source_text"] = end, source
			}
			return page
		}
	}
	page := cueOfPieces(rows[first:last+1], a.at, end, text)
	page["id"], page["source_text"] = id, source
	return page
}

func trimmedCue(cue map[string]any) map[string]any {
	cue = cloneMap(cue)
	delete(cue, "joint")
	if text, ok := cue["text"].(string); ok {
		cue["text"] = trimFinalMarks(text)
	}
	return cue
}

// PlaybackTranslations keeps the original source timeline for the editor
// and original-only playback. The page where a stored cue begins retains its
// ID. Other pages have negative display-only IDs, distinct from database IDs.
func PlaybackTranslations(rows, cues []map[string]any, budget SplitBudget) ([]map[string]any, bool) {
	if len(cues) == 0 {
		return cues, false
	}
	pages := displayPages(cutTrack(rows, cues, budget))
	stored := segmentIndex(rows)
	changed := len(pages) != len(cues)
	for i, page := range pages {
		// Name the caller's rows, not the pieces cut from them.
		ids, _ := page["source_segment_ids"].([]any)
		named := make([]any, 0, len(ids))
		for _, id := range ids {
			position, known := stored[stringOf(id)]
			if !known {
				position, known = stored[baseID(id)]
			}
			if known {
				id = rows[position]["id"]
			}
			if len(named) == 0 || stringOf(named[len(named)-1]) != stringOf(id) {
				named = append(named, id)
			}
		}
		if len(ids) > 0 {
			page["source_segment_ids"] = named
		}
		if !changed {
			from, to := boundsOf(page)
			start, end := boundsOf(cues[i])
			changed = from != start || to != end || page["source_text"] != nil || page["text"] != cues[i]["text"]
		}
	}
	if !changed {
		return cues, false
	}
	return pages, true
}

// cutTrack cuts a stored track once. Pieces carry derived ids, and the cues
// rebuilt after the first of each stored cue carry none.
func cutTrack(rows, cues []map[string]any, budget SplitBudget) ([]map[string]any, []map[string]any, SplitBudget) {
	derived := func(item map[string]any) bool {
		return item["id"] == nil || strings.Contains(stringOf(item["id"]), "~")
	}
	if !slices.ContainsFunc(rows, derived) && !slices.ContainsFunc(cues, derived) {
		rows, cues = cutForDisplay(rows, cues, budget)
	}
	return rows, cues, budget
}

// cutForDisplay is SentenceSplit for a presentation copy. Every later part of a
// cue remembers what stood before it, so a clip can restore the stored text
// exactly: a space between two clauses is the only mark of their pause.
func cutForDisplay(rows, stored []map[string]any, budget SplitBudget) ([]map[string]any, []map[string]any) {
	rows, cues := SentenceSplit(rows, stored, budget)
	texts := make(map[string]string, len(stored))
	for _, cue := range stored {
		if id := cue["id"]; id != nil {
			texts[stringOf(id)] = strings.TrimSpace(stringOf(cue["text"]))
		}
	}
	rest := ""
	for _, cue := range cues {
		first := cue["id"] != nil
		if first {
			rest = texts[stringOf(cue["id"])]
		}
		text := stringOf(cue["text"])
		tail := strings.TrimLeftFunc(rest, textlayout.IsSpace)
		if !strings.HasPrefix(tail, text) {
			rest = ""
			continue
		}
		if !first {
			cue["joint"] = rest[:len(rest)-len(tail)]
		}
		rest = tail[len(text):]
	}
	return rows, cues
}

// displayTrack is displayPages for a file: every page also gets a source row
// of its own, and rows without a translation stay for the placeholder.
func displayTrack(rows, cues []map[string]any, budget SplitBudget) ([]map[string]any, []map[string]any) {
	if len(cues) == 0 {
		return rows, cues
	}
	pages := displayPages(rows, cues, budget)
	shown := map[string]bool{}
	outRows := make([]map[string]any, 0, len(rows)+len(pages))
	for number, page := range pages {
		if page["source_text"] == nil {
			continue
		}
		for _, id := range page["source_segment_ids"].([]any) {
			shown[stringOf(id)] = true
		}
		id := "page~" + strconv.Itoa(number)
		outRows = append(outRows, map[string]any{"id": id, "start_ms": page["start_ms"], "end_ms": page["end_ms"],
			"source_text": page["source_text"], "translated_text": page["text"]})
		page["source_segment_ids"] = []any{id}
	}
	for _, row := range rows {
		if row["id"] == nil || !shown[stringOf(row["id"])] {
			outRows = append(outRows, row)
		}
	}
	sort.SliceStable(outRows, func(left, right int) bool {
		return lessTiming(outRows[left]["start_ms"], outRows[right]["start_ms"])
	})
	return outRows, pages
}

// PlaybackSources keeps source IDs and onsets for seeking. Always compute
// translated pages against the unextended rows before displaying these.
func PlaybackSources(rows []map[string]any, pages ...map[string]any) ([]map[string]any, bool) {
	out, changed := rows, false
	edited := editedRows(rows)
	translated := map[string]int64{} // until when a row has its translation
	for _, page := range pages {
		_, end := boundsOf(page)
		ids, _ := page["source_segment_ids"].([]any)
		for _, id := range ids {
			translated[stringOf(id)] = max(translated[stringOf(id)], end)
		}
	}
	for i := 0; i+1 < len(rows); i++ {
		if edited[baseID(rows[i]["id"])] {
			continue
		}
		_, end := boundsOf(rows[i])
		next, _ := boundsOf(rows[i+1])
		until := rowsEnd(rows[i:i+1], next)
		if shown, ok := translated[stringOf(rows[i]["id"])]; ok {
			until = max(end, min(until, shown))
		}
		if until == end {
			continue
		}
		if !changed {
			out, changed = slices.Clone(rows), true
		}
		out[i] = cloneMap(rows[i])
		out[i]["end_ms"] = until
	}
	return out, changed
}

// editedRows finds the rows somebody corrected. The editor drops the word
// timings of a row when its times or its words change, so a row without any on
// a track that has them keeps exactly the times it was given.
func editedRows(rows []map[string]any) map[string]bool {
	timed := map[string]bool{}
	for _, row := range rows {
		if words, _ := row["word_timings"].([]any); len(words) > 0 {
			timed[baseID(row["id"])] = true
		}
	}
	edited := map[string]bool{}
	for _, row := range rows {
		if id := baseID(row["id"]); len(timed) > 0 && !timed[id] {
			edited[id] = true
		}
	}
	return edited
}

// rowsEnd is how long the pieces of one source row stay on screen before the
// next onset.
func rowsEnd(pieces []map[string]any, next int64) int64 {
	start, _ := boundsOf(pieces[0])
	_, end := boundsOf(pieces[len(pieces)-1])
	source, speech := speechOf(pieces)
	if end <= start || !strings.ContainsFunc(source, func(r rune) bool { return unicode.Is(unicode.Latin, r) || unicode.Is(unicode.Han, r) }) {
		return end
	}
	return tailEnd(start, end, speech.end(end), next, readingMS(source, ""))
}

// sourceEnd covers both players: the guest is sent the pieces of a cut row, the
// owner the whole row.
func sourceEnd(rows []map[string]any, last int, next int64) int64 {
	first := last
	for first > 0 && baseID(rows[first-1]["id"]) == baseID(rows[last]["id"]) && rows[last]["id"] != nil {
		first--
	}
	return max(rowsEnd(rows[last:last+1], next), rowsEnd(rows[first:last+1], next))
}

// baseID is the id of the stored row a piece was cut from.
func baseID(id any) string {
	base, _, _ := strings.Cut(stringOf(id), "~")
	return base
}

type ReadingStats struct{ Short, Long, FastChinese, FastEnglish, Total int }

// readingMS allows nine Chinese characters or seventeen English ones a second.
// A Latin letter or a digit inside a Chinese line is half as wide as a
// character and counts as half of one.
func readingMS(source, target string) int64 {
	return max(chineseReadingMS(target), englishReadingMS(source))
}

func chineseReadingMS(text string) int64 {
	return (int64(segmentation.DisplayWidth(text))*1000 + 17) / 18
}

func englishReadingMS(text string) int64 {
	if !strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Latin, r) }) {
		return 0
	}
	return (int64(utf8.RuneCountInString(text))*1000 + 16) / 17
}

// MeasureReading counts once per displayed pair. Spaces count in the English
// reading time.
func MeasureReading(rows, cues []map[string]any, budget SplitBudget) ReadingStats {
	rows, cues = PlaybackSplit(rows, cues, budget)
	pages, _ := PlaybackTranslations(rows, cues, budget)
	byID := segmentIndex(rows)
	stats := ReadingStats{Total: len(pages)}
	for _, page := range pages {
		from, to := boundsOf(page)
		ms := to - from
		if ms < targetCueMS {
			stats.Short++
		}
		source := stringOf(page["source_text"])
		if pos, ok := byID[singleSourceID(page)]; ok && source == "" {
			source = stringOf(rows[pos]["source_text"])
		}
		if ms > maxCueMS {
			stats.Long++
		}
		if chineseReadingMS(stringOf(page["text"])) > ms {
			stats.FastChinese++
		}
		if englishReadingMS(source) > ms {
			stats.FastEnglish++
		}
	}
	return stats
}
