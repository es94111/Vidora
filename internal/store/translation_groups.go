package store

import (
	"database/sql"
	"strings"

	"github.com/es94111/vidora/internal/captions"
)

func translationCuesTx(tx *sql.Tx, videoID string) ([]map[string]any, error) {
	rows, err := tx.Query("SELECT "+cueColumns+" FROM translation_cues WHERE video_id = ? ORDER BY ordinal, id", videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cues []map[string]any
	for rows.Next() {
		cue, err := scanCue(rows)
		if err != nil {
			return nil, err
		}
		cues = append(cues, cue)
	}
	return cues, rows.Err()
}

// reconcileTranslationGroups carries intact sentences through a bulk source
// edit and removes the mirrored text of any sentence the edit invalidates. New words
// do, except in the rows listed as reworded.
func reconcileTranslationGroups(before, after, cues []map[string]any, reworded map[int64]bool) map[int64]TranslationCueInput {
	groups := captions.TranslationGroups(before, cues)
	if len(groups) == 0 {
		return nil
	}
	positions := make(map[int64]int, len(after))
	for i, segment := range after {
		positions[toInt(segment["id"])] = i
	}
	kept := map[int64]TranslationCueInput{}
	for _, group := range groups {
		members := before[group.SourceStart:group.SourceEnd]
		anchor := members[0]
		anchorID := toInt(anchor["id"])
		first, found := positions[anchorID]
		if !found {
			continue
		}
		unchanged := first+len(members) <= len(after)
		ids := make([]string, 0, len(members))
		for i, member := range members {
			if !unchanged {
				break
			}
			updated := after[first+i]
			if toInt(updated["id"]) != toInt(member["id"]) ||
				toInt(updated["start_ms"]) != toInt(member["start_ms"]) ||
				toInt(updated["end_ms"]) != toInt(member["end_ms"]) ||
				textOf(updated["source_text"]) != textOf(member["source_text"]) && !reworded[toInt(member["id"])] ||
				textOf(updated["translated_text"]) != textOf(member["translated_text"]) && !reworded[toInt(member["id"])] {
				unchanged = false
				break
			}
			ids = append(ids, textOf(member["id"]))
		}
		if unchanged {
			cue := cues[group.CueIndex]
			text := textOf(cue["text"])
			if respelled := textOf(after[first]["translated_text"]); respelled != textOf(anchor["translated_text"]) {
				text = respelled
			}
			kept[anchorID] = TranslationCueInput{
				StartMs: pointerTo(toInt(cue["start_ms"])), EndMs: pointerTo(toInt(cue["end_ms"])),
				Text: text, SourceSegmentIDs: ids,
			}
		} else if textOf(after[first]["translated_text"]) == textOf(anchor["translated_text"]) {
			after[first]["translated_text"] = ""
		}
	}
	return kept
}

func translationCueForSegment(segment map[string]any, id int64, kept map[int64]TranslationCueInput) (TranslationCueInput, bool) {
	if cue, ok := kept[id]; ok {
		return cue, true
	}
	text := textOf(segment["translated_text"])
	if strings.TrimSpace(text) == "" {
		return TranslationCueInput{}, false
	}
	return TranslationCueInput{
		StartMs: pointerTo(toInt(segment["start_ms"])), EndMs: pointerTo(toInt(segment["end_ms"])),
		Text: text, SourceSegmentIDs: []string{intString(id)},
	}, true
}
