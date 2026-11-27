package admin

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Queryer is the subset of *sql.DB and *sql.Tx the admin reads need.
type Queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

var emailPattern = regexp.MustCompile(`^[^\s@/]+@[^\s@/]+\.[^\s@/]+$`)

// queryMaps runs a statement and returns every row as a column->value map.
// Scanning by column keeps the port honest for SELECT *, whose shape follows
// the migration schema rather than a struct.
func queryMaps(ctx context.Context, queryer Queryer, statement string, args ...any) ([]map[string]any, error) {
	rows, err := queryer.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(columns))
		targets := make([]any, len(columns))
		for index := range values {
			targets[index] = &values[index]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(columns))
		for index, name := range columns {
			if name == "vidora_ordinal" {
				continue
			}
			value := values[index]
			if raw, ok := value.([]byte); ok {
				value = string(raw)
			}
			row[name] = value
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

// jsonDetail renders the ordered, Python-compatible JSON admin.py writes into
// admin_audit.detail: json.dumps keeps insertion order and does not escape
// non-ASCII text.
func jsonDetail(pairs ...any) string {
	var builder strings.Builder
	builder.WriteByte('{')
	for index := 0; index+1 < len(pairs); index += 2 {
		if index > 0 {
			builder.WriteString(", ")
		}
		builder.WriteString(`"` + pairs[index].(string) + `": `)
		builder.WriteString(pythonValue(pairs[index+1]))
	}
	builder.WriteByte('}')
	return builder.String()
}

func pythonValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case string:
		var buffer bytes.Buffer
		encoder := json.NewEncoder(&buffer)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(typed); err != nil {
			return `""`
		}
		return strings.TrimSuffix(buffer.String(), "\n")
	case *int:
		if typed == nil {
			return "null"
		}
		return strconv.Itoa(*typed)
	case int:
		return strconv.Itoa(typed)
	}
	return fmt.Sprint(value)
}
