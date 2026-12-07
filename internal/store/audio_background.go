package store

import (
	"context"
	"database/sql"
	"errors"
)

const AudioBackgroundSchemaVersion = 69

type AudioBackgroundImage struct {
	ID           string
	Name         string
	ImageKey     string
	ThumbnailKey string
}

func (s *Store) SaveAudioBackground(ctx context.Context, owner string, image AudioBackgroundImage) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO audio_background_images(id, owner, name, image_key, thumbnail_key, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		image.ID, owner, image.Name, image.ImageKey, image.ThumbnailKey, s.timestamp())
	return err
}

func (s *Store) ListAudioBackgrounds(ctx context.Context, owner string) ([]AudioBackgroundImage, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, image_key, thumbnail_key "+
		"FROM audio_background_images WHERE owner = ? ORDER BY created_at DESC, id", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	images := []AudioBackgroundImage{}
	for rows.Next() {
		var image AudioBackgroundImage
		if err := rows.Scan(&image.ID, &image.Name, &image.ImageKey, &image.ThumbnailKey); err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, rows.Err()
}

func (s *Store) AudioBackground(ctx context.Context, owner, id string) (*AudioBackgroundImage, error) {
	var image AudioBackgroundImage
	err := s.db.QueryRowContext(ctx, "SELECT id, name, image_key, thumbnail_key "+
		"FROM audio_background_images WHERE owner = ? AND id = ?", owner, id).
		Scan(&image.ID, &image.Name, &image.ImageKey, &image.ThumbnailKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &image, err
}

func (s *Store) SetAudioBackground(ctx context.Context, owner, videoID, id string, personal bool) error {
	query := "UPDATE videos SET audio_background = ? WHERE id = ? AND owner = ? AND media_kind = 'audio'"
	args := []any{id, videoID, owner}
	if personal {
		query += " AND EXISTS (SELECT 1 FROM audio_background_images WHERE id = ? AND owner = ?)"
		args = append(args, id, owner)
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

const audioBackgroundMediaKeys = `SELECT image_key FROM audio_background_images
UNION SELECT thumbnail_key FROM audio_background_images`

func (s *Store) AudioBackgroundMediaKeys(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, audioBackgroundMediaKeys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}
