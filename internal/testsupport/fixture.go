// Package testsupport holds the fixture helpers the Go golden tests share.
//
// Each golden test compares a Go result against a fixture recorded from the
// Python baseline, so the comparison has to be identical everywhere: numbers
// by value, maps and slices flattened to their JSON shape.
package testsupport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// Load reads one golden fixture file.
func Load(t *testing.T, path string) map[string]any {
	t.Helper()
	body, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return document
}

// MustMap reads a recorded object.
func MustMap(t *testing.T, value any) map[string]any {
	t.Helper()
	fields, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("want an object, got %T", value)
	}
	return fields
}

// MustSlice reads a recorded array.
func MustSlice(t *testing.T, value any) []any {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("want an array, got %T", value)
	}
	return items
}

// MapsOf reads a recorded array of objects.
func MapsOf(t *testing.T, value any) []map[string]any {
	t.Helper()
	items := MustSlice(t, value)
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		result = append(result, MustMap(t, item))
	}
	return result
}

// TextsOf reads a recorded array of strings.
func TextsOf(t *testing.T, value any) []string {
	t.Helper()
	items := MustSlice(t, value)
	result := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("want text, got %T", item)
		}
		result = append(result, text)
	}
	return result
}

// Text reads a recorded string, treating a missing one as empty.
func Text(t *testing.T, value any) string {
	t.Helper()
	if value == nil {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		t.Fatalf("want text, got %T", value)
	}
	return text
}

// Number reads a recorded number.
func Number(t *testing.T, value any) float64 {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		t.Fatalf("want a number, got %T", value)
	}
	parsed, err := number.Float64()
	if err != nil {
		t.Fatalf("number %v: %v", number, err)
	}
	return parsed
}

// Field reads a recorded string field by name, treating a missing one as empty.
func Field(t *testing.T, fields map[string]any, name string) string {
	t.Helper()
	return Text(t, fields[name])
}

// CompareJSON fails when got differs from want. Numbers compare by value so a
// Python float and a Go int that denote the same quantity are equal, and any
// slice or map is flattened to the JSON shape both sides share.
func CompareJSON(t *testing.T, want, got any) {
	t.Helper()
	left := normalize(t, want)
	right := normalize(t, got)
	if reflect.DeepEqual(left, right) {
		return
	}
	t.Fatalf("value differs from the Python baseline\nwant: %s\n got: %s",
		encode(t, left), encode(t, right))
}

func normalize(t *testing.T, value any) any {
	t.Helper()
	switch typed := value.(type) {
	case nil:
		return nil
	case json.Number:
		return canonical(typed.String())
	case int:
		return canonical(strconv.Itoa(typed))
	case int64:
		return canonical(strconv.FormatInt(typed, 10))
	case float64:
		return canonical(strconv.FormatFloat(typed, 'g', -1, 64))
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Slice, reflect.Array:
		items := make([]any, reflected.Len())
		for index := range items {
			items[index] = normalize(t, reflected.Index(index).Interface())
		}
		return items
	case reflect.Map:
		fields := make(map[string]any, reflected.Len())
		for _, key := range reflected.MapKeys() {
			fields[fmt.Sprint(key.Interface())] = normalize(t, reflected.MapIndex(key).Interface())
		}
		return fields
	}
	return value
}

// canonical is one spelling per value: 12, 12.0 and 12e0 all become "12".
func canonical(text string) string {
	if !strings.ContainsAny(text, ".eE") {
		if value, err := strconv.ParseInt(text, 10, 64); err == nil {
			return strconv.FormatInt(value, 10)
		}
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return text
	}
	return strconv.FormatFloat(value, 'g', -1, 64)
}

func encode(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(body)
}

// ExpectOutcome compares a recorded outcome: either a value or the error text.
func ExpectOutcome(t *testing.T, want any, value func() any, failure func() error) {
	t.Helper()
	fields := MustMap(t, want)
	if recorded, present := fields["value"]; present {
		CompareJSON(t, recorded, value())
		return
	}
	err := failure()
	if err == nil {
		t.Fatalf("expected an error, got nil")
	}
	if wantErr := MustMap(t, fields["error"]); wantErr["message"] != err.Error() {
		t.Fatalf("error message differs\nwant: %v\n got: %v", wantErr["message"], err)
	}
}
