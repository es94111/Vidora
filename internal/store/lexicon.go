package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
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
		"SELECT source, target, note, revision FROM lexicon WHERE owner = ? ORDER BY lower(source) ASC", owner)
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
		"SELECT source, target, note FROM lexicon WHERE owner = ? ORDER BY lower(source) ASC", owner)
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

// SaveLexicon replaces the account glossary and bumps its revision.
//
// It returns ErrStaleRevision when baseRevision is set and no longer current, so
// two tabs cannot silently overwrite each other.
func (s *Store) SaveLexicon(ctx context.Context, owner string, entries []any, baseRevision *int64) (map[string]any, error) {
	cleaned := cleanLexicon(entries)
	now := s.timestamp()
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		revision, err := s.nextRevision(ctx, tx, "lexicon_state", owner, baseRevision, now)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM lexicon WHERE owner = ?", owner); err != nil {
			return err
		}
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

// nextRevision moves a lexicon on, or refuses when baseRevision is set and no longer
// current. The row it writes stays locked until the transaction ends, so of two saves with
// the same base only one succeeds.
func (s *Store) nextRevision(ctx context.Context, tx *sql.Tx, stateTable, owner string, baseRevision *int64, now string) (int64, error) {
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+stateTable+"(owner, revision, updated_at) VALUES (?, 0, ?) ON CONFLICT(owner) DO NOTHING", owner, now); err != nil {
		return 0, err
	}
	statement, args := "UPDATE "+stateTable+" SET revision = revision + 1, updated_at = ? WHERE owner = ?", []any{now, owner}
	if baseRevision != nil {
		statement, args = statement+" AND revision = ?", append(args, *baseRevision)
	}
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return 0, err
	}
	if moved, err := result.RowsAffected(); err != nil || moved == 0 {
		return 0, cmp.Or(err, ErrStaleRevision)
	}
	state, err := txRow(ctx, tx, "SELECT revision FROM "+stateTable+" WHERE owner = ?", owner)
	if err != nil {
		return 0, err
	}
	return toInt(state["revision"]), nil
}
