package store_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/es94111/vidora/internal/store"
)

// The fixture was captured from vidora/languages.py during the port and is frozen
// from v1.46.0 on. The labels and the rejection messages are user-facing, so the
// only honest test is a byte-for-byte comparison with the recorded result.
func TestLanguageGolden(t *testing.T) {
	fixture := loadLanguageFixture(t)
	t.Run("constants", func(t *testing.T) {
		compareFixture(t, "constants", fixture, canonical(map[string]any{
			"modes":          store.LanguageModes,
			"max_candidates": store.MaxCandidates,
			"default_mode":   store.LanguageAuto,
		}, nil))
	})
	t.Run("catalogue", func(t *testing.T) {
		compareFixture(t, "catalogue", fixture, canonical(store.Catalogue(), nil))
	})
	t.Run("summaries", func(t *testing.T) {
		rows := fixture["summaries"].([]any)
		got := make([]any, 0, len(rows))
		for _, row := range rows {
			selection := row.(map[string]any)["selection"]
			value, err := store.SummaryLanguageSelection(selection)
			got = append(got, map[string]any{
				"selection": selection,
				"outcome":   languageOutcome(value, err),
			})
		}
		compareFixture(t, "summaries", fixture, canonical(got, nil))
	})
	t.Run("resolved", func(t *testing.T) {
		rows := fixture["resolved"].([]any)
		got := make([]any, 0, len(rows))
		for _, row := range rows {
			selection := row.(map[string]any)["selection"]
			resolved, err := store.ResolveLanguageSelection(selection)
			var value map[string]any
			if err == nil {
				value = resolved.Map()
			}
			got = append(got, map[string]any{
				"selection": selection,
				"outcome":   languageOutcome(value, err),
			})
		}
		compareFixture(t, "resolved", fixture, canonical(got, nil))
	})
	t.Run("described", func(t *testing.T) {
		rows := fixture["described"].([]any)
		got := make([]any, 0, len(rows))
		for _, row := range rows {
			fields := row.(map[string]any)
			// The exporter describes the same two-entry candidate list under
			// every mode, so the mode alone decides the outcome.
			selection := map[string]any{"mode": fields["selection"], "ids": []any{"es-ES", "es-MX"}}
			value, err := store.DescribeSelection(selection, textOr(fields["detected"]))
			got = append(got, map[string]any{
				"selection": fields["selection"],
				"detected":  fields["detected"],
				"outcome":   languageOutcome(value, err),
			})
		}
		compareFixture(t, "described", fixture, canonical(got, nil))
	})
	t.Run("labels", func(t *testing.T) {
		// The inputs mirror export_ai.py. Python accepts None, and the Go
		// signatures take a string, so null becomes the empty id that yields the
		// same answer.
		byID := []any{}
		for _, value := range []string{"zh", "es-MX", "", "", ""} {
			byID = append(byID, store.LabelOf(value))
		}
		forCode := []any{}
		for _, value := range []string{"es", "ES", "ja", "", ""} {
			forCode = append(forCode, store.LabelForCode(value))
		}
		codeOf := []any{}
		for _, value := range []string{"es-MX", "pt-PT", "xx", ""} {
			codeOf = append(codeOf, store.CodeOf(value))
		}
		compareFixture(t, "labels", fixture, canonical(map[string]any{
			"by_id": byID, "for_code": forCode, "code_of": codeOf,
		}, nil))
	})
}

// languageOutcome mirrors the exporter's {"value"|"error"} envelope.
func languageOutcome(value any, err error) map[string]any {
	if err == nil {
		return map[string]any{"value": value}
	}
	kind := "LanguageSelectionError"
	if _, ok := err.(*store.LanguageSelectionError); !ok {
		kind = "ValueError"
	}
	return map[string]any{"error": map[string]any{"type": kind, "message": err.Error()}}
}

// textOr reads a fixture string, treating null as the empty string.
func textOr(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

func loadLanguageFixture(t *testing.T) map[string]any {
	t.Helper()
	path := filepath.Join("testdata", "language.json")
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var document map[string]any
	// Decoding numbers as float64 keeps the comparison with the canonicalised
	// Go values type-compatible.
	if err := json.Unmarshal(payload, &document); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	section, ok := document["language"].(map[string]any)
	if !ok {
		t.Fatalf("%s has no language section", path)
	}
	return section
}
