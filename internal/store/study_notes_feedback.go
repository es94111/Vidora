package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/db"
)

const (
	MaxStudyNoteTextRunes = 4000
	MaxFeedbackTextRunes  = 5000
)

type StudyNote struct {
	ID          int64  `json:"id"`
	VideoID     string `json:"video_id"`
	TimestampMS int64  `json:"timestamp_ms"`
	Text        string `json:"text"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type ProblemReport struct {
	ID          int64  `json:"id"`
	Owner       string `json:"owner"`
	VideoID     string `json:"video_id"`
	VideoTitle  string `json:"video_title"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
}

func normalizeStudyText(value string, maxRunes int, label string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", validationf("%s不能為空。", label)
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRunes {
		return "", validationf("%s不得超過 %d 個字元。", label, maxRunes)
	}
	return value, nil
}

func (s *Store) ensureOwnedVideo(ctx context.Context, tx *sql.Tx, videoID, owner string) error {
	var exists int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM videos WHERE id = ? AND owner = ?`, videoID, owner).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) ListStudyNotes(ctx context.Context, videoID, owner string) ([]StudyNote, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM videos WHERE id = ? AND owner = ?`, videoID, owner).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, video_id, timestamp_ms, text, created_at, updated_at
FROM video_notes WHERE video_id = ? AND owner = ?
ORDER BY timestamp_ms, id`, videoID, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notes := []StudyNote{}
	for rows.Next() {
		var note StudyNote
		if err := rows.Scan(&note.ID, &note.VideoID, &note.TimestampMS, &note.Text, &note.CreatedAt, &note.UpdatedAt); err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

func (s *Store) CreateStudyNote(ctx context.Context, videoID, owner string, timestampMS int64, text string) (*StudyNote, error) {
	if timestampMS < 0 {
		return nil, validationf("時間位置不能小於 0。")
	}
	text, err := normalizeStudyText(text, MaxStudyNoteTextRunes, "筆記")
	if err != nil {
		return nil, err
	}
	createdAt := s.timestamp()
	var id int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.ensureOwnedVideo(ctx, tx, videoID, owner); err != nil {
			return err
		}
		var err error
		id, err = db.InsertID(ctx, s.db, tx, "id", `INSERT INTO video_notes(video_id, owner, timestamp_ms, text, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`, videoID, owner, timestampMS, db.OpaqueText(s.db, text), createdAt, createdAt)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &StudyNote{ID: id, VideoID: videoID, TimestampMS: timestampMS, Text: text, CreatedAt: createdAt, UpdatedAt: createdAt}, nil
}

func (s *Store) UpdateStudyNote(ctx context.Context, videoID, owner string, noteID, timestampMS int64, text string) (*StudyNote, error) {
	if timestampMS < 0 {
		return nil, validationf("時間位置不能小於 0。")
	}
	text, err := normalizeStudyText(text, MaxStudyNoteTextRunes, "筆記")
	if err != nil {
		return nil, err
	}
	updatedAt := s.timestamp()
	var note StudyNote
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.ensureOwnedVideo(ctx, tx, videoID, owner); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE video_notes SET timestamp_ms = ?, text = ?, updated_at = ? WHERE id = ? AND video_id = ? AND owner = ?`, timestampMS, db.OpaqueText(s.db, text), updatedAt, noteID, videoID, owner)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrNotFound
		}
		note = StudyNote{ID: noteID, VideoID: videoID, TimestampMS: timestampMS, Text: text, UpdatedAt: updatedAt}
		return tx.QueryRowContext(ctx, `SELECT created_at FROM video_notes WHERE id = ? AND video_id = ? AND owner = ?`, noteID, videoID, owner).Scan(&note.CreatedAt)
	})
	if err != nil {
		return nil, err
	}
	return &note, nil
}

func (s *Store) DeleteStudyNote(ctx context.Context, videoID, owner string, noteID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.ensureOwnedVideo(ctx, tx, videoID, owner); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM video_notes WHERE id = ? AND video_id = ? AND owner = ?`, noteID, videoID, owner)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) CreateProblemReport(ctx context.Context, owner, videoID, description string) (*ProblemReport, error) {
	description, err := normalizeStudyText(description, MaxFeedbackTextRunes, "問題描述")
	if err != nil {
		return nil, err
	}
	report := &ProblemReport{Owner: owner, Description: description, CreatedAt: s.timestamp()}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if videoID != "" {
			if err := s.ensureOwnedVideo(ctx, tx, videoID, owner); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, `SELECT title FROM videos WHERE id = ? AND owner = ?`, videoID, owner).Scan(&report.VideoTitle); err != nil {
				return err
			}
			report.VideoID = videoID
		}
		var err error
		report.ID, err = db.InsertID(ctx, s.db, tx, "id", `INSERT INTO problem_reports(owner, video_id, video_title, description, created_at) VALUES (?, ?, ?, ?, ?)`, owner, report.VideoID, report.VideoTitle, db.OpaqueText(s.db, description), report.CreatedAt)
		return err
	})
	if err != nil {
		return nil, err
	}
	return report, nil
}

func (s *Store) ListProblemReports(ctx context.Context, limit, offset int) ([]ProblemReport, int, error) {
	if limit < 1 || limit > 100 || offset < 0 {
		return nil, 0, validationf("分頁參數無效。")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM problem_reports`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, owner, video_id, video_title, description, created_at
FROM problem_reports ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	reports := []ProblemReport{}
	for rows.Next() {
		var report ProblemReport
		if err := rows.Scan(&report.ID, &report.Owner, &report.VideoID, &report.VideoTitle, &report.Description, &report.CreatedAt); err != nil {
			return nil, 0, err
		}
		reports = append(reports, report)
	}
	return reports, total, rows.Err()
}
