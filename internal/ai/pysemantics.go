package ai

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The Python baseline leans on builtins whose semantics differ from Go's
// equivalents. These wrappers expose the shared implementations so the stage
// packages (chapters, speech) behave the same way this package does.

// PyStrip trims the characters Python's str.strip() trims.
func PyStrip(text string) string { return pyStrip(text) }

// PyTruthy is Python's truth test for a value decoded from JSON.
func PyTruthy(value any) bool { return truthy(value) }

// PyStr renders a scalar the way str(value or "") does.
func PyStr(value any) string { return pyTextOrEmpty(value) }

// PyInt reports the integer a Python “type(value) is int“ test accepts: a
// JSON integer, never a float, a numeric string or a boolean.
func PyInt(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case json.Number:
		text := typed.String()
		if strings.ContainsAny(text, ".eE") {
			return 0, false
		}
		parsed, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return 0, false
		}
		return int(parsed), true
	}
	return 0, false
}

// PyField is one key/value pair of an ordered JSON object.
type PyField struct {
	Key   string
	Value any
}

// PyObject renders fields as a JSON object that keeps the given key order.
func PyObject(fields ...PyField) any {
	object := make(orderedObject, 0, len(fields))
	for _, field := range fields {
		object = append(object, orderedField{key: field.Key, value: field.Value})
	}
	return object
}

// PyJSON renders a value the way json.dumps(value, ensure_ascii=False) does.
//
// The recorded prompts embed it verbatim, so a stage that builds one outside
// this package must use it instead of encoding/json: a single extra space is a
// different request.
func PyJSON(value any) string { return pyJSONValue(value) }

// PyRuneLen is Python's len() for a string: characters, not bytes.
func PyRuneLen(text string) int { return utf8.RuneCountInString(text) }
