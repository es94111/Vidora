package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/es94111/vidora/internal/chapters"
)

// jobAbortKind names the two ways a write-back can lose the job.
const (
	JobAbortCancelled = "cancelled"
	JobAbortLease     = "lease"
)

// JobAbortError reports that a write-back lost the job: it was cancelled, or the
// lease expired and another worker owns it now.
//
// The store cannot answer with jobs.ErrCancelled itself because the jobs package
// depends on the store, so the job handler translates this value back.
type JobAbortError struct {
	Kind    string
	Message string
}

func (e *JobAbortError) Error() string { return e.Message }

func init() {
	ChapterJobParams = chapterJobParams
}

// chapterJobParams is vidora.store._chapter_job_params. It freezes the source a
// generation runs against, so a confirmation cannot later certify a different
// transcript.
func chapterJobParams(ctx context.Context, tx *sql.Tx, videoID string, params map[string]any,
	owner *string) (map[string]any, error) {
	source, err := chapterSourceTx(ctx, tx, videoID, owner)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, jobRule("找不到影片。")
	}
	if strings.TrimSpace(source.MediaKey) == "" {
		return nil, jobRule("請先上傳影片，再產生小節。")
	}
	saved, err := latestChaptersTx(ctx, tx, videoID)
	if err != nil {
		return nil, err
	}
	expected, err := checkChapterRevision(saved, params["expected_revision"])
	if err != nil {
		return nil, err
	}
	confirmed := false
	if raw, present := params["overwrite_confirmed"]; present {
		boolean, isBool := raw.(bool)
		if !isBool {
			return nil, jobRule("overwrite_confirmed 必須為布林值。")
		}
		confirmed = boolean
	}
	if saved != nil && !confirmed {
		return nil, &chapters.Conflict{Message: chapters.ConflictOverwrite}
	}
	if _, err := chapters.TimedSegments(source.Segments, source.DurationMS); err != nil {
		return nil, err
	}
	captured := chapterCapturedSource(source)
	// A retry passes its original snapshot back in, so keep the confirmed source
	// instead of silently rebasing onto a newer transcript.
	for key, value := range captured {
		if raw, present := params[key]; present && !sameChapterValue(raw, value) {
			return nil, &chapters.Conflict{Message: chapters.ConflictSource}
		}
	}
	payload := make(map[string]any, len(captured)+2)
	payload["expected_revision"] = expected
	payload["overwrite_confirmed"] = confirmed
	for key, value := range captured {
		payload[key] = value
	}
	return payload, nil
}

// chapterCapturedSource is the provenance a chapters job freezes.
func chapterCapturedSource(source *ChapterSource) map[string]any {
	return map[string]any{
		"source_revision": source.SourceRevision,
		"source_version":  source.SourceVersion,
		"source_hash":     source.SourceHash,
		"duration_ms":     source.DurationMS,
	}
}

// sameChapterValue compares a stored parameter with the live source value. The
// parameter round-trips through JSON, so a number comes back as json.Number and
// the comparison is by canonical encoding rather than by Go type.
func sameChapterValue(raw any, wanted any) bool {
	if textOf(raw) == textOf(wanted) && isChapterScalar(raw) && isChapterScalar(wanted) {
		return true
	}
	left, leftErr := json.Marshal(canonicalValue(raw))
	right, rightErr := json.Marshal(canonicalValue(wanted))
	return leftErr == nil && rightErr == nil && string(left) == string(right)
}

func isChapterScalar(value any) bool {
	switch value.(type) {
	case string, json.Number, bool, nil, int, int64, float64:
		return true
	}
	return false
}

// ChapterGenerationSource re-checks the frozen parameters and returns the source
// they were captured against, which is what a retried job must keep using.
func (s *Store) ChapterGenerationSource(ctx context.Context, videoID string, params map[string]any,
	owner *string) (*ChapterSource, error) {
	var source *ChapterSource
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := chapterJobParams(ctx, tx, videoID, params, owner); err != nil {
			return err
		}
		read, err := chapterSourceTx(ctx, tx, videoID, owner)
		source = read
		return err
	})
	if err != nil {
		return nil, err
	}
	return source, nil
}

// latestChaptersTx reads the newest saved revision inside a transaction.
func latestChaptersTx(ctx context.Context, tx *sql.Tx, videoID string) (map[string]any, error) {
	return txRow(ctx, tx,
		"SELECT * FROM video_chapter_revisions WHERE video_id = ? ORDER BY revision DESC LIMIT 1", videoID)
}

// checkChapterRevision refuses a stale expectation, which is the lost-update
// guard every chapter write goes through.
func checkChapterRevision(saved map[string]any, expectedRevision any) (int64, error) {
	expected, err := chapters.Revision(expectedRevision)
	if err != nil {
		return 0, err
	}
	current := int64(0)
	if saved != nil {
		current = toInt(saved["revision"])
	}
	if expected != current {
		return 0, &chapters.Conflict{Message: chapters.ConflictRevision}
	}
	return current, nil
}

// insertChapterRevision appends one revision and returns the payload rendered
// against the current source.
func insertChapterRevision(ctx context.Context, tx *sql.Tx, source *ChapterSource, values []any,
	revision int64, provenance *ChapterSource, manuallyEdited bool, model string,
	jobID *string, updatedAt string) (map[string]any, error) {
	encoded, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	job := any(nil)
	if jobID != nil {
		job = *jobID
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO video_chapter_revisions(video_id, revision, source_revision, source_version, source_hash, "+
			"duration_ms, chapters_json, manually_edited, model, updated_at, generation_job_id) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		source.VideoID, revision, provenance.SourceRevision, provenance.SourceVersion,
		provenance.SourceHash, provenance.DurationMS, string(encoded), boolInt(manuallyEdited),
		truncateRunes(strings.TrimSpace(model), 300), updatedAt, job,
	); err != nil {
		return nil, err
	}
	saved, err := latestChaptersTx(ctx, tx, source.VideoID)
	if err != nil {
		return nil, err
	}
	return ChapterPayload(source, saved), nil
}

// SaveChapters is vidora.store.save_chapters: a manual edit that cannot certify
// an old AI result against new media or subtitles.
func (s *Store) SaveChapters(ctx context.Context, videoID string, values any, expectedRevision any,
	owner *string) (map[string]any, error) {
	var result map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		source, err := chapterSourceTx(ctx, tx, videoID, owner)
		if err != nil || source == nil {
			return err
		}
		saved, err := latestChaptersTx(ctx, tx, videoID)
		if err != nil {
			return err
		}
		current, err := checkChapterRevision(saved, expectedRevision)
		if err != nil {
			return err
		}
		validated, err := chapters.Validate(values, source.DurationMS)
		if err != nil {
			return err
		}
		provenance := sourceProvenance(source)
		model := ""
		if saved != nil {
			provenance = &ChapterSource{
				VideoID:        videoID,
				SourceRevision: toInt(saved["source_revision"]),
				SourceVersion:  textOf(saved["source_version"]),
				SourceHash:     textOf(saved["source_hash"]),
				DurationMS:     toInt(saved["duration_ms"]),
			}
			model = textOf(saved["model"])
		}
		result, err = insertChapterRevision(ctx, tx, source, chapters.Payloads(validated), current+1,
			provenance, true, model, nil, s.timestamp())
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// sourceProvenance renders a source as the provenance columns a revision stores.
func sourceProvenance(source *ChapterSource) *ChapterSource {
	return &ChapterSource{
		VideoID:        source.VideoID,
		SourceRevision: source.SourceRevision,
		SourceVersion:  source.SourceVersion,
		SourceHash:     source.SourceHash,
		DurationMS:     source.DurationMS,
	}
}

// ListChapterRevisions is vidora.store.list_chapter_revisions.
func (s *Store) ListChapterRevisions(ctx context.Context, videoID string, owner *string) ([]map[string]any, error) {
	source, err := s.ChapterSource(ctx, videoID, owner)
	if err != nil || source == nil {
		return nil, err
	}
	rows, err := s.getRows(ctx,
		"SELECT * FROM video_chapter_revisions WHERE video_id = ? ORDER BY revision DESC", videoID)
	if err != nil {
		return nil, err
	}
	revisions := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		revisions = append(revisions, ChapterPayload(source, row))
	}
	return revisions, nil
}

// chapterPublishKinds are the job kinds allowed to publish chapters.
var chapterPublishKinds = map[string]bool{"chapters": true, "pipeline": true, "transcribe": true}

// PublishChapters saves a generated set under one write lock, so a stop, a
// source edit or a manual save cannot win afterwards. A chapters job is
// completed in the same transaction. An automatic one (pipeline, transcribe)
// only records the result in its checkpoint and stays running under its
// lease: later stages still run, and the worker finishes it the usual way.
// It returns the saved payload and the job row as written.
func (s *Store) PublishChapters(ctx context.Context, jobID, leaseOwner string,
	values []chapters.Chapter, model string) (map[string]any, map[string]any, error) {
	var result, written map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		job, err := txRow(ctx, tx, "SELECT * FROM processing_jobs WHERE id = ?", jobID)
		if err != nil {
			return err
		}
		if job == nil || !chapterPublishKinds[textOf(job["kind"])] {
			return &JobAbortError{Kind: JobAbortLease, Message: "找不到小節工作。"}
		}
		if toInt(job["cancel_requested"]) != 0 {
			return &JobAbortError{Kind: JobAbortCancelled, Message: "使用者取消工作。"}
		}
		now := s.timestamp()
		expires := textOf(job["lease_expires_at"])
		if textOf(job["status"]) != "running" || textOf(job["lease_owner"]) != leaseOwner ||
			expires == "" || expires <= now {
			return &JobAbortError{Kind: JobAbortLease, Message: "執行權已失效。"}
		}
		automatic := textOf(job["kind"]) != "chapters"
		checkpoint := decodeJSONObject(job["checkpoint_json"])
		params := decodeJSONObject(job["params_json"])
		if automatic {
			snapshot, _ := checkpoint["automatic_chapters_source"].(map[string]any)
			params = snapshot
		}
		if params == nil {
			return jobRule("缺少小節來源快照。")
		}
		videoID := textOf(job["video_id"])
		var owner *string
		if raw := textOf(job["owner"]); raw != "" {
			owner = &raw
		}
		source, err := chapterSourceTx(ctx, tx, videoID, owner)
		if err != nil {
			return err
		}
		if source == nil {
			return jobRule("找不到影片。")
		}
		saved, err := latestChaptersTx(ctx, tx, videoID)
		if err != nil {
			return err
		}
		// Automatic processing never replaces a manual edit, even one saved while
		// the model was still generating against the preceding revision.
		if automatic && saved != nil && toInt(saved["manually_edited"]) != 0 {
			result = ChapterPayload(source, saved)
			checkpoint["automatic_chapters_skipped"] = "manually_edited"
		} else {
			if _, err := chapterJobParams(ctx, tx, videoID, params, owner); err != nil {
				return err
			}
			validated, err := chapters.Validate(chapters.Payloads(values), source.DurationMS)
			if err != nil {
				return err
			}
			expected, err := chapters.Revision(params["expected_revision"])
			if err != nil {
				return err
			}
			result, err = insertChapterRevision(ctx, tx, source, chapters.Payloads(validated),
				expected+1, sourceProvenance(source), false, model, &jobID, now)
			if err != nil {
				return err
			}
		}
		if automatic {
			checkpoint["automatic_chapters"] = true
		}
		checkpoint["chapters_revision"] = result["revision"]
		encoded, err := json.Marshal(checkpoint)
		if err != nil {
			return err
		}
		if automatic {
			if _, err := tx.ExecContext(ctx,
				"UPDATE processing_jobs SET step = ?, checkpoint_json = ?, updated_at = ? WHERE id = ?",
				"小節已儲存", string(encoded), now, jobID,
			); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx,
			"UPDATE processing_jobs SET status = 'completed', step = ?, progress = 100, "+
				"checkpoint_json = ?, lease_owner = '', lease_expires_at = NULL, error = '', "+
				"updated_at = ?, finished_at = ? WHERE id = ?",
			"小節已儲存", string(encoded), now, now, jobID,
		); err != nil {
			return err
		}
		row, err := txRow(ctx, tx, "SELECT * FROM processing_jobs WHERE id = ?", jobID)
		if err != nil {
			return err
		}
		written = JobPayload(row)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return result, written, nil
}
