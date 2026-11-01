package share

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
)

// row is one result row with Python-ish typing: TEXT arrives as string, NULL as
// nil, and INTEGER as int64. Keeping that shape is what lets the SQL below stay
// a line-for-line copy of vidora/sharing.py.
type row map[string]any

func queryRows(ctx context.Context, db *sql.DB, statement string, args ...any) ([]row, error) {
	return queryRowsIn(ctx, db, statement, args...)
}

// querier is the subset of *sql.DB and *sql.Tx the read helpers need, so a
// caller already inside a transaction can reuse them.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryRowsIn(ctx context.Context, db querier, statement string, args ...any) ([]row, error) {
	rows, err := db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := make([]row, 0, 8)
	for rows.Next() {
		cells := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for index := range cells {
			pointers[index] = &cells[index]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		entry := make(row, len(columns))
		for index, name := range columns {
			entry[name] = cellValue(cells[index])
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

func queryOne(ctx context.Context, db querier, statement string, args ...any) (row, bool, error) {
	rows, err := queryRowsIn(ctx, db, statement, args...)
	if err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	return rows[0], true, nil
}

func cellValue(value any) any {
	switch typed := value.(type) {
	case []byte:
		return string(typed)
	case nil:
		return nil
	default:
		return typed
	}
}

func textOf(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case nil:
		return ""
	}
	return ""
}

func intOf(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case bool:
		if typed {
			return 1
		}
		return 0
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0
		}
		return parsed
	case nil:
		return 0
	}
	return 0
}

func intPtr(value any) *int64 {
	if value == nil {
		return nil
	}
	number := intOf(value)
	return &number
}

func boolOf(value any) bool { return intOf(value) != 0 }

func jsonStrings(value string) []string {
	decoded := []string{}
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		return []string{}
	}
	return decoded
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func itoa(value int64) string { return strconv.FormatInt(value, 10) }
