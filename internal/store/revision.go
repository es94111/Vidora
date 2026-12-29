package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/db"
)

// Subtitle revisions and transcript versions, mirrored from vidora/store.py.
//
// A revision is the unit of subtitle change. Overwriting the live subtitles
// first snapshots them, so a bad import or a wrong AI pass can always be traced
// back to what was there before. The conflict rule is part of the contract: a
// client that saved against a stale revision must be told, never silently
// applied on top of someone else's edit.

// Subtitle archive reasons, stored with each snapshot.
const (
	ArchiveSourceSwitch = "source-switch"
	ArchiveReplace      = "replace"
	ArchiveManualBatch  = "manual_batch"
	ArchiveRetranslate  = "retranslate"
)

// MaxSegmentTextLength bounds one source or translated segment.
const MaxSegmentTextLength = 10000

// RevisionState is the answer to "may this client still write?".
type RevisionState struct {
	Current  int64
	Conflict bool
}

// CheckSubtitleRevision reports the live revision and whether the caller's base
// revision is stale.
//
// A nil base revision means the caller is not participating in optimistic
// concurrency (the import path), which is not a conflict.
func (s *Store) CheckSubtitleRevision(ctx context.Context, videoID string, owner *string, baseRevision *int64) (RevisionState, error) {
	state, err := s.OwnedContext(ctx, videoID, owner)
	if err != nil {
		return RevisionState{}, err
	}
	if state == nil {
		return RevisionState{}, ErrNotFound
	}
	current := toInt(state["current_subtitle_revision"])
	if baseRevision != nil && *baseRevision != current {
		return RevisionState{Current: current, Conflict: true}, nil
	}
	return RevisionState{Current: current}, nil
}

// bumpSubtitleRevision advances the live revision.
func bumpSubtitleRevision(tx *sql.Tx, videoID string) error {
	_, err := tx.Exec(
		"UPDATE videos SET current_subtitle_revision = current_subtitle_revision + 1 WHERE id = ?",
		videoID)
	return err
}

// videoContextTx reads the bookkeeping columns inside a transaction.
func videoContextTx(tx *sql.Tx, videoID string) (map[string]any, error) {
	var id, owner string
	var mediaKey sql.NullString
	var sourceVersion, revision int64
	err := tx.QueryRow(
		"SELECT id, owner, media_key, current_source_version, current_subtitle_revision "+
			"FROM videos WHERE id = ?", videoID).Scan(
		&id, &owner, &mediaKey, &sourceVersion, &revision)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"video_id":                  id,
		"owner":                     owner,
		"media_key":                 nullableString(pointerOf(mediaKey)),
		"current_source_version":    sourceVersion,
		"current_subtitle_revision": revision,
	}, nil
}

// ArchiveSubtitles snapshots the live subtitles before they are overwritten.
//
// A video that already holds a snapshot for its current revision is left alone,
// and “coalesceSeconds“ folds rapid edits into the snapshot taken just before:
// ten keystrokes should not become ten versions.
func (s *Store) archiveSubtitles(tx *sql.Tx, videoID, reason string, coalesceSeconds int) (string, error) {
	state, err := videoContextTx(tx, videoID)
	if err != nil || state == nil {
		return "", err
	}
	revision := toInt(state["current_subtitle_revision"])
	var found int
	err = tx.QueryRow(
		"SELECT 1 FROM transcript_segments WHERE video_id = ? LIMIT 1", videoID).Scan(&found)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	err = tx.QueryRow(
		"SELECT 1 FROM transcript_versions WHERE video_id = ? AND revision = ?",
		videoID, revision).Scan(&found)
	if err == nil {
		return "", nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	if coalesceSeconds > 0 {
		cutoff := FormatTimestamp(s.now().UTC().Add(-timeSeconds(coalesceSeconds)))
		err = tx.QueryRow(
			"SELECT 1 FROM transcript_versions WHERE video_id = ? AND created_at >= ?",
			videoID, cutoff).Scan(&found)
		if err == nil {
			return "", nil
		}
		if err != sql.ErrNoRows {
			return "", err
		}
	}
	sourceVersion := toInt(state["current_source_version"])
	var assetID sql.NullString
	err = tx.QueryRow(
		"SELECT id FROM media_assets WHERE video_id = ? AND source_version = ? "+
			"ORDER BY created_at DESC LIMIT 1", videoID, sourceVersion).Scan(&assetID)
	if err != nil && err != sql.ErrNoRows {
		return "", err
	}
	versionID := newUUID()
	if _, err := tx.Exec(
		"INSERT INTO transcript_versions(id, video_id, owner, kind, revision, source_version, "+
			"source_asset_id, reason, created_at) VALUES (?, ?, ?, 'archived', ?, ?, ?, ?, ?)",
		versionID, videoID, textOf(state["owner"]), revision, sourceVersion,
		nullableString(pointerOf(assetID)), truncateRunes(reason, 80), s.timestamp()); err != nil {
		return "", err
	}
	if db.IsPostgres(s.db) {
		if err := archivePostgresSubtitles(tx, videoID, versionID); err != nil {
			return "", err
		}
		return versionID, nil
	}
	if _, err := tx.Exec(
		"INSERT INTO transcript_version_segments(version_id, ordinal, start_ms, end_ms, source_text, "+
			"translated_text, word_timings_json, speaker) "+
			"SELECT ?, ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, speaker "+
			"FROM transcript_segments WHERE video_id = ? ORDER BY ordinal",
		versionID, videoID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(
		"INSERT INTO transcript_version_translation_cues(version_id, ordinal, start_ms, end_ms, text, "+
			"source_segment_ids_json, source_word_ranges_json) "+
			"SELECT ?, ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json "+
			"FROM translation_cues WHERE video_id = ? ORDER BY ordinal",
		versionID, videoID); err != nil {
		return "", err
	}
	return versionID, nil
}

// archiveReadingAssets snapshots the generated reading products.
func (s *Store) archiveReadingAssets(tx *sql.Tx, videoID string, kinds []string) error {
	state, err := videoContextTx(tx, videoID)
	if err != nil || state == nil {
		return err
	}
	statement := "SELECT kind, body FROM reading_assets WHERE video_id = ?"
	args := []any{videoID}
	if kinds != nil {
		if len(kinds) == 0 {
			return nil
		}
		statement += " AND kind IN (" + placeholders(len(kinds)) + ")"
		for _, kind := range kinds {
			args = append(args, kind)
		}
	}
	type asset struct{ Kind, Body string }
	assets := make([]asset, 0, 8)
	rows, err := tx.Query(statement, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var item asset
		if err := rows.Scan(&item.Kind, &item.Body); err != nil {
			rows.Close()
			return err
		}
		assets = append(assets, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	created := s.timestamp()
	for _, item := range assets {
		var version int64
		if err := tx.QueryRow(
			"SELECT COALESCE(MAX(version), 0) + 1 FROM reading_asset_versions "+
				"WHERE video_id = ? AND kind = ?", videoID, item.Kind).Scan(&version); err != nil {
			return err
		}
		if _, err := tx.Exec(
			"INSERT INTO reading_asset_versions(video_id, owner, kind, version, body, status, "+
				"source_revision, created_at) VALUES (?, ?, ?, ?, ?, 'superseded', ?, ?)",
			videoID, textOf(state["owner"]), item.Kind, version, item.Body,
			toInt(state["current_subtitle_revision"]), created); err != nil {
			return err
		}
	}
	return nil
}

// placeholders renders n comma separated question marks.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func timeSeconds(seconds int) time.Duration {
	return time.Duration(seconds) * time.Second
}

// NormalizedWordTimings clamps word timings to the segment they belong to.
//
// Out-of-range words are dropped rather than clipped to zero length: a word
// with no duration cannot be highlighted, and keeping it would make the
// karaoke follow a position the audio never reaches.
func NormalizedWordTimings(value any, startMs, endMs int64) []any {
	items, ok := value.([]any)
	if !ok {
		return []any{}
	}
	type word struct {
		Text       string
		Start, End int64
	}
	words := make([]word, 0, len(items))
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		text := strings.TrimSpace(textOf(item["text"]))
		start, err := wordBound(item, "start_ms", "start")
		if err {
			continue
		}
		end, failed := wordBound(item, "end_ms", "end")
		if failed {
			continue
		}
		if start < startMs {
			start = startMs
		}
		if end > endMs {
			end = endMs
		}
		if text != "" && end > start {
			words = append(words, word{Text: truncateRunes(text, 500), Start: start, End: end})
		}
	}
	sort.SliceStable(words, func(left, right int) bool {
		if words[left].Start != words[right].Start {
			return words[left].Start < words[right].Start
		}
		return words[left].End < words[right].End
	})
	timings := make([]any, 0, len(words))
	for _, item := range words {
		timings = append(timings, map[string]any{
			"text":     item.Text,
			"start_ms": item.Start,
			"end_ms":   item.End,
		})
	}
	return timings
}

// wordBound reads a millisecond bound, falling back to the seconds field the
// provider API uses. The second return value reports a value that cannot be
// converted, which drops the word.
func wordBound(item map[string]any, millisKey, secondsKey string) (int64, bool) {
	if raw, present := item[millisKey]; present && raw != nil {
		number, ok := toFloat(raw)
		if !ok || math.IsNaN(number) || math.IsInf(number, 0) {
			return 0, true
		}
		return int64(number), false
	}
	number, ok := toFloat(item[secondsKey])
	if !ok {
		if item[secondsKey] == nil {
			return 0, false
		}
		return 0, true
	}
	return int64(math.RoundToEven(number * 1000)), false
}

// TranslationCueInput is one translated cue to write with a segment batch.
type TranslationCueInput struct {
	StartMs          *int64
	EndMs            *int64
	Text             string
	SourceSegmentIDs []string
	SourceWordRanges []any
	// internal marks cue ids that already refer to the segments just inserted,
	// which is how the auto-generated cues address them.
	internal bool
}

// SegmentInput is one transcript segment to write.
type SegmentInput struct {
	Ordinal        int
	StartMs        int64
	EndMs          int64
	SourceText     string
	TranslatedText string
	Speaker        string
	WordTimings    string
	ExternalID     *string
}

// NormaliseSegments validates a segment batch the way store.replace_segments
// does, keeping the caller's ordinal so cue mapping stays addressable.
func NormaliseSegments(items []map[string]any) []SegmentInput {
	normalized := make([]SegmentInput, 0, len(items))
	for index, item := range items {
		start := toInt(item["start_ms"])
		if start < 0 {
			start = 0
		}
		end := start + 1
		if raw, present := item["end_ms"]; present {
			end = toInt(raw)
		}
		if end < start+1 {
			end = start + 1
		}
		source := firstPresent(item, "source_text", "original_text", "text")
		translated := firstPresent(item, "translated_text", "translation")
		speaker := strings.TrimSpace(textOf(item["speaker"]))
		words := item["word_timings"]
		if _, present := item["word_timings"]; !present {
			words = item["words"]
		}
		if strings.TrimSpace(source) == "" && strings.TrimSpace(translated) == "" {
			continue
		}
		encoded, err := json.Marshal(NormalizedWordTimings(words, start, end))
		if err != nil {
			encoded = []byte("[]")
		}
		segment := SegmentInput{
			Ordinal:        index,
			StartMs:        start,
			EndMs:          end,
			SourceText:     truncateRunes(source, MaxSegmentTextLength),
			TranslatedText: truncateRunes(translated, MaxSegmentTextLength),
			Speaker:        truncateRunes(speaker, 40),
			WordTimings:    string(encoded),
		}
		if raw, present := item["id"]; present && raw != nil {
			id := textOf(raw)
			segment.ExternalID = &id
		}
		normalized = append(normalized, segment)
	}
	return normalized
}

// firstPresent returns the first key that exists, mirroring dict.get chaining.
func firstPresent(item map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, present := item[key]; present {
			return textOf(value)
		}
	}
	return ""
}

// insertTranslationCueSQL writes one translated cue row; callers that insert
// many cues in a loop prepare it once and use insertPreparedCue.
const insertTranslationCueSQL = "INSERT INTO translation_cues(video_id, ordinal, start_ms, end_ms, text, " +
	"source_segment_ids_json, source_word_ranges_json) VALUES (?, ?, ?, ?, ?, ?, ?)"

// insertTranslationCue writes one translated cue.
func insertTranslationCue(tx *sql.Tx, videoID string, ordinal int, cue TranslationCueInput) error {
	statement, err := tx.Prepare(insertTranslationCueSQL)
	if err != nil {
		return err
	}
	defer statement.Close()
	return insertPreparedCue(statement, videoID, ordinal, cue)
}

// insertPreparedCue writes one cue through an already prepared statement.
func insertPreparedCue(statement *sql.Stmt, videoID string, ordinal int, cue TranslationCueInput) error {
	start := int64(0)
	if cue.StartMs != nil {
		start = *cue.StartMs
	}
	end := int64(0)
	if cue.EndMs != nil {
		end = *cue.EndMs
	}
	segments, err := json.Marshal(cue.SourceSegmentIDs)
	if err != nil {
		return err
	}
	ranges, err := json.Marshal(cue.SourceWordRanges)
	if err != nil {
		return err
	}
	_, err = statement.Exec(videoID, ordinal, start, end, cue.Text, string(segments), string(ranges))
	return err
}

// normalizeCueOrdinals renumbers cues by their position in time.
func normalizeCueOrdinals(tx *sql.Tx, videoID string) error {
	rows, err := tx.Query(
		"SELECT id FROM translation_cues WHERE video_id = ? ORDER BY start_ms, end_ms, id", videoID)
	if err != nil {
		return err
	}
	ids := make([]int64, 0, 32)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	update, err := tx.Prepare("UPDATE translation_cues SET ordinal = ? WHERE id = ?")
	if err != nil {
		return err
	}
	defer update.Close()
	for ordinal, id := range ids {
		if _, err := update.Exec(ordinal, id); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceSegments rewrites a video's subtitles as one revision.
//
// A nil cues argument means "one cue per translated segment", which is what the
// import path relies on. Supplied cues are validated against the segments they
// claim to translate, so a translation can never point at text that is not
// there.
func (s *Store) ReplaceSegments(ctx context.Context, videoID string, segments []map[string]any, owner *string, cues []TranslationCueInput, leases ...SubtitleWriteLease) ([]map[string]any, error) {
	return s.replaceSegments(ctx, videoID, segments, owner, cues, "", nil, leases)
}

// VerbatimReason marks a recogniser output before any dictionary, conversion or proofreading.
const VerbatimReason = "stt-verbatim"

// SaveVerbatim publishes and snapshots the recogniser's actual words in one transaction.
// The existing version reader also handles compressed PostgreSQL archives.
func (s *Store) SaveVerbatim(ctx context.Context, videoID string, segments []map[string]any, owner *string, model string, lease SubtitleWriteLease) ([]map[string]any, error) {
	if model == "" {
		model = "unknown"
	}
	return s.replaceSegments(ctx, videoID, segments, owner, nil, model, nil, []SubtitleWriteLease{lease})
}

// PrepareTranscript only replaces the revision this job just recorded.
func (s *Store) PrepareTranscript(ctx context.Context, videoID string, segments []map[string]any, owner *string, expected int64, lease SubtitleWriteLease) ([]map[string]any, error) {
	return s.replaceSegments(ctx, videoID, segments, owner, nil, "", &expected, []SubtitleWriteLease{lease})
}

func (s *Store) replaceSegments(ctx context.Context, videoID string, segments []map[string]any, owner *string, cues []TranslationCueInput, rawModel string, expected *int64, leases []SubtitleWriteLease) ([]map[string]any, error) {
	normalized := NormaliseSegments(segments)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.checkSubtitleWriteLease(ctx, tx, videoID, leases); err != nil {
			return err
		}
		state, err := videoContextTx(tx, videoID)
		if err != nil {
			return err
		}
		if state == nil {
			return ErrNotFound
		}
		if owner != nil && textOf(state["owner"]) != *owner {
			return ErrNotFound
		}
		if expected != nil && toInt(state["current_subtitle_revision"]) != *expected {
			return ErrStaleCorrection
		}
		if _, err := s.archiveSubtitles(tx, videoID, ArchiveReplace, 0); err != nil {
			return err
		}
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM translation_cues WHERE video_id = ?", videoID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM transcript_segments WHERE video_id = ?", videoID); err != nil {
			return err
		}
		byExternalID := map[string]int64{}
		byOrdinal := map[int]int64{}
		sourceInfo := map[int64]SegmentInput{}
		segmentInsert, err := tx.PrepareContext(ctx, db.ReturningID(s.db, "id",
			"INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text, "+
				"translated_text, word_timings_json, speaker) VALUES (?, ?, ?, ?, ?, ?, ?, ?)"))
		if err != nil {
			return err
		}
		defer segmentInsert.Close()
		for _, segment := range normalized {
			segmentID, err := db.PreparedInsertID(ctx, s.db, segmentInsert,
				videoID, segment.Ordinal, segment.StartMs, segment.EndMs, segment.SourceText,
				segment.TranslatedText, segment.WordTimings, segment.Speaker)
			if err != nil {
				return err
			}
			if segment.ExternalID != nil {
				byExternalID[*segment.ExternalID] = segmentID
			}
			byOrdinal[segment.Ordinal] = segmentID
			sourceInfo[segmentID] = segment
		}
		pending := make([]TranslationCueInput, 0, len(normalized))
		if cues == nil {
			for _, segment := range normalized {
				if segment.TranslatedText == "" {
					continue
				}
				sourceID := byOrdinal[segment.Ordinal]
				if segment.ExternalID != nil {
					if mapped, present := byExternalID[*segment.ExternalID]; present {
						sourceID = mapped
					}
				}
				start, end := segment.StartMs, segment.EndMs
				pending = append(pending, TranslationCueInput{
					StartMs:          &start,
					EndMs:            &end,
					Text:             segment.TranslatedText,
					SourceSegmentIDs: []string{intString(sourceID)},
					internal:         true,
				})
			}
		} else {
			pending = cues
		}
		cueOrdinal := 0
		cueInsert, err := tx.Prepare(insertTranslationCueSQL)
		if err != nil {
			return err
		}
		defer cueInsert.Close()
		for _, cue := range pending {
			if len(cue.SourceSegmentIDs) == 0 {
				return validationf("譯文片段必須保留至少一個原文來源。")
			}
			sourceIDs := make([]int64, 0, len(cue.SourceSegmentIDs))
			seen := map[int64]bool{}
			for _, value := range cue.SourceSegmentIDs {
				var sourceID int64
				if cue.internal {
					number := toInt(value)
					if _, tracked := sourceInfo[number]; !tracked {
						return validationf("譯文片段的原文來源無法對應匯入的字幕。")
					}
					sourceID = number
				} else {
					mapped, present := byExternalID[value]
					if !present {
						return validationf("譯文片段的原文來源無法對應匯入的字幕。")
					}
					sourceID = mapped
				}
				if !seen[sourceID] {
					seen[sourceID] = true
					sourceIDs = append(sourceIDs, sourceID)
				}
			}
			minimumStart := minStart(sourceIDs, sourceInfo)
			maximumEnd := maxEnd(sourceIDs, sourceInfo)
			start, end := minimumStart, maximumEnd
			if cue.StartMs != nil {
				start = *cue.StartMs
			}
			if cue.EndMs != nil {
				end = *cue.EndMs
			}
			if start < 0 {
				start = 0
			}
			if end < start+1 {
				end = start + 1
			}
			if start < minimumStart || end > maximumEnd {
				return validationf("譯文片段時間必須位於來源字幕範圍內。")
			}
			text := truncateRunes(strings.TrimSpace(cue.Text), MaxSegmentTextLength)
			if text == "" {
				continue
			}
			ranges := make([]any, 0, len(cue.SourceWordRanges))
			for _, raw := range cue.SourceWordRanges {
				item, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				mapped, present := byExternalID[textOf(item["segment_id"])]
				if !present || !seen[mapped] {
					return validationf("譯文詞序映射的原文來源無效。")
				}
				wordEnd := toInt(item["word_end"])
				if _, present := item["word_end"]; !present {
					wordEnd = -1
				}
				ranges = append(ranges, map[string]any{
					"segment_id": mapped,
					"word_start": toInt(item["word_start"]),
					"word_end":   wordEnd,
				})
			}
			startCopy, endCopy := start, end
			if err := insertPreparedCue(cueInsert, videoID, cueOrdinal, TranslationCueInput{
				StartMs:          &startCopy,
				EndMs:            &endCopy,
				Text:             text,
				SourceSegmentIDs: intStrings(sourceIDs),
				SourceWordRanges: ranges,
			}); err != nil {
				return err
			}
			cueOrdinal++
		}
		if err := normalizeCueOrdinals(tx, videoID); err != nil {
			return err
		}
		if err := bumpSubtitleRevision(tx, videoID); err != nil || rawModel == "" {
			return err
		}
		id, err := s.archiveSubtitles(tx, videoID, VerbatimReason, 0)
		if err != nil {
			return err
		}
		if id == "" {
			return validationf("無法保存原始逐字稿。")
		}
		_, err = tx.ExecContext(ctx, "UPDATE transcript_versions SET model = ? WHERE id = ?", rawModel, id)
		return err
	})
	if err != nil {
		if err == ErrNotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return s.ListSegments(ctx, videoID, nil)
}

// minStart and maxEnd bound a cue to the segments it translates.
func minStart(ids []int64, info map[int64]SegmentInput) int64 {
	var smallest int64
	for index, id := range ids {
		value := info[id].StartMs
		if index == 0 || value < smallest {
			smallest = value
		}
	}
	return smallest
}

func maxEnd(ids []int64, info map[int64]SegmentInput) int64 {
	var largest int64
	for index, id := range ids {
		value := info[id].EndMs
		if index == 0 || value > largest {
			largest = value
		}
	}
	return largest
}

func jsonNumber(value int64) string { return strconv.FormatInt(value, 10) }

func intString(value int64) string { return jsonNumber(value) }

func intStrings(values []int64) []string {
	texts := make([]string, 0, len(values))
	for _, value := range values {
		texts = append(texts, jsonNumber(value))
	}
	return texts
}

// ListTranscriptVersions lists the snapshots taken for a video.
func (s *Store) ListTranscriptVersions(ctx context.Context, videoID string, owner *string) ([]map[string]any, error) {
	owned, err := s.owns(ctx, videoID, owner)
	if err != nil || !owned {
		return []map[string]any{}, err
	}
	segmentCount := "(SELECT COUNT(*) FROM transcript_version_segments s WHERE s.version_id = v.id)"
	cueCount := "(SELECT COUNT(*) FROM transcript_version_translation_cues c WHERE c.version_id = v.id)"
	from := " FROM transcript_versions v"
	order := "v.created_at DESC, v.rowid DESC"
	if db.IsPostgres(s.db) {
		segmentCount = "COALESCE(a.segment_count, " + segmentCount + ")"
		cueCount = "COALESCE(a.cue_count, " + cueCount + ")"
		from += " LEFT JOIN transcript_archive_versions a ON a.version_id = v.id"
		order = "v.created_at DESC, v.revision DESC, v.id DESC"
	}
	statement := "SELECT v.id, v.kind, v.revision, v.source_version, v.reason, v.language, " +
		"v.provider, v.model, v.created_at, " + segmentCount + " AS segment_count, " +
		cueCount + " AS translation_cue_count" + from + " WHERE v.video_id = ? " +
		"ORDER BY " + order
	versions := make([]map[string]any, 0, 8)
	err = s.query(ctx, statement, []any{videoID}, func(rows *sql.Rows) error {
		version, err := rowMap(rows)
		if err != nil {
			return err
		}
		versions = append(versions, version)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return versions, nil
}

// GetTranscriptVersion returns one snapshot with its segments and cues.
func (s *Store) GetTranscriptVersion(ctx context.Context, videoID, versionID string, owner *string) (map[string]any, error) {
	owned, err := s.owns(ctx, videoID, owner)
	if err != nil {
		return nil, err
	}
	if !owned {
		return nil, ErrNotFound
	}
	var version map[string]any
	err = s.query(ctx,
		"SELECT id, kind, revision, source_version, reason, language, provider, model, created_at "+
			"FROM transcript_versions WHERE video_id = ? AND id = ?",
		[]any{videoID, versionID}, func(rows *sql.Rows) error {
			row, err := rowMap(rows)
			if err != nil {
				return err
			}
			version = row
			return nil
		})
	if err != nil {
		return nil, err
	}
	if version == nil {
		return nil, ErrNotFound
	}
	if db.IsPostgres(s.db) {
		found, err := s.loadSubtitleArchive(ctx, videoID, versionID, version)
		if err != nil {
			return nil, err
		}
		if found {
			return version, nil
		}
	}
	segments := make([]any, 0, 32)
	err = s.query(ctx,
		"SELECT ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json, "+
			"speaker FROM transcript_version_segments WHERE version_id = ? ORDER BY ordinal",
		[]any{versionID}, func(rows *sql.Rows) error {
			segment, err := rowMap(rows)
			if err != nil {
				return err
			}
			segment["word_timings"] = jsonLoads(segment["word_timings_json"], []any{})
			delete(segment, "word_timings_json")
			segments = append(segments, segment)
			return nil
		})
	if err != nil {
		return nil, err
	}
	version["segments"] = segments
	cues := make([]any, 0, 32)
	err = s.query(ctx,
		"SELECT ordinal, start_ms, end_ms, text, source_segment_ids_json, source_word_ranges_json "+
			"FROM transcript_version_translation_cues WHERE version_id = ? ORDER BY ordinal",
		[]any{versionID}, func(rows *sql.Rows) error {
			cue, err := rowMap(rows)
			if err != nil {
				return err
			}
			cue["source_segment_ids"] = jsonLoads(cue["source_segment_ids_json"], []any{})
			cue["source_word_ranges"] = jsonLoads(cue["source_word_ranges_json"], []any{})
			delete(cue, "source_segment_ids_json")
			delete(cue, "source_word_ranges_json")
			cues = append(cues, cue)
			return nil
		})
	if err != nil {
		return nil, err
	}
	version["translation_cues"] = cues
	return version, nil
}

// ListReadingAssetVersions lists the superseded reading products.
func (s *Store) ListReadingAssetVersions(ctx context.Context, videoID string, owner *string) ([]map[string]any, error) {
	owned, err := s.owns(ctx, videoID, owner)
	if err != nil || !owned {
		return []map[string]any{}, err
	}
	versions := make([]map[string]any, 0, 8)
	err = s.query(ctx,
		"SELECT kind, version, body, status, source_revision, model, created_at "+
			"FROM reading_asset_versions WHERE video_id = ? ORDER BY kind, version DESC",
		[]any{videoID}, func(rows *sql.Rows) error {
			row, err := rowMap(rows)
			if err != nil {
				return err
			}
			versions = append(versions, row)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return versions, nil
}

// ReplaceMedia swaps the source file and returns the previous storage key.
//
// Switching to a genuinely different file invalidates everything derived from
// the old one: live subtitles are dropped, the source version moves on, and the
// previous asset is retired. Re-uploading the same key is not a switch, so the
// existing subtitles survive.
func (s *Store) ReplaceMedia(ctx context.Context, videoID, filename, mediaKey, mediaType string) (map[string]any, *string, error) {
	var previousKey *string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := videoContextTx(tx, videoID)
		if err != nil {
			return err
		}
		if state == nil {
			return ErrNotFound
		}
		previousKey = optionalString(state["media_key"])
		sourceVersion := toInt(state["current_source_version"])
		switching := previousKey != nil && *previousKey != mediaKey
		if switching {
			if _, err := s.archiveSubtitles(tx, videoID, ArchiveSourceSwitch, 0); err != nil {
				return err
			}
			if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM transcript_segments WHERE video_id = ?", videoID); err != nil {
				return err
			}
			if err := bumpSubtitleRevision(tx, videoID); err != nil {
				return err
			}
			if _, err := tx.Exec(
				"UPDATE media_assets SET retired_at = ? WHERE video_id = ? AND retired_at IS NULL",
				s.timestamp(), videoID); err != nil {
				return err
			}
			sourceVersion++
		}
		if previousKey == nil || *previousKey != mediaKey {
			if _, err := tx.Exec(
				"INSERT INTO media_assets(id, video_id, owner, storage_key, purpose, source_version, "+
					"mime_type, created_at) VALUES (?, ?, ?, ?, 'source', ?, ?, ?)",
				newUUID(), videoID, textOf(state["owner"]), mediaKey, sourceVersion,
				mediaType, s.timestamp()); err != nil {
				return err
			}
		}
		kind := "video"
		if strings.HasPrefix(mediaType, "audio/") {
			kind = "audio"
		}
		_, err = tx.Exec(
			"UPDATE videos SET filename = ?, media_key = ?, media_type = ?, last_played_ms = 0, last_played_at = '', "+
				"current_source_version = ?, media_web_playable = 0, media_kind = ?, "+
				"audio_background = CASE WHEN ? = 'audio' THEN audio_background ELSE '' END WHERE id = ?",
			filename, mediaKey, mediaType, sourceVersion, kind, kind, videoID)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	video, err := s.GetVideo(ctx, videoID, nil)
	if err != nil {
		return nil, nil, err
	}
	return video, previousKey, nil
}

// SetMediaWebPlayable records whether the stored file plays in browsers and on
// iPhone as it is, so playback can skip the WebM copy. The write only lands
// while mediaKey is still the video's current file: a probe that finished
// after another replacement must not mark the newer file.
func (s *Store) SetMediaWebPlayable(ctx context.Context, videoID, mediaKey string, playable bool) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE videos SET media_web_playable = ? WHERE id = ? AND media_key = ?",
		boolInt(playable), videoID, mediaKey)
	return err
}
