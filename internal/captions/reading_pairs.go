package captions

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/segmentation"
)

// Width-only pieces have no database cue ID or word-range alignment. Join
// only a complete run belonging to ONE original source. Never change a
// stored subtitle, a partial manual translation or an editor's clock.
func foldLayoutCuts(rows, cues []map[string]any) ([]map[string]any, bool) {
	if len(cues) < 2 {
		return cues, false
	}
	index := segmentIndex(rows)
	var out []map[string]any
	original := func(c map[string]any) string {
		ranges, _ := c["source_word_ranges"].([]any)
		ids, _ := c["source_segment_ids"].([]any)
		if c["id"] != nil || len(ranges) != 0 || len(ids) == 0 {
			return ""
		}
		base, _, _ := strings.Cut(stringOf(ids[0]), "~")
		for _, id := range ids {
			k, _, _ := strings.Cut(stringOf(id), "~")
			if k != base {
				return ""
			}
		}
		return base
	}
	for i := 0; i < len(cues); {
		base := original(cues[i])
		j := i + 1
		if base != "" {
			for j < len(cues) && original(cues[j]) == base {
				j++
			}
		}
		if j-i >= 2 && j-i <= 16 {
			if joined := layoutPair(rows, cues[i:j], index, base); joined != nil {
				if out == nil {
					out = make([]map[string]any, 0, len(cues))
					out = append(out, cues[:i]...)
				}
				out = append(out, joined)
				i = j
				continue
			}
		}
		if out != nil {
			out = append(out, cues[i:j]...)
		}
		i = j
	}
	if out == nil {
		return cues, false
	}
	return out, true
}

func layoutPair(rows, cues []map[string]any, index map[string]int, base string) map[string]any {
	first, ok := index[base]
	if !ok {
		return nil
	}
	a, _ := boundsOf(rows[first])
	last := first - 1
	cursor := a
	var source, translation []string
	for i, c := range cues {
		from, to := boundsOf(c)
		if from < cursor || (from-cursor > 500 && !strings.Contains(singleSourceID(c), "~")) || to <= from || (i == 0 && from != a) {
			return nil
		}
		cursor = to
		text := strings.TrimSpace(stringOf(c["text"]))
		if text == "" || len(text) > 1024 || len(segmentation.InternalSentenceBreaks(text)) > 0 || (i+1 < len(cues) && segmentation.EndsSentence(text)) {
			return nil
		}
		translation = append(translation, text)
		for _, id := range c["source_segment_ids"].([]any) {
			pos, found := index[stringOf(id)]
			if !found || pos < first || pos < last || pos > last+1 {
				return nil
			}
			if pos == last {
				continue
			}
			row := rows[pos]
			st, en := boundsOf(row)
			if en <= st || stringOf(row["speaker"]) != stringOf(rows[first]["speaker"]) {
				return nil
			}
			if pos > first {
				_, priorEnd := boundsOf(rows[pos-1])
				if st < priorEnd || st-priorEnd > 500 || segmentation.EndsSentence(source[len(source)-1]) {
					return nil
				}
			}
			s := strings.TrimSpace(stringOf(row["source_text"]))
			if s == "" || len(s) > 4096 || len(segmentation.InternalSentenceBreaks(s)) > 0 {
				return nil
			}
			source = append(source, s)
			last = pos
		}
	}
	if last < first {
		return nil
	}
	_, b := boundsOf(rows[last])
	if cursor != b || b-a > 7000 {
		return nil
	}
	merged := cueOfPieces(rows[first:last+1], a, b, JoinSourceWords(translation))
	merged["source_text"] = JoinSourceWords(source)
	return merged
}

// A second independent width split of an aligned pair can emit the same
// source twice, or a translation with no source. Keep short, indivisible
// utterances paired and let the renderer wrap within that time window.
func keepReadingPair(source, target string, start, end int64) bool {
	return start >= 0 && end > start && end-start <= 7000 && len(source) <= 4096 && len(target) <= 1024 &&
		len(segmentation.InternalSentenceBreaks(strings.ReplaceAll(source, ";", ","))) == 0 && len(segmentation.InternalSentenceBreaks(target)) == 0
}

type ReadingStats struct{ Short, Long, Fast, Total int }

func readingMS(source, target string) int64 {
	han := 0
	for _, r := range target {
		if unicode.Is(unicode.Han, r) {
			han++
		}
	}
	ms := (int64(han)*1000 + 8) / 9
	if strings.ContainsFunc(source, func(r rune) bool { return unicode.Is(unicode.Latin, r) }) {
		ms = max(ms, (int64(utf8.RuneCountInString(source))*1000+16)/17)
	}
	return ms
}

// Count once per displayed pair. Include spaces in the English reading
// budget; code embedded in a Chinese caption is not a sequence of Han glyphs.
func MeasureReading(rows, cues []map[string]any, budget SplitBudget) ReadingStats {
	rows, cues = PlaybackSplit(rows, cues, budget)
	pages, _ := PlaybackTranslations(rows, cues, budget)
	byID := segmentIndex(rows)
	stats := ReadingStats{Total: len(pages)}
	for _, page := range pages {
		from, to := boundsOf(page)
		ms := to - from
		if ms < 1000 {
			stats.Short++
		}
		target := stringOf(page["text"])
		source := stringOf(page["source_text"])
		if pos, ok := byID[singleSourceID(page)]; ok && source == "" {
			source = stringOf(rows[pos]["source_text"])
		}
		if ms > 7000 {
			stats.Long++
		}
		if readingMS(source, target) > ms {
			stats.Fast++
		}
	}
	return stats
}
