package store

import (
	"context"
	"database/sql"
	"errors"
)

// STTReview never updates the live subtitle track. Only human-reviewed text
// can become a label, even when the original model output was already correct.
type STTReview struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Text     string `json:"text"`
	Language string `json:"language"`
	Revision int64  `json:"revision"`
}

func (s *Store) STTReviews(ctx context.Context, videoID, owner string, source int64) (map[string]STTReview, error) {
	reviews := map[string]STTReview{}
	err := s.query(ctx, `SELECT r.sample_id,r.status,r.transcript,r.language,r.revision FROM stt_reviews r
 JOIN videos v ON v.id=r.video_id AND v.current_source_version=r.source_version
 WHERE v.id=? AND v.owner=? AND r.source_version=?`, []any{videoID, owner, source}, func(rows *sql.Rows) error {
		var review STTReview
		if err := rows.Scan(&review.ID, &review.Status, &review.Text, &review.Language, &review.Revision); err != nil {
			return err
		}
		reviews[review.ID] = review
		return nil
	})
	return reviews, err
}

// SaveSTTReview rejects a stale source, changed subtitles, or concurrent edits.
// Sample boundaries are re-derived by the caller, not accepted from a browser.
func (s *Store) SaveSTTReview(ctx context.Context, videoID, owner string, source, revision, start, end int64, review STTReview) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, &owner)
		if err != nil {
			return err
		}
		if state == nil {
			return ErrNotFound
		}
		if toInt(state["current_source_version"]) != source || toInt(state["current_subtitle_revision"]) != revision {
			return ErrStaleCorrection
		}
		args := []any{review.Status, review.Text, review.Language, s.timestamp(), videoID, source, review.ID}
		var result sql.Result
		if review.Revision == 0 {
			result, err = tx.ExecContext(ctx, `INSERT INTO stt_reviews(status,transcript,language,updated_at,video_id,source_version,sample_id,start_ms,end_ms,revision)
   VALUES (?,?,?,?,?,?,?,?,?,1) ON CONFLICT(video_id,source_version,sample_id) DO NOTHING`, append(args, start, end)...)
		} else {
			result, err = tx.ExecContext(ctx, `UPDATE stt_reviews SET status=?,transcript=?,language=?,updated_at=?,revision=revision+1
    WHERE video_id=? AND source_version=? AND sample_id=? AND revision=?`, append(args, review.Revision)...)
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrStaleCorrection
		}
		return nil
	})
}

// STTSource returns the newest raw version for this media generation. For
// older videos there may only be edited subtitles, which are hints, never raw.
func (s *Store) STTSource(ctx context.Context, videoID, owner string, source int64) ([]map[string]any, string, bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT t.id FROM transcript_versions t
 JOIN videos v ON v.id=t.video_id AND t.source_version=v.current_source_version
 WHERE v.id=? AND v.owner=? AND t.source_version=? AND t.reason=? ORDER BY t.revision DESC LIMIT 1`, videoID, owner, source, VerbatimReason).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		rows, err := s.ListSegments(ctx, videoID, &owner)
		return rows, "", false, err
	}
	if err != nil {
		return nil, "", false, err
	}
	v, err := s.GetTranscriptVersion(ctx, videoID, id, &owner)
	if err != nil {
		return nil, "", false, err
	}
	segments, _ := v["segments"].([]any)
	rows := make([]map[string]any, 0, len(segments))
	for _, item := range segments {
		if row, ok := item.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	return rows, textOf(v["model"]), true, nil
}
