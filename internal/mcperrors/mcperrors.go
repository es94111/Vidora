// Package mcperrors exposes read-only service errors to the MCP tools.
//
// It mirrors vidora/mcp_errors.py: the database is opened read-only, every
// displayed field is redacted and truncated, and no owner or raw row data can
// leak through an error message.
package mcperrors

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

const (
	MaxQueryLength  = 200
	MaxSourceLength = 100
	MaxErrorIDLen   = 128
	MaxResults      = 100
	DefaultResults  = 20
)

// DataError is a safe-to-display failure for unavailable local Vidora data.
type DataError struct{ Message string }

func (e *DataError) Error() string { return e.Message }

var (
	unavailable   = &DataError{"Vidora's database is unavailable. Set VIDORA_DATA_DIR and supply the original VIDORA_DATABASE_KEY."}
	uninitialized = &DataError{"Vidora error records are not initialized. Start Vidora once to create or upgrade its database."}
)

// ErrorRecord is one redacted service error.
type ErrorRecord struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Operation string `json:"operation"`
	ServiceID string `json:"service_id"`
	JobID     string `json:"job_id"`
	VideoID   string `json:"video_id"`
	Message   string `json:"message"`
	Resolved  bool   `json:"resolved"`
	CreatedAt string `json:"created_at"`
}

// SearchResult is the paged answer of Search.
type SearchResult struct {
	Items         []ErrorRecord `json:"items"`
	ReturnedCount int           `json:"returned_count"`
	Limit         int           `json:"limit"`
	HasMore       bool          `json:"has_more"`
}

// GetResult is the answer of Get.
type GetResult struct {
	Error *ErrorRecord `json:"error"`
}

const columns = "id, source, operation, service_id, job_id, video_id, message, resolved, created_at"

type rowScanner interface {
	Scan(dest ...any) error
}

func record(row rowScanner) (ErrorRecord, error) {
	var item ErrorRecord
	var resolved int
	if err := row.Scan(&item.ID, &item.Source, &item.Operation, &item.ServiceID, &item.JobID,
		&item.VideoID, &item.Message, &resolved, &item.CreatedAt); err != nil {
		return ErrorRecord{}, err
	}
	item.ID = safeText(item.ID, MaxErrorIDLen)
	item.Source = safeText(item.Source, MaxSourceLength)
	item.Operation = safeText(item.Operation, 200)
	item.ServiceID = safeText(item.ServiceID, 254)
	item.JobID = safeText(item.JobID, 254)
	item.VideoID = safeText(item.VideoID, 254)
	item.Message = safeText(item.Message, 2000)
	item.CreatedAt = safeText(item.CreatedAt, 64)
	item.Resolved = resolved != 0
	return item, nil
}

func safeText(value string, maximum int) string {
	return truncateRunes(store.Redact(value), maximum)
}

func truncateRunes(value string, maximum int) string {
	runes := []rune(value)
	if len(runes) <= maximum {
		return value
	}
	return string(runes[:maximum])
}

// openReadOnly opens the database without write access and checks the table.
func openReadOnly(ctx context.Context, path string, key []byte) (*sql.DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, unavailable
	}
	handle, err := db.Open(ctx, path, key, db.Options{ReadOnly: true})
	if err != nil {
		return nil, unavailable
	}
	var found int
	if err := handle.QueryRowContext(ctx,
		"SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'service_errors'").Scan(&found); err != nil {
		handle.Close()
		if errors.Is(err, sql.ErrNoRows) {
			return nil, uninitialized
		}
		return nil, unavailable
	}
	return handle, nil
}

// Search returns redacted service errors, newest first; a blank query returns
// recent errors. limit is validated here so callers cannot ask for everything.
func Search(ctx context.Context, path string, key []byte, query string, source *string,
	resolved *bool, limit int) (SearchResult, error) {
	if len([]rune(query)) > MaxQueryLength {
		return SearchResult{}, fmt.Errorf("query must be a string of at most %d characters", MaxQueryLength)
	}
	query = strings.TrimSpace(query)
	if source != nil {
		if len([]rune(*source)) > MaxSourceLength {
			return SearchResult{}, fmt.Errorf("source must be a string of at most %d characters", MaxSourceLength)
		}
		trimmed := strings.TrimSpace(*source)
		source = &trimmed
	}
	if limit < 1 || limit > MaxResults {
		return SearchResult{}, fmt.Errorf("limit must be an integer between 1 and %d", MaxResults)
	}

	clauses := []string{}
	values := []any{}
	if query != "" {
		fields := []string{"message", "operation", "source", "service_id", "job_id", "video_id", "id"}
		parts := make([]string, 0, len(fields))
		for _, field := range fields {
			parts = append(parts, field+" LIKE ? ESCAPE '\\'")
		}
		clauses = append(clauses, "("+strings.Join(parts, " OR ")+")")
		for range fields {
			values = append(values, likePattern(query))
		}
	}
	if source != nil && *source != "" {
		clauses = append(clauses, "source = ?")
		values = append(values, *source)
	}
	if resolved != nil {
		clauses = append(clauses, "resolved = ?")
		values = append(values, boolInt(*resolved))
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}

	handle, err := openReadOnly(ctx, path, key)
	if err != nil {
		return SearchResult{}, err
	}
	defer handle.Close()
	rows, err := handle.QueryContext(ctx,
		"SELECT "+columns+" FROM service_errors"+where+" ORDER BY created_at DESC, id DESC LIMIT ?",
		append(values, limit+1)...)
	if err != nil {
		return SearchResult{}, unavailable
	}
	defer rows.Close()
	items := []ErrorRecord{}
	for rows.Next() {
		item, scanErr := record(rows)
		if scanErr != nil {
			return SearchResult{}, unavailable
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return SearchResult{}, unavailable
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return SearchResult{Items: items, ReturnedCount: len(items), Limit: limit, HasMore: hasMore}, nil
}

// Get returns one redacted error by exact ID, without exposing its owner.
func Get(ctx context.Context, path string, key []byte, errorID string) (GetResult, error) {
	if strings.TrimSpace(errorID) == "" || len([]rune(errorID)) > MaxErrorIDLen {
		return GetResult{}, fmt.Errorf("error_id must be a non-empty string of at most %d characters", MaxErrorIDLen)
	}
	handle, err := openReadOnly(ctx, path, key)
	if err != nil {
		return GetResult{}, err
	}
	defer handle.Close()
	item, err := record(handle.QueryRowContext(ctx,
		"SELECT "+columns+" FROM service_errors WHERE id = ?", strings.TrimSpace(errorID)))
	if errors.Is(err, sql.ErrNoRows) {
		return GetResult{}, nil
	}
	if err != nil {
		return GetResult{}, unavailable
	}
	return GetResult{Error: &item}, nil
}

func likePattern(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")
	return "%" + replacer.Replace(value) + "%"
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
