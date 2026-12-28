package captions

import (
	"cmp"
	"slices"
	"strings"

	"github.com/es94111/vidora/internal/textlayout"
)

// ChineseTalk reports a transcript of a recording in Chinese. Such a video has a
// single version, in Traditional Chinese: no original beside a translation.
func ChineseTalk(segments []map[string]any) bool {
	lines := make([]string, len(segments))
	for i, segment := range segments {
		lines[i] = stringOf(segment["source_text"])
	}
	return textlayout.ChineseTalk(lines)
}

// TrackLanguage is the version a subtitle file can have: a Chinese recording has one.
func TrackLanguage(segments []map[string]any, language string) string {
	if ChineseTalk(segments) {
		return "translated"
	}
	return language
}

// Untranslated lists, in order, the segments that still show 「（尚未翻譯）」: a
// non-blank source with a blank translation, no cue that names the segment as its
// source, and no cue without sources overlapping it in time. The frontend's
// missingTranslationSegments applies the same rule.
func Untranslated(segments, cues []map[string]any) []map[string]any {
	covered := map[string]bool{}
	type span struct{ start, end int64 }
	unlinked := []span{}
	for _, cue := range cues {
		if strings.TrimSpace(stringOf(cue["text"])) == "" {
			continue
		}
		ids, _ := cue["source_segment_ids"].([]any)
		linked := false
		for _, id := range ids {
			if key := strings.TrimSpace(stringOf(id)); key != "" {
				covered[key], linked = true, true
			}
		}
		if !linked {
			start, end := boundsOf(cue)
			unlinked = append(unlinked, span{start, end})
		}
	}
	missing := []map[string]any{}
	for _, segment := range segments {
		if strings.TrimSpace(stringOf(segment["source_text"])) == "" ||
			strings.TrimSpace(stringOf(segment["translated_text"])) != "" ||
			covered[stringOf(segment["id"])] {
			continue
		}
		start, end := boundsOf(segment)
		if !slices.ContainsFunc(unlinked, func(cue span) bool { return cue.start < end && cue.end > start }) {
			missing = append(missing, segment)
		}
	}
	return missing
}

// OwnWords makes a recording in Chinese its own Chinese track: a line nobody
// translated says what was said, in Traditional characters. Nothing of that is
// stored, so a correction of the transcript is one of the subtitles as well.
func OwnWords(segments, cues []map[string]any) ([]map[string]any, []map[string]any) {
	if !ChineseTalk(segments) {
		return segments, cues
	}
	// Earlier releases stored what the models wrote, and that was not always Traditional.
	segments, cues = inTraditional(segments, "translated_text"), inTraditional(cues, "text")
	missing := map[string]bool{}
	for _, segment := range Untranslated(segments, cues) {
		missing[stringOf(segment["id"])] = true
	}
	if len(missing) == 0 {
		return segments, cues
	}
	segments, stored := slices.Clone(segments), len(cues)
	cues = slices.Clone(cues)
	for i, segment := range segments {
		if !missing[stringOf(segment["id"])] {
			continue
		}
		row := cloneMap(segment)
		row["translated_text"] = textlayout.Traditional(stringOf(row["source_text"]))
		segments[i] = row
		if stored > 0 { // without any cue, the rows are the track
			cues = append(cues, map[string]any{"id": -int64Of(row["id"]), "start_ms": row["start_ms"], "end_ms": row["end_ms"],
				"text": row["translated_text"], "source_segment_ids": []any{stringOf(row["id"])}, "source_word_ranges": []any{}})
		}
	}
	slices.SortStableFunc(cues, func(a, b map[string]any) int {
		from, _ := boundsOf(a)
		to, _ := boundsOf(b)
		return cmp.Compare(from, to)
	})
	for i := range cues {
		cues[i] = cloneMap(cues[i])
		cues[i]["ordinal"] = i
	}
	return segments, cues
}

// IsOwnTrack reports segments whose subtitles say just what was said.
func IsOwnTrack(segments []map[string]any) bool {
	return len(segments) > 0 && !slices.ContainsFunc(segments, func(segment map[string]any) bool {
		return stringOf(segment["translated_text"]) != textlayout.Traditional(stringOf(segment["source_text"]))
	})
}

// inTraditional rewrites one field and copies only the rows it changes.
func inTraditional(rows []map[string]any, field string) []map[string]any {
	copied := false
	for i, row := range rows {
		text := stringOf(row[field])
		next := textlayout.Traditional(text)
		if next == text {
			continue
		}
		if !copied {
			rows, copied = slices.Clone(rows), true
		}
		rows[i] = cloneMap(row)
		rows[i][field] = next
	}
	return rows
}
