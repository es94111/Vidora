package store

import (
	"context"
	"database/sql"
)

const ReadingSpeechSchemaVersion = 68

const requiredReadingSpeechKeys = `SELECT p.object_key FROM reading_speech_parts p
	JOIN reading_speech_generations g ON g.id=p.generation_id
	WHERE g.state IN ('active','candidate') AND p.state='ready' AND p.object_key<>''`

const stagedReadingSpeechKeys = `SELECT a.object_key FROM reading_speech_attempts a
	JOIN reading_speech_parts p ON p.attempt_id=a.id
	JOIN reading_speech_generations g ON g.id=p.generation_id
	WHERE g.state IN ('active','candidate') AND a.dispatched=1
UNION SELECT a.object_key || '.json' FROM reading_speech_attempts a
	WHERE a.dispatched=1 AND (a.metered=0 OR EXISTS (
		SELECT 1 FROM reading_speech_parts p JOIN reading_speech_generations g ON g.id=p.generation_id
		WHERE p.attempt_id=a.id AND g.state IN ('active','candidate')))`

// ReadingSpeechMediaKeys lists the required files and, optionally, the files
// that may exist for a dispatched but uncommitted attempt. An uncommitted
// attempt need not have completed its PUT when the snapshot was taken.
func (s *Store) ReadingSpeechMediaKeys(ctx context.Context, staged bool) ([]string, error) {
	query := requiredReadingSpeechKeys
	if staged {
		query += " UNION " + stagedReadingSpeechKeys
	}
	query += " ORDER BY 1"
	var keys []string
	err := s.query(ctx, query, nil, func(rows *sql.Rows) error {
		var key string
		if err := rows.Scan(&key); err != nil {
			return err
		}
		keys = append(keys, key)
		return nil
	})
	return keys, err
}
