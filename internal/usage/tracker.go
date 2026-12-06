package usage

import (
	"encoding/json"
	"math"
	"reflect"
)

// usageKeys are the response fields that carry token counts. Gemini reports
// usageMetadata, OpenAI usage, and the compatibility layers differ again.
var usageKeys = []string{"usage", "usage_metadata", "usageMetadata"}

// tokenField is one stored counter and the spellings providers use for it. The
// first present spelling wins, so a provider that reports both an alias and the
// canonical name is read once.
type tokenField struct {
	name       string
	candidates []string
}

var tokenFields = []tokenField{
	{"input_tokens", []string{"prompt_tokens", "input_tokens", "promptTokenCount", "total_input_tokens"}},
	{"output_tokens", []string{"completion_tokens", "output_tokens", "candidatesTokenCount", "total_output_tokens"}},
	{"cached_read_tokens", []string{"cached_tokens", "cache_read_input_tokens", "cachedContentTokenCount"}},
	{"cache_write_tokens", []string{"cache_creation_input_tokens", "cache_write_tokens"}},
	{"reasoning_tokens", []string{"reasoning_tokens", "thoughts_token_count"}},
	{"total_tokens", []string{"total_tokens", "totalTokenCount"}},
}

// Tracker collects the token counts a provider reported. It is per request: a
// stale count from an earlier call must never be billed to this one.
type Tracker struct {
	counts map[string]int64
	input  *int64
	output *int64
}

// Capture records the usage block of one provider response. A response without
// a usage block leaves the counts alone, so a provider that omits them records
// "unknown" rather than zero.
func (t *Tracker) Capture(response any) {
	block, ok := usageBlock(response)
	if !ok {
		return
	}
	details := map[string]int64{}
	for _, field := range tokenFields {
		for _, candidate := range field.candidates {
			value, present := block[candidate]
			if !present {
				continue
			}
			if number, ok := tokenValue(value); ok {
				details[field.name] = number
			}
			break
		}
	}
	t.counts = details
	t.input, t.output = pair(block)
}

// ReportedTokens reads the input/output token pair one provider response
// reported, for callers that hold the raw response rather than a ledger
// reservation (the Track events). A side the provider did not report stays
// nil — unknown, never a fake zero — exactly as the ledger records it.
func ReportedTokens(response any) (*int64, *int64) {
	tracker := &Tracker{}
	tracker.Capture(response)
	return tracker.tokens()
}

// details returns the counters, or nil when nothing was captured.
func (t *Tracker) details() map[string]int64 { return t.counts }

// tokens returns the two counters the ledger bills, nil when unreported.
func (t *Tracker) tokens() (*int64, *int64) { return t.input, t.output }

// usageBlock is the first non-empty usage object of a response.
func usageBlock(response any) (map[string]any, bool) {
	object, ok := response.(map[string]any)
	if !ok {
		return nil, false
	}
	for _, key := range usageKeys {
		value, present := object[key]
		// Python reads `usage or usage_metadata or usageMetadata`, so an empty
		// block falls through to the next spelling.
		if !present || !truthy(value) {
			continue
		}
		block, isObject := value.(map[string]any)
		if !isObject {
			// A truthy non-object is the shape the reference also refuses; it
			// stops rather than mixing in another field's counts.
			return nil, false
		}
		return block, true
	}
	return nil, false
}

// truthy is Python's `x or y` test for the values a provider response can hold.
func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case json.Number:
		number, err := typed.Float64()
		return err != nil || number != 0
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Map, reflect.Slice, reflect.Array, reflect.String:
		return reflected.Len() > 0
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return reflected.Int() != 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return reflected.Uint() != 0
	case reflect.Float32, reflect.Float64:
		return reflected.Float() != 0
	}
	return true
}

// pair reads the counters that were actually reported, so an unreported side
// stays unknown instead of billing zero.
func pair(block map[string]any) (*int64, *int64) {
	var input, output *int64
	for _, candidate := range tokenFields[0].candidates {
		if value, present := block[candidate]; present {
			if number, ok := tokenValue(value); ok {
				input = &number
			}
			break
		}
	}
	for _, candidate := range tokenFields[1].candidates {
		if value, present := block[candidate]; present {
			if number, ok := tokenValue(value); ok {
				output = &number
			}
			break
		}
	}
	return input, output
}

// tokenValue accepts a non-negative integer count and nothing else. A bool is
// not a count even though Go, like Python, would convert it.
func tokenValue(value any) (int64, bool) {
	switch typed := value.(type) {
	case bool:
		return 0, false
	case int:
		if typed >= 0 {
			return int64(typed), true
		}
	case int32:
		if typed >= 0 {
			return int64(typed), true
		}
	case int64:
		if typed >= 0 {
			return typed, true
		}
	case uint64:
		if typed <= math.MaxInt64 {
			return int64(typed), true
		}
	case float32:
		return tokenValue(float64(typed))
	case float64:
		// float64 reaches 2^63 exactly, so the bound must be inclusive.
		if typed == math.Trunc(typed) && typed >= 0 && typed < math.MaxInt64 {
			return int64(typed), true
		}
	case json.Number:
		number, err := typed.Int64()
		if err == nil && number >= 0 {
			return number, true
		}
	}
	return 0, false
}
