package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Candidate translations and the apply path, mirrored from
// vidora/store.py (save/get_translation_preview, update_translations).
//
// A candidate is stored next to the live subtitles instead of in them: a long
// AI pass must never overwrite text a reviewer has not accepted, and the
// revision recorded with the candidate is what makes a stale one detectable.

// TranslationPreviewTTL is how long an unapplied candidate stays readable.
const TranslationPreviewTTL = 24 * time.Hour

// TranslationPreview is one stored candidate translation.
type TranslationPreview struct {
	ID              string `json:"id"`
	VideoID         string `json:"video_id"`
	BaseRevision    int64  `json:"base_revision"`
	SourceDigest    string `json:"source_digest"`
	Items           []any  `json:"items"`
	TranslationCues []any  `json:"translation_cues"`
	CreatedAt       string `json:"created_at"`
	ExpiresAt       string `json:"expires_at"`
	Stale           bool   `json:"stale"`
}

// TranslationText is one segment's new translated text.
type TranslationText struct {
	ID   int64
	Text string
}

// TranslationSourceDigest fingerprints the source text a translation batch was
// produced from, so a candidate cannot be applied to changed subtitles.
func TranslationSourceDigest(rows []map[string]any) string {
	hasher := sha256.New()
	for _, row := range rows {
		fmt.Fprintf(hasher, "%d\x1f%s\x1e", toInt(row["id"]), textOf(row["source_text"]))
	}
	return hex.EncodeToString(hasher.Sum(nil))[:32]
}

// GetTranslationPreview returns one owner's candidate and whether the revision
// it was built on is still current. An expired candidate is removed and reads
// as missing.
func (s *Store) GetTranslationPreview(ctx context.Context, videoID, previewID string, owner *string) (*TranslationPreview, error) {
	var preview *TranslationPreview
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil || state == nil {
			return err
		}
		preview, err = readTranslationPreview(tx, videoID, previewID, textOf(state["owner"]))
		if err != nil || preview == nil {
			return err
		}
		if preview.ExpiresAt <= s.timestamp() {
			if _, err := tx.Exec("DELETE FROM translation_previews WHERE id = ?", previewID); err != nil {
				return err
			}
			preview = nil
			return nil
		}
		preview.Stale = toInt(state["current_subtitle_revision"]) != preview.BaseRevision
		return nil
	})
	if err != nil {
		return nil, err
	}
	return preview, nil
}

// readTranslationPreview loads the stored row; expiry is the caller's call.
func readTranslationPreview(tx *sql.Tx, videoID, previewID, owner string) (*TranslationPreview, error) {
	var (
		preview              TranslationPreview
		itemsJSON, cuesJSON  string
		createdAt, expiresAt string
		digest               string
	)
	err := tx.QueryRow(
		"SELECT id, video_id, base_revision, source_digest, items_json, cues_json, created_at, "+
			"expires_at FROM translation_previews WHERE id = ? AND video_id = ? AND owner = ?",
		previewID, videoID, owner).Scan(
		&preview.ID, &preview.VideoID, &preview.BaseRevision, &digest, &itemsJSON, &cuesJSON,
		&createdAt, &expiresAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	preview.SourceDigest = digest
	preview.Items = jsonList(itemsJSON)
	preview.TranslationCues = jsonList(cuesJSON)
	preview.CreatedAt = createdAt
	preview.ExpiresAt = expiresAt
	return &preview, nil
}

// jsonList decodes a stored JSON array, treating anything else as empty.
func jsonList(raw string) []any {
	decoded := jsonLoads(raw, []any{})
	if items, ok := decoded.([]any); ok {
		return items
	}
	return []any{}
}

// SaveTranslationPreview persists a candidate without touching live subtitles.
//
// A nil result with a nil error means the video is missing or owned by somebody
// else, which the caller reports as 404.
func (s *Store) SaveTranslationPreview(ctx context.Context, videoID string, translations []TranslationText, translationCues []any, owner *string, baseRevision int64, sourceDigest string) (*TranslationPreview, error) {
	previewID := newUUID()
	now := s.now().UTC()
	createdAt := FormatTimestamp(now)
	expiresAt := FormatTimestamp(now.Add(TranslationPreviewTTL))
	updates := make(map[int64]string, len(translations))
	for _, item := range translations {
		updates[item.ID] = truncateRunes(strings.TrimSpace(item.Text), MaxSegmentTextLength)
	}
	if len(updates) == 0 {
		return nil, validationf("候選譯文不完整，沒有儲存。")
	}
	covered := map[int64]bool{}
	for _, raw := range translationCues {
		cue, _ := raw.(map[string]any)
		ids, _ := cue["source_segment_ids"].([]any)
		if len(ids) > 1 && strings.TrimSpace(textOf(cue["text"])) != "" && updates[toInt(ids[0])] != "" {
			for _, id := range ids {
				covered[toInt(id)] = true
			}
		}
	}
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
		if toInt(state["current_subtitle_revision"]) != baseRevision {
			return validationf("字幕已在翻譯期間變更，候選結果未儲存。")
		}
		rows, err := readTranslationSources(tx, videoID, "ORDER BY ordinal, id")
		if err != nil {
			return err
		}
		current := make(map[int64]bool, len(rows))
		for _, row := range rows {
			current[toInt(row["id"])] = true
		}
		aligned := len(current) == len(updates)
		for id := range updates {
			if !current[id] {
				aligned = false
			}
		}
		if !aligned || TranslationSourceDigest(rows) != sourceDigest {
			return validationf("字幕內容已在翻譯期間變更，候選結果未儲存。")
		}
		items := make([]any, 0, len(rows))
		for _, row := range rows {
			id := toInt(row["id"])
			if updates[id] == "" && !covered[id] && strings.TrimSpace(textOf(row["source_text"])) != "" {
				return validationf("候選譯文不完整，沒有儲存。")
			}
			items = append(items, map[string]any{
				"id":             id,
				"start_ms":       toInt(row["start_ms"]),
				"end_ms":         toInt(row["end_ms"]),
				"source_text":    textOf(row["source_text"]),
				"current_text":   textOf(row["translated_text"]),
				"candidate_text": updates[id],
			})
		}
		cues := translationCues
		if cues == nil {
			cues = []any{}
		}
		if _, err := tx.Exec("DELETE FROM translation_previews WHERE expires_at <= ?", createdAt); err != nil {
			return err
		}
		_, err = tx.Exec(
			"INSERT INTO translation_previews(id, video_id, owner, base_revision, source_digest, "+
				"items_json, cues_json, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			previewID, videoID, textOf(state["owner"]), baseRevision, sourceDigest,
			marshalJSON(items), marshalJSON(cues), createdAt, expiresAt)
		return err
	})
	if err != nil {
		return nil, err
	}
	if missing {
		return nil, nil
	}
	return s.GetTranslationPreview(ctx, videoID, previewID, owner)
}

// readTranslationSources loads the segment rows a translation batch reads,
// optionally with an ORDER BY clause.
func readTranslationSources(tx *sql.Tx, videoID, order string) ([]map[string]any, error) {
	statement := "SELECT id, start_ms, end_ms, source_text, translated_text " +
		"FROM transcript_segments WHERE video_id = ?"
	if order != "" {
		statement += " " + order
	}
	rows, err := tx.Query(statement, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]map[string]any, 0, 32)
	for rows.Next() {
		var id, start, end int64
		var source, translated sql.NullString
		if err := rows.Scan(&id, &start, &end, &source, &translated); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{
			"id":              id,
			"start_ms":        start,
			"end_ms":          end,
			"source_text":     nullableString(pointerOf(source)),
			"translated_text": nullableString(pointerOf(translated)),
		})
	}
	return items, rows.Err()
}

// UpdateTranslations writes a translation batch as one revision.
//
// Expected sources, cue coverage and the expected revision are all preconditions
// of the same write: a batch translated from text that has since changed must be
// rejected, never partially applied. A nil result with a nil error means the
// video is missing or owned by somebody else.
func (s *Store) UpdateTranslations(ctx context.Context, videoID string, translations []TranslationText, owner *string, expectedSources map[int64]string, translationCues []any, expectedRevision *int64) ([]map[string]any, error) {
	return s.updateTranslations(ctx, videoID, translations, owner, expectedSources, translationCues, expectedRevision, "", "")
}

var (
	ErrTranslationJobCancelled = errors.New("翻譯工作已取消")
	ErrTranslationJobLeaseLost = errors.New("翻譯工作執行權已失效")
)

// UpdateJobTranslations checks the worker's lease and cancellation in the
// transaction that checks the revision and writes the live subtitles.
func (s *Store) UpdateJobTranslations(ctx context.Context, jobID, leaseOwner, videoID string, translations []TranslationText, owner *string, expectedSources map[int64]string, translationCues []any, expectedRevision *int64) ([]map[string]any, error) {
	return s.updateTranslations(ctx, videoID, translations, owner, expectedSources, translationCues, expectedRevision, jobID, leaseOwner)
}

func (s *Store) updateTranslations(ctx context.Context, videoID string, translations []TranslationText, owner *string, expectedSources map[int64]string, translationCues []any, expectedRevision *int64, jobID, leaseOwner string) ([]map[string]any, error) {
	cueRows := translationCues
	missing := true
	asked := s.timestamp() // the wait for the database does not count, see subtitleWrite
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if jobID != "" {
			var cancelled bool
			err := tx.QueryRowContext(ctx, "SELECT cancel_requested FROM processing_jobs"+
				" WHERE id = ? AND video_id = ? AND status = 'running' AND lease_owner = ?"+
				" AND (lease_expires_at IS NULL OR lease_expires_at >= ?)",
				jobID, videoID, leaseOwner, asked).Scan(&cancelled)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				return ErrTranslationJobLeaseLost
			case err != nil:
				return err
			case cancelled:
				return ErrTranslationJobCancelled
			}
		}
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil {
			return err
		}
		if state == nil {
			return nil
		}
		missing = false
		if expectedRevision != nil && toInt(state["current_subtitle_revision"]) != *expectedRevision {
			return validationf("字幕修訂已變更，請重新翻譯。")
		}
		normalized := make([]TranslationText, 0, len(translations))
		translationIDs := make(map[int64]bool, len(translations))
		for _, item := range translations {
			normalized = append(normalized, TranslationText{
				ID:   item.ID,
				Text: truncateRunes(strings.TrimSpace(item.Text), MaxSegmentTextLength),
			})
			translationIDs[item.ID] = true
		}
		actual, err := readActualTranslations(tx, videoID)
		if err != nil {
			return err
		}
		for id, source := range expectedSources {
			row, present := actual[id]
			if !present || textOf(row["source_text"]) != source {
				return validationf("字幕原文已在翻譯期間變更，請重新翻譯。")
			}
		}
		for id := range translationIDs {
			if _, present := actual[id]; !present {
				return validationf("字幕片段已變更，請重新翻譯。")
			}
		}
		cues, err := liveCueRows(tx, videoID)
		if err != nil {
			return err
		}
		doomed := make([]int64, 0, len(cues))
		for _, cue := range cues {
			intersects := false
			covered := true
			for _, id := range cue.Sources {
				if translationIDs[id] {
					intersects = true
				} else {
					covered = false
				}
			}
			if intersects && !covered {
				return validationf("重新翻譯前，請先選取這段譯文對應的所有原文字幕。")
			}
			if intersects {
				doomed = append(doomed, cue.ID)
			}
		}
		var translated int
		err = tx.QueryRow(
			"SELECT 1 FROM transcript_segments WHERE video_id = ? AND translated_text != '' LIMIT 1",
			videoID).Scan(&translated)
		switch {
		case err == nil:
			if _, err := s.archiveSubtitles(tx, videoID, ArchiveRetranslate, 0); err != nil {
				return err
			}
		case err != sql.ErrNoRows:
			return err
		}
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		texts, last := make([][]any, 0, len(normalized)), map[int64]int{} // every id was found in this video above
		for i, item := range normalized {
			last[item.ID] = i
		}
		for i, item := range normalized {
			if last[item.ID] == i {
				texts = append(texts, []any{item.ID, item.Text})
			}
		}
		if err := bulkUpdate(tx, "transcript_segments", []bulkColumn{translationColumn}, texts); err != nil {
			return err
		}
		if err := bulkDelete(tx, "translation_cues", doomed); err != nil {
			return err
		}
		pending := cueRows
		if len(pending) == 0 {
			pending = autoTranslationCues(normalized, actual)
		}
		if err := insertTranslationCues(tx, videoID, pending, translationIDs, actual); err != nil {
			return err
		}
		if err := normalizeCueOrdinals(tx, videoID); err != nil {
			return err
		}
		return bumpSubtitleRevision(tx, videoID)
	})
	if err != nil {
		return nil, err
	}
	if missing {
		return nil, nil
	}
	return s.ListSegments(ctx, videoID, owner)
}

// readActualTranslations loads the rows a translation batch addresses.
func readActualTranslations(tx *sql.Tx, videoID string) (map[int64]map[string]any, error) {
	rows, err := tx.Query(
		"SELECT id, start_ms, end_ms, source_text, word_timings_json FROM transcript_segments "+
			"WHERE video_id = ?", videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	actual := make(map[int64]map[string]any, 32)
	for rows.Next() {
		var id, start, end int64
		var source, timings sql.NullString
		if err := rows.Scan(&id, &start, &end, &source, &timings); err != nil {
			return nil, err
		}
		actual[id] = map[string]any{
			"id":                id,
			"start_ms":          start,
			"end_ms":            end,
			"source_text":       nullableString(pointerOf(source)),
			"word_timings_json": nullableString(pointerOf(timings)),
		}
	}
	return actual, rows.Err()
}

// liveCue is one stored cue's id and the segments it covers.
type liveCue struct {
	ID      int64
	Sources []int64
}

// liveCueRows lists the live cues so a retranslation can tell which ones it
// replaces and which ones it would leave dangling.
func liveCueRows(tx *sql.Tx, videoID string) ([]liveCue, error) {
	rows, err := tx.Query(
		"SELECT id, source_segment_ids_json FROM translation_cues WHERE video_id = ?", videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := make([]liveCue, 0, 32)
	for rows.Next() {
		var id int64
		var encoded sql.NullString
		if err := rows.Scan(&id, &encoded); err != nil {
			return nil, err
		}
		all = append(all, liveCue{ID: id, Sources: sourceIDs(encoded.String)})
	}
	return all, rows.Err()
}

// autoTranslationCues builds one cue per translated segment, which is what a
// batch without explicit cue mapping produces.
func autoTranslationCues(translations []TranslationText, actual map[int64]map[string]any) []any {
	cues := make([]any, 0, len(translations))
	for _, item := range translations {
		if item.Text == "" {
			continue
		}
		row, present := actual[item.ID]
		if !present {
			continue
		}
		cues = append(cues, map[string]any{
			"text":               item.Text,
			"start_ms":           toInt(row["start_ms"]),
			"end_ms":             toInt(row["end_ms"]),
			"source_segment_ids": []any{item.ID},
		})
	}
	return cues
}

// insertTranslationCues writes the cue rows a translation batch produced.
func insertTranslationCues(tx *sql.Tx, videoID string, pending []any, translationIDs map[int64]bool, actual map[int64]map[string]any) error {
	written := cueBatch{videoID: videoID}
	for _, raw := range pending {
		cue, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		sources, err := intList(cue["source_segment_ids"])
		if err != nil {
			return validationf("譯文片段的原文來源無效。")
		}
		if len(sources) == 0 {
			return validationf("譯文片段的原文來源無效。")
		}
		for _, id := range sources {
			if !translationIDs[id] {
				return validationf("譯文片段的原文來源無效。")
			}
		}
		rows := make([]map[string]any, 0, len(sources))
		for _, id := range sources {
			rows = append(rows, actual[id])
		}
		lower, upper := boundsOf(rows)
		start := lower
		if value, present := cue["start_ms"]; present && value != nil {
			start = toInt(value)
		}
		if start < 0 {
			start = 0
		}
		end := upper
		if value, present := cue["end_ms"]; present && value != nil {
			end = toInt(value)
		}
		if end < start+1 {
			end = start + 1
		}
		if start < lower || end > upper {
			return validationf("譯文片段時間必須位於來源字幕範圍內。")
		}
		text := truncateRunes(strings.TrimSpace(textOf(cue["text"])), MaxSegmentTextLength)
		if text == "" {
			continue
		}
		ranges := cue["source_word_ranges"]
		if _, ok := ranges.([]any); !ok {
			ranges = []any{}
		}
		ids := make([]string, 0, len(sources))
		for _, id := range sources {
			ids = append(ids, fmt.Sprint(id))
		}
		err = written.add(0, TranslationCueInput{
			StartMs:          &start,
			EndMs:            &end,
			Text:             text,
			SourceSegmentIDs: ids,
			SourceWordRanges: ranges.([]any),
		})
		if err != nil {
			return err
		}
	}
	return written.write(tx)
}

// intList coerces a decoded id list, rejecting anything that is not a whole
// number so a malformed candidate cannot address the wrong segment.
func intList(value any) ([]int64, error) {
	items, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("store: expected a list of segment ids")
	}
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		switch item.(type) {
		case int, int64, float64, json.Number:
			ids = append(ids, toInt(item))
		default:
			return nil, fmt.Errorf("store: segment id %v is not a number", item)
		}
	}
	return ids, nil
}

// boundsOf reports the first start and last end of the source rows.
func boundsOf(rows []map[string]any) (int64, int64) {
	lower, upper := int64(0), int64(0)
	for index, row := range rows {
		start, end := toInt(row["start_ms"]), toInt(row["end_ms"])
		if index == 0 || start < lower {
			lower = start
		}
		if index == 0 || end > upper {
			upper = end
		}
	}
	return lower, upper
}
