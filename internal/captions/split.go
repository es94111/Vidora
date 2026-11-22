package captions

import (
	"sort"
	"strings"

	"github.com/es94111/vidora/internal/segmentation"
)

// syntheticCutSpanMS is the stand-in duration used to cut a text whose stored
// times are corrupt; the real times are repaired at emission.
const syntheticCutSpanMS = 3_600_000

// SentenceSplit rewrites subtitle data into one-sentence cues (一句一段).
//
// Every viewer-facing subtitle artefact — downloads, bundles, share tracks,
// burned-in renders — runs through this before it is written, so a stored
// paragraph-length cue can never reach the screen again. Segments are cut on
// sentence marks and, for run-on sentences, inside the video's SplitBudget —
// how much text one caption page of its style shows; the zero budget keeps
// the legacy segmentation.DefaultMaxWidth for both languages — with word
// timings when they are available and proportional estimates otherwise. A
// source is cut narrower when its translation is relatively wider, so the
// translation that travels with it fits its own budget. That translation is
// cut again on its own sentence marks and budget, so no cue text ever holds
// two sentences even when one source sentence translates into several. The
// established segmentation rules still bound the cut: a
// short tail keeps the splitter's 1.35x width grace instead of becoming a lone
// fragment, and cues shorter than segmentation.MinPieceMS per piece are not
// torn apart.
//
// Cue text wins over the translated fields, exactly like the exporter, and one
// cue's sentences are divided over the source pieces it covers without
// splitting or duplicating a sentence. That matters because the store mirrors
// a multi-segment cue's full text onto every covered segment: rebuilding from
// those fields would show the translation twice.
//
// Clean data round-trips verbatim: cues that need no cutting and translate
// only unsplit sources keep their ids and word-range alignment untouched.
// Cues that do get cut lose that fine alignment — the rebuilt cues address
// their sentence piece as a whole. When cutting is needed but no cue table
// exists, one is derived from the translated fields so the one-sentence rule
// can reach the output without inventing alignment that was never there.
func SentenceSplit(segments, translationCues []map[string]any, budget SplitBudget) ([]map[string]any, []map[string]any) {
	translationWidth := budget.translation()
	groupSources := make(map[int]bool)
	groupCues := make(map[int]bool)
	for _, group := range TranslationGroups(segments, translationCues) {
		groupCues[group.CueIndex] = true
		for index := group.SourceStart; index < group.SourceEnd; index++ {
			groupSources[index] = true
		}
	}
	working := make([]map[string]any, len(segments))
	for index, segment := range segments {
		working[index] = cloneMap(segment)
	}
	liftTranslations(working, translationCues, translationWidth)
	byID := segmentIndex(working)

	// Cut every source into sentence pieces, keeping the pieces of one source
	// together so cue coverage can be reasoned about per original.
	runs := make([][]map[string]any, len(working))
	changed := false
	needsRebuild := make([]bool, len(working))
	for index, segment := range working {
		if groupSources[index] {
			runs[index] = []map[string]any{segment}
			continue
		}
		start, end := boundsOf(segment)
		healthy := end > start && start >= 0
		candidate := segment
		if !healthy {
			// Corrupt times must be repaired, never emitted verbatim (plan
			// §7.5): the text is cut over a synthetic span and every piece
			// gets its own strictly positive slice of the repaired span below.
			changed = true
			needsRebuild[index] = true
			base := max(start, 0)
			candidate = cloneMap(segment)
			candidate["start_ms"], candidate["end_ms"] = base, base+syntheticCutSpanMS
			start = base
		}
		pieces, err := segmentation.SplitCue(candidate,
			segmentation.DefaultMaxSeconds, budget.cueWidth(candidate))
		// Defensive: SplitCue only fails on a nil cue, which a segment map
		// never is; falling back to the uncut data beats inventing a cut.
		if err != nil {
			return segments, translationCues
		}
		if !healthy {
			rescalePieces(pieces, start)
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
	cueHealthy := make([]bool, len(translationCues))
	for index, cue := range translationCues {
		if groupCues[index] {
			cueCuts[index] = []map[string]any{cue}
			cueHealthy[index] = true
			continue
		}
		cueCuts[index] = splitLoneCue(cue, translationWidth)
		if len(cueCuts[index]) > 1 {
			changed = true
		}
		if start, end := boundsOf(cue); end > start && start >= 0 {
			cueHealthy[index] = true
		} else {
			// Corrupt times must be repaired, never emitted verbatim.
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
	cueTableExpected := len(translationCues) > 0
	for original, run := range runs {
		if groupSources[original] {
			continue
		}
		if len(run) > 1 {
			needsRebuild[original] = true
		}
		for _, piece := range run {
			if len(splitPieceText(piece, translationWidth)) > 1 {
				needsRebuild[original] = true
				changed = true
				cueTableExpected = true
			}
		}
	}
	if !changed {
		return segments, translationCues
	}

	placed := make([]placedPiece, 0, len(working)+4)
	positionsOf := make([][]int, len(working))
	for original, run := range runs {
		for _, piece := range run {
			positionsOf[original] = append(positionsOf[original], len(placed))
			placed = append(placed, placedPiece{piece: piece, original: original})
		}
	}
	pieces := make([]map[string]any, 0, len(placed))
	for _, entry := range placed {
		pieces = append(pieces, entry.piece)
	}
	assignPieceIDs(pieces)
	for ordinal, piece := range pieces {
		piece["ordinal"] = ordinal
	}

	// Clean cues over unsplit sources stay verbatim, ids and word ranges
	// included; everything else is rebuilt from the cue text first and the
	// translated fields second.
	keep := make([]bool, len(translationCues))
	covered := make([]bool, len(working))
	rebuiltCovers := make([]bool, len(working))
	for index, cue := range translationCues {
		if orphans[index] || len(cueCuts[index]) > 1 || !cueHealthy[index] {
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
	for index, cue := range translationCues {
		if orphans[index] || keep[index] {
			continue
		}
		if strings.TrimSpace(stringOf(cue["text"])) == "" {
			continue
		}
		mapped := mappedSegments(working, byID, cue)
		// The cue's text is authoritative for every source it translates — the
		// exporter's "independent cues win" rule. The mirrored translated_text
		// fields must never re-emit parts of it on pieces the cue did not
		// cover in time (plan §4.1「不重複」).
		for _, original := range mapped {
			covered[original] = true
			rebuiltCovers[original] = true
		}
		targets := make([]int, 0, 4)
		cueStart, cueEnd := boundsOf(cue)
		overlapping := make([]int, 0, 4)
		for position, entry := range placed {
			for _, original := range mapped {
				if entry.original != original {
					continue
				}
				targets = append(targets, position)
				start, end := boundsOf(entry.piece)
				if start < cueEnd && end > cueStart {
					overlapping = append(overlapping, position)
				}
				break
			}
		}
		// Several sequential cues over one paragraph segment must land on
		// their own sentence pieces: prefer the pieces the cue's own time
		// range overlaps instead of re-covering every piece.
		if len(overlapping) > 0 {
			targets = overlapping
		}
		if len(targets) == 0 {
			continue
		}
		rebuilt = append(rebuilt, pairCueWithPieces(pieces, targets, cueCuts[index])...)
		for _, target := range targets {
			placed[target].assigned = true
		}
	}
	for _, entry := range placed {
		if entry.assigned {
			continue
		}
		if rebuiltCovers[entry.original] {
			// The cue's text was already emitted for this source; the mirrored
			// field must not re-appear through the exporter's un-represented
			// fallback (plan §4.1「不重複」).
			entry.piece["translated_text"] = ""
		}
	}
	// Fields fill the originals no cue speaks for. The original's full
	// translation is cut on its own sentence marks and paired with its pieces
	// exactly like a cue, so an asymmetric translation never shreds mid-word
	// (plan §5.1「不能按相同字數百分比分割」、§4.1).
	for original := range runs {
		if covered[original] {
			continue
		}
		full := strings.TrimSpace(stringOf(working[original]["translated_text"]))
		if full == "" {
			continue
		}
		start, end := boundsOf(working[original])
		cuts := splitLoneCue(map[string]any{"start_ms": start, "end_ms": end, "text": full}, translationWidth)
		targets := positionsOf[original]
		if len(cuts) == len(targets) {
			// One sentence per piece: keep the field pairing and derive cues
			// only when a cue table is expected anyway.
			for offset, target := range targets {
				text := stringOf(cuts[offset]["text"])
				placed[target].piece["translated_text"] = text
				placed[target].assigned = true
				if cueTableExpected {
					pieceStart, pieceEnd := boundsOf(placed[target].piece)
					from, to := clampEvent(cuts[offset], pieceStart, pieceEnd)
					rebuilt = append(rebuilt, cueOfPieces(
						[]map[string]any{placed[target].piece}, from, to, text))
				}
			}
			continue
		}
		// Asymmetric counts: whole sentences pair with piece runs like a cue,
		// and the fields step aside — their text is fully represented by the
		// derived cues.
		rebuilt = append(rebuilt, pairCueWithPieces(pieces, targets, cuts)...)
		for _, target := range targets {
			placed[target].piece["translated_text"] = ""
			placed[target].assigned = true
		}
	}
	for index := range translationCues {
		if orphans[index] {
			// A source-less cue still obeys the one-sentence rule; corrupt
			// times are repaired into positive slices while cutting.
			start, end := boundsOf(translationCues[index])
			rebuilt = append(rebuilt, sliceCuts(nil, cueCuts[index], max(start, 0), max(end, 0))...)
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

// pairCueWithPieces divides one cue's sentence cuts over the source pieces it
// covers. Equal counts pair one to one. More sentences than pieces keep every
// sentence whole and share the piece's time between them; fewer sentences
// group whole pieces under one sentence. A sentence is never split and never
// shown twice (plan §4.1「不漏字、不重複」), and every event starts before it
// ends (plan §7.5).
func pairCueWithPieces(pieces []map[string]any, targets []int, cuts []map[string]any) []map[string]any {
	result := make([]map[string]any, 0, len(cuts))
	if len(targets) == 0 || len(cuts) == 0 {
		return result
	}
	if len(cuts) == len(targets) {
		for offset, target := range targets {
			start, end := boundsOf(pieces[target])
			from, to := clampEvent(cuts[offset], start, end)
			result = append(result, cueOfPieces(
				[]map[string]any{pieces[target]}, from, to, stringOf(cuts[offset]["text"])))
		}
		return result
	}
	if len(cuts) > len(targets) {
		// The sentences stay whole and share the piece's time in order —
		// inside the range the cuts themselves occupy, so a cue that covers
		// only part of a piece never spills over its siblings (plan §7.5).
		for targetIndex, bucket := range groupEvenly(len(cuts), len(targets)) {
			members := []map[string]any{pieces[targets[targetIndex]]}
			start, end := boundsOf(members[0])
			bucketCuts := gatherCuts(cuts, bucket)
			if lo, hi := cutsRange(bucketCuts); hi > lo {
				if lo > start {
					start = lo
				}
				if hi < end {
					end = hi
				}
				if end <= start {
					start, end = boundsOf(members[0])
				}
			}
			result = append(result, sliceCuts(members, bucketCuts, start, end)...)
		}
		return result
	}
	// Fewer sentences than pieces: contiguous piece runs form one source.
	for cutIndex, bucket := range groupEvenly(len(targets), len(cuts)) {
		members := make([]map[string]any, 0, len(bucket))
		for _, position := range bucket {
			members = append(members, pieces[targets[position]])
		}
		start, end := spanBounds(members)
		from, to := clampEvent(cuts[cutIndex], start, end)
		result = append(result, cueOfPieces(members, from, to, stringOf(cuts[cutIndex]["text"])))
	}
	return result
}

// gatherCuts picks the bucket's cuts in order.
func gatherCuts(cuts []map[string]any, bucket []int) []map[string]any {
	picked := make([]map[string]any, 0, len(bucket))
	for _, position := range bucket {
		picked = append(picked, cuts[position])
	}
	return picked
}

// cutsRange returns the earliest start and latest end of a cut run.
func cutsRange(cuts []map[string]any) (int64, int64) {
	var lo, hi int64
	for index, cut := range cuts {
		start, end := boundsOf(cut)
		if index == 0 || start < lo {
			lo = start
		}
		if index == 0 || end > hi {
			hi = end
		}
	}
	return lo, hi
}

// rescalePieces gives each piece its own strictly positive slice of a repaired
// span — one millisecond per piece, the store's own "end = start + 1" repair.
func rescalePieces(pieces []map[string]any, start int64) {
	for index, piece := range pieces {
		piece["start_ms"] = start + int64(index)
		piece["end_ms"] = start + int64(index) + 1
	}
}

// sliceCuts gives every cut its own strictly positive slice of the span. A
// span too short to hold one millisecond per sentence has its end extended —
// the store's own "end = start + 1" repair applied per sentence — because
// plan §7.5 forbids zero-length events and §4.1 forbids dropping or merging
// sentences that the data does hold.
func sliceCuts(members []map[string]any, cuts []map[string]any, start, end int64) []map[string]any {
	result := make([]map[string]any, 0, len(cuts))
	if len(cuts) == 0 {
		return result
	}
	if end < start+int64(len(cuts)) {
		end = start + int64(len(cuts))
	}
	weights := make([]int, 0, len(cuts))
	total := 0
	for _, cut := range cuts {
		weight := max(1, segmentation.DisplayWidth(stringOf(cut["text"])))
		weights = append(weights, weight)
		total += weight
	}
	cursor := start
	remaining := len(cuts)
	cumulative := 0
	for offset, cut := range cuts {
		remaining--
		cumulative += weights[offset]
		boundary := end
		if remaining > 0 {
			boundary = start + int64(float64(end-start)*float64(cumulative)/float64(total))
			boundary = max(boundary, cursor+1)
			boundary = min(boundary, end-int64(remaining))
		}
		result = append(result, cueOfPieces(members, cursor, boundary, stringOf(cut["text"])))
		cursor = boundary
	}
	return result
}

// clampEvent keeps a cut's estimated times inside the piece span while every
// event still starts before it ends (plan §7.5).
func clampEvent(cut map[string]any, start, end int64) (int64, int64) {
	if end <= start {
		end = start + 1
	}
	from := int64Of(cut["start_ms"])
	to := int64Of(cut["end_ms"])
	last := end - 1
	if from < start || from > last {
		from = min(max(start, from), last)
	}
	if to <= from {
		to = from + 1
	}
	if to > end {
		to = end
	}
	return from, to
}

// groupEvenly splits count positions into groups contiguous groups whose sizes
// differ by at most one.
func groupEvenly(count, groups int) [][]int {
	result := make([][]int, 0, groups)
	if groups < 1 || count < groups {
		return result
	}
	base := count / groups
	extra := count % groups
	position := 0
	for group := 0; group < groups; group++ {
		size := base
		if group < extra {
			size++
		}
		members := make([]int, 0, size)
		for offset := 0; offset < size; offset++ {
			members = append(members, position)
			position++
		}
		result = append(result, members)
	}
	return result
}

// cueOfPieces derives one translation cue over one or more source pieces.
func cueOfPieces(members []map[string]any, start, end int64, text string) map[string]any {
	sources := make([]any, 0, len(members))
	for _, member := range members {
		if id, present := member["id"]; present && id != nil {
			sources = append(sources, id)
		}
	}
	return map[string]any{
		"start_ms":           start,
		"end_ms":             end,
		"text":               text,
		"source_segment_ids": sources,
		"source_word_ranges": []any{},
	}
}

func spanBounds(members []map[string]any) (int64, int64) {
	low, high := boundsOf(members[0])
	for _, member := range members[1:] {
		start, end := boundsOf(member)
		if start < low {
			low = start
		}
		if end > high {
			high = end
		}
	}
	return low, high
}

func int64Of(value any) int64 {
	number, _ := toInt64(defaultValue(value, 0))
	return number
}

// placedPiece is one cut piece with the source index it came from and
// whether a rebuilt cue already speaks for it.
type placedPiece struct {
	piece    map[string]any
	original int
	assigned bool
}

// splitPieceText cuts one piece's translated field on its sentence marks and
// inside the translation width.
func splitPieceText(piece map[string]any, width int) []map[string]any {
	text := strings.TrimSpace(stringOf(piece["translated_text"]))
	if text == "" {
		return nil
	}
	return splitLoneCue(map[string]any{
		"start_ms": piece["start_ms"], "end_ms": piece["end_ms"], "text": text,
	}, width)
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
		cueStart, cueEnd := boundsOf(cue)
		for index, segment := range segments {
			start, end := boundsOf(segment)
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
func liftTranslations(segments []map[string]any, cues []map[string]any, width int) {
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
			// A pending lift counts: two overlapping cues over one segment
			// must not both pour their text into it (plan §4.1「不重複」).
			if len(pending[index]) > 0 ||
				strings.TrimSpace(stringOf(segments[index]["translated_text"])) != "" {
				alreadyTranslated = true
				break
			}
		}
		if alreadyTranslated {
			continue
		}
		var pieces []string
		if cuts := splitLoneCue(cue, width); len(cuts) == len(mapped) {
			for _, cut := range cuts {
				pieces = append(pieces, stringOf(cut["text"]))
			}
		} else {
			weights := make([]int, 0, len(mapped))
			for _, index := range mapped {
				weights = append(weights, max(1, segmentation.DisplayWidth(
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
// translation width, keeping its timing monotonic. A source-less cue relies
// on this alone; a paired cue uses it for the translation half.
func splitLoneCue(cue map[string]any, width int) []map[string]any {
	text := strings.TrimSpace(stringOf(cue["text"]))
	start, end := boundsOf(cue)
	if text == "" {
		return []map[string]any{cloneMap(cue)}
	}
	if end <= start || start < 0 {
		// The cue's times are corrupt (zero-length, reversed, or before the
		// video); the one-sentence rule still applies to its text. Cut over a
		// synthetic span and let the emission repair the times (clampEvent /
		// sliceCuts).
		start = max(start, 0)
		end = start + syntheticCutSpanMS
	}
	pieces, err := segmentation.SplitCue(map[string]any{
		"start_ms": start, "end_ms": end,
		"source_text": "", "translated_text": text, "word_timings": []any{},
	}, segmentation.DefaultMaxSeconds, width)
	// Defensive: only a malformed map can fail here, and the uncut text is
	// the honest fallback for it.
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
func assignPieceIDs(pieces []map[string]any) {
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
}

// boundsOf reads a mapping's time range as milliseconds.
func boundsOf(cue map[string]any) (int64, int64) {
	return int64Of(cue["start_ms"]), int64Of(cue["end_ms"])
}

func lessTiming(left, right any) bool {
	return int64Of(left) < int64Of(right)
}
