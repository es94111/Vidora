package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	"github.com/es94111/vidora/internal/corrections"
	"github.com/es94111/vidora/internal/db"
)

// Store primitives the background pipeline needs: what language the provider
// heard, which correction rules a job pinned, how a correction lands on the
// live cues, and the media and reading products a job produces.
//
// They live here rather than in the job runner because every one of them edits
// video state and must therefore go through the same transactional bookkeeping
// (snapshot first, bump the revision, archive the reading products).

// ErrStaleCorrection reports that a cue changed while an AI pass was running.
var ErrStaleCorrection = errors.New("subtitle source changed during correction")

// RecordDetectedLanguage remembers what the transcription provider reported.
//
// The interface shows the detected language next to the requested one so a
// mismatch is visible rather than hidden behind "auto".
func (s *Store) RecordDetectedLanguage(ctx context.Context, videoID, code string, leases ...SubtitleWriteLease) (string, error) {
	detected := strings.ToLower(strings.TrimSpace(code))
	if detected == "" {
		return "", nil
	}
	if len(detected) > 20 {
		detected = detected[:20]
	}
	return detected, s.subtitleWrite(ctx, videoID, leases, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"UPDATE videos SET detected_language = ? WHERE id = ?", detected, videoID)
		return err
	})
}

// CorrectionSnapshot pins both dictionaries for a new job.
//
// A retry reproduces the same output even after the account rules changed,
// which is why the revision travels with the rules.
func (s *Store) CorrectionSnapshot(ctx context.Context, owner string) (map[string]any, error) {
	dictionaries, revision, err := s.readDictionaries(ctx, owner, DictionaryTranscription, DictionaryProofreading)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"revision": revision,
		"rules":    ruleRows(dictionaries[DictionaryTranscription]),
		"advice":   ruleRows(dictionaries[DictionaryProofreading]),
	}, nil
}

// ResolveCorrections returns the rules a running job must apply.
//
// A job always uses the snapshot taken when it was created; only a job without
// one falls back to the account's live rules.
func (s *Store) ResolveCorrections(ctx context.Context, owner string, snapshot any) ([]corrections.Rule, error) {
	return s.pinnedDictionary(ctx, owner, snapshot, "rules", DictionaryTranscription)
}

// ResolveAdvice returns what the owner wants the AI to know when it proofreads.
func (s *Store) ResolveAdvice(ctx context.Context, owner string, snapshot any) ([]corrections.Rule, error) {
	return s.pinnedDictionary(ctx, owner, snapshot, "advice", DictionaryProofreading)
}

func (s *Store) pinnedDictionary(ctx context.Context, owner string, snapshot any, key, kind string) ([]corrections.Rule, error) {
	if pinned, ok := snapshot.(map[string]any); ok {
		if rules, ok := pinned[key].([]any); ok {
			return corrections.Clean(rules)
		}
	}
	rules, _, err := s.Dictionary(ctx, owner, kind)
	return rules, err
}

// EffectiveGlossary merges the account glossary with the video's own terms.
func (s *Store) EffectiveGlossary(ctx context.Context, owner string, videoGlossary []any) ([]any, error) {
	return s.effectiveGlossary(ctx, owner, videoGlossary)
}

// ApplyCorrectionRules corrects the live cues once, keeping the uncorrected
// text as a version.
//
// When nothing matches, no revision is created, so an unrelated rule book
// cannot churn the history. A nil result means the video is missing or belongs
// to someone else.
func (s *Store) ApplyCorrectionRules(ctx context.Context, videoID string, rules []corrections.Rule, owner *string, leases ...SubtitleWriteLease) (map[string]any, error) {
	var result map[string]any
	err := s.subtitleWrite(ctx, videoID, leases, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil || state == nil {
			return err
		}
		current := toInt(state["current_subtitle_revision"])
		if len(rules) == 0 {
			result = map[string]any{
				"changed":  int64(0),
				"revision": current,
				"summary":  corrections.Summarise(map[string]int{}, 0),
				"matches":  map[string]int{},
			}
			return nil
		}
		rows, err := liveCuesTx(ctx, tx, videoID)
		if err != nil {
			return err
		}
		cues, totals, changed := corrections.ApplyToSegments(rows, rules)
		if changed == 0 {
			result = map[string]any{
				"changed":  int64(0),
				"revision": current,
				"summary":  corrections.Summarise(totals, 0),
				"matches":  map[string]int{},
			}
			return nil
		}
		if _, err := s.archiveSubtitles(tx, videoID, "transcription_correction", 0); err != nil {
			return err
		}
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		translations, err := translationCuesTx(tx, videoID)
		if err != nil {
			return err
		}
		kept := reconcileTranslationGroups(rows, cues, translations, nil)
		// Recheck word anchors against the corrected source. Any existing
		// translation is re-anchored as
		// one conservative cue per source segment.
		if _, err := tx.ExecContext(ctx, "DELETE FROM translation_cues WHERE video_id = ?", videoID); err != nil {
			return err
		}
		texts, written := [][]any{}, cueBatch{videoID: videoID}
		for index, cue := range cues {
			id, source, translated := toInt(cue["id"]), textOf(cue["source_text"]), textOf(cue["translated_text"])
			timings := correctedTimings(rows[index], source)
			if source != textOf(rows[index]["source_text"]) || translated != textOf(rows[index]["translated_text"]) ||
				timings != textOf(rows[index]["word_timings_json"]) {
				texts = append(texts, []any{id, source, translated, timings})
			}
			if input, ok := translationCueForSegment(cue, id, kept); ok {
				if err := written.add(index, input); err != nil {
					return err
				}
			}
		}
		if err := bulkUpdate(tx, "transcript_segments", []bulkColumn{sourceColumn, translationColumn, timingsColumn}, texts); err != nil {
			return err
		}
		if err := written.write(tx); err != nil {
			return err
		}
		if err := bumpSubtitleRevision(tx, videoID); err != nil {
			return err
		}
		result = map[string]any{
			"changed":  int64(changed),
			"revision": current + 1,
			"matches":  totals,
			"summary":  corrections.Summarise(totals, changed),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ApplyAITranscriptCorrection writes AI-corrected cues once.
//
// Every update must still sit on the source text it was produced from;
// ErrStaleCorrection is returned otherwise instead of guessing.
func (s *Store) ApplyAITranscriptCorrection(ctx context.Context, videoID string, updates []any, owner *string,
	expectedSources map[string]string, reason string, leases ...SubtitleWriteLease) (map[string]any, error) {
	texts := make(map[int64]string, len(updates))
	for _, item := range updates {
		pair, ok := item.([]any)
		if !ok || len(pair) < 2 {
			continue
		}
		// A model has nothing to say about removing a cue.
		if text := strings.TrimSpace(truncateRunes(textOf(pair[1]), MaxSegmentTextLength)); text != "" {
			texts[toInt(pair[0])] = text
		}
	}
	return s.rewriteTranscript(ctx, videoID, texts, owner, expectedSources, reason, nil, leases)
}

// ArchiveTidy is the snapshot reason of a transcript before it was tidied.
const ArchiveTidy = "tidy"

// ArchiveVote names the version before the recognisers' vote was applied.
const ArchiveVote = "stt-vote"

// ArchiveProofread names the version before a run of the AI correction.
const ArchiveProofread = "ai_correct"

// OnlyRewritten reports that no person edited the transcript since a revision: each one
// after it was written by the proofreading or the tidying. Quick edits share an archive,
// so a revision without one of its own is a person's.
func (s *Store) OnlyRewritten(ctx context.Context, videoID string, since int64) (bool, error) {
	var current, rewritten int64
	err := s.db.QueryRowContext(ctx, "SELECT v.current_subtitle_revision, (SELECT COUNT(DISTINCT a.revision) FROM transcript_versions a "+
		"WHERE a.video_id = v.id AND a.revision >= ? AND a.revision < v.current_subtitle_revision AND a.reason IN (?, ?)) "+
		"FROM videos v WHERE v.id = ?", since, ArchiveProofread, ArchiveTidy, videoID).Scan(&current, &rewritten)
	return current >= since && rewritten == current-since, err
}

// TidyTranscript writes the tidied text of some cues, under the same condition, together
// with the proofreading report about them. An empty text removes its cue: it only held a
// sound.
func (s *Store) TidyTranscript(ctx context.Context, videoID string, texts map[int64]string, owner *string,
	expectedSources map[string]string, report ProofreadingChange, lease SubtitleWriteLease) (map[string]any, error) {
	return s.rewriteTranscript(ctx, videoID, texts, owner, expectedSources, ArchiveTidy, report, []SubtitleWriteLease{lease})
}

func (s *Store) rewriteTranscript(ctx context.Context, videoID string, texts map[int64]string, owner *string,
	expectedSources map[string]string, reason string, report ProofreadingChange, leases []SubtitleWriteLease) (map[string]any, error) {
	var result map[string]any
	err := s.subtitleWrite(ctx, videoID, leases, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil || state == nil {
			return err
		}
		current := toInt(state["current_subtitle_revision"])
		result = map[string]any{"changed": int64(0), "revision": current}
		if len(texts) == 0 {
			return nil
		}
		rows, err := liveCuesTx(ctx, tx, videoID)
		if err != nil {
			return err
		}
		if len(expectedSources) > 0 {
			actual := make(map[int64]string, len(rows))
			for _, row := range rows {
				actual[toInt(row["id"])] = textOf(row["source_text"])
			}
			for rawID, source := range expectedSources {
				if text, ok := actual[toInt(rawID)]; !ok || text != source {
					return ErrStaleCorrection
				}
			}
		}
		changed := int64(0)
		cues, before := make([]map[string]any, 0, len(rows)), make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			cue := copyMapping(row)
			if text, ok := texts[toInt(row["id"])]; ok && text != textOf(row["source_text"]) {
				changed++
				if text == "" {
					continue
				}
				cue["source_text"], cue["translated_text"] = text, "" // it translates the old words
			}
			cues, before = append(cues, cue), append(before, row)
		}
		if changed == 0 {
			return nil
		}
		if _, err := s.archiveSubtitles(tx, videoID, truncateRunes(reason, 80), 0); err != nil {
			return err
		}
		if err := s.archiveReadingAssets(tx, videoID, nil); err != nil {
			return err
		}
		translations, err := translationCuesTx(tx, videoID)
		if err != nil {
			return err
		}
		kept := reconcileTranslationGroups(rows, cues, translations, nil)
		if _, err := tx.ExecContext(ctx, "DELETE FROM translation_cues WHERE video_id = ?", videoID); err != nil {
			return err
		}
		removed := []int64{}
		for _, row := range rows {
			if text, ok := texts[toInt(row["id"])]; ok && text == "" {
				removed = append(removed, toInt(row["id"]))
			}
		}
		if err := bulkDelete(tx, "transcript_segments", removed); err != nil {
			return err
		}
		sources, translated, moved, written := [][]any{}, [][]any{}, [][]any{}, cueBatch{videoID: videoID}
		for index, cue := range cues {
			id, row := toInt(cue["id"]), before[index]
			if source := textOf(cue["source_text"]); source != textOf(row["source_text"]) {
				sources = append(sources, []any{id, source, correctedTimings(row, source)})
			}
			if text := textOf(cue["translated_text"]); text != textOf(row["translated_text"]) {
				translated = append(translated, []any{id, text})
			}
			if len(cues) < len(rows) && toInt(row["ordinal"]) != int64(index) {
				moved = append(moved, []any{id, index})
			}
			if input, ok := translationCueForSegment(cue, id, kept); ok {
				if err := written.add(index, input); err != nil {
					return err
				}
			}
		}
		if err := bulkUpdate(tx, "transcript_segments", []bulkColumn{sourceColumn, timingsColumn}, sources); err != nil {
			return err
		}
		if err := bulkUpdate(tx, "transcript_segments", []bulkColumn{translationColumn}, translated); err != nil {
			return err
		}
		if err := bulkUpdate(tx, "transcript_segments", []bulkColumn{ordinalColumn}, moved); err != nil {
			return err
		}
		if err := written.write(tx); err != nil {
			return err
		}
		if report != nil {
			if err := changeProofreadingTx(ctx, tx, videoID, report); err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		if err := bumpSubtitleRevision(tx, videoID); err != nil {
			return err
		}
		result = map[string]any{"changed": changed, "revision": current + 1}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// SaveReadingAssets writes the summaries and transcripts generated from one
// subtitle revision.
//
// Only kinds whose body actually changed are archived, so regenerating an
// identical summary does not create history.
func (s *Store) SaveReadingAssets(ctx context.Context, videoID string, assets map[string]any, owner *string,
	sourceRevision *int64, model string) (map[string]any, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil || state == nil {
			return err
		}
		revision := toInt(state["current_subtitle_revision"])
		if sourceRevision != nil {
			revision = *sourceRevision
		}
		if revision < 0 {
			revision = 0
		}
		rows, err := txRows(ctx, tx,
			"SELECT kind, body FROM reading_assets WHERE video_id = ?", videoID)
		if err != nil {
			return err
		}
		existing := make(map[string]string, len(rows))
		for _, row := range rows {
			existing[textOf(row["kind"])] = textOf(row["body"])
		}
		kinds := make([]string, 0, len(assets))
		for kind, body := range assets {
			if previous, ok := existing[kind]; ok && previous != textOf(body) {
				kinds = append(kinds, kind)
			}
		}
		sort.Strings(kinds)
		if err := s.archiveReadingAssets(tx, videoID, kinds); err != nil {
			return err
		}
		now := s.timestamp()
		trimmedModel := truncateRunes(model, 120)
		names := make([]string, 0, len(assets))
		for kind := range assets {
			names = append(names, kind)
		}
		sort.Strings(names)
		for _, kind := range names {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO reading_assets(video_id, kind, body, updated_at, source_revision, model) "+
					"VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(video_id, kind) DO UPDATE SET body = excluded.body, "+
					"updated_at = excluded.updated_at, source_revision = excluded.source_revision, model = excluded.model",
				videoID, kind, textOf(assets[kind]), now, revision, trimmedModel); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetReadingAssets(ctx, videoID, owner)
}

// MediaAssetInput describes one stored object to record against a video.
type MediaAssetInput struct {
	VideoID    string
	StorageKey string
	Owner      *string
	Purpose    string
	MimeType   string
	SizeBytes  int64
	DurationMs int64
	Codec      string
	Checksum   string
}

// AddMediaAsset records a stored object as an asset of a video without
// touching the video's own media.
//
// A nil result means the video is missing or belongs to someone else.
func (s *Store) AddMediaAsset(ctx context.Context, input MediaAssetInput) (map[string]any, error) {
	storageKey := strings.TrimSpace(input.StorageKey)
	if storageKey == "" {
		return nil, ErrMissingStorageKey
	}
	purpose := input.Purpose
	if purpose == "" {
		purpose = "export"
	}
	sizeBytes := input.SizeBytes
	if sizeBytes < 0 {
		sizeBytes = 0
	}
	durationMs := input.DurationMs
	if durationMs < 0 {
		durationMs = 0
	}
	assetID := NewUUID()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, input.VideoID, input.Owner)
		if err != nil {
			return err
		}
		if state == nil {
			return errNotFoundSentinel
		}
		sourceVersion := toInt(state["current_source_version"])
		if sourceVersion == 0 {
			sourceVersion = 1
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO media_assets(id, video_id, owner, storage_key, purpose, source_version, "+
				"mime_type, size_bytes, duration_ms, codec, checksum, created_at) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			assetID, input.VideoID, textOf(state["owner"]), storageKey, truncateRunes(purpose, 40), sourceVersion,
			truncateRunes(input.MimeType, 120), sizeBytes, durationMs, truncateRunes(input.Codec, 60),
			truncateRunes(input.Checksum, 120), s.timestamp())
		return err
	})
	if errors.Is(err, errNotFoundSentinel) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getMediaAsset(ctx, input.VideoID, assetID, input.Owner)
}

// LatestMediaAssetID is the newest live asset of a video, so a finished job can
// point at what it produced.
func (s *Store) LatestMediaAssetID(ctx context.Context, videoID string) (string, error) {
	row, err := s.getRow(ctx,
		"SELECT id FROM media_assets WHERE video_id = ? AND retired_at IS NULL "+
			"ORDER BY created_at DESC, "+db.Ordinal(s.db)+" DESC LIMIT 1", videoID)
	if err != nil || row == nil {
		return "", err
	}
	return textOf(row["id"]), nil
}

// getMediaAsset reads one asset back so the caller sees what was recorded.
func (s *Store) getMediaAsset(ctx context.Context, videoID, assetID string, owner *string) (map[string]any, error) {
	owned, err := s.owns(ctx, videoID, owner)
	if err != nil || !owned {
		return nil, err
	}
	return s.getRow(ctx, "SELECT * FROM media_assets WHERE video_id = ? AND id = ?", videoID, assetID)
}

// GetMediaAsset reads one asset, scoped to the video's owner.
func (s *Store) GetMediaAsset(ctx context.Context, videoID, assetID string, owner *string) (map[string]any, error) {
	return s.getMediaAsset(ctx, videoID, assetID, owner)
}

// ErrMissingStorageKey reports an asset without a stored object.
var ErrMissingStorageKey = errors.New("缺少儲存鍵。")

// errNotFoundSentinel lets a transaction report "absent" without confusing it
// with a real database failure.
var errNotFoundSentinel = errors.New("not found")

// liveCuesTx reads the live cues in display order inside a transaction.
func liveCuesTx(ctx context.Context, tx *sql.Tx, videoID string) ([]map[string]any, error) {
	return txRows(ctx, tx,
		"SELECT id, ordinal, start_ms, end_ms, source_text, translated_text, word_timings_json "+
			"FROM transcript_segments WHERE video_id = ? ORDER BY ordinal", videoID)
}

// pointerTo is the address of a local copy, safe to hand to a struct field.
func pointerTo(value int64) *int64 { return &value }
