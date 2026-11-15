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
// sentence marks with word timings when they are available and proportional
// estimates otherwise; the translation of a source sentence travels with it.
//
// Already sentence-sized data is returned untouched, including cue ids and
// word-range alignment, so clean round-trips lose nothing. When cutting does
// happen, translation cues are rebuilt one per translated sentence piece and
// orphan cues (no matching source) are cut on their own sentence marks.
func SentenceSplit(segments, translationCues []map[string]any) ([]map[string]any, []map[string]any) {
	working := make([]map[string]any, len(segments))
	for index, segment := range segments {
		working[index] = cloneMap(segment)
	}
	liftTranslations(working, translationCues)
	split, err := segmentation.SplitSegments(working,
		segmentation.DefaultMaxSeconds, segmentation.DefaultMaxWidth)
	if err != nil {
		return segments, translationCues
	}
	orphans := orphanCueIndexes(segments, translationCues)
	orphanPieces := make(map[int][]map[string]any, len(orphans))
	changed := len(split) != len(segments)
	for _, index := range orphans {
		pieces := splitLoneCue(translationCues[index])
		orphanPieces[index] = pieces
		if len(pieces) > 1 {
			changed = true
		}
	}
	if !changed {
		return segments, translationCues
	}
	pieces := assignPieceIDs(split)
	if len(translationCues) == 0 {
		// No cue table existed, so none is manufactured; the per-piece
		// translated_text fields carry the translation as before. The nil-ness
		// of the input list is preserved for the store's import semantics.
		return pieces, translationCues
	}
	rebuilt := rebuildTranslationCues(pieces)
	for index := range translationCues {
		if replacement, present := orphanPieces[index]; present {
			rebuilt = append(rebuilt, replacement...)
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
	return pieces, rebuilt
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

// liftTranslations copies independent cue text onto the source segments it
// translates, mirroring the store's split_long backfill: a cue whose segments
// already carry a translation is never duplicated onto them, and a cue that
// covers several segments is divided by source width.
func liftTranslations(segments []map[string]any, cues []map[string]any) {
	if len(cues) == 0 || len(segments) == 0 {
		return
	}
	byID := make(map[string]int, len(segments))
	for index, segment := range segments {
		if id, present := segment["id"]; present && id != nil {
			byID[stringOf(id)] = index
		}
	}
	pending := make(map[int][]string)
	for _, cue := range cues {
		text := strings.TrimSpace(stringOf(cue["text"]))
		if text == "" {
			continue
		}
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
			// A cue whose ids no longer match still translates the words it
			// overlaps in time; that is the same fallback the exporter uses.
			cueStart, cueEnd := cueBounds(cue)
			for index, segment := range segments {
				start, end := segmentBounds(segment)
				if start < cueEnd && end > cueStart && !seen[index] {
					seen[index] = true
					mapped = append(mapped, index)
				}
			}
		}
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
		weights := make([]int, 0, len(mapped))
		for _, index := range mapped {
			weights = append(weights, maxInt(1, segmentation.DisplayWidth(
				stringOf(segments[index]["source_text"]))))
		}
		for offset, piece := range segmentation.SplitText(text, len(mapped), weights) {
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

// orphanCueIndexes finds cues that translate no segment at all, by id or by
// time. Those cues still reach the viewer, so their text must be cut too.
func orphanCueIndexes(segments, cues []map[string]any) []int {
	orphans := make([]int, 0, 2)
	for index, cue := range cues {
		matched := false
		if ids, ok := cue["source_segment_ids"].([]any); ok && len(ids) > 0 {
			wanted := make(map[string]bool, len(ids))
			for _, raw := range ids {
				wanted[stringOf(raw)] = true
			}
			for _, segment := range segments {
				if id, present := segment["id"]; present && id != nil && wanted[stringOf(id)] {
					matched = true
					break
				}
			}
		}
		if !matched {
			cueStart, cueEnd := cueBounds(cue)
			for _, segment := range segments {
				start, end := segmentBounds(segment)
				if start < cueEnd && end > cueStart {
					matched = true
					break
				}
			}
		}
		if !matched {
			orphans = append(orphans, index)
		}
	}
	return orphans
}

// splitLoneCue cuts one source-less cue on its own sentence marks.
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
			"start_ms":           piece["start_ms"],
			"end_ms":             piece["end_ms"],
			"text":               cut,
			"source_segment_ids": []any{},
			"source_word_ranges": []any{},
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

// rebuildTranslationCues writes one cue per translated sentence piece, which
// keeps the source sentence and its translation paired one to one. One source
// sentence may translate into several sentences, so the translation is cut
// again on its own sentence marks: every cue text stays one sentence (一句一段)
// while the source sentence is only listed once by the exporter.
func rebuildTranslationCues(pieces []map[string]any) []map[string]any {
	rebuilt := make([]map[string]any, 0, len(pieces))
	for _, piece := range pieces {
		text := strings.TrimSpace(stringOf(piece["translated_text"]))
		if text == "" {
			continue
		}
		var sources []any
		if id, present := piece["id"]; present && id != nil {
			sources = append(sources, id)
		}
		for _, cut := range splitLoneCue(map[string]any{
			"start_ms": piece["start_ms"], "end_ms": piece["end_ms"], "text": text,
		}) {
			cutText := strings.TrimSpace(stringOf(cut["text"]))
			if cutText == "" {
				continue
			}
			rebuilt = append(rebuilt, map[string]any{
				"start_ms":           cut["start_ms"],
				"end_ms":             cut["end_ms"],
				"text":               cutText,
				"source_segment_ids": append([]any(nil), sources...),
				"source_word_ranges": []any{},
			})
		}
	}
	return rebuilt
}

// cueBounds and segmentBounds read a mapping's time range as milliseconds.
func cueBounds(cue map[string]any) (int64, int64) {
	start, _ := toInt64(defaultValue(cue["start_ms"], 0))
	end, _ := toInt64(defaultValue(cue["end_ms"], 0))
	return start, end
}

func segmentBounds(segment map[string]any) (int64, int64) {
	return cueBounds(segment)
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
