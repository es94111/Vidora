package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	"github.com/es94111/vidora/internal/corrections"
)

// ErrStaleRevision reports a save based on a revision someone else has already
// replaced. Python signals it by returning None, which the handler renders as 409.
var ErrStaleRevision = errors.New("store: stale revision")

// Glossary limits, matching vidora.store's MAX_LEXICON_* constants.
const (
	MaxLexiconEntries = 500
	MaxLexiconSource  = 120
)

// cleanLexicon normalises glossary entries exactly like clean_lexicon: trimmed,
// 120-character fields, first spelling of a source wins, at most 500 entries.
//
// It is deliberately separate from cleanGlossary: the video settings glossary and
// the account lexicon have different limits in Python, and merging the two would
// make one of them silently lose entries.
func cleanLexicon(value any) []any {
	items, ok := value.([]any)
	if !ok {
		return []any{}
	}
	cleaned := make([]any, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		source := truncateRunes(collapseSpaces(textOf(entry["source"])), MaxLexiconSource)
		target := truncateRunes(collapseSpaces(textOf(entry["target"])), MaxLexiconSource)
		note := truncateRunes(collapseSpaces(textOf(entry["note"])), 160)
		if source == "" || target == "" {
			continue
		}
		key := casefold(source)
		if seen[key] {
			continue
		}
		seen[key] = true
		cleaned = append(cleaned, map[string]any{"source": source, "target": target, "note": note})
		if len(cleaned) >= MaxLexiconEntries {
			break
		}
	}
	return cleaned
}

// collapseSpaces is Python's " ".join(str.split()).
func collapseSpaces(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// casefold lowercases for glossary merging. Python uses str.casefold; the extra
// mappings that differ from ToLower (ß, ﬁ, ...) do not appear in practice, and
// keeping one definition here makes the merge order deterministic.
func casefold(value string) string { return strings.ToLower(value) }

// GetLexicon reads the account glossary plus the revision used for conflicts.
func (s *Store) GetLexicon(ctx context.Context, owner string) (map[string]any, error) {
	rows, err := s.getRows(ctx,
		"SELECT source, target, note, revision FROM lexicon WHERE owner = ? ORDER BY source COLLATE NOCASE ASC", owner)
	if err != nil {
		return nil, err
	}
	state, err := s.getRow(ctx, "SELECT revision FROM lexicon_state WHERE owner = ?", owner)
	if err != nil {
		return nil, err
	}
	entries := make([]any, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, map[string]any{
			"source": textOf(row["source"]),
			"target": textOf(row["target"]),
			"note":   textOf(row["note"]),
		})
	}
	revision := int64(0)
	if state != nil {
		revision = toInt(state["revision"])
	}
	return map[string]any{
		"entries":           entries,
		"revision":          revision,
		"limit":             MaxLexiconEntries,
		"max_source_length": MaxLexiconSource,
	}, nil
}

// effectiveGlossary merges the account glossary with the video's own terms, the
// video winning, and sorts by the case-folded source. That ordering is what makes
// two runs produce byte-identical job payloads.
func (s *Store) effectiveGlossary(ctx context.Context, owner string, videoGlossary []any) ([]any, error) {
	lexicon, err := s.GetLexicon(ctx, owner)
	if err != nil {
		return nil, err
	}
	return mergeGlossary(anySlice(lexicon["entries"]), videoGlossary), nil
}

// effectiveGlossaryTx is the same merge on an open transaction handle, because a
// job row is created inside one and the pool holds a single connection.
func (s *Store) effectiveGlossaryTx(ctx context.Context, tx *sql.Tx, owner string, videoGlossary []any) ([]any, error) {
	rows, err := txRows(ctx, tx,
		"SELECT source, target, note FROM lexicon WHERE owner = ? ORDER BY source COLLATE NOCASE ASC", owner)
	if err != nil {
		return nil, err
	}
	entries := make([]any, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, map[string]any{
			"source": textOf(row["source"]),
			"target": textOf(row["target"]),
			"note":   textOf(row["note"]),
		})
	}
	return mergeGlossary(entries, videoGlossary), nil
}

func mergeGlossary(account, video []any) []any {
	merged := map[string]map[string]any{}
	for _, item := range account {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		merged[casefold(textOf(entry["source"]))] = map[string]any{
			"source": textOf(entry["source"]),
			"target": textOf(entry["target"]),
			"note":   textOf(entry["note"]),
		}
	}
	for _, item := range cleanLexicon(video) {
		entry := item.(map[string]any)
		merged[casefold(textOf(entry["source"]))] = map[string]any{
			"source": textOf(entry["source"]),
			"target": textOf(entry["target"]),
			"note":   textOf(entry["note"]),
		}
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	entries := make([]any, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, merged[key])
	}
	return entries
}

// GetCorrectionLexicon reads the account's transcription correction rules.
//
// Unlike the glossary the source is compared case-sensitively, so "cat" and
// "Cat" are two rules and both are returned.
func (s *Store) GetCorrectionLexicon(ctx context.Context, owner string) (map[string]any, error) {
	rows, err := s.getRows(ctx,
		"SELECT source, target, note FROM correction_lexicon WHERE owner = ? ORDER BY source ASC", owner)
	if err != nil {
		return nil, err
	}
	entries := make([]any, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, map[string]any{
			"source": textOf(row["source"]),
			"target": textOf(row["target"]),
			"note":   textOf(row["note"]),
		})
	}
	state, err := s.getRow(ctx, "SELECT revision FROM correction_lexicon_state WHERE owner = ?", owner)
	if err != nil {
		return nil, err
	}
	revision := int64(0)
	if state != nil {
		revision = toInt(state["revision"])
	}
	return map[string]any{
		"entries":          entries,
		"revision":         revision,
		"limit":            corrections.MaxRules,
		"max_field_length": corrections.MaxFieldLength,
	}, nil
}

// SaveLexicon replaces the account glossary and bumps its revision.
//
// It returns ErrStaleRevision when baseRevision is set and no longer current, so
// two tabs cannot silently overwrite each other.
func (s *Store) SaveLexicon(ctx context.Context, owner string, entries []any, baseRevision *int64) (map[string]any, error) {
	cleaned := cleanLexicon(entries)
	if err := s.storeLexicon(ctx, "lexicon", "lexicon_state", owner, baseRevision, func(tx *sql.Tx, revision int64, now string) error {
		for _, item := range cleaned {
			entry := item.(map[string]any)
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO lexicon(id, owner, source, target, note, revision, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
				NewUUID(), owner, entry["source"], entry["target"], entry["note"], revision, now, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return s.GetLexicon(ctx, owner)
}

// SaveCorrectionLexicon replaces the correction rules and bumps their revision.
func (s *Store) SaveCorrectionLexicon(ctx context.Context, owner string, entries []any, baseRevision *int64) (map[string]any, error) {
	rules, err := corrections.Clean(entries)
	if err != nil {
		return nil, err
	}
	if err := s.storeLexicon(ctx, "correction_lexicon", "correction_lexicon_state", owner, baseRevision, func(tx *sql.Tx, revision int64, now string) error {
		for _, rule := range rules {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO correction_lexicon(id, owner, source, target, note, revision, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
				NewUUID(), owner, rule.Source, rule.Target, rule.Note, revision, now, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return s.GetCorrectionLexicon(ctx, owner)
}

// storeLexicon is the shared replace-and-bump of both lexicons. The table names
// are constants from this file, never request data.
func (s *Store) storeLexicon(ctx context.Context, table, stateTable, owner string, baseRevision *int64,
	insert func(*sql.Tx, int64, string) error) error {
	now := s.timestamp()
	return s.tx(ctx, func(tx *sql.Tx) error {
		state, err := txRow(ctx, tx, "SELECT revision FROM "+stateTable+" WHERE owner = ?", owner)
		if err != nil {
			return err
		}
		current := int64(0)
		if state != nil {
			current = toInt(state["revision"])
		}
		if baseRevision != nil && *baseRevision != current {
			return ErrStaleRevision
		}
		revision := current + 1
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO "+stateTable+"(owner, revision, updated_at) VALUES (?, ?, ?) "+
				"ON CONFLICT(owner) DO UPDATE SET revision = excluded.revision, updated_at = excluded.updated_at",
			owner, revision, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE owner = ?", owner); err != nil {
			return err
		}
		return insert(tx, revision, now)
	})
}
