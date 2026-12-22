package captions

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/textlayout"
)

// PlaybackSplit repairs the viewing copy before applying the normal display budget.
func PlaybackSplit(rows, cues []map[string]any, budget SplitBudget) ([]map[string]any, []map[string]any) {
	rows, cues, _ = ReadableTimeline(rows, cues)
	return cutForDisplay(rows, cues, budget)
}

// Allow for quantization when a damaged track has been exported and
// reimported. ASS timestamps have centisecond (10 ms) precision.
const collapsedCueMS = 10

// ReadableTimeline projects old, damaged STT results for playback only. The
// caller must keep the original rows for editing, revisions and alignment.
func ReadableTimeline(rows, cues []map[string]any) ([]map[string]any, []map[string]any, bool) {
	shifts := map[int64]int64{}
	original := rows
	for i := 0; i < len(rows); {
		start, end := boundsOf(rows[i])
		if end <= start || end-start > collapsedCueMS {
			i++
			continue
		}
		// The old splitter reused one word boundary, then parked all remaining
		// time in the tail. Require both symptoms within a single speech clip.
		stop, collapsed, shortCueCount := i, 0, 0
		last := start
		continuous := func(row map[string]any, a, b int64) bool {
			if b-start > 240000 || stringOf(row["speaker"]) != stringOf(rows[i]["speaker"]) {
				return false
			}
			if a == last {
				return true
			}
			// ASS rounds both ends to the same centisecond. The importer
			// clamps that zero-length row to 1 ms. Only accept this overlap.
			if stop == i || a%10 != 0 || last != a+1 {
				return false
			}
			previous, _ := boundsOf(rows[stop-1])
			return previous == a
		}
		for stop < len(rows) && stop-i < segmentation.MaxPiecesPerCue {
			a, b := boundsOf(rows[stop])
			if b <= a || !continuous(rows[stop], a, b) {
				break
			}
			if b-a <= collapsedCueMS {
				collapsed++
			}
			if b-a < segmentation.MinPieceMS {
				shortCueCount++
			}
			last = b
			stop++
			// Short clips can exhibit the same collapse. Three adjacent
			// collapsed rows plus enough remaining speech are strong evidence.
			if b-a > 20000 || (collapsed >= 3 && b-a > collapsedCueMS && last-start >= int64(stop-i)*segmentation.MinPieceMS) {
				// A subsequent width split can divide that same tail again.
				for b-a > 20000 && stop < len(rows) {
					a, b = boundsOf(rows[stop])
					if b-a <= 20000 || !continuous(rows[stop], a, b) {
						break
					}
					last = b
					stop++
				}
				if collapsed >= 3 && shortCueCount*2 >= stop-i && last-start >= int64(stop-i)*segmentation.MinPieceMS && chineseRun(rows[i:stop]) {
					if len(shifts) == 0 {
						rows = slices.Clone(rows)
					}
					distributeRows(rows[i:stop], start, last, shifts)
				}
				break
			}
		}
		i = max(i+1, stop)
	}
	// Combine only consecutive, fully mapped character fragments that tile a
	// single source. Text comes from the live cues, never a stale translation.
	if len(cues) == 0 {
		return rows, cues, len(shifts) > 0
	}
	repaired := map[int]bool{}
	index := segmentIndex(original)
	keys := slices.Sorted(maps.Keys(shifts))
	// Partially aligned translations may begin between source boundaries.
	project := func(t int64) int64 {
		i, found := slices.BinarySearch(keys, t)
		if found {
			return shifts[t]
		}
		if i == 0 || i == len(keys) {
			return t
		}
		a, b := keys[i-1], keys[i]
		if shifts[a] == a && shifts[b] == b {
			return t
		}
		return shifts[a] + (t-a)*(shifts[b]-shifts[a])/(b-a)
	}
	out := make([]map[string]any, 0, len(cues))
	for first := 0; first < len(cues); {
		end := first + 1
		group := cues[first:end]
		if id := singleSourceID(cues[first]); id != "" {
			for end < len(cues) && singleSourceID(cues[end]) == id {
				end++
			}
			group = cues[first:end]
			if n, ok := index[id]; ok && len(group) > 1 {
				if joined := joinCharacterCues(original[n], group); joined != nil {
					repaired[n] = true
					group = []map[string]any{joined}
				}
			}
		}
		for _, cue := range group {
			a, b := boundsOf(cue)
			left, right := project(a), project(b)
			// Equal ASS timestamps cannot distinguish multiple source rows.
			// Use the outer edges of the mapped sources for whole-phrase cues.
			firstSource, lastSource, mapped := sourceSpan(cue, index)
			if mapped {
				from, _ := boundsOf(original[firstSource])
				_, to := boundsOf(original[lastSource])
				if a == from && b == to {
					left, _ = boundsOf(rows[firstSource])
					_, right = boundsOf(rows[lastSource])
				}
			}
			if left != a || right != b {
				if mapped && firstSource == lastSource {
					repaired[firstSource] = true
				}
				cue = cloneMap(cue)
				cue["start_ms"], cue["end_ms"] = left, max(left+1, right)
				cue["source_word_ranges"] = []any{}
			}
			out = append(out, cue)
		}
		first = end
	}
	if len(shifts) > 0 || len(out) != len(cues) {
		rows, out = joinBrokenPhrases(rows, out, index, repaired)
		return rows, out, true
	}
	return rows, cues, false
}

func distributeRows(rows []map[string]any, start, end int64, shifts map[int64]int64) {
	weights := make([]int64, len(rows))
	var total int64
	for i, row := range rows {
		weights[i] = int64(max(1, segmentation.DisplayWidth(stringOf(row["source_text"]))))
		total += weights[i]
	}
	extra := end - start - int64(len(rows))*segmentation.MinPieceMS
	from := start
	var used int64
	for i, row := range rows {
		used += weights[i]
		to := start + int64(i+1)*segmentation.MinPieceMS + extra*used/total
		a, b := boundsOf(row)
		// Keep the first occurrence of a shared start and skip artificial
		// 1 ms end points clamped by the ASS importer.
		if _, seen := shifts[a]; !seen {
			shifts[a] = from
		}
		if i+1 == len(rows) {
			shifts[b] = to
		}
		copy := cloneMap(row)
		copy["start_ms"], copy["end_ms"] = from, to
		copy["word_timings"] = []any{}
		rows[i] = copy
		from = to
	}
}

// sourceSpan accepts only a complete run of consecutive source ids.
func sourceSpan(cue map[string]any, index map[string]int) (int, int, bool) {
	ids, _ := cue["source_segment_ids"].([]any)
	if len(ids) == 0 {
		return 0, 0, false
	}
	first, ok := index[stringOf(ids[0])]
	if !ok {
		return 0, 0, false
	}
	for offset, id := range ids[1:] {
		if n, found := index[stringOf(id)]; !found || n != first+offset+1 {
			return 0, 0, false
		}
	}
	return first, first + len(ids) - 1, true
}

func singleSourceID(cue map[string]any) string {
	ids, _ := cue["source_segment_ids"].([]any)
	if len(ids) != 1 {
		return ""
	}
	return stringOf(ids[0])
}

func joinCharacterCues(row map[string]any, cues []map[string]any) map[string]any {
	from, to := boundsOf(row)
	cursor := from
	parts := make([]string, 0, len(cues))
	short, mapped := 0, 0
	stranded := false
	for _, cue := range cues {
		a, b := boundsOf(cue)
		text := strings.TrimSpace(stringOf(cue["text"]))
		if a != cursor || b <= a || text == "" {
			return nil
		}
		if ranges, _ := cue["source_word_ranges"].([]any); len(ranges) == 1 {
			mapped++
		}
		if b-a < 800 {
			short++
		}
		if utf8.RuneCountInString(text) == 1 && (b-a < 800 || strings.ContainsAny(text, "，、。？！；：")) {
			stranded = true
		}
		parts = append(parts, text)
		cursor = b
	}
	if cursor != to || (!stranded && short*2 < len(cues)) || to-from > 7000 || !textlayout.LooksChinese(stringOf(row["source_text"])) || !textlayout.LooksChinese(strings.Join(parts, "")) {
		return nil
	}
	// A previous width split may have cleared every word range. Only
	// reassemble those cues when the complete stored text agrees.
	if mapped != len(cues) && (mapped != 0 || !stranded || strings.Join(strings.Fields(strings.Join(parts, "")), "") != strings.Join(strings.Fields(stringOf(row["translated_text"])), "")) {
		return nil
	}
	joined := cloneMap(cues[0])
	joined["text"] = JoinSourceWords(parts)
	joined["end_ms"] = to
	joined["source_word_ranges"] = []any{}
	return joined
}

func chineseRun(rows []map[string]any) bool {
	var text strings.Builder
	for _, row := range rows {
		text.WriteString(stringOf(row["source_text"]))
	}
	return textlayout.LooksChinese(text.String())
}

// chineseContinuation checks the boundaries shared by reading and playback.
func chineseContinuation(first, next map[string]any, end, deadline int64) bool {
	a, b := boundsOf(next)
	return a >= end && a-end <= 500 && b > a && b <= deadline && stringOf(first["speaker"]) == stringOf(next["speaker"]) && textlayout.LooksChinese(stringOf(next["source_text"]))
}

// ReadingRows rejoins unfinished Chinese clauses for the text view only.
// Keep the first seek point, and never cross a pause or a missing translation.
func ReadingRows(rows []map[string]any, original bool) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for i := 0; i < len(rows); {
		row := rows[i]
		source := strings.TrimSpace(stringOf(row["source_text"]))
		translated := strings.TrimSpace(stringOf(row["translated_text"]))
		start, end := boundsOf(row)
		i++
		if textlayout.LooksChinese(source) && (original || translated != "") {
			for i < len(rows) && !segmentation.EndsSentence(source) {
				next := rows[i]
				_, b := boundsOf(next)
				text := strings.TrimSpace(stringOf(next["source_text"]))
				target := strings.TrimSpace(stringOf(next["translated_text"]))
				if !chineseContinuation(row, next, end, start+15000) ||
					(!original && (target == "" || segmentation.EndsSentence(translated))) {
					break
				}
				if !original {
					if strings.HasSuffix(source, "，") && !strings.HasSuffix(translated, "，") && !strings.HasSuffix(translated, ",") {
						translated += "，"
					}
					translated = JoinSourceWords([]string{translated, target})
				}
				source = JoinSourceWords([]string{source, text})
				end = b
				i++
			}
		}
		line := cloneMap(row)
		line["source_text"], line["translated_text"], line["end_ms"] = source, translated, end
		out = append(out, line)
	}
	return out
}

// On a damaged track, reuse the existing multi-source cue representation
// for short continuations. Require a one-to-one, full-span pair on both sides.
func joinBrokenPhrases(rows, cues []map[string]any, index map[string]int, repaired map[int]bool) ([]map[string]any, []map[string]any) {
	rows = slices.Clone(rows)
	out := make([]map[string]any, 0, len(cues))
	for i := 0; i < len(cues); {
		cue := cues[i]
		first, ok := index[singleSourceID(cue)]
		i++
		if !ok {
			out = append(out, cue)
			continue
		}
		start, end := boundsOf(cue)
		a, b := boundsOf(rows[first])
		source := strings.TrimSpace(stringOf(rows[first]["source_text"]))
		text := strings.TrimSpace(stringOf(cue["text"]))
		ids := []any{rows[first]["id"]}
		if start == a && end == b && textlayout.LooksChinese(source) && text != "" {
			for i < len(cues) && !segmentation.EndsSentence(source) && !segmentation.EndsSentence(text) {
				n, ok := index[singleSourceID(cues[i])]
				if !ok || n != first+len(ids) || (!repaired[n-1] && !repaired[n]) {
					break
				}
				next := rows[n]
				from, to := boundsOf(next)
				left, right := boundsOf(cues[i])
				nextSource := strings.TrimSpace(stringOf(next["source_text"]))
				nextText := strings.TrimSpace(stringOf(cues[i]["text"]))
				if from != left || to != right || !chineseContinuation(rows[first], next, end, start+7000) || nextText == "" {
					break
				}
				if segmentation.DisplayWidth(text+nextText) > 40 {
					break
				}
				source = JoinSourceWords([]string{source, nextSource})
				text = JoinSourceWords([]string{text, nextText})
				ids = append(ids, next["id"])
				rows[n] = cloneMap(next)
				rows[n]["translated_text"] = ""
				end = to
				i++
			}
		}
		if len(ids) > 1 {
			rows[first] = cloneMap(rows[first])
			rows[first]["translated_text"] = text
			cue = cloneMap(cue)
			cue["text"], cue["end_ms"], cue["source_segment_ids"], cue["source_word_ranges"] = text, end, ids, []any{}
		}
		out = append(out, cue)
	}
	return rows, out
}
