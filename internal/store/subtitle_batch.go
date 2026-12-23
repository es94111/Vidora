package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/subtitles"
)

// manualBatchArchive is the subtitle snapshot reason a batch edit records.
const manualBatchArchive = "manual_batch"

// SubtitleBatch is the outcome of one batch edit.
//
// A stale BaseRevision reports Conflict with no changes instead of writing, so
// the caller can reload before applying.
type SubtitleBatch struct {
	Segments         []map[string]any
	Changes          []map[string]any
	Summary          string
	PreviousRevision int64
	Revision         int64
	Conflict         bool
}

// UpdateSubtitles applies cue operations as one revision.
//
// A nil result (with a nil error) means the video is missing or owned by
// somebody else, which the caller reports as 404.
func (s *Store) UpdateSubtitles(ctx context.Context, videoID string, operations []any, baseRevision *int64, owner *string, preview bool) (*SubtitleBatch, error) {
	result := &SubtitleBatch{}
	missing := true
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil {
			return err
		}
		if state == nil {
			return nil
		}
		missing = false
		current := toInt(state["current_subtitle_revision"])
		conflict := baseRevision != nil && *baseRevision != current
		if conflict && !preview {
			// A stale revision must not be applied; the caller reloads first.
			result.PreviousRevision, result.Revision, result.Conflict = current, current, true
			return nil
		}
		currentCues, err := readBatchCues(tx, videoID)
		if err != nil {
			return err
		}
		translations, err := translationCuesTx(tx, videoID)
		if err != nil {
			return err
		}
		if hasSplitLong(operations) {
			err := backfillSplitTranslations(tx, videoID, currentCues)
			if err != nil {
				return err
			}
			for _, group := range captions.TranslationGroups(currentCues, translations) {
				for _, member := range currentCues[group.SourceStart:group.SourceEnd] {
					member[subtitles.GroupedTranslationMember] = true
				}
			}
		}
		cues, changes, err := subtitles.ApplyOperations(currentCues, operations)
		if err != nil {
			return operationFailure(err)
		}
		reworded := map[int64]bool{}
		for _, raw := range operations {
			if operation, ok := raw.(map[string]any); ok && operation[subtitles.KeepTranslation] == true {
				reworded[toInt(operation["id"])] = true
			}
		}
		kept := reconcileTranslationGroups(currentCues, cues, translations, reworded)
		result.Segments = cues
		result.Changes = changes
		result.Summary = subtitles.Summarise(changes)
		result.PreviousRevision = current
		result.Revision = current
		result.Conflict = conflict
		if preview || conflict || len(changes) == 0 {
			return nil
		}
		if _, err := s.archiveSubtitles(tx, videoID, manualBatchArchive, segmentEditCoalesceSeconds); err != nil {
			return err
		}
		// Reading products are snapshotted and then flagged as stale by the
		// revision bump, so the viewer keeps them until they ask for a refresh.
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM translation_cues WHERE video_id = ?", videoID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM transcript_segments WHERE video_id = ?", videoID); err != nil {
			return err
		}
		// Cue ids are kept so a client (or another tab) can still address them.
		// Insert the retained ids first so an automatic id can never collide
		// with one that is about to be restored.
		inserts, err := prepareSegmentInserts(s.db, tx)
		if err != nil {
			return err
		}
		defer inserts.close()
		cueInsert, err := tx.Prepare(insertTranslationCueSQL)
		if err != nil {
			return err
		}
		defer cueInsert.Close()
		assigned := make(map[int]int64, len(cues))
		for index, cue := range cues {
			cueID := toInt(cue["id"])
			if cueID <= 0 {
				continue
			}
			if err := insertBatchCue(ctx, inserts, videoID, index, cue, &cueID); err != nil {
				return err
			}
			assigned[index] = cueID
		}
		for index, cue := range cues {
			if _, present := assigned[index]; present {
				continue
			}
			var cueID int64
			if err := insertBatchCue(ctx, inserts, videoID, index, cue, &cueID); err != nil {
				return err
			}
			assigned[index] = cueID
		}
		for index, cue := range cues {
			cue["id"] = assigned[index]
			if input, ok := translationCueForSegment(cue, assigned[index], kept); ok {
				if err := insertPreparedCue(cueInsert, videoID, index, input); err != nil {
					return err
				}
			}
		}
		if err := bumpSubtitleRevision(tx, videoID); err != nil {
			return err
		}
		result.Revision = current + 1
		return nil
	})
	if err != nil {
		return nil, err
	}
	if missing {
		return nil, nil
	}
	return result, nil
}

// readBatchCues loads every cue a batch edit may rewrite.
func readBatchCues(tx *sql.Tx, videoID string) ([]map[string]any, error) {
	rows, err := tx.Query(
		"SELECT id, ordinal, start_ms, end_ms, source_text, translated_text, "+
			"word_timings_json, speaker FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
		videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cues := make([]map[string]any, 0, 64)
	for rows.Next() {
		var id, ordinal, start, end int64
		var source, translated, timings, speaker string
		if err := rows.Scan(&id, &ordinal, &start, &end, &source, &translated, &timings, &speaker); err != nil {
			return nil, err
		}
		cues = append(cues, map[string]any{
			"id": id, "ordinal": ordinal, "start_ms": start, "end_ms": end,
			"source_text": source, "translated_text": translated,
			"word_timings": jsonLoads(timings, []any{}), "speaker": speaker,
		})
	}
	return cues, rows.Err()
}

// batchSegmentInserts are the two prepared inserts a bulk cue rewrite repeats
// per row, with and without a caller-supplied id.
type batchSegmentInserts struct {
	handle    *sql.DB
	withID    *sql.Stmt
	withoutID *sql.Stmt
}

// prepareSegmentInserts prepares both variants once per transaction.
func prepareSegmentInserts(handle *sql.DB, tx *sql.Tx) (batchSegmentInserts, error) {
	const columns = "video_id, ordinal, start_ms, end_ms, source_text, translated_text, " +
		"word_timings_json, speaker"
	inserts := batchSegmentInserts{handle: handle}
	var err error
	if inserts.withID, err = tx.Prepare(
		"INSERT INTO transcript_segments(id, " + columns + ") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"); err != nil {
		return batchSegmentInserts{}, err
	}
	if inserts.withoutID, err = tx.Prepare(db.ReturningID(handle, "id",
		"INSERT INTO transcript_segments("+columns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?)")); err != nil {
		inserts.withID.Close()
		return batchSegmentInserts{}, err
	}
	return inserts, nil
}

func (inserts batchSegmentInserts) close() {
	inserts.withID.Close()
	inserts.withoutID.Close()
}

// insertBatchCue writes one cue, reusing cueID when the caller kept the id.
func insertBatchCue(ctx context.Context, inserts batchSegmentInserts, videoID string, ordinal int, cue map[string]any, cueID *int64) error {
	start, end := toInt(cue["start_ms"]), toInt(cue["end_ms"])
	encoded, err := json.Marshal(NormalizedWordTimings(cue["word_timings"], start, end))
	if err != nil {
		encoded = []byte("[]")
	}
	speaker := clipRunes(strings.TrimSpace(textOf(cue["speaker"])), 40)
	values := []any{videoID, ordinal, start, end, textOf(cue["source_text"]),
		textOf(cue["translated_text"]), string(encoded), speaker}
	if *cueID > 0 {
		_, err := inserts.withID.Exec(append([]any{*cueID}, values...)...)
		return err
	}
	inserted, err := db.PreparedInsertID(ctx, inserts.handle, inserts.withoutID, values...)
	if err != nil {
		return err
	}
	*cueID = inserted
	return nil
}

// hasSplitLong reports whether any operation cuts cues into shorter pieces.
func hasSplitLong(operations []any) bool {
	for _, raw := range operations {
		operation, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if subtitles.OperationKind(operation) == "split_long" {
			return true
		}
	}
	return false
}

// backfillSplitTranslations gives cues the text of imported independent
// translation cues.
//
// An imported subtitle can keep its translation only in translation_cues while
// translated_text is empty. Splitting rebuilds those cues from the segment
// text, so recover the words first instead of dropping them.
func backfillSplitTranslations(tx *sql.Tx, videoID string, cues []map[string]any) error {
	byID := make(map[int64]map[string]any, len(cues))
	for _, cue := range cues {
		if _, present := cue["id"]; !present {
			continue
		}
		byID[int64(toInt(cue["id"]))] = cue
	}
	if len(byID) == 0 {
		return nil
	}
	rows, err := tx.Query(
		"SELECT text, source_segment_ids_json FROM translation_cues "+
			"WHERE video_id = ? ORDER BY ordinal, id", videoID)
	if err != nil {
		return err
	}
	type cueText struct {
		Text string
		IDs  []int64
	}
	translated := make([]cueText, 0, 32)
	for rows.Next() {
		var text, encoded string
		if err := rows.Scan(&text, &encoded); err != nil {
			rows.Close()
			return err
		}
		translated = append(translated, cueText{Text: text, IDs: sourceIDs(encoded)})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	pending := make(map[int64][]string, len(byID))
	for _, cue := range translated {
		text := strings.TrimSpace(cue.Text)
		if text == "" {
			continue
		}
		mapped := make([]int64, 0, len(cue.IDs))
		for _, sourceID := range cue.IDs {
			if _, present := byID[sourceID]; present {
				mapped = append(mapped, sourceID)
			}
		}
		if len(mapped) == 0 {
			continue
		}
		// Never duplicate a cue onto text that is already present.
		alreadyTranslated := false
		for _, sourceID := range mapped {
			if strings.TrimSpace(textOf(byID[sourceID]["translated_text"])) != "" {
				alreadyTranslated = true
				break
			}
		}
		if alreadyTranslated {
			continue
		}
		weights := make([]int, 0, len(mapped))
		for _, sourceID := range mapped {
			weights = append(weights, max(1, segmentation.DisplayWidth(textOf(byID[sourceID]["source_text"]))))
		}
		for index, piece := range segmentation.SplitText(text, len(mapped), weights) {
			if index >= len(mapped) {
				break
			}
			if piece != "" {
				pending[mapped[index]] = append(pending[mapped[index]], piece)
			}
		}
	}
	for sourceID, pieces := range pending {
		byID[sourceID]["translated_text"] = strings.Join(pieces, "\n")
	}
	return nil
}

// sourceIDs decodes a cue's source segment ids, which may be stored as JSON
// strings or numbers.
func sourceIDs(encoded string) []int64 {
	ids := make([]int64, 0, 4)
	for _, raw := range jsonLoads(encoded, []any{}).([]any) {
		ids = append(ids, int64(toInt(raw)))
	}
	return ids
}

// operationFailure turns a rejected batch into the validation error the API
// reports as 400.
func operationFailure(err error) error {
	var operation *subtitles.OperationError
	if errors.As(err, &operation) {
		return &ValidationError{Reason: operation.Message}
	}
	return err
}
