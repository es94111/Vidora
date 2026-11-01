package pricing

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// object is a JSON object that remembers the key order of its source document:
// the catalog ranks equally suitable models by the order providers appear, so
// decoding into map[string]any would change which price wins.
type object struct {
	keys   []string
	values map[string]any
}

func (o *object) get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	value, ok := o.values[key]
	return value, ok
}

// each walks the entries in document order.
func (o *object) each(visit func(key string, value any) error) error {
	for _, key := range o.keys {
		if err := visit(key, o.values[key]); err != nil {
			return err
		}
	}
	return nil
}

func (o *object) len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// decodeJSON parses a document the way json.loads does: objects keep insertion
// order and numbers stay exact until a caller asks for them.
func decodeJSON(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	value, err := decodeValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing content after JSON value")
	}
	return value, nil
}

func decodeValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	switch delimiter {
	case '{':
		result := &object{values: map[string]any{}}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("JSON object key is not a string")
			}
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			// Python keeps the first position of a repeated key and the last value.
			if _, exists := result.values[key]; !exists {
				result.keys = append(result.keys, key)
			}
			result.values[key] = value
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return result, nil
	case '[':
		items := []any{}
		for decoder.More() {
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			items = append(items, value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return items, nil
	default:
		return nil, errors.New("unexpected JSON delimiter")
	}
}
