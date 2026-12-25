package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/es94111/vidora/internal/corrections"
)

// An account has two dictionaries of words that come out wrong. One is applied to the letter
// as soon as a transcription is done, the other one is advice for the AI that proofreads it.
// The same wrong word stands in one of them only.
const (
	DictionaryTranscription = "transcription"
	DictionaryProofreading  = "proofreading"
)

// DictionaryFullError reports a dictionary that would get too long.
type DictionaryFullError struct{ Limit int }

func (e *DictionaryFullError) Error() string {
	return fmt.Sprintf("辭典最多 %d 個錯誤文字。", e.Limit)
}

// DictionaryChange counts what a change did. Moved are wrong words that led to another right
// word before, or stood in the other dictionary.
type DictionaryChange struct {
	Added     int `json:"added"`
	Moved     int `json:"moved"`
	Removed   int `json:"removed"`
	Unchanged int `json:"unchanged"`
}

// Dictionary reads one dictionary of an account and the revision both of them share.
func (s *Store) Dictionary(ctx context.Context, owner, kind string) ([]corrections.Rule, int64, error) {
	dictionaries, revision, err := s.readDictionaries(ctx, owner, kind)
	return dictionaries[kind], revision, err
}

// Read entries and their shared revision in one statement so a concurrent
// commit cannot split a snapshot. Keep the owner row even before the first
// save or after the last entry is removed.
func (s *Store) readDictionaries(ctx context.Context, owner string, kinds ...string) (map[string][]corrections.Rule, int64, error) {
	dictionaries := make(map[string][]corrections.Rule, len(kinds))
	args := []any{owner}
	for _, kind := range kinds {
		dictionaries[kind] = []corrections.Rule{}
		args = append(args, kind)
	}
	statement := `SELECT COALESCE(st.revision, 0), e.kind, e.source, e.target, e.note
		FROM (SELECT CAST(? AS TEXT) AS owner) AS account
		LEFT JOIN correction_lexicon_state AS st ON st.owner = account.owner
		LEFT JOIN correction_lexicon AS e ON e.owner = account.owner AND e.kind IN (` + placeholders(len(kinds)) + `)
		ORDER BY e.source ASC`
	var revision int64
	err := s.query(ctx, statement, args, func(rows *sql.Rows) error {
		var kind, source, target, note sql.NullString
		if err := rows.Scan(&revision, &kind, &source, &target, &note); err != nil {
			return err
		}
		if kind.Valid {
			dictionaries[kind.String] = append(dictionaries[kind.String], corrections.Rule{
				Source: source.String, Target: target.String, Note: note.String,
			})
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return dictionaries, revision, nil
}

// ChangeDictionary takes words out of a dictionary and puts words in, or replaces all of it.
// A rule to remove without wrong words stands for all that lead to its right word.
// It returns ErrStaleRevision when baseRevision is set and no longer current. Without one the
// change is made on top of whatever somebody else has saved in the meantime.
func (s *Store) ChangeDictionary(ctx context.Context, owner, kind string, remove, add []corrections.Rule, replace bool, baseRevision *int64) (DictionaryChange, error) {
	return s.changeDictionary(ctx, owner, kind, remove, add, replace, baseRevision, editDictionary)
}

// RememberAdvice must never move a user's explicit STT replacement into
// the contextual dictionary as a side effect of answering a review question.
func (s *Store) RememberAdvice(ctx context.Context, owner string, rules []corrections.Rule) (DictionaryChange, error) {
	return s.changeDictionary(ctx, owner, DictionaryProofreading, nil, rules, false, nil, rememberReview)
}

type dictionaryEdit int

const (
	editDictionary dictionaryEdit = iota
	rememberReview
	replaceWithNotes
)

func (s *Store) changeDictionary(ctx context.Context, owner, kind string, remove, add []corrections.Rule, replace bool, baseRevision *int64, mode dictionaryEdit) (DictionaryChange, error) {
	var change DictionaryChange
	now := s.timestamp()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		change = DictionaryChange{}
		revision, err := s.nextRevision(ctx, tx, "correction_lexicon_state", owner, baseRevision, now)
		if err != nil {
			return err
		}
		rows, err := txRows(ctx, tx, "SELECT source, target, note, kind FROM correction_lexicon WHERE owner = ?", owner)
		if err != nil {
			return err
		}
		type entry struct{ target, note, kind string }
		before, after := map[string]entry{}, map[string]entry{}
		for _, row := range rows {
			item := entry{textOf(row["target"]), textOf(row["note"]), textOf(row["kind"])}
			before[textOf(row["source"])] = item
			if !replace || item.kind != kind {
				after[textOf(row["source"])] = item
			}
		}
		for _, rule := range remove {
			for source, old := range after {
				if old.kind == kind && old.target == rule.Target && (rule.Source == source || rule.Source == "") {
					delete(after, source)
				}
			}
		}
		for _, rule := range add {
			if mode == rememberReview && (before[rule.Source].kind == DictionaryTranscription || rule.Source == "" || rule.Target == "" ||
				corrections.FieldLength(rule.Source) > corrections.MaxFieldLength || corrections.FieldLength(rule.Target) > corrections.MaxFieldLength) {
				continue
			}
			note := rule.Note
			if old := before[rule.Source]; note == "" && mode != replaceWithNotes {
				note = old.note
			}
			after[rule.Source] = entry{rule.Target, note, kind}
			switch old, stood := before[rule.Source]; {
			case !stood:
				change.Added++
			case old.target != rule.Target || old.kind != kind:
				change.Moved++
			default:
				change.Unchanged++
			}
		}
		count := 0
		for _, item := range after {
			if item.kind == kind {
				count++
			}
		}
		if count > corrections.MaxRules && len(add) > 0 {
			return &DictionaryFullError{corrections.MaxRules}
		}
		for source, old := range before {
			item, stays := after[source]
			if stays && item == old {
				delete(after, source)
				continue
			}
			if !stays {
				change.Removed++
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM correction_lexicon WHERE owner = ? AND source = ?", owner, source); err != nil {
				return err
			}
		}
		for source, item := range after {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO correction_lexicon(id, owner, source, target, note, kind, revision, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
				NewUUID(), owner, source, item.target, item.note, item.kind, revision, now, now); err != nil {
				return err
			}
		}
		return nil
	})
	return change, err
}

// GetCorrectionLexicon is the dictionary for the transcription, a row for each wrong word.
//
// Unlike the glossary the source is compared case-sensitively, so "cat" and
// "Cat" are two rules and both are returned.
func (s *Store) GetCorrectionLexicon(ctx context.Context, owner string) (map[string]any, error) {
	rules, revision, err := s.Dictionary(ctx, owner, DictionaryTranscription)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"entries":          ruleRows(rules),
		"revision":         revision,
		"limit":            corrections.MaxRules,
		"max_field_length": corrections.MaxFieldLength,
	}, nil
}

func ruleRows(rules []corrections.Rule) []any {
	entries := make([]any, len(rules))
	for i, rule := range rules {
		entries[i] = map[string]any{"source": rule.Source, "target": rule.Target, "note": rule.Note}
	}
	return entries
}

// SaveCorrectionLexicon replaces the correction rules and bumps their revision.
func (s *Store) SaveCorrectionLexicon(ctx context.Context, owner string, entries []any, baseRevision *int64) (map[string]any, error) {
	rules, err := corrections.Clean(entries)
	if err != nil {
		return nil, err
	}
	if _, err := s.changeDictionary(ctx, owner, DictionaryTranscription, nil, rules, true, baseRevision, replaceWithNotes); err != nil {
		return nil, err
	}
	return s.GetCorrectionLexicon(ctx, owner)
}
