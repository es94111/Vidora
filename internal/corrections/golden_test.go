package corrections_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/es94111/vidora/internal/corrections"
)

// TestCorrectionsGolden compares the rule engine against the Python baseline
// in internal/ai/testdata/ai.json.
func TestCorrectionsGolden(t *testing.T) {
	fixture := loadSection(t, "corrections")
	checks := map[string]func(t *testing.T, want any){
		"constants":      checkConstants,
		"field_lengths":  checkFieldLengths,
		"clean":          checkClean,
		"clean_many":     checkCleanMany,
		"clean_duplicate": checkCleanDuplicate,
		"apply":          checkApply,
		"segments":       checkSegments,
	}
	// internal/ai reads the other sections of the same fixture.
	for _, name := range sortedKeys(checks) {
		want, present := fixture[name]
		if !present {
			t.Fatalf("fixture has no %s section", name)
		}
		t.Run(name, func(t *testing.T) {
			checks[name](t, want)
		})
	}
}

func checkConstants(t *testing.T, want any) {
	t.Helper()
	got := map[string]any{
		"max_rules":        corrections.MaxRules,
		"max_field_length": corrections.MaxFieldLength,
		"max_note_length":  corrections.MaxNoteLength,
	}
	compare(t, want, got)
}

func checkFieldLengths(t *testing.T, want any) {
	t.Helper()
	cases := mustSlice(t, want)
	got := make([]map[string]any, 0, len(cases))
	for _, entry := range cases {
		fields := mustMap(t, entry)
		text := fields["text"]
		value := ""
		if text != nil {
			value = text.(string)
		}
		got = append(got, map[string]any{"text": text, "length": corrections.FieldLength(value)})
	}
	compare(t, want, got)
}

func checkClean(t *testing.T, want any) {
	t.Helper()
	rules, err := corrections.Clean(ruleEntries())
	outcome := map[string]any{"rules": nil, "error": nil}
	if err != nil {
		outcome["error"] = err.Error()
	} else {
		outcome["rules"] = ruleMaps(rules)
	}
	compare(t, want, outcome)
}

func checkCleanMany(t *testing.T, want any) {
	t.Helper()
	entries := make([]any, 0, corrections.MaxRules+5)
	for index := 0; index < corrections.MaxRules+5; index++ {
		entries = append(entries, map[string]any{
			"source": "s" + itoa(index), "target": "t" + itoa(index),
		})
	}
	rules, err := corrections.Clean(entries)
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	compare(t, want, len(rules))
}

func checkCleanDuplicate(t *testing.T, want any) {
	t.Helper()
	rules, err := corrections.Clean([]any{
		map[string]any{"source": "cat", "target": "貓"},
		map[string]any{"source": "cat", "target": "貓咪"},
		map[string]any{"source": "Cat", "target": "貓"},
	})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	compare(t, want, ruleMaps(rules))
}

func checkApply(t *testing.T, want any) {
	t.Helper()
	cases := mustSlice(t, want)
	got := make([]map[string]any, 0, len(cases))
	for _, entry := range cases {
		fields := mustMap(t, entry)
		text := fields["text"].(string)
		rules := ruleSet(t, fields["rules"])
		result, counts := corrections.ApplyText(text, rules)
		got = append(got, map[string]any{
			"text": text, "rules": fields["rules"], "result": result, "counts": counts,
		})
	}
	compare(t, want, got)
}

func checkSegments(t *testing.T, want any) {
	t.Helper()
	rules := []corrections.Rule{{Source: "cat", Target: "貓"}, {Source: "Cat", Target: "貓咪"}}
	corrected, totals, changed := corrections.ApplyToSegments(segments(), rules)
	untouched, emptyTotals, emptyChanged := corrections.ApplyToSegments(segments(), nil)
	got := map[string]any{
		"corrected":          corrected,
		"totals":             totals,
		"changed":            changed,
		"summary":            corrections.Summarise(totals, changed),
		"untouched":          untouched,
		"untouched_totals":   emptyTotals,
		"untouched_changed":  emptyChanged,
		"untouched_summary":  corrections.Summarise(emptyTotals, emptyChanged),
	}
	compare(t, want, got)
}

// ruleEntries is the rule list of the fixture's clean case, including the
// entries that are not rules at all.
func ruleEntries() []any {
	return []any{
		"not a rule",
		map[string]any{"source": " 台北 ", "target": " 臺北 ", "note": "  地名  "},
		map[string]any{"source": "台北", "target": "臺北市", "note": ""},
		map[string]any{"source": "cat", "target": "貓"},
		map[string]any{"source": "Cat", "target": "貓咪"},
		map[string]any{"source": "", "target": "空白"},
		map[string]any{"source": "沒有目標", "target": ""},
		map[string]any{"source": repeat("n", corrections.MaxFieldLength+1), "target": "長"},
		map[string]any{"source": "長目標", "target": repeat("t", corrections.MaxFieldLength+1)},
		map[string]any{"source": "note", "target": "註記", "note": repeat("n", corrections.MaxNoteLength+50)},
	}
}

func segments() []map[string]any {
	return []map[string]any{
		{"id": "a", "source_text": "cat is here", "translated_text": "貓在這裡", "start_ms": 0},
		{"id": "b", "source_text": "no match", "translated_text": "沒有", "start_ms": 1000},
		{"id": "c", "source_text": "Cat", "translated_text": "", "start_ms": 2000},
		{"id": "d", "start_ms": 3000},
	}
}

func ruleSet(t *testing.T, value any) []corrections.Rule {
	t.Helper()
	rules := []corrections.Rule{}
	for _, entry := range mustSlice(t, value) {
		fields := mustMap(t, entry)
		rules = append(rules, corrections.Rule{
			Source: fields["source"].(string), Target: fields["target"].(string),
		})
	}
	return rules
}

func ruleMaps(rules []corrections.Rule) []map[string]any {
	out := make([]map[string]any, 0, len(rules))
	for _, rule := range rules {
		out = append(out, map[string]any{"source": rule.Source, "target": rule.Target, "note": rule.Note})
	}
	return out
}

func loadSection(t *testing.T, name string) map[string]any {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "ai", "testdata", "ai.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document map[string]any
	decodeJSON(t, string(body), &document)
	section, ok := document[name].(map[string]any)
	if !ok {
		t.Fatalf("fixture has no %s section", name)
	}
	return section
}

func compare(t *testing.T, want, got any) {
	t.Helper()
	wantJSON := mustJSON(t, want)
	gotJSON := mustJSON(t, got)
	var left, right any
	decodeJSON(t, wantJSON, &left)
	decodeJSON(t, gotJSON, &right)
	if reflect.DeepEqual(left, right) {
		return
	}
	t.Fatalf("value differs from the Python baseline\nwant: %s\n got: %s", wantJSON, gotJSON)
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(body)
}

func decodeJSON(t *testing.T, body string, target any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader([]byte(body)))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func mustMap(t *testing.T, value any) map[string]any {
	t.Helper()
	fields, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("want an object, got %T", value)
	}
	return fields
}

func mustSlice(t *testing.T, value any) []any {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("want an array, got %T", value)
	}
	return items
}

func sortedKeys[T any](fields map[string]T) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func repeat(text string, count int) string {
	out := make([]byte, 0, count*len(text))
	for index := 0; index < count; index++ {
		out = append(out, text...)
	}
	return string(out)
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := []byte{}
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
