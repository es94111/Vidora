package segmentation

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
)

// loadFixture reads testdata/segmentation.json, captured from the reference
// splitter during the port.
func loadFixture(t *testing.T) map[string]any {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "segmentation.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document map[string]any
	decodeJSON(t, body, &document)
	return document
}

// compare asserts that a Go value matches the Python baseline. Numbers are
// compared by value so an int 1 and a float 1.0 in the fixture are equal.
func compare(t *testing.T, want, got any) {
	t.Helper()
	wantJSON := mustJSON(t, want)
	gotJSON := mustJSON(t, got)
	var left, right any
	decodeJSON(t, []byte(wantJSON), &left)
	decodeJSON(t, []byte(gotJSON), &right)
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

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return body
}

func decodeJSON(t *testing.T, body []byte, target any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(body))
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

// runValue drives one fixture case that is expected to succeed.
func runValue(t *testing.T, want any, call func() (any, error)) {
	t.Helper()
	got, err := call()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	compare(t, mustMap(t, want)["value"], got)
}

// mappingsOf converts a decoded JSON array of objects into cue mappings.
func mappingsOf(t *testing.T, value any) []map[string]any {
	t.Helper()
	items := mustSlice(t, value)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, mustMap(t, item))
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
		t.Fatalf("want an integer, got %v", number)
	}
	return int(parsed)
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

func floatOf(t *testing.T, value any) float64 {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		t.Fatalf("want a number, got %T", value)
	}
	parsed, err := number.Float64()
	if err != nil {
		t.Fatalf("want a number, got %v", number)
	}
	return parsed
}
