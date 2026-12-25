package store_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/corrections"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

func parityStore(t *testing.T) *store.Store {
	t.Helper()
	handle, err := testpg.OpenForParity(t, t.Context(), filepath.Join(t.TempDir(), "vidora.sqlite3"), testKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
	return store.New(handle)
}

func rules(pairs ...string) []corrections.Rule {
	list := []corrections.Rule{}
	for i := 0; i < len(pairs); i += 2 {
		list = append(list, corrections.Rule{Source: pairs[i], Target: pairs[i+1]})
	}
	return list
}

func TestDictionariesChange(t *testing.T) {
	ctx, s := context.Background(), parityStore(t)
	const owner, spoken, read = "a@example.test", store.DictionaryTranscription, store.DictionaryProofreading
	change := func(kind string, remove, add []corrections.Rule, replace bool, want store.DictionaryChange) {
		t.Helper()
		got, err := s.ChangeDictionary(ctx, owner, kind, remove, add, replace, nil)
		if err != nil || got != want {
			t.Fatalf("change = %+v (%v), want %+v", got, err, want)
		}
	}
	has := func(owner, kind string, want []corrections.Rule) {
		t.Helper()
		if got, _, err := s.Dictionary(ctx, owner, kind); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s of %s = %+v (%v), want %+v", kind, owner, got, err, want)
		}
	}
	change(spoken, nil, rules("乙一", "乙", "乙二", "乙"), false, store.DictionaryChange{Added: 2})
	change(read, nil, rules("人文", "仁文", "仁文", "仁文"), false, store.DictionaryChange{Added: 2})
	// Editing an entry is one step: the old words go, the new ones come.
	change(spoken, rules("乙一", "乙", "乙二", "乙"), rules("乙二", "乙", "乙三", "乙"), false, store.DictionaryChange{Added: 1, Removed: 1, Unchanged: 1})
	has(owner, spoken, rules("乙三", "乙", "乙二", "乙"))
	// A wrong word stands in one dictionary only, and removing needs the right word as well.
	change(spoken, rules("乙三", "丙"), rules("人文", "仁文"), false, store.DictionaryChange{Moved: 1})
	has(owner, read, rules("仁文", "仁文"))
	has(owner, spoken, rules("乙三", "乙", "乙二", "乙", "人文", "仁文"))
	// Replacing one dictionary leaves the other one and other accounts alone.
	if _, err := s.ChangeDictionary(ctx, "b@example.test", spoken, nil, rules("甲", "乙"), false, nil); err != nil {
		t.Fatal(err)
	}
	change(spoken, nil, rules("乙三", "丁"), true, store.DictionaryChange{Moved: 1, Removed: 2})
	has(owner, spoken, rules("乙三", "丁"))
	has(owner, read, rules("仁文", "仁文"))
	has("b@example.test", spoken, rules("甲", "乙"))
	snapshot, err := s.CorrectionSnapshot(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	advice, err := s.ResolveAdvice(ctx, owner, snapshot)
	if err != nil || !reflect.DeepEqual(advice, rules("仁文", "仁文")) {
		t.Fatalf("advice = %+v (%v)", advice, err)
	}
}

func TestDictionarySnapshotByOwner(t *testing.T) {
	ctx, s := t.Context(), parityStore(t)
	const a, b = "a@example.test", "b@example.test"
	const spoken, read = store.DictionaryTranscription, store.DictionaryProofreading
	save := func(owner, kind string, entries []corrections.Rule) {
		t.Helper()
		if _, err := s.ChangeDictionary(ctx, owner, kind, nil, entries, true, nil); err != nil {
			t.Fatal(err)
		}
	}
	check := func(owner string, revision int64, wantRules, wantAdvice []corrections.Rule) {
		t.Helper()
		snapshot, err := s.CorrectionSnapshot(ctx, owner)
		if err != nil || snapshot["revision"] != revision {
			t.Fatalf("snapshot = %v (%v), want revision %d", snapshot, err, revision)
		}
		for kind, want := range map[string][]corrections.Rule{spoken: wantRules, read: wantAdvice} {
			got, rev, err := s.Dictionary(ctx, owner, kind)
			if err != nil || rev != revision || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s at %d = %v (%v), want %v at %d", kind, rev, got, err, want, revision)
			}
		}
		for key, want := range map[string][]corrections.Rule{"rules": wantRules, "advice": wantAdvice} {
			entries, ok := snapshot[key].([]any)
			if !ok || entries == nil {
				t.Fatalf("missing pinned %s in %v", key, snapshot)
			}
			if got, err := corrections.Clean(entries); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("snapshot %s = %v (%v), want %v", key, got, err, want)
			}
		}
	}
	save(b, read, rules("word", "B"))
	check(a, 0, rules(), rules())
	save(a, spoken, rules("word", "A"))
	save(a, read, rules("other", "hint"))
	check(a, 2, rules("word", "A"), rules("other", "hint"))
	save(a, spoken, nil)
	check(a, 3, rules(), rules("other", "hint"))
	save(a, read, nil)
	check(a, 4, rules(), rules())
	check(b, 1, rules(), rules("word", "B"))
}

func TestDictionarySnapshotDuringMoves(t *testing.T) {
	ctx, s := t.Context(), parityStore(t)
	const owner = "a@example.test"
	// Each save moves the same source to the other dictionary. Its target
	// records the shared revision, so every committed snapshot is identifiable.
	const moves = 40
	done := make(chan error, 1)
	go func() {
		for revision := 1; revision <= moves; revision++ {
			kind := store.DictionaryTranscription
			if revision%2 == 0 {
				kind = store.DictionaryProofreading
			}
			if _, err := s.ChangeDictionary(ctx, owner, kind, nil, rules("word", fmt.Sprint(revision)), false, nil); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	defer func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	for range moves {
		snapshot, err := s.CorrectionSnapshot(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		rev := snapshot["revision"].(int64)
		spoken, advice := []any{}, []any{}
		if rev > 0 {
			entry := map[string]any{"source": "word", "target": fmt.Sprint(rev), "note": ""}
			if rev%2 == 0 {
				advice = append(advice, entry)
			} else {
				spoken = append(spoken, entry)
			}
		}
		if !reflect.DeepEqual(snapshot["rules"], spoken) || !reflect.DeepEqual(snapshot["advice"], advice) {
			t.Fatalf("inconsistent snapshot at revision %d: %v", rev, snapshot)
		}
		// This independent read may have advanced to another revision.
		got, revision, err := s.Dictionary(ctx, owner, store.DictionaryTranscription)
		want := rules()
		if revision%2 == 1 {
			want = rules("word", fmt.Sprint(revision))
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("transcription at revision %d = %v (%v), want %v", revision, got, err, want)
		}
	}
}

func TestDictionaryLimit(t *testing.T) {
	ctx, s := context.Background(), parityStore(t)
	many := []corrections.Rule{}
	for i := range corrections.MaxRules {
		many = append(many, corrections.Rule{Source: fmt.Sprintf("錯%d", i), Target: "對"})
	}
	if _, err := s.ChangeDictionary(ctx, "a@example.test", store.DictionaryTranscription, nil, many, true, nil); err != nil {
		t.Fatal(err)
	}
	var full *store.DictionaryFullError
	if _, err := s.ChangeDictionary(ctx, "a@example.test", store.DictionaryTranscription, nil, rules("再一個", "對"), false, nil); !errors.As(err, &full) {
		t.Fatalf("one more = %v", err)
	}
	if got, _, _ := s.Dictionary(ctx, "a@example.test", store.DictionaryTranscription); len(got) != corrections.MaxRules {
		t.Fatalf("%d words left", len(got))
	}
}

// Of saves that start from the same revision one wins. Changes without a revision add up.
func TestDictionarySavesAtTheSameTime(t *testing.T) {
	ctx, s := context.Background(), parityStore(t)
	const owner = "a@example.test"
	if _, err := s.ChangeDictionary(ctx, owner, store.DictionaryTranscription, nil, rules("甲", "乙"), false, nil); err != nil {
		t.Fatal(err)
	}
	base := int64(1)
	var group sync.WaitGroup
	saved, failures := make([]error, 8), make([]error, 8)
	for i := range saved {
		group.Go(func() {
			_, saved[i] = s.ChangeDictionary(ctx, owner, store.DictionaryTranscription, nil, rules(fmt.Sprintf("同%d", i), "時"), true, &base)
		})
	}
	group.Wait()
	won := 0
	for _, err := range saved {
		if err == nil {
			won++
		} else if !errors.Is(err, store.ErrStaleRevision) {
			t.Fatal(err)
		}
	}
	if won != 1 {
		t.Fatalf("%d saves with the same base succeeded", won)
	}
	for i := range failures {
		group.Go(func() {
			_, failures[i] = s.ChangeDictionary(ctx, owner, store.DictionaryProofreading, nil, rules(fmt.Sprintf("字%d", i), "詞"), false, nil)
		})
	}
	group.Wait()
	if err := errors.Join(failures...); err != nil {
		t.Fatal(err)
	}
	if got, revision, _ := s.Dictionary(ctx, owner, store.DictionaryProofreading); len(got) != 8 || revision != 10 {
		t.Fatalf("%d words at revision %d", len(got), revision)
	}
}

func TestDictionaryRememberAdvicePreservesExplicitRulesAndNotes(t *testing.T) {
	ctx, s := t.Context(), parityStore(t)
	const owner = "member@example.test"
	original := rules("甲", "乙")
	original[0].Note = "只用於轉錄"
	if _, err := s.ChangeDictionary(ctx, owner, store.DictionaryTranscription, nil, original, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeDictionary(ctx, owner, store.DictionaryTranscription, nil, rules("甲", "乙"), true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RememberAdvice(ctx, owner, rules("甲", "丙", "丁", "戊")); err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string][]corrections.Rule{store.DictionaryTranscription: original, store.DictionaryProofreading: rules("丁", "戊")} {
		if got, _, err := s.Dictionary(ctx, owner, kind); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %+v, %v", kind, got, err)
		}
	}
}
