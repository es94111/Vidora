package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
)

// Per-owner caption style memory: the last caption parameters an owner
// actually changed, applied to new videos so every fresh upload does not need
// the same adjustments again.
//
// The frozen migration manifest only covers the Python-era schema. Go-native
// features own their tables with an idempotent "CREATE TABLE IF NOT EXISTS" at
// first use — the same pattern internal/costs, internal/alerts and
// internal/archive use for theirs — so existing databases gain the table
// without touching the frozen baseline.

const captionDefaultsTable = "CREATE TABLE IF NOT EXISTS caption_defaults (" +
	"owner TEXT PRIMARY KEY, payload TEXT NOT NULL, updated_at TEXT NOT NULL)"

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

// captionDefaultsForTx reads the remembered payload, creating the table on
// first use. A missing or unreadable row simply means factory defaults.
func captionDefaultsForTx(ctx context.Context, tx *sql.Tx, owner string) (map[string]any, error) {
	if _, err := tx.ExecContext(ctx, captionDefaultsTable); err != nil {
		return nil, err
	}
	var payload string
	err := tx.QueryRowContext(ctx,
		"SELECT payload FROM caption_defaults WHERE owner = ?", owner).Scan(&payload)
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

// rememberCaptionDefaultsTx stores the payload as the owner's last caption
// parameters.
func rememberCaptionDefaultsTx(ctx context.Context, tx *sql.Tx, owner string,
	payload map[string]any) error {
	if _, err := tx.ExecContext(ctx, captionDefaultsTable); err != nil {
		return err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		"INSERT INTO caption_defaults(owner, payload, updated_at) VALUES (?, ?, ?) "+
			"ON CONFLICT(owner) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at",
		owner, string(encoded), Now())
	return err
}
