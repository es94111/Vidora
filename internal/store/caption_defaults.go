package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
)

// Per-owner caption style memory: the last caption parameters an owner
// actually changed. Reads apply it to all of that owner's videos, and new
// videos start with it so every fresh upload does not need the same adjustments
// again. Its table is created by the versioned startup migration in migrations.json.

// captionDefaultsPayload keeps exactly what "caption parameters" means in the
// interface: the style schema fields plus the presentation format. Values are
// cleaned first so two payloads can be compared structurally.
func captionDefaultsPayload(settings map[string]any) map[string]any {
	cleaned := CleanCaptionStyle(settings)
	payload := make(map[string]any, len(cleaned)+1)
	for _, field := range CaptionStyleSchema {
		payload[field.Key] = cleaned[field.Key]
	}
	if oneOfString(settings["caption_format"], "ass", "vtt") {
		payload["caption_format"] = textOf(settings["caption_format"])
	}
	return payload
}

// equalCaptionDefaults compares two cleaned payloads.
func equalCaptionDefaults(left, right map[string]any) bool {
	return reflect.DeepEqual(left, right)
}

func captionDefaultsPatch(settings map[string]any) map[string]any {
	patch := map[string]any{}
	for _, field := range CaptionStyleSchema {
		if value, present := settings[field.Key]; present {
			patch[field.Key] = value
		}
	}
	if value, present := settings["caption_format"]; present {
		patch["caption_format"] = "vtt"
		if oneOfString(value, "ass", "vtt") {
			patch["caption_format"] = textOf(value)
		}
	}
	return patch
}

func mergeCaptionDefaults(defaults, patch map[string]any) map[string]any {
	payload := captionDefaultsPayload(defaults)
	for key, value := range patch {
		payload[key] = value
	}
	return captionDefaultsPayload(payload)
}

// captionDefaultsForTx reads the remembered payload. A missing or unreadable
// row simply means factory defaults.
func captionDefaultsForTx(ctx context.Context, tx *sql.Tx, owner string) (map[string]any, error) {
	var payload string
	err := tx.QueryRowContext(ctx,
		"SELECT payload FROM caption_defaults WHERE owner = ?", owner).Scan(&payload)
	return decodeCaptionDefaults(payload, err)
}

func (s *Store) captionDefaultsForOwner(ctx context.Context, owner string) (map[string]any, error) {
	if owner == "" {
		return nil, nil
	}
	var payload string
	err := s.db.QueryRowContext(ctx,
		"SELECT payload FROM caption_defaults WHERE owner = ?", owner).Scan(&payload)
	return decodeCaptionDefaults(payload, err)
}

// captionDefaultsAll reads every owner's remembered payload in one query, for
// callers that must not open a second connection while a rows cursor is open
// (the pool is single-connection; a second query would deadlock).
func (s *Store) captionDefaultsAll(ctx context.Context) (map[string]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT owner, payload FROM caption_defaults")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	defaults := map[string]map[string]any{}
	for rows.Next() {
		var owner, payload string
		if err := rows.Scan(&owner, &payload); err != nil {
			return nil, err
		}
		values, err := decodeCaptionDefaults(payload, nil)
		if err != nil {
			return nil, err
		}
		if values != nil {
			defaults[owner] = values
		}
	}
	return defaults, rows.Err()
}

func decodeCaptionDefaults(payload string, err error) (map[string]any, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	values := map[string]any{}
	if err := json.Unmarshal([]byte(payload), &values); err != nil {
		return nil, nil
	}
	return values, nil
}

func applyCaptionDefaults(video map[string]any, defaults map[string]any) {
	if len(defaults) == 0 {
		return
	}
	settings, ok := video["settings"].(map[string]any)
	if !ok {
		return
	}
	for key, value := range CleanCaptionStyle(defaults) {
		settings[key] = value
	}
	if oneOfString(defaults["caption_format"], "ass", "vtt") {
		settings["caption_format"] = textOf(defaults["caption_format"])
	}
}

// rememberCaptionDefaultsTx stores the payload as the owner's last caption
// parameters. The timestamp comes from the Store clock so fixture comparisons
// stay byte-identical under a frozen clock.
func rememberCaptionDefaultsTx(ctx context.Context, tx *sql.Tx, owner string,
	payload map[string]any, now string) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		"INSERT INTO caption_defaults(owner, payload, updated_at) VALUES (?, ?, ?) "+
			"ON CONFLICT(owner) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at",
		owner, string(encoded), now)
	return err
}
