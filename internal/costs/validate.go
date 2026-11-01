package costs

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/textlayout"
)

// decimalTextLimit is the len(str(value)) bound _decimal checks before it even
// tries to parse.
const decimalTextLimit = 80

// decimalLimit is the tightest exponent Decimal may report: six decimal places
// for a rate and nine for a whole number.
const (
	decimalPlacesLimit = -6
	decimalExponentMax = 9
)

// decimalValue is _decimal: a nonnegative exact decimal, at most six decimal
// places, rendered the way Python's format(value, 'f') renders it.
func decimalValue(value any, label string, maximum exact) (string, error) {
	text, ok := decimalText(value)
	if !ok || utf8.RuneCountInString(text) > decimalTextLimit {
		return "", admin.Errorf(400, "%s: invalid decimal", label)
	}
	number, ok := parseExact(text)
	if !ok || number.mantissa.Sign() < 0 || number.aboveMax() ||
		number.exponent < decimalPlacesLimit || number.exponent > decimalExponentMax ||
		compareExact(number, maximum) > 0 {
		return "", admin.Errorf(400, "%s: expected finite nonnegative decimal, at most six decimal places", label)
	}
	return number.String(), nil
}

// decimalText turns the value types Python's Decimal accepts through str()
// into the text it would have parsed.
func decimalText(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case int:
		return strconv.Itoa(typed), true
	case int64:
		return strconv.FormatInt(typed, 10), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return strconv.FormatFloat(typed, 'g', -1, 64), true
		}
		return floatText(typed), true
	case json.Number:
		text := typed.String()
		if !strings.ContainsAny(text, ".eE") {
			return text, true
		}
		number, err := typed.Float64()
		if err != nil {
			return text, true
		}
		return floatText(number), true
	}
	return "", false
}

// floatText renders a float the way str() would: no exponent for the ordinary
// price range, and a trailing ".0" so an integral float keeps its exponent.
func floatText(value float64) string {
	text := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}
	return text
}

// monthPattern is the only month shape a report accepts.
var monthPattern = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)

// monthValue is _month: a YYYY-MM label, defaulting to the current UTC month.
// Future months are allowed and simply report empty totals.
func monthValue(value any, fallback func() string) (string, error) {
	if value == nil {
		return fallback(), nil
	}
	text, ok := value.(string)
	if !ok || !monthPattern.MatchString(text) || strings.HasPrefix(text, "0000") {
		return "", admin.New(400, "month must be YYYY-MM")
	}
	return text, nil
}

// paging is _paging: offset 0–1e9 and limit 1–200, both integers, never bools.
func paging(filters map[string]any) (size, offset int, err error) {
	rawOffset, hasOffset := filters["offset"]
	rawSize, hasSize := filters["limit"]
	if !hasOffset {
		rawOffset = 0
	}
	if !hasSize {
		rawSize = 50
	}
	if _, ok := rawOffset.(bool); ok {
		return 0, 0, badPaging()
	}
	if _, ok := rawSize.(bool); ok {
		return 0, 0, badPaging()
	}
	offset, ok := pyIntValue(rawOffset)
	if !ok {
		return 0, 0, badPaging()
	}
	size, ok = pyIntValue(rawSize)
	if !ok {
		return 0, 0, badPaging()
	}
	if offset < 0 || offset > 1000000000 || size < 1 || size > 200 {
		return 0, 0, badPaging()
	}
	return size, offset, nil
}

func badPaging() error {
	return admin.New(400, "offset must be 0–1000000000 and limit 1–200")
}

// pyIntValue is int(): bools are not integers, floats truncate toward zero,
// numeric strings are read with an optional sign.
func pyIntValue(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		return int(typed), true
	case json.Number:
		if number, err := typed.Int64(); err == nil {
			return int(number), true
		}
		if number, err := typed.Float64(); err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) {
			return int(number), true
		}
		return 0, false
	case string:
		text := strings.TrimFunc(typed, textlayout.IsSpace)
		text = strings.ReplaceAll(text, "_", "")
		number, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return 0, false
		}
		return int(number), true
	}
	return 0, false
}
