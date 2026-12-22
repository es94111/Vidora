package ai

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Small models sometimes put the meaning of one row into its neighbour: the
// next sentence appears twice, or every following row moves up by one. All ids
// come back, so only the content shows it. Two signs need no dictionary:
//
//   - Two neighbouring translations share half of their character pairs although
//     the two sources do not resemble each other.
//   - The rest of the talk shows how a word is translated there. A row that has
//     none of its own known words but several of its neighbour's is shifted.
//
// On 9,000 sentence pairs of human TED translations these signs mark about 5 of
// 1,000 rows. Therefore a finding only asks for a second translation; it never
// removes text.

const (
	issueRepeated = "跨段重複"
	issueShifted  = "前後錯位"
	issueWording  = "固定譯法"
)

// alignment holds what one track says row by row. A row without a translation
// has no text and is never a finding.
type alignment struct {
	sources, texts []string
	terms          []GlossaryTerm
	words, pairs   []map[string]bool
	wordRows       map[string][]int
	pairRows       map[string]int
	// usual lists the pairs that stand beside a word in at least half of its
	// other rows, before the rows around the tested one are taken out.
	usual map[string][]string
}

type misplacement struct {
	row, other int // other is -1 when only the row itself is concerned
	issue      string
}

var latinWord = regexp.MustCompile(`\p{Latin}+`)

// wordStem folds the common English endings, so "seeds" and "seed" agree.
func wordStem(word string) string {
	word = strings.ToLower(word)
	for _, ending := range []string{"ing", "ed", "es", "s"} {
		if base, found := strings.CutSuffix(word, ending); found && len(base) >= 3 {
			word = base
			break
		}
	}
	if len(word) > 3 {
		word = strings.TrimSuffix(word, "e")
	}
	return word
}

func characterPairs(text string) map[string]bool {
	runes := []rune(speechKey(text))
	pairs := make(map[string]bool, len(runes))
	for i := 0; i+1 < len(runes); i++ {
		pairs[string(runes[i:i+2])] = true
	}
	return pairs
}

// overlap is the share of part that also occurs in whole.
func overlap(whole, part map[string]bool) float64 {
	shared := 0
	for item := range part {
		if whole[item] {
			shared++
		}
	}
	return float64(shared) / float64(max(1, len(part)))
}

func newAlignment(rows, drafts []map[string]any, terms ...GlossaryTerm) *alignment {
	texts := make(map[int]string, len(drafts))
	for _, draft := range drafts {
		texts[intOf(draft["id"])] = textOf(draft["text"])
	}
	a := &alignment{terms: terms, wordRows: map[string][]int{}, pairRows: map[string]int{}, usual: map[string][]string{}}
	for i, row := range rows {
		source, text := textOf(row["source_text"]), ""
		// Word-aligned fragments cannot be replaced by a whole sentence.
		if len(mapList(row["word_timings"])) == 0 || row[TranslationContextKey] != nil {
			text = texts[intOf(row["id"])]
		}
		words := map[string]bool{}
		for _, word := range latinWord.FindAllString(source, -1) {
			if len(word) >= 3 {
				words[wordStem(word)] = true
			}
		}
		a.sources, a.texts = append(a.sources, source), append(a.texts, text)
		a.words, a.pairs = append(a.words, words), append(a.pairs, characterPairs(text))
		if text == "" {
			continue
		}
		for word := range words {
			a.wordRows[word] = append(a.wordRows[word], i)
		}
		for pair := range a.pairs[i] {
			a.pairRows[pair]++
		}
	}
	for word, rows := range a.wordRows {
		counts := map[string]int{}
		for _, row := range rows {
			for pair := range a.pairs[row] {
				counts[pair]++
			}
		}
		for pair, count := range counts {
			if count >= 2 && 2*count >= len(rows)-3 {
				a.usual[word] = append(a.usual[word], pair)
			}
		}
	}
	return a
}

// sameSpeech reports whether two sources resemble each other, so that similar
// translations are expected.
func (a *alignment) sameSpeech(i, j int) bool {
	units := func(text string) map[string]bool {
		words := map[string]bool{}
		for _, word := range latinWord.FindAllString(text, -1) {
			words[strings.ToLower(word)] = true
		}
		if len(words) == 0 {
			return characterPairs(text)
		}
		return words
	}
	left, right := units(a.sources[i]), units(a.sources[j])
	return max(overlap(left, right), overlap(right, left)) >= 0.5
}

func hanCount(text string) int {
	count := 0
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			count++
		}
	}
	return count
}

// repeats reports whether row i says what row j says as well.
func (a *alignment) repeats(i, j int) bool {
	return j >= 0 && j < len(a.texts) && hanCount(a.texts[j]) >= 6 && overlap(a.pairs[i], a.pairs[j]) >= 0.5 && !a.sameSpeech(i, j)
}

// evidence counts the words that only the source of row from has, among those
// whose translation the talk shows elsewhere, and how many of them row i uses.
func (a *alignment) evidence(i, from, without int) (used, known int) {
	near := func(rows []int) (count int) {
		for _, row := range rows {
			if row >= i-1 && row <= i+1 {
				count++
			}
		}
		return count
	}
	for word := range a.words[from] {
		if a.words[without][word] {
			continue
		}
		rows := a.wordRows[word]
		others := len(rows) - near(rows)
		if others < 2 {
			continue
		}
		shown, spoken := false, false
		for _, pair := range a.usual[word] {
			together, all := 0, a.pairRows[pair]
			for _, row := range rows {
				if a.pairs[row][pair] {
					together++
				}
			}
			for row := max(0, i-1); row <= min(len(a.pairs)-1, i+1); row++ {
				if a.pairs[row][pair] {
					all--
					if a.words[row][word] {
						together--
					}
				}
			}
			if together >= 2 && 2*together >= others && 2*together >= all {
				shown, spoken = true, spoken || a.pairs[i][pair]
			}
		}
		if shown {
			known++
		}
		if spoken {
			used++
		}
	}
	return used, known
}

func (a *alignment) shifted(i, j int) bool {
	if j < 0 || j >= len(a.texts) || a.texts[i] == "" {
		return false
	}
	theirs, _ := a.evidence(i, j, i)
	if theirs < 2 {
		return false
	}
	own, known := a.evidence(i, i, j)
	return own == 0 && known > 0
}

// has repeats one finding on the present texts.
func (a *alignment) has(found misplacement) bool {
	switch found.issue {
	case issueRepeated:
		return a.repeats(found.row, found.other) || a.repeats(found.other, found.row)
	case issueShifted:
		return a.shifted(found.row, found.other)
	}
	return missesWording(a.sources[found.row], a.texts[found.row], a.terms)
}

// misplaced lists the findings in speaking order. Of two rows that say the same
// the one that contains the other comes first: it most likely has the excess.
func (a *alignment) misplaced() []misplacement {
	var found []misplacement
	for i, text := range a.texts {
		if text == "" {
			continue
		}
		for _, j := range []int{i - 1, i + 1} {
			if a.shifted(i, j) {
				found = append(found, misplacement{i, j, issueShifted})
			}
		}
		if missesWording(a.sources[i], text, a.terms) {
			found = append(found, misplacement{i, -1, issueWording})
		}
		switch next := i + 1; {
		case a.repeats(i, next):
			found = append(found, misplacement{i, next, issueRepeated}, misplacement{next, i, issueRepeated})
		case next < len(a.texts) && a.repeats(next, i):
			found = append(found, misplacement{next, i, issueRepeated}, misplacement{i, next, issueRepeated})
		}
	}
	return found
}

// RepairStats counts rows, not findings.
type RepairStats struct {
	Flagged, Repaired int
	Reasons           map[string]int
}

// RepairTranslations translates every misplaced row again on its own, where no
// neighbour can leak in, and keeps the new text only if that removes the
// finding and passes the usual checks. One right answer can uncover the next
// wrong row of a shifted run, so the search starts over after each of them.
// Rows that were already misplaced with the same text in earlier have had their
// second translation and are not asked for again.
func RepairTranslations(complete CompleteFunc, rows, earlier, drafts []map[string]any, terms []GlossaryTerm, limit int) ([]map[string]any, RepairStats, error) {
	stats := RepairStats{Reasons: map[string]int{}}
	out := slices.Clone(drafts)
	position := make(map[int]int, len(out))
	for i, draft := range out {
		position[intOf(draft["id"])] = i
	}
	tried := map[int]bool{}
	if past := newAlignment(rows, earlier, terms...); len(earlier) > 0 {
		present := newAlignment(rows, drafts)
		for _, item := range past.misplaced() {
			tried[item.row] = past.texts[item.row] == present.texts[item.row]
		}
	}
	for calls := 0; calls < limit; calls++ {
		track := newAlignment(rows, out, terms...)
		found := track.misplaced()
		next := slices.IndexFunc(found, func(item misplacement) bool { return !tried[item.row] })
		if next < 0 {
			break
		}
		item := found[next]
		tried[item.row] = true
		stats.Flagged++
		stats.Reasons[item.issue]++
		row := maps.Clone(rows[item.row])
		row[TranslationContextKey] = map[string]string{}
		reply, err := TranslateCueBatchOnce(complete, []map[string]any{row}, terms, "", true)
		if err != nil && TranslationFailureReason(err) != formatFailure {
			return out, stats, err
		}
		if len(reply) == 0 {
			continue
		}
		text, prior := textOf(reply[0]["text"]), track.texts[item.row]
		if text == "" || TranslationCueIssue(row, prior, text, terms) != "" || losesWording(track.sources[item.row], prior, text, terms) {
			continue
		}
		at := position[intOf(row["id"])]
		before := out[at]
		out[at] = reply[0]
		if newAlignment(rows, out, terms...).has(item) {
			out[at] = before
			continue
		}
		stats.Repaired++
	}
	return out, stats, nil
}
