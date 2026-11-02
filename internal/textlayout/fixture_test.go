package textlayout_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/textlayout"
)

// loadFixture reads testdata/layout.json, captured from the reference layout pass
// during the port.
func loadFixture(t *testing.T) map[string]any {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "layout.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document map[string]any
	decodeJSON(t, string(body), &document)
	return document
}

// compare asserts that a Go value matches the Python baseline. Numbers are
// compared by value so an int 1 and a float 1.0 in the fixture are equal.
func compare(t *testing.T, want, got any) {
	t.Helper()
	wantJSON := mustJSON(t, want)
	gotJSON := mustJSON(t, got)
	var left, right any
	decodeJSON(t, wantJSON, &left)
	decodeJSON(t, gotJSON, &right)
	leftJSON, rightJSON := numeric(left), numeric(right)
	if reflect.DeepEqual(leftJSON, rightJSON) {
		return
	}
	lines := make([]string, 0, 16)
	collectDiffs("", leftJSON, rightJSON, &lines)
	t.Fatalf("value differs from the Python baseline\n  %s", strings.Join(lines, "\n  "))
}

// collectDiffs walks two decoded JSON values and records leaf mismatches.
func collectDiffs(path string, want, got any, lines *[]string) {
	if len(*lines) >= 24 {
		return
	}
	wantFields, wantIsMap := want.(map[string]any)
	gotFields, gotIsMap := got.(map[string]any)
	if wantIsMap && gotIsMap {
		keys := map[string]bool{}
		for key := range wantFields {
			keys[key] = true
		}
		for key := range gotFields {
			keys[key] = true
		}
		for _, key := range sortedKeys(keys) {
			collectDiffs(path+"."+key, wantFields[key], gotFields[key], lines)
		}
		return
	}
	wantItems, wantIsSlice := want.([]any)
	gotItems, gotIsSlice := got.([]any)
	if wantIsSlice && gotIsSlice && len(wantItems) == len(gotItems) {
		for index := range wantItems {
			collectDiffs(fmt.Sprintf("%s[%d]", path, index), wantItems[index], gotItems[index], lines)
		}
		return
	}
	if reflect.DeepEqual(want, got) {
		return
	}
	*lines = append(*lines, fmt.Sprintf("%s: want %v, got %v", path, want, got))
}

// numeric rewrites every json.Number as a float64 so 1 and 1.0 compare equal.
func numeric(value any) any {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return typed.String()
		}
		return parsed
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = numeric(item)
		}
		return out
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, numeric(item))
		}
		return out
	}
	return value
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

// runOutcome drives one fixture case: either the value or the error contract.
func runOutcome(t *testing.T, want any, call func() (any, error)) {
	t.Helper()
	fields := mustMap(t, want)
	if raw, found := fields["error"]; found {
		detail := mustMap(t, raw)
		_, err := call()
		if err == nil {
			t.Fatalf("want %v, got no error", detail["message"])
		}
		compare(t, map[string]any{
			"type":    textlayout.ErrorKind(err),
			"message": err.Error(),
		}, detail)
		return
	}
	got, err := call()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	compare(t, fields["value"], got)
}

// ------------------------------------------------------------ option parsing

func stringsOf(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func intsOf(t *testing.T, value any) []int {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]int, 0, len(items))
	for _, item := range items {
		out = append(out, intOf(t, item))
	}
	return out
}

func intOf(t *testing.T, value any) int {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		t.Fatalf("want a number, got %T", value)
	}
	parsed, err := number.Int64()
	if err != nil {
		t.Fatalf("want an integer, got %v: %v", number, err)
	}
	return int(parsed)
}

// scalarOf converts a JSON value into the Go value a Python keyword argument
// would receive, keeping ints, floats, strings, bools and null distinct.
func scalarOf(t *testing.T, value any) any {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		return value
	}
	if parsed, err := number.Int64(); err == nil {
		return int(parsed)
	}
	parsed, err := number.Float64()
	if err != nil {
		t.Fatalf("bad number %v: %v", number, err)
	}
	return parsed
}

func floatPtrOf(t *testing.T, value any) *float64 {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		return nil
	}
	parsed, err := number.Float64()
	if err != nil {
		t.Fatalf("bad number %v: %v", number, err)
	}
	return &parsed
}

func stringPtrOf(value any) *string {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	return &text
}

func boolPtrOf(value any) *bool {
	flag, ok := value.(bool)
	if !ok {
		return nil
	}
	return &flag
}

// policyOf builds a policy the way the fixture's "policy" mapping does.
func policyOf(t *testing.T, value any) *textlayout.LayoutPolicy {
	t.Helper()
	mapping, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	policy, err := textlayout.PolicyFromMapping(mapping)
	if err != nil {
		t.Fatalf("policy %v: %v", mapping, err)
	}
	return &policy
}

// textOptionsOf maps one "kwargs" object onto TextLayoutOptions.
func textOptionsOf(t *testing.T, value any) *textlayout.TextLayoutOptions {
	t.Helper()
	options := &textlayout.TextLayoutOptions{}
	mapping, ok := value.(map[string]any)
	if !ok {
		return options
	}
	for _, key := range sortedKeys(mapping) {
		item := mapping[key]
		switch key {
		case "policy":
			options.Policy = policyOf(t, item)
		case "language":
			options.Language = stringPtrOf(item)
		case "protected_terms", "terms":
			options.ProtectedTerms = append(options.ProtectedTerms, stringsOf(item)...)
		case "phrases":
			options.Phrases = stringsOf(item)
		case "names":
			options.Names = stringsOf(item)
		case "locked_ranges":
			options.LockedRanges = item
		case "manual_breaks":
			options.ManualBreaks = intsOf(t, item)
		default:
			t.Fatalf("unhandled layout_text keyword %q", key)
		}
	}
	return options
}

// subtitleOptionsOf maps one "kwargs" object onto SubtitleOptions.
func subtitleOptionsOf(t *testing.T, value any) *textlayout.SubtitleOptions {
	t.Helper()
	options := &textlayout.SubtitleOptions{}
	mapping, ok := value.(map[string]any)
	if !ok {
		return options
	}
	for _, key := range sortedKeys(mapping) {
		item := mapping[key]
		switch key {
		case "start_ms":
			options.StartMS = scalarOf(t, item)
		case "end_ms":
			options.EndMS = scalarOf(t, item)
		case "policy":
			options.Policy = policyOf(t, item)
		case "source_language":
			options.SourceLanguage = stringPtrOf(item)
		case "translated_language":
			options.TranslatedLanguage = stringPtrOf(item)
		case "protected_terms":
			options.ProtectedTerms = stringsOf(item)
		case "source_protected_terms":
			options.SourceProtectedTerms = stringsOf(item)
		case "translated_protected_terms":
			options.TranslatedProtectedTerms = stringsOf(item)
		case "terms":
			options.Terms = stringsOf(item)
		case "phrases":
			options.Phrases = stringsOf(item)
		case "names":
			options.Names = stringsOf(item)
		case "source_names":
			options.SourceNames = stringsOf(item)
		case "translated_names":
			options.TranslatedNames = stringsOf(item)
		case "locked_ranges":
			options.LockedRanges = item
		case "source_locked_ranges":
			options.SourceLockedRanges = item
		case "translated_locked_ranges":
			options.TranslatedLockedRanges = item
		case "manual_breaks":
			options.ManualBreaks = intsOf(t, item)
		case "source_manual_breaks":
			options.SourceManualBreaks = intsOf(t, item)
		case "translated_manual_breaks":
			options.TranslatedManualBreaks = intsOf(t, item)
		case "language_mode":
			options.LanguageMode = item
		default:
			t.Fatalf("unhandled layout_subtitle keyword %q", key)
		}
	}
	return options
}

// wrapOptionsOf maps one "kwargs" object onto WrapOptions.
func wrapOptionsOf(t *testing.T, value any) *textlayout.WrapOptions {
	t.Helper()
	options := &textlayout.WrapOptions{}
	mapping, ok := value.(map[string]any)
	if !ok {
		return options
	}
	for _, key := range sortedKeys(mapping) {
		item := mapping[key]
		switch key {
		case "font_px":
			options.FontPx = floatPtrOf(t, item)
		case "spacing_px":
			options.SpacingPx = floatPtrOf(t, item)
		case "scale_x":
			options.ScaleX = floatPtrOf(t, item)
		case "protect_format_tags":
			options.ProtectFormatTags = boolPtrOf(item)
		case "language":
			options.Language = stringPtrOf(item)
		case "protected_terms":
			options.ProtectedTerms = stringsOf(item)
		case "locked_ranges":
			options.LockedRanges = item
		case "manual_breaks":
			options.ManualBreaks = intsOf(t, item)
		default:
			t.Fatalf("unhandled wrap_lines keyword %q", key)
		}
	}
	return options
}

// runeList splits a sorted rune string into the single-character list the
// fixture stores for each Unicode set.
func runeList(text string) []string {
	out := make([]string, 0, len(text))
	for _, value := range text {
		out = append(out, string(value))
	}
	return out
}
