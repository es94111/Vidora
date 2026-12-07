package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/es94111/vidora/internal/db"
)

const MaxReadingVoicePresets = 30

const readingVoiceExistsMessage = "這個音色代碼已經儲存。"

type ReadingVoicePreset struct {
	Provider  string `json:"provider"`
	VoiceID   string `json:"voice_id"`
	Label     string `json:"label"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type ReadingVoicePreferences struct {
	Presets        []ReadingVoicePreset `json:"presets"`
	DefaultVoiceID string               `json:"default_voice_id"`
}

func (s *Store) ReadingVoicePreferences(ctx context.Context, owner, provider string) (ReadingVoicePreferences, error) {
	result := ReadingVoicePreferences{Presets: []ReadingVoicePreset{}}
	err := s.query(ctx, `SELECT p.provider, p.voice_id, p.label, p.created_at, p.updated_at,
		COALESCE(d.voice_id, '')
		FROM reading_voice_presets p
		LEFT JOIN reading_voice_defaults d
		  ON d.owner = p.owner AND d.provider = p.provider AND d.voice_id = p.voice_id
		WHERE p.owner = ? AND p.provider = ?
		ORDER BY p.created_at, p.voice_id`, []any{owner, provider}, func(rows *sql.Rows) error {
		var preset ReadingVoicePreset
		var defaultID string
		if err := rows.Scan(&preset.Provider, &preset.VoiceID, &preset.Label, &preset.CreatedAt, &preset.UpdatedAt, &defaultID); err != nil {
			return err
		}
		if defaultID != "" {
			result.DefaultVoiceID = defaultID
		}
		result.Presets = append(result.Presets, preset)
		return nil
	})
	return result, err
}

func (s *Store) DefaultReadingVoice(ctx context.Context, owner, provider string) (string, error) {
	var voiceID string
	err := s.db.QueryRowContext(ctx, `SELECT voice_id FROM reading_voice_defaults
		WHERE owner = ? AND provider = ?`, owner, provider).Scan(&voiceID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return voiceID, err
}

func (s *Store) HasReadingVoicePreset(ctx context.Context, owner, provider, voiceID string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM reading_voice_presets
		WHERE owner = ? AND provider = ? AND voice_id = ?)`, owner, provider, voiceID).Scan(&found)
	return found, err
}

func (s *Store) CreateReadingVoicePreset(ctx context.Context, owner, provider, voiceID, label string) error {
	// The write transaction serializes the count check with other writers.
	// PostgreSQL's shared driver also locks across application instances.
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.timestamp()
		result, err := tx.ExecContext(ctx, `INSERT INTO reading_voice_presets(owner, provider, voice_id, label, created_at, updated_at)
			SELECT ?, ?, ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM reading_voice_presets
				WHERE owner = ? AND provider = ?) < ?`,
			owner, provider, voiceID, label, now, now, owner, provider, MaxReadingVoicePresets)
		if db.IsUniqueViolation(err) {
			return &ConflictError{Reason: readingVoiceExistsMessage}
		}
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err == nil && affected == 0 {
			return &ConflictError{Reason: fmt.Sprintf("最多可保存 %d 個 ElevenLabs 音色。", MaxReadingVoicePresets)}
		}
		return err
	})
}

func (s *Store) UpdateReadingVoicePreset(ctx context.Context, owner, provider, previousVoiceID, voiceID, label string) error {
	// The default follows an edited ID through the composite foreign key.
	return s.tx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE reading_voice_presets SET voice_id = ?, label = ?, updated_at = ?
			WHERE owner = ? AND provider = ? AND voice_id = ?`, voiceID, label, s.timestamp(), owner, provider, previousVoiceID)
		if db.IsUniqueViolation(err) {
			return &ConflictError{Reason: readingVoiceExistsMessage}
		}
		return readingVoicePresetAffected(result, err)
	})
}

func (s *Store) DeleteReadingVoicePreset(ctx context.Context, owner, provider, voiceID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `DELETE FROM reading_voice_presets
			WHERE owner = ? AND provider = ? AND voice_id = ?`, owner, provider, voiceID)
		return readingVoicePresetAffected(result, err)
	})
}

func (s *Store) SetDefaultReadingVoice(ctx context.Context, owner, provider, voiceID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if voiceID == "" {
			_, err := tx.ExecContext(ctx, "DELETE FROM reading_voice_defaults WHERE owner = ? AND provider = ?", owner, provider)
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO reading_voice_defaults(owner, provider, voice_id)
			SELECT owner, provider, voice_id FROM reading_voice_presets WHERE owner = ? AND provider = ? AND voice_id = ?
			ON CONFLICT(owner, provider) DO UPDATE SET voice_id = excluded.voice_id`, owner, provider, voiceID)
		return readingVoicePresetAffected(result, err)
	})
}

func readingVoicePresetAffected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		return ErrNotFound
	}
	return err
}
