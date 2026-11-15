package captions

import (
	"sort"
	"strings"

	"github.com/es94111/vidora/internal/segmentation"
)

// SentenceSplit rewrites subtitle data into one-sentence cues (一句一段).
//
// Every viewer-facing subtitle artefact — downloads, bundles, share tracks,
// burned-in renders — runs through this before it is written, so a stored
// paragraph-length cue can never reach the screen again. Segments are cut on
// sentence marks and, for run-on sentences, inside the 68 full-width picture
// budget of segmentation.DefaultMaxWidth, with word timings when they are
// available and proportional estimates otherwise. The translation of a source
// sentence travels with it and is cut again on its own sentence marks, so no
// cue text ever holds two sentences even when one source sentence translates
// into several. The established segmentation rules still bound the cut: a
// short tail keeps the splitter's 1.35x width grace instead of becoming a lone
// fragment, and cues shorter than segmentation.MinPieceMS per piece are not
// torn apart.
//
// Clean data round-trips verbatim: cues that need no cutting and translate
// only unsplit sources keep their ids and word-range alignment untouched.
// Cues that do get cut lose that fine alignment — the rebuilt cues address
// their sentence piece as a whole. When cutting is needed but no cue table
// exists, one is derived from the translated fields so the one-sentence rule
// can reach the output without inventing alignment that was never there.
func SentenceSplit(segments, translationCues []map[string]any) ([]map[string]any, []map[string]any) {
	working := make([]map[string]any, len(segments))
	for index, segment := range segments {
		working[index] = cloneMap(segment)
	}
	liftTranslations(working, translationCues)
	byID := segmentIndex(working)

	// Cut every source into sentence pieces, keeping the pieces of one source
	// together so cue coverage can be reasoned about per original.
	runs := make([][]map[string]any, len(working))
	changed := false
	for index, segment := range working {
		pieces, err := segmentation.SplitCue(segment,
			segmentation.DefaultMaxSeconds, segmentation.DefaultMaxWidth)
		if err != nil {
			return segments, translationCues
		}
		runs[index] = pieces
		if len(pieces) > 1 {
			changed = true
		}
	}

	// A cue text may need cutting even when its source sentence does not: one
	// source sentence can translate into several sentences (plan §5.1 keeps
	// the pair together as one event, but the one-sentence output rule still
	// applies to the text the viewer reads).
	cueCuts := make([][]map[string]any, len(translationCues))
	orphans := make(map[int]bool, len(translationCues))
	needsRebuild := make([]bool, len(working))
	for index, cue := range translationCues {
		cueCuts[index] = splitLoneCue(cue)
		if len(cueCuts[index]) > 1 {
			changed = true
		}
		mapped := mappedSegments(working, byID, cue)
		if len(mapped) == 0 {
			orphans[index] = true
			continue
		}
		if len(cueCuts[index]) > 1 {
			for _, original := range mapped {
				needsRebuild[original] = true
			}
		}
	}
	// The translated field itself may need cutting even on an unsplit source,
	// and then a cue table is derived even when none was stored, so the cut
	// reaches the output.
	manufacture := len(translationCues) > 0
	for original, run := range runs {
		if len(run) > 1 {
			needsRebuild[original] = true
		}
		for _, piece := range run {
			text := strings.TrimSpace(stringOf(piece["translated_text"]))
			if text == "" {
				continue
			}
			if len(splitLoneCue(map[string]any{
				"start_ms": piece["start_ms"], "end_ms": piece["end_ms"], "text": text,
			})) > 1 {
				needsRebuild[original] = true
				changed = true
				manufacture = true
			}
		}
	}
	if !changed {
		return segments, translationCues
	}

	pieces := make([]map[string]any, 0, len(working)+4)
	for _, run := range runs {
		pieces = append(pieces, run...)
	}
	assignPieceIDs(pieces)
	for ordinal, piece := range pieces {
		piece["ordinal"] = ordinal
	}

	// Clean cues over unsplit sources stay verbatim, ids and word ranges
	// included; everything else is rebuilt from the translated fields, which
	// the lift and the store keep in sync with the cue text.
	keep := make([]bool, len(translationCues))
	covered := make([]bool, len(working))
	for index, cue := range translationCues {
		if orphans[index] || len(cueCuts[index]) > 1 {
			continue
		}
		mapped := mappedSegments(working, byID, cue)
		if len(mapped) == 0 {
			continue
		}
		rebuilds := false
		for _, original := range mapped {
			if needsRebuild[original] {
				rebuilds = true
				break
			}
		}
		if rebuilds {
			continue
		}
		keep[index] = true
		for _, original := range mapped {
			covered[original] = true
		}
	}
	rebuilt := make([]map[string]any, 0, len(pieces)+len(translationCues))
	for index, cue := range translationCues {
		if keep[index] {
			rebuilt = append(rebuilt, cue)
		}
	}
	for original, run := range runs {
		if covered[original] {
			continue
		}
		for _, piece := range run {
			text := strings.TrimSpace(stringOf(piece["translated_text"]))
			if text == "" {
				continue
			}
			cuts := splitLoneCue(map[string]any{
				"start_ms": piece["start_ms"], "end_ms": piece["end_ms"], "text": text,
			})
			if len(cuts) == 1 && !manufacture {
				continue
			}
			for _, cut := range cuts {
				rebuilt = append(rebuilt, cueOfPiece(piece, cut))
			}
		}
	}
	for index := range translationCues {
		if orphans[index] {
			rebuilt = append(rebuilt, cueCuts[index]...)
		}
	}
	sort.SliceStable(rebuilt, func(left, right int) bool {
		if rebuilt[left]["start_ms"] != rebuilt[right]["start_ms"] {
			return lessTiming(rebuilt[left]["start_ms"], rebuilt[right]["start_ms"])
		}
		return lessTiming(rebuilt[left]["end_ms"], rebuilt[right]["end_ms"])
	})
	for ordinal, cue := range rebuilt {
		cue["ordinal"] = ordinal
	}
	// A missing cue table stays missing when nothing had to be cut up, so the
	// store keeps deriving one cue per translated segment on import.
	if len(rebuilt) == 0 && translationCues == nil {
		return pieces, nil
	}
	return pieces, rebuilt
}

// cueOfPiece derives one translation cue from a cut of a piece's own
// translated text; the piece is its one source.
func cueOfPiece(piece, cut map[string]any) map[string]any {
	var sources []any
	if id, present := piece["id"]; present && id != nil {
		sources = append(sources, id)
	}
	return map[string]any{
		"start_ms":           cut["start_ms"],
		"end_ms":             cut["end_ms"],
		"text":               cut["text"],
		"source_segment_ids": sources,
		"source_word_ranges": []any{},
	}
}

// cloneMap copies one cue mapping: the values are reused, but the copy owns
// its keys, so lifting a translation cannot leak into the caller's segments.
func cloneMap(item map[string]any) map[string]any {
	cloned := make(map[string]any, len(item)+1)
	for key, value := range item {
		cloned[key] = value
	}
	return cloned
}

// segmentIndex maps segment ids to their position.
func segmentIndex(segments []map[string]any) map[string]int {
	byID := make(map[string]int, len(segments))
	for index, segment := range segments {
		if id, present := segment["id"]; present && id != nil {
			byID[stringOf(id)] = index
		}
	}
	return byID
}

// mappedSegments returns the source segments a cue translates: by explicit id
// first, then — like the exporter's fallback — by time overlap when the ids
// are stale.
func mappedSegments(segments []map[string]any, byID map[string]int, cue map[string]any) []int {
	mapped := make([]int, 0, 2)
	seen := map[int]bool{}
	if ids, ok := cue["source_segment_ids"].([]any); ok {
		for _, raw := range ids {
			if index, known := byID[stringOf(raw)]; known && !seen[index] {
				seen[index] = true
				mapped = append(mapped, index)
			}
		}
	}
	if len(mapped) == 0 {
		cueStart, cueEnd := cueBounds(cue)
		for index, segment := range segments {
			start, end := cueBounds(segment)
			if start < cueEnd && end > cueStart && !seen[index] {
				seen[index] = true
				mapped = append(mapped, index)
			}
		}
	}
	return mapped
}

// liftTranslations copies independent cue text onto the source segments it
// translates, mirroring the store's split_long backfill: a cue whose segments
// already carry a translation is never duplicated onto them. When a cue covers
// several segments and its sentences divide cleanly, the sentences travel one
// to one (plan §5.1); otherwise the established width-weighted division of the
// store's backfill applies.
func liftTranslations(segments []map[string]any, cues []map[string]any) {
	if len(cues) == 0 || len(segments) == 0 {
		return
	}
	byID := segmentIndex(segments)
	pending := make(map[int][]string)
	for _, cue := range cues {
		text := strings.TrimSpace(stringOf(cue["text"]))
		if text == "" {
			continue
		}
		mapped := mappedSegments(segments, byID, cue)
		if len(mapped) == 0 {
			continue
		}
		alreadyTranslated := false
		for _, index := range mapped {
			if strings.TrimSpace(stringOf(segments[index]["translated_text"])) != "" {
				alreadyTranslated = true
				break
			}
		}
		if alreadyTranslated {
			continue
		}
		var pieces []string
		if cuts := splitLoneCue(cue); len(cuts) == len(mapped) {
			for _, cut := range cuts {
				pieces = append(pieces, stringOf(cut["text"]))
			}
		} else {
			weights := make([]int, 0, len(mapped))
			for _, index := range mapped {
				weights = append(weights, maxInt(1, segmentation.DisplayWidth(
					stringOf(segments[index]["source_text"]))))
			}
			pieces = segmentation.SplitText(text, len(mapped), weights)
		}
		for offset, piece := range pieces {
			if offset >= len(mapped) || piece == "" {
				continue
			}
			index := mapped[offset]
			pending[index] = append(pending[index], piece)
		}
	}
	for index, pieces := range pending {
		segments[index]["translated_text"] = strings.Join(pieces, "\n")
	}
}

// splitLoneCue cuts one cue's own text on its sentence marks and inside the
// picture width, keeping its timing monotonic. A source-less cue relies on
// this alone; a paired cue uses it for the translation half.
func splitLoneCue(cue map[string]any) []map[string]any {
	text := strings.TrimSpace(stringOf(cue["text"]))
	start, end := cueBounds(cue)
	if text == "" || end <= start {
		return []map[string]any{cloneMap(cue)}
	}
	pieces, err := segmentation.SplitCue(map[string]any{
		"start_ms": start, "end_ms": end,
		"source_text": "", "translated_text": text, "word_timings": []any{},
	}, segmentation.DefaultMaxSeconds, segmentation.DefaultMaxWidth)
	if err != nil || len(pieces) <= 1 {
		return []map[string]any{cloneMap(cue)}
	}
	result := make([]map[string]any, 0, len(pieces))
	for _, piece := range pieces {
		cut := strings.TrimSpace(stringOf(piece["translated_text"]))
		if cut == "" {
			continue
		}
		result = append(result, map[string]any{
			"start_ms": piece["start_ms"],
			"end_ms":   piece["end_ms"],
			"text":     cut,
		})
	}
	if len(result) == 0 {
		return []map[string]any{cloneMap(cue)}
	}
	return result
}

// assignPieceIDs gives every cut piece a stable id: the first piece keeps the
// original cue id and later pieces get derived ids. Derived ids carry a "~",
// which database and imported ids never contain, and the collision guard makes
// them unique even against unusual imported ids.
func assignPieceIDs(pieces []map[string]any) []map[string]any {
	used := make(map[string]bool, len(pieces))
	for _, piece := range pieces {
		if id, present := piece["id"]; present && id != nil {
			used[stringOf(id)] = true
		}
	}
	base := ""
	run := 0
	for index, piece := range pieces {
		if id, present := piece["id"]; present && id != nil {
			base = stringOf(id)
			run = 0
			continue
		}
		run++
		stem := base
		if stem == "" {
			stem = "piece" + stringOf(index)
		}
		candidate := ""
		for suffix := run; ; suffix++ {
			candidate = stem + "~" + stringOf(suffix)
			if !used[candidate] {
				run = suffix
				break
			}
		}
		piece["id"] = candidate
		used[candidate] = true
	}
	return pieces
}

// cueBounds reads a mapping's time range as milliseconds.
func cueBounds(cue map[string]any) (int64, int64) {
	start, _ := toInt64(defaultValue(cue["start_ms"], 0))
	end, _ := toInt64(defaultValue(cue["end_ms"], 0))
	return start, end
}

func lessTiming(left, right any) bool {
	leftMS, _ := toInt64(defaultValue(left, 0))
	rightMS, _ := toInt64(defaultValue(right, 0))
	return leftMS < rightMS
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}
