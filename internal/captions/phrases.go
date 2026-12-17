package captions

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/textlayout"
)

// A timeline gets a single allowance, shared across groups and recursive
// retries. Charge scanned bytes plus a fixed cost per row/cut comparison.
// This allows thousands of ordinary clauses but bounds dense punctuation
// to at most 65,536 comparisons, even when no candidate is usable.
const (
	maxPaginationWork = 2 << 20
	rowComparisonCost = 32
	maxCutAttempts    = 64
)

type paginationWork struct {
	remaining int
}

func newPaginationWork() *paginationWork {
	return &paginationWork{remaining: maxPaginationWork}
}

func (work *paginationWork) spend(cost int) bool {
	if cost > work.remaining {
		work.remaining = 0
		return false
	}
	work.remaining -= cost
	return true
}

// A translated sentence can span several short English STT rows. When both
// languages fit, keep the thought intact. Otherwise pair a Chinese clause
// break with a real source timestamp instead of independently cutting two
// texts and intersecting their estimated times.
func (work *paginationWork) phrasePages(rows []map[string]any, cue map[string]any, budget SplitBudget) ([]map[string]any, []map[string]any) {
	text := stringOf(cue["text"])
	if len(rows) < 2 || len(rows) > 24 || len(text) > 1024 || !work.spend(len(text)+len(rows)) || !utf8.ValidString(text) {
		return nil, nil
	}
	text = strings.TrimSpace(text)
	start, end := boundsOf(cue)
	if !textlayout.LooksChinese(text) {
		return nil, nil
	}
	words := make([]string, len(rows))
	weakEnd := make([]bool, len(rows))
	widths := make([]int, len(rows)+1)
	for i, row := range rows {
		if i > 0 {
			from, _ := boundsOf(row)
			_, previousEnd := boundsOf(rows[i-1])
			if from-previousEnd > 500 || stringOf(row["speaker"]) != stringOf(rows[i-1]["speaker"]) {
				return nil, nil
			}
		}
		source := stringOf(row["source_text"])
		if len(source) > 4096 || !work.spend(len(source)) {
			return nil, nil
		}
		words[i] = strings.TrimSpace(source)
		weakEnd[i] = segmentation.WeakEnglishEnding(words[i])
		if textlayout.LooksChinese(words[i]) || len(segmentation.InternalSentenceBreaks(words[i])) > 0 ||
			(i+1 < len(rows) && segmentation.EndsSentence(words[i])) {
			return nil, nil
		}
		widths[i+1] = widths[i] + segmentation.DisplayWidth(words[i])
	}
	// One extra source line is preferable to separating a short translation
	// from its noun or unit. ASS and the player still wrap to the chosen style.
	maxSource := 2 * budgetWidth(budget.SourceWidth)
	maxTarget := budget.translation() * 135 / 100
	type cut struct {
		row, offset int
		timeMS      int64
		score       float64
	}
	// Bound retries even on malformed input with many possible cuts.
	remainingCutAttempts := maxCutAttempts
	var parts, translations []map[string]any
	var appendPhrasePages func(int, int, int64, int64, string) bool
	appendPhrasePages = func(first, last int, from, to int64, phrase string) bool {
		if !work.spend(len(phrase)) {
			return false
		}
		targetWidth := segmentation.DisplayWidth(phrase)
		sourceWidth := widths[last] - widths[first]
		breaks := segmentation.InternalSentenceBreaks(phrase)
		fits := (targetWidth <= maxTarget && sourceWidth <= maxSource) ||
			(targetWidth <= budget.translation()*5/3 && sourceWidth <= maxSource*6/5 &&
				!strings.ContainsAny(phrase, "，："))
		if fits && len(breaks) == 0 && to-from <= segmentation.DefaultMaxSeconds*1000 {
			row := cloneMap(rows[first])
			row["start_ms"], row["end_ms"] = from, to
			row["source_text"], row["translated_text"] = JoinSourceWords(words[first:last]), phrase
			delete(row, "word_timings")
			page := cueOfPieces(rows[first:last], from, to, phrase)
			page["source_text"] = row["source_text"]
			parts, translations = append(parts, row), append(translations, page)
			return true
		}
		// Each complete sentence needs at least one source row.
		if last-first < 2 || len(breaks) >= last-first || remainingCutAttempts == 0 {
			return false
		}
		// Keep only the best cuts that could still be tried. Inserting
		// after ties preserves the original stable traversal order.
		var best [maxCutAttempts]cut
		count, left, previous := 0, 0, 0
		endOffset := 0
		previousEndsClause := false
		for _, cluster := range textlayout.GraphemeClusters(phrase, true) {
			offset := endOffset
			endOffset += len(cluster)
			next, _ := utf8.DecodeRuneInString(cluster)
			sentenceEnd := breaks[offset]
			punctuation := sentenceEnd || previousEndsClause
			// A joiner can attach the punctuation to the preceding letter.
			lastBase, _ := utf8.DecodeLastRuneInString(strings.TrimRightFunc(cluster, func(r rune) bool {
				return r == '\u200D' || textlayout.IsSpace(r) || textlayout.IsLayoutExtend(r)
			}))
			previousEndsClause = lastBase == '，' || lastBase == '：'
			if strings.ContainsRune(lineStartForbidden, next) {
				continue
			}
			if !punctuation && !clauseStart(phrase[offset:]) {
				continue
			}
			// Each interval is measured once, not once per later prefix.
			left += segmentation.DisplayWidth(phrase[previous:offset])
			previous = offset
			if left == 0 || left == targetWidth || (!sentenceEnd && min(left, targetWidth-left) < 8) {
				continue
			}
			ratio := float64(left) / float64(targetWidth)
			if !work.spend((last - first - 1) * rowComparisonCost) {
				return false
			}
			for i := first + 1; i < last; i++ {
				t, _ := boundsOf(rows[i])
				if t-from < 1000 || to-t < 1000 {
					continue
				}
				share := float64(widths[i]-widths[first]) / float64(max(1, sourceWidth))
				elapsed := float64(t-from) / float64(to-from)
				score := math.Abs(share-ratio) + 0.4*math.Abs(0.5-ratio) + 0.35*math.Abs(elapsed-ratio)
				// Prefer real pauses that leave time for both languages. CJK
				// display units are twice the number of ideographs.
				pressure := func(en, zh int, ms int64) float64 {
					return math.Max(0, math.Max(float64(en)/17, float64(zh)/18)*1000/float64(ms)-1)
				}
				score += 0.2 * (pressure(widths[i]-widths[first], left, t-from) + pressure(widths[last]-widths[i], targetWidth-left, to-t))
				if punctuation {
					score -= 0.22
				}
				if strings.HasSuffix(words[i-1], ",") || strings.HasSuffix(words[i-1], ":") {
					score -= 0.12
				}
				if left <= maxTarget && widths[i]-widths[first] > maxSource ||
					targetWidth-left <= maxTarget && widths[last]-widths[i] > maxSource {
					score += 0.3
				}
				if weakEnd[i-1] {
					score += 0.55
				}
				if sentenceEnd {
					score -= 1
				}
				at := sort.Search(count, func(n int) bool { return best[n].score > score })
				if at < remainingCutAttempts {
					count = min(count+1, remainingCutAttempts)
					copy(best[at+1:count], best[at:count-1])
					best[at] = cut{i, offset, t, score}
				}
			}
		}
		before := len(parts)
		for _, c := range best[:count] {
			if remainingCutAttempts == 0 || work.remaining == 0 {
				break
			}
			remainingCutAttempts--
			if appendPhrasePages(first, c.row, from, c.timeMS, strings.TrimSpace(phrase[:c.offset])) &&
				appendPhrasePages(c.row, last, c.timeMS, to, strings.TrimSpace(phrase[c.offset:])) {
				return true
			}
			parts, translations = parts[:before], translations[:before]
		}
		return false
	}
	if !appendPhrasePages(0, len(rows), start, end, text) {
		return nil, nil
	}
	return parts, translations
}

// Prefer a new clause to a break inside a noun, name or quantity.
func clauseStart(text string) bool {
	for _, start := range []string{"因為", "所以", "雖然", "但是", "不過", "然而", "而是", "而且", "如果", "接著", "然後", "同時", "其實", "只是", "才能", "就能", "為了", "也就是", "例如", "還是", "反而", "因此"} {
		if strings.HasPrefix(text, start) {
			return true
		}
	}
	return false
}

// PlaybackTranslations keeps the original source timeline for the editor
// and original-only playback. The first page retains the stored cue ID.
// Later pages have negative display-only IDs, distinct from database IDs.
func PlaybackTranslations(rows, cues []map[string]any, budget SplitBudget) ([]map[string]any, bool) {
	// Group against original boundaries before extending standalone cues.
	cues, folded := foldLayoutCuts(rows, cues)
	groups := presentationGroups(rows, cues, &budget)
	cues, held := holdShortLines(rows, cues, false)
	if len(groups) == 0 {
		return cues, held || folded
	}
	out := make([]map[string]any, 0, len(cues))
	next := 0
	paged := held || folded
	for _, group := range groups {
		out = append(out, cues[next:group.CueIndex]...)
		next = group.CueIndex + 1
		cue := cues[group.CueIndex]
		pages := group.translations
		if group.joined {
			next++
		}
		if len(pages) < 2 && !group.joined {
			copy := cloneMap(cue)
			copy["source_text"] = group.SourceText
			out = append(out, copy)
			continue
		}
		paged = true
		for i, page := range pages {
			page["id"] = cue["id"]
			if i > 0 {
				page["id"] = -len(out)
			}
			out = append(out, page)
		}
	}
	out = append(out, cues[next:]...)
	if paged {
		for i, cue := range out {
			out[i] = cloneMap(cue)
			out[i]["ordinal"] = i
		}
	}
	return out, paged
}
