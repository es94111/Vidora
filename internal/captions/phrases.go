package captions

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/textlayout"
)

// A translated sentence can span several short English STT rows. When both
// languages fit, keep the thought intact. Otherwise pair a Chinese clause
// break with a real source timestamp instead of independently cutting two
// texts and intersecting their estimated times.
func phrasePages(rows []map[string]any, cue map[string]any, budget SplitBudget) ([]map[string]any, []map[string]any) {
	text := strings.TrimSpace(stringOf(cue["text"]))
	start, end := boundsOf(cue)
	if len(rows) > 24 || len(text) > 1024 || !textlayout.LooksChinese(text) {
		return nil, nil
	}
	words := make([]string, len(rows))
	widths := make([]int, len(rows)+1)
	for i, row := range rows {
		if i > 0 {
			from, _ := boundsOf(row)
			_, previousEnd := boundsOf(rows[i-1])
			if from-previousEnd > 500 || stringOf(row["speaker"]) != stringOf(rows[i-1]["speaker"]) {
				return nil, nil
			}
		}
		words[i] = strings.TrimSpace(stringOf(row["source_text"]))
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
	remainingCutAttempts := 64
	var parts, translations []map[string]any
	var appendPhrasePages func(int, int, int64, int64, string) bool
	appendPhrasePages = func(first, last int, from, to int64, phrase string) bool {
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
		var candidates []cut
		for offset, next := range phrase {
			if strings.ContainsRune(lineStartForbidden, next) {
				continue
			}
			prefix := phrase[:offset]
			sentenceEnd := breaks[offset]
			punctuation := sentenceEnd || strings.HasSuffix(prefix, "，") || strings.HasSuffix(prefix, "：")
			if !punctuation && !clauseStart(phrase[offset:]) {
				continue
			}
			left := segmentation.DisplayWidth(phrase[:offset])
			if left == 0 || left == targetWidth || (!sentenceEnd && min(left, targetWidth-left) < 8) {
				continue
			}
			ratio := float64(left) / float64(targetWidth)
			for i := first + 1; i < last; i++ {
				t, _ := boundsOf(rows[i])
				if t-from < 850 || to-t < 850 {
					continue
				}
				share := float64(widths[i]-widths[first]) / float64(max(1, sourceWidth))
				elapsed := float64(t-from) / float64(to-from)
				score := math.Abs(share-ratio) + 0.4*math.Abs(0.5-ratio) + 0.35*math.Abs(elapsed-ratio)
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
				if sentenceEnd {
					score -= 1
				}
				candidates = append(candidates, cut{i, offset, t, score})
			}
		}
		slices.SortStableFunc(candidates, func(a, b cut) int { return cmp.Compare(a.score, b.score) })
		before := len(parts)
		for _, c := range candidates {
			if remainingCutAttempts == 0 {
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
	groups := TranslationGroups(rows, cues)
	if len(groups) == 0 {
		return cues, false
	}
	out := make([]map[string]any, 0, len(cues))
	next := 0
	paged := false
	for _, group := range groups {
		out = append(out, cues[next:group.CueIndex]...)
		next = group.CueIndex + 1
		cue := cues[group.CueIndex]
		_, pages := phrasePages(rows[group.SourceStart:group.SourceEnd], cue, budget)
		if len(pages) < 2 {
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
