package pricing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/db"
)

// schema mirrors pricing_catalog.install_schema statement for statement: the
// Python service and the Go port read the same rows, so the DDL cannot drift.
var schema = []string{
	"CREATE TABLE IF NOT EXISTS ai_pricing_catalog (model_key TEXT PRIMARY KEY, model TEXT NOT NULL, deployment TEXT NOT NULL, input_usd_per_million TEXT NOT NULL, cached_input_usd_per_million TEXT, output_usd_per_million TEXT NOT NULL, batch_usd_per_million TEXT, updated_at TEXT NOT NULL)",
	"CREATE INDEX IF NOT EXISTS idx_ai_pricing_catalog_model ON ai_pricing_catalog(model)",
	"CREATE TABLE IF NOT EXISTS ai_pricing_catalog_state (id INTEGER PRIMARY KEY CHECK(id = 1), source_url TEXT NOT NULL, etag TEXT, last_modified TEXT, fetched_at TEXT, checked_at TEXT, status TEXT NOT NULL, error TEXT, row_count INTEGER NOT NULL DEFAULT 0)",
}

// State is the ai_pricing_catalog_state row.
type State struct {
	SourceURL    string  `json:"source_url"`
	ETag         *string `json:"etag"`
	LastModified *string `json:"last_modified"`
	FetchedAt    *string `json:"fetched_at"`
	CheckedAt    *string `json:"checked_at"`
	Status       string  `json:"status"`
	Error        *string `json:"error"`
	RowCount     int     `json:"row_count"`
}

// Service owns the catalog table, the sync state row and the in-process lock
// that keeps two syncs from replacing the catalog at the same time.
type Service struct {
	DB     *sql.DB
	Store  interface{ Timestamp() string }
	Now    func() time.Time
	Client HTTPClient
	Getenv Getenv
	// Backfill estimates prices for requests recorded before the catalog
	// arrived; costs installs it, tests can leave it nil.
	Backfill func(ctx context.Context) (int, error)

	mu sync.Mutex
}

// InstallSchema creates the catalog tables when they are missing.
func (s *Service) InstallSchema(ctx context.Context) error {
	for _, statement := range schema {
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// timestamp renders now the way store.Now does, so Python and Go timestamps in
// the same database compare as text.
func (s *Service) timestamp() string {
	if s.Store != nil {
		return s.Store.Timestamp()
	}
	return formatTime(s.now())
}

// State reads the singleton state row, missing when the catalog never synced.
func (s *Service) State(ctx context.Context) (*State, error) {
	row := s.DB.QueryRowContext(ctx,
		"SELECT source_url, etag, last_modified, fetched_at, checked_at, status, error, row_count "+
			"FROM ai_pricing_catalog_state WHERE id=1")
	var state State
	if err := row.Scan(&state.SourceURL, &state.ETag, &state.LastModified, &state.FetchedAt,
		&state.CheckedAt, &state.Status, &state.Error, &state.RowCount); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &state, nil
}

// RowCount counts the installed catalog rows.
func (s *Service) RowCount(ctx context.Context) (int, error) {
	var count int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM ai_pricing_catalog").Scan(&count)
	return count, err
}

func (s *Service) saveState(ctx context.Context, exec execer, url string, now string, state State) error {
	_, err := exec.ExecContext(ctx,
		"INSERT INTO ai_pricing_catalog_state"+
			"(id, source_url, etag, last_modified, fetched_at, checked_at, status, error, row_count) "+
			"VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET "+
			"source_url=excluded.source_url, etag=excluded.etag, last_modified=excluded.last_modified, "+
			"fetched_at=excluded.fetched_at, checked_at=excluded.checked_at, status=excluded.status, "+
			"error=excluded.error, row_count=excluded.row_count",
		url, state.ETag, state.LastModified, state.FetchedAt, now, state.Status, state.Error, state.RowCount)
	return err
}

// execer is satisfied by both *sql.DB and *sql.Tx.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// RecordFailure stores the failure so status() reports it and the next tick
// waits out RetryAfterError. A database error here is not worth failing on: the
// caller is already reporting the sync failure.
func (s *Service) RecordFailure(ctx context.Context, url string, now time.Time, message string) {
	safe := sanitizeError(message)
	previous, err := s.State(ctx)
	if err != nil {
		return
	}
	state := State{Status: "error", Error: &safe}
	if previous != nil {
		state.ETag = previous.ETag
		state.LastModified = previous.LastModified
		state.FetchedAt = previous.FetchedAt
		state.RowCount = previous.RowCount
	}
	_ = s.saveState(ctx, s.DB, url, formatTime(now), state)
}

// Replace installs a parsed catalog as one transaction and reports what
// changed. A no-op sync still rewrites the state row so the next tick waits.
func (s *Service) Replace(ctx context.Context, url string, rows []Row, now time.Time, etag, lastModified *string) (map[string]any, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	old := map[string]Row{}
	existing, err := tx.QueryContext(ctx,
		"SELECT model_key, model, deployment, input_usd_per_million, cached_input_usd_per_million, "+
			"output_usd_per_million, batch_usd_per_million FROM ai_pricing_catalog")
	if err != nil {
		return nil, err
	}
	for existing.Next() {
		var row Row
		if err := existing.Scan(&row.ModelKey, &row.Model, &row.Deployment, &row.Input,
			&row.CachedInput, &row.Output, &row.Batch); err != nil {
			existing.Close()
			return nil, err
		}
		old[row.ModelKey] = row
	}
	if err := existing.Err(); err != nil {
		existing.Close()
		return nil, err
	}
	existing.Close()
	added, updated, unchanged := 0, 0, 0
	current := make(map[string]struct{}, len(rows))
	stamp := formatTime(now)
	for _, row := range rows {
		current[row.ModelKey] = struct{}{}
		previous, exists := old[row.ModelKey]
		switch {
		case !exists:
			added++
		case previous.Model != row.Model || previous.Deployment != row.Deployment ||
			previous.Input != row.Input || !sameString(previous.CachedInput, row.CachedInput) ||
			previous.Output != row.Output || !sameString(previous.Batch, row.Batch):
			updated++
		default:
			unchanged++
		}
	}
	removed := 0
	for key := range old {
		if _, exists := current[key]; !exists {
			removed++
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM ai_pricing_catalog"); err != nil {
		return nil, err
	}
	insert, err := tx.PrepareContext(ctx,
		"INSERT INTO ai_pricing_catalog(model_key, model, deployment, input_usd_per_million, "+
			"cached_input_usd_per_million, output_usd_per_million, batch_usd_per_million, updated_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if _, err := insert.ExecContext(ctx, row.ModelKey, row.Model, row.Deployment, row.Input,
			row.CachedInput, row.Output, row.Batch, stamp); err != nil {
			insert.Close()
			return nil, err
		}
	}
	insert.Close()
	fetched := stamp
	state := State{ETag: etag, LastModified: lastModified, FetchedAt: &fetched,
		Status: "current", RowCount: len(rows)}
	if err := s.saveState(ctx, tx, url, stamp, state); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	status := "unchanged"
	if added != 0 || updated != 0 || removed != 0 {
		status = "updated"
	}
	result := map[string]any{
		"status":     status,
		"source_url": url,
		"row_count":  len(rows),
		"added":      added,
		"updated":    updated,
		"removed":    removed,
		"unchanged":  unchanged,
		"backfilled": 0,
		"fetched_at": stamp,
		"checked_at": stamp,
		"error":      nil,
	}
	if s.Backfill != nil {
		backfilled, err := s.Backfill(ctx)
		if err != nil {
			return nil, err
		}
		result["backfilled"] = backfilled
	}
	return result, nil
}

// optionalString unboxes a nullable column for a result map, so callers see
// the same string-or-nil the Python service returns.
func optionalString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func sameString(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

// Sync checks the source and replaces the catalog when it changed. force only
// bypasses the interval check; conditional headers still avoid downloading an
// unchanged file.
func (s *Service) Sync(ctx context.Context, force bool) (map[string]any, error) {
	url, err := SourceURL(s.Getenv)
	if err != nil {
		return nil, err
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.State(ctx)
	if err != nil {
		return nil, err
	}
	count, err := s.RowCount(ctx)
	if err != nil {
		return nil, err
	}
	if !force && !Due(state, now, url, s.Getenv) {
		result := map[string]any{
			"status":     "skipped",
			"source_url": url,
			"row_count":  count,
			"backfilled": 0,
			"fetched_at": nil,
			"checked_at": nil,
			"error":      nil,
		}
		if state != nil {
			result["fetched_at"] = optionalString(state.FetchedAt)
			result["checked_at"] = optionalString(state.CheckedAt)
			result["error"] = optionalString(state.Error)
		}
		return result, nil
	}
	var etag, lastModified *string
	if state != nil && state.SourceURL == url {
		etag, lastModified = state.ETag, state.LastModified
	}
	response, err := s.Fetch(ctx, url, etag, lastModified)
	if err != nil {
		if _, ok := err.(*admin.Error); ok {
			s.RecordFailure(ctx, url, now, err.Error())
		} else {
			message := "價格目錄同步失敗，既有價格保持不變。"
			s.RecordFailure(ctx, url, now, message)
			err = admin.New(502, message)
		}
		return nil, err
	}
	if response.NotModified {
		fetched := formatTime(now)
		if state != nil && state.FetchedAt != nil {
			fetched = *state.FetchedAt
		}
		stored := fetched
		saved := State{ETag: response.ETag, LastModified: response.LastModified,
			FetchedAt: &stored, Status: "current", RowCount: count}
		if err := s.saveState(ctx, s.DB, url, formatTime(now), saved); err != nil {
			return nil, err
		}
		return map[string]any{
			"status":     "not_modified",
			"source_url": url,
			"row_count":  count,
			"backfilled": 0,
			"added":      0,
			"updated":    0,
			"removed":    0,
			"unchanged":  count,
			"fetched_at": fetched,
			"checked_at": formatTime(now),
			"error":      nil,
		}, nil
	}
	rows, err := Parse(response.Text)
	if err != nil {
		s.RecordFailure(ctx, url, now, err.Error())
		return nil, err
	}
	return s.Replace(ctx, url, rows, now, response.ETag, response.LastModified)
}

// Tick is the maintenance entry point: automatic syncs are disabled when the
// interval is 0, and a failure is reported through status() instead of raised.
func (s *Service) Tick(ctx context.Context) map[string]any {
	result, err := s.Sync(ctx, false)
	if err != nil {
		return nil
	}
	return result
}

// Status describes the catalog for the operator screen.
func (s *Service) Status(ctx context.Context) (map[string]any, error) {
	url, configErr := SourceURL(s.Getenv)
	var configMessage any
	if configErr != nil {
		url = DefaultSourceURL
		configMessage = configErr.Error()
	}
	state, err := s.State(ctx)
	if err != nil {
		return nil, err
	}
	count, err := s.RowCount(ctx)
	if err != nil {
		return nil, err
	}
	status := "never"
	errorValue := configMessage
	var fetchedAt, checkedAt, lastSourceURL any
	var fetchedPtr, checkedPtr *string
	if configErr != nil {
		status = "error"
	}
	if state != nil {
		status = state.Status
		fetchedAt, fetchedPtr = state.FetchedAt, state.FetchedAt
		checkedAt, checkedPtr = state.CheckedAt, state.CheckedAt
		lastSourceURL = state.SourceURL
		if state.Error != nil {
			errorValue = *state.Error
		} else if configErr != nil {
			errorValue = configMessage
		}
	}
	if status != "error" && count == 0 {
		status = "never"
	}
	hours := SyncHours(s.Getenv)
	fetched := parseTime(fetchedPtr)
	checked := parseTime(checkedPtr)
	if checked == nil {
		checked = fetched
	}
	stale := false
	if hours != 0 && checked != nil {
		stale = s.now().Sub(*checked) >= time.Duration(hours)*time.Hour
	}
	return map[string]any{
		"source_url":      url,
		"auto_sync_hours": hours,
		"status":          status,
		"row_count":       count,
		"fetched_at":      fetchedAt,
		"checked_at":      checkedAt,
		"error":           errorValue,
		"last_source_url": lastSourceURL,
		"stale":           stale,
	}, nil
}

// ListCatalog pages and searches the installed catalog.
func (s *Service) ListCatalog(ctx context.Context, filters map[string]any) (map[string]any, error) {
	offset, ok := pyInt(filters["offset"], 0)
	if !ok {
		return nil, badPaging()
	}
	size, ok := pyInt(filters["limit"], 50)
	if !ok {
		return nil, badPaging()
	}
	if offset < 0 || offset > 1000000000 || size < 1 || size > 200 {
		return nil, badPaging()
	}
	where := []string{}
	args := []any{}
	search := ""
	if raw, ok := filters["q"]; ok {
		if text, ok := raw.(string); ok {
			search = pyStrip(text)
		}
	}
	if search != "" {
		if len([]rune(search)) > 160 || controlRe.MatchString(search) {
			return nil, admin.New(400, "q 格式不正確。")
		}
		where = append(where, "("+db.LikeText(s.DB, "model_key")+" OR "+
			db.LikeText(s.DB, "model")+" OR "+db.LikeText(s.DB, "deployment")+")")
		pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(search) + "%"
		args = append(args, pattern, pattern, pattern)
	}
	clause := ""
	if len(where) != 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM ai_pricing_catalog"+clause, args...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx,
		"SELECT model_key, model, deployment, input_usd_per_million, cached_input_usd_per_million, "+
			"output_usd_per_million, batch_usd_per_million, updated_at FROM ai_pricing_catalog"+clause+
			" ORDER BY deployment, model LIMIT ? OFFSET ?", append(append([]any{}, args...), size, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var key, model, deployment, input, output, updated string
		var cached, batch *string
		if err := rows.Scan(&key, &model, &deployment, &input, &cached, &output, &batch, &updated); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{
			"model_key":                    key,
			"model":                        model,
			"deployment":                   deployment,
			"input_usd_per_million":        input,
			"cached_input_usd_per_million": cached,
			"output_usd_per_million":       output,
			"batch_usd_per_million":        batch,
			"updated_at":                   updated,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{
		"items":    items,
		"total":    total,
		"limit":    size,
		"offset":   offset,
		"currency": "USD",
		"unit":     "per_million_tokens",
	}, nil
}

func badPaging() error {
	return admin.New(400, "offset 必須是 0–1000000000，limit 必須是 1–200。")
}

// pyInt converts the filter values the admin UI sends, accepting numeric
// strings the way Python's int() does.
func pyInt(value any, fallback int) (int, bool) {
	switch typed := value.(type) {
	case nil:
		return fallback, true
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		if typed != float64(int(typed)) {
			return 0, false
		}
		return int(typed), true
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return int(parsed), true
		}
		asFloat, err := typed.Float64()
		if err != nil || asFloat != float64(int(asFloat)) {
			return 0, false
		}
		return int(asFloat), true
	case string:
		text := pyStrip(typed)
		if text == "" {
			return 0, false
		}
		parsed, err := parsePyInt(text)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

func parsePyInt(text string) (int, error) {
	negative := false
	index := 0
	if index < len(text) && (text[index] == '+' || text[index] == '-') {
		negative = text[index] == '-'
		index++
	}
	if index >= len(text) {
		return 0, fmt.Errorf("invalid int")
	}
	value := 0
	for ; index < len(text); index++ {
		if text[index] < '0' || text[index] > '9' {
			return 0, fmt.Errorf("invalid int")
		}
		value = value*10 + int(text[index]-'0')
	}
	if negative {
		value = -value
	}
	return value, nil
}

// Querier is the query surface a price lookup needs, so a caller inside a
// transaction resolves prices on the connection it already holds.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Lookup resolves the price fallback for a model against a whole database.
func Lookup(ctx context.Context, handle *sql.DB, model string) (*Price, error) {
	return LookupIn(ctx, handle, handle, model)
}

// LookupIn is Lookup over any querier, including an open transaction. An exact
// key wins; a catalog written before namespaced IDs were normalized still
// stores the vendor prefix, so a miss also matches the legacy key; a
// reasoning-effort suffix is retried without it.
func LookupIn(ctx context.Context, handle *sql.DB, dbQuery Querier, model string) (*Price, error) {
	key := ModelKey(model)
	for {
		if key == "" {
			return nil, nil
		}
		row := dbQuery.QueryRowContext(ctx,
			"SELECT input_usd_per_million, output_usd_per_million FROM ai_pricing_catalog WHERE model_key=?",
			key)
		var price Price
		if err := row.Scan(&price.Input, &price.Output); err == nil {
			return &price, nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		// The legacy pattern treats backslashes literally.
		pattern := "%-" + strings.ReplaceAll(key, "\\", "\\\\")
		legacy, err := dbQuery.QueryContext(ctx,
			"SELECT model, input_usd_per_million, output_usd_per_million FROM ai_pricing_catalog "+
				"WHERE "+db.LikeText(handle, "model_key")+" ORDER BY length(model_key), model_key", pattern)
		if err != nil {
			return nil, err
		}
		type legacyRow struct {
			model string
			price Price
		}
		found := []legacyRow{}
		for legacy.Next() {
			var item legacyRow
			if err := legacy.Scan(&item.model, &item.price.Input, &item.price.Output); err != nil {
				legacy.Close()
				return nil, err
			}
			model := item.model
			item.price.Model = &model
			found = append(found, item)
		}
		if err := legacy.Err(); err != nil {
			legacy.Close()
			return nil, err
		}
		legacy.Close()
		for _, item := range found {
			if ModelKey(item.model) == key {
				price := item.price
				return &price, nil
			}
		}
		base := effortSuffixRe.ReplaceAllString(key, "")
		if base == key {
			return nil, nil
		}
		key = base
	}
}

// Price is the fallback price a catalog row supplies. Legacy rows carry the
// display name they matched, which the Python service also returns.
type Price struct {
	Model  *string `json:"model,omitempty"`
	Input  string  `json:"input_usd_per_million"`
	Output string  `json:"output_usd_per_million"`
}
