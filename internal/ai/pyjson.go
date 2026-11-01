package ai

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The model prompts embed json.dumps output verbatim, so the Go port has to
// reproduce Python's separators, key order and string escaping exactly: a
// prompt that differs by one space is a different request.

// orderedField is one key/value pair of an orderedObject.
type orderedField struct {
	key   string
	value any
}

// orderedObject renders as a JSON object with the fields in declaration order,
// the way a Python dict keeps its insertion order.
type orderedObject []orderedField

// pyJSONValue renders a value the way json.dumps(value, ensure_ascii=False)
// does for the shapes the prompts embed.
func pyJSONValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case string:
		return pyJSONString(typed)
	case json.Number:
		return typed.String()
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return pythonFloat(typed)
	case orderedObject:
		parts := make([]string, 0, len(typed))
		for _, field := range typed {
			parts = append(parts, pyJSONString(field.key)+": "+pyJSONValue(field.value))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []orderedObject:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, pyJSONValue(item))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, pyJSONValue(item))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return pyJSONString(textOf(value))
}

// pyJSONString quotes a string the way json.dumps does with ensure_ascii=False.
func pyJSONString(text string) string {
	var builder strings.Builder
	builder.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"':
			builder.WriteString(`\"`)
		case '\\':
			builder.WriteString(`\\`)
		case '\n':
			builder.WriteString(`\n`)
		case '\r':
			builder.WriteString(`\r`)
		case '\t':
			builder.WriteString(`\t`)
		case '\b':
			builder.WriteString(`\b`)
		case '\f':
			builder.WriteString(`\f`)
		default:
			if r < 0x20 {
				builder.WriteString(fmt.Sprintf(`\u%04x`, r))
				continue
			}
			builder.WriteRune(r)
		}
	}
	builder.WriteByte('"')
	return builder.String()
}

// pythonJSONDecodeError renders the JSONDecodeError text the translation and
// correction errors quote. Only the "no value at all" case is reproduced
// exactly; that is the shape a model reply takes when it is not JSON.
func pythonJSONDecodeError(raw string) string {
	line, column, offset := 1, 1, 0
	for offset < len(raw) {
		r, size := utf8.DecodeRuneInString(raw[offset:])
		if !isJSONSpace(r) {
			break
		}
		if r == '\n' {
			line++
			column = 1
		} else {
			column++
		}
		offset += size
	}
	return fmt.Sprintf("Expecting value: line %d column %d (char %d)", line, column, utf8.RuneCountInString(raw[:offset]))
}

func isJSONSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r'
}

// pythonTypeName is the type name Python's own type() would report.
func pythonTypeName(value any) string {
	switch value.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case json.Number:
		if _, err := value.(json.Number).Int64(); err == nil {
			return "int"
		}
		return "float"
	case int, int64:
		return "int"
	case float64:
		return "float"
	case []any:
		return "list"
	case map[string]any:
		return "dict"
	}
	return "object"
}

// pythonIntErrorMessage is the ValueError text int() raises for a bad literal.
func pythonIntErrorMessage(value string) string {
	return fmt.Sprintf("invalid literal for int() with base 10: '%s'", value)
}
