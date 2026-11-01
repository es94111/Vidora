package textlayout

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// toFloat mirrors Python's float() for the JSON-shaped values this package
// accepts.
func toFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case nil:
		return 0, false
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case int32:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	case bool:
		return 0, false
	case string:
		trimmed := trimASCIISpace(typed)
		if trimmed == "" {
			return 0, false
		}
		parsed, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

// toInt mirrors Python's int() for the JSON-shaped values this package
// accepts, including truncation toward zero.
func toInt(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		return int(typed), true
	case float32:
		return int(typed), true
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return int(parsed), true
		}
		if parsed, err := typed.Float64(); err == nil {
			return int(parsed), true
		}
		return 0, false
	case bool:
		return 0, false
	case string:
		trimmed := trimASCIISpace(typed)
		if parsed, err := strconv.Atoi(trimmed); err == nil {
			return parsed, true
		}
		if parsed, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(parsed) {
			return int(parsed), true
		}
		return 0, false
	}
	if number, ok := toFloat(value); ok {
		return int(number), true
	}
	return 0, false
}

func trimASCIISpace(value string) string {
	start := 0
	end := len(value)
	for start < end && isASCIISpaceByte(value[start]) {
		start++
	}
	for end > start && isASCIISpaceByte(value[end-1]) {
		end--
	}
	return value[start:end]
}

func isASCIISpaceByte(value byte) bool {
	switch value {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	}
	return false
}

// itemText mirrors Python's str() for the scalar values a caller can pass.
func itemText(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case float64:
		return formatFloat(typed)
	case float32:
		return formatFloat(float64(typed))
	case json.Number:
		return typed.String()
	}
	return fmt.Sprintf("%v", value)
}

// formatFloat mirrors Python's repr for float values.
func formatFloat(value float64) string {
	if value == math.Trunc(value) && math.Abs(value) < 1e16 {
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	return strconv.FormatFloat(value, 'g', -1, 64)
}

// pythonFloat renders a float with Python's "%.*f" semantics.
func pythonFloat(value float64, digits int) string {
	return strconv.FormatFloat(value, 'f', digits, 64)
}

// pySum mirrors CPython 3.12's sum(), which accumulates floats with the
// Neumaier compensated algorithm instead of a naive running total.
func pySum(values []float64) float64 {
	total := 0.0
	compensation := 0.0
	for _, value := range values {
		sum := total + value
		if math.Abs(total) >= math.Abs(value) {
			compensation += (total - sum) + value
		} else {
			compensation += (value - sum) + total
		}
		total = sum
	}
	if compensation != 0 && !math.IsInf(compensation, 0) && !math.IsNaN(compensation) {
		total += compensation
	}
	return total
}

// stringList coerces a caller value into a string slice using the same
// semantics as _normalise_terms: a bare string is one item.
func stringList(value any) []string {
	switch typed := value.(type) {
	case nil:
		return nil
	case string:
		if typed == "" {
			return nil
		}
		return []string{typed}
	case []string:
		return typed
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			text := itemText(item)
			if text != "" {
				result = append(result, text)
			}
		}
		return result
	}
	return nil
}
