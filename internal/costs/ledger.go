// Package costs ports vidora/costs.py: USD estimates, the immutable price
// snapshot every request carries, and the monthly totals that outlive usage
// retention.
//
// Money is decimal text end to end. A rate is USD per million tokens, so a rate
// multiplied by a token count is already a microdollar amount, and the only
// rounding is the per-request half-up step.
package costs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math/big"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/store"
)

// querier is the connection surface the ledger needs, so a caller can pass
// either the pool or the transaction usage already holds.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Price is the pair of rates a reservation snapshots onto its ledger row.
type Price struct {
	Input  string
	Output string
}

// Catalog is the price source consulted after exact manual prices: the manual
// table always wins, and the catalog is the fallback for listed vendors.
type Catalog interface {
	InstallSchema(ctx context.Context) error
	Status(ctx context.Context) (map[string]any, error)
}

// Service performs the billing operations for one database.
type Service struct {
	DB      *sql.DB
	Catalog Catalog
	// repriceCursor 續掃位置：查無單價的列永留篩選集，游標跨呼叫前進才不會
	// 讓它們堵住後面的列（第 7 輪【中】）。repriceMu 序列化整個重算（管理端
	// 平行存價可並行進入，游標讀寫不可競爭——CodeReview #4）。
	repriceMu     sync.Mutex
	repriceCursor string
	// Now returns the timestamp written to operator-visible rows.
	Now func() string
	// Month returns the current UTC month for a report that omits one.
	Month func() string
}

// New wires a service over an open database. A nil catalog leaves the manual
// price table as the only source.
func New(db *sql.DB, catalog Catalog) *Service {
	return &Service{
		DB:      db,
		Catalog: catalog,
		Now:     store.Now,
		Month:   func() string { return store.Now()[:7] },
	}
}

// schema is the idempotent migration. Installing it never guesses prices for
// usage recorded before it ran: those rows become unknown, not today's price.
var schema = []string{
	"CREATE TABLE IF NOT EXISTS ai_pricing (id TEXT PRIMARY KEY, service_id TEXT NOT NULL, model TEXT NOT NULL, input_usd_per_million TEXT NOT NULL, output_usd_per_million TEXT NOT NULL, updated_at TEXT NOT NULL, UNIQUE(service_id, model))",
	"CREATE TABLE IF NOT EXISTS ai_cost_ledger (usage_id TEXT PRIMARY KEY, owner TEXT NOT NULL, month TEXT NOT NULL, input_rate TEXT, output_rate TEXT, state TEXT NOT NULL, cost_micro TEXT)",
	"CREATE TABLE IF NOT EXISTS ai_cost_monthly (owner TEXT NOT NULL, month TEXT NOT NULL, known INTEGER NOT NULL DEFAULT 0, unknown INTEGER NOT NULL DEFAULT 0, pending INTEGER NOT NULL DEFAULT 0, cost_micro TEXT NOT NULL DEFAULT '0', PRIMARY KEY(owner, month))",
	"CREATE TABLE IF NOT EXISTS ai_cost_settings (id INTEGER PRIMARY KEY CHECK(id = 1), payload TEXT NOT NULL)",
	"CREATE INDEX IF NOT EXISTS idx_ai_cost_month ON ai_cost_monthly(month)",
}

// InstallSchema creates the cost tables and backfills a ledger for usage that
// predates them.
func (s *Service) InstallSchema(ctx context.Context) error {
	for _, statement := range schema {
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if s.Catalog != nil {
		if err := s.Catalog.InstallSchema(ctx); err != nil {
			return err
		}
	}
	type historical struct{ id, owner, createdAt, status string }
	// keyset 分批（P1 技術債）：單一批次 5000 列，讀完即寫，不再整表載入。
	lastID := ""
	for {
		rows, err := s.DB.QueryContext(ctx,
			"SELECT id, owner, created_at, status FROM ai_usage WHERE status != 'blocked' AND id > ? ORDER BY id LIMIT 5000",
			lastID)
		if err != nil {
			return err
		}
		history := []historical{}
		for rows.Next() {
			var item historical
			if err := rows.Scan(&item.id, &item.owner, &item.createdAt, &item.status); err != nil {
				rows.Close()
				return err
			}
			history = append(history, item)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		// Close before writing: one pooled connection cannot run a query and
		// an insert at the same time.
		rows.Close()
		if len(history) == 0 {
			return nil
		}
		lastID = history[len(history)-1].id
		for _, item := range history {
			state := "unknown"
			if item.status == "running" {
				state = "pending"
			}
			month := monthOf(item.createdAt)
			result, err := s.DB.ExecContext(ctx,
				"INSERT INTO ai_cost_ledger VALUES (?, ?, ?, NULL, NULL, ?, NULL) ON CONFLICT DO NOTHING",
				item.id, item.owner, month, state)
			if err != nil {
				return err
			}
			if inserted, err := result.RowsAffected(); err != nil {
				return err
			} else if inserted == 0 {
				continue
			}
			change := delta{unknown: boolCount(state == "unknown"), pending: boolCount(state == "pending")}
			if err := s.adjust(ctx, s.DB, item.owner, month, change); err != nil {
				return err
			}
		}
	}
}

func boolCount(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// monthOf reads the UTC month out of a stored timestamp.
func monthOf(timestamp string) string {
	if parsed, err := time.Parse(time.RFC3339, timestamp); err == nil {
		return parsed.UTC().Format("2006-01")
	}
	if len(timestamp) >= 7 {
		return timestamp[:7]
	}
	return timestamp
}

// delta is one adjustment to a monthly total bucket.
type delta struct {
	known   int64
	unknown int64
	pending int64
	micro   *big.Int
}

func (d *delta) add(micro *big.Int) {
	if d.micro == nil {
		d.micro = new(big.Int)
	}
	d.micro.Add(d.micro, micro)
}

// adjust is _adjust: it keeps the aggregate row's counters and its exact total
// in step with the ledger.
func (s *Service) adjust(ctx context.Context, exec querier, owner, month string, change delta) error {
	if _, err := exec.ExecContext(ctx,
		"INSERT INTO ai_cost_monthly(owner, month) VALUES (?, ?) ON CONFLICT DO NOTHING", owner, month); err != nil {
		return err
	}
	var stored string
	if err := exec.QueryRowContext(ctx,
		"SELECT cost_micro FROM ai_cost_monthly WHERE owner=? AND month=?", owner, month).Scan(&stored); err != nil {
		return err
	}
	total := new(big.Int)
	if parsed, ok := new(big.Int).SetString(stored, 10); ok {
		total = parsed
	}
	if change.micro != nil {
		total.Add(total, change.micro)
	}
	_, err := exec.ExecContext(ctx,
		"UPDATE ai_cost_monthly SET known=known+?, unknown=unknown+?, pending=pending+?, cost_micro=? WHERE owner=? AND month=?",
		change.known, change.unknown, change.pending, total.String(), owner, month)
	return err
}

// snapshot resolves the price a request records: an exact manual price first,
// then the catalog.
func (s *Service) snapshot(ctx context.Context, q querier, serviceID, model string) (*Price, error) {
	var price Price
	err := q.QueryRowContext(ctx,
		"SELECT input_usd_per_million, output_usd_per_million FROM ai_pricing WHERE service_id=? AND model=?",
		serviceID, model).Scan(&price.Input, &price.Output)
	if err == nil {
		return &price, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	listed, err := pricing.LookupIn(ctx, s.DB, q, model)
	if err != nil || listed == nil {
		return nil, err
	}
	return &Price{Input: listed.Input, Output: listed.Output}, nil
}

// microEstimate is _micro: the combined estimate for one request, rounded
// half-up to a whole microdollar.
func microEstimate(inputRate, outputRate string, inputTokens, outputTokens int64) (*big.Int, error) {
	input, ok := parsePlain(inputRate)
	if !ok {
		return nil, fmt.Errorf("costs: invalid input rate %q", inputRate)
	}
	output, ok := parsePlain(outputRate)
	if !ok {
		return nil, fmt.Errorf("costs: invalid output rate %q", outputRate)
	}
	total := addExact(multiply(input, big.NewInt(inputTokens)), multiply(output, big.NewInt(outputTokens)))
	return roundHalfUp(total), nil
}

// tokenCount reports a token count usable for an estimate; anything else stays
// unreported rather than being guessed.
func tokenCount(value *int64) (int64, bool) {
	if value == nil || *value < 0 {
		return 0, false
	}
	return *value, true
}

// storedCount is tokenCount for a column read back from SQLite, where a value
// that is not an integer is not a token count.
func storedCount(value any) (int64, bool) {
	if number, ok := value.(int64); ok && number >= 0 {
		return number, true
	}
	return 0, false
}

// RepriceResult reports what a reprice sweep changed.
type RepriceResult struct {
	Repriced  int
	Estimated int
}

// RepriceMissing estimates recorded requests that had no price when they ran.
//
// Only rows without a stored snapshot are touched, so a request that was
// priced when it ran keeps that price even after the catalog changes. Pending
// rows stay pending; they only gain a snapshot for their own finalization.
func (s *Service) RepriceMissing(ctx context.Context, limit int) (RepriceResult, error) {
	s.repriceMu.Lock()
	defer s.repriceMu.Unlock()
	result := RepriceResult{}
	size := limit
	if size < 1 {
		size = 1
	}
	if size > 5000 {
		// 單一交易的天花板（P1 技術債）：剩餘的列留給下一次呼叫。
		size = 5000
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	type entry struct {
		usageID, owner, month, state string
		serviceID, model             sql.NullString
		inputTokens, outputTokens    any
	}
	// 續掃游標（第 7 輪【中】）：查無單價的列會永遠留在篩選集，若每次呼叫都
	// 從頭掃，它們會永久堵住後面的列。游標跨呼叫前進，整輪完成才回卷。
	last := s.repriceCursor
	completed := false
	type priceKey struct{ serviceID, model string }
	// Rows for the same service and model share a price lookup. Cache misses
	// only for this transaction so the next sweep sees newly added prices.
	prices := make(map[priceKey]*Price)
	for pages := 0; pages < 4; pages++ {
		var page []entry
		rows, err := tx.QueryContext(ctx,
			"SELECT l.usage_id, l.owner, l.month, l.state, u.service_id, u.model, u.input_tokens, u.output_tokens "+
				"FROM ai_cost_ledger l LEFT JOIN ai_usage u ON u.id = l.usage_id "+
				"WHERE (l.input_rate IS NULL OR l.output_rate IS NULL) AND l.usage_id > ? "+
				"ORDER BY l.usage_id LIMIT ?", last, size)
		if err != nil {
			return result, err
		}
		for rows.Next() {
			var item entry
			if err := rows.Scan(&item.usageID, &item.owner, &item.month, &item.state, &item.serviceID, &item.model,
				&item.inputTokens, &item.outputTokens); err != nil {
				rows.Close()
				return result, err
			}
			page = append(page, item)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return result, err
		}
		rows.Close()
		if len(page) == 0 {
			completed = true
			break
		}
		last = page[len(page)-1].usageID
		type snapshot struct{ input, output, usageID string }
		snapshots := []snapshot{}
		groups := map[[2]string]*delta{}
		for _, item := range page {
			var price *Price
			if item.model.Valid {
				key := priceKey{serviceID: item.serviceID.String, model: item.model.String}
				cached, found := prices[key]
				if !found {
					cached, err = s.snapshot(ctx, tx, key.serviceID, key.model)
					if err != nil {
						return result, err
					}
					prices[key] = cached
				}
				price = cached
			}
			if price == nil {
				continue
			}
			snapshots = append(snapshots, snapshot{price.Input, price.Output, item.usageID})
			result.Repriced++
			inputTokens, hasInput := storedCount(item.inputTokens)
			outputTokens, hasOutput := storedCount(item.outputTokens)
			if item.state != "unknown" || !hasInput || !hasOutput {
				continue
			}
			micro, err := microEstimate(price.Input, price.Output, inputTokens, outputTokens)
			if err != nil {
				return result, err
			}
			if _, err := tx.ExecContext(ctx,
				"UPDATE ai_cost_ledger SET state='known', cost_micro=? WHERE usage_id=?", micro.String(), item.usageID); err != nil {
				return result, err
			}
			key := [2]string{item.owner, item.month}
			group, ok := groups[key]
			if !ok {
				group = &delta{}
				groups[key] = group
			}
			group.known++
			group.unknown--
			group.add(micro)
			result.Estimated++
		}
		for _, item := range snapshots {
			if _, err := tx.ExecContext(ctx,
				"UPDATE ai_cost_ledger SET input_rate=?, output_rate=? WHERE usage_id=?",
				item.input, item.output, item.usageID); err != nil {
				return result, err
			}
		}
		for key, group := range groups {
			if err := s.adjust(ctx, tx, key[0], key[1], *group); err != nil {
				return result, err
			}
		}
	}
	if completed {
		s.repriceCursor = ""
	} else {
		s.repriceCursor = last
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

// Backfill is the best-effort reprice a price write triggers. A failure is
// logged and swallowed: an operator's price change must not fail because the
// estimate sweep hit a locked row.
func (s *Service) Backfill() int {
	result, err := s.RepriceMissing(context.Background(), 20000)
	if err != nil {
		log.Printf("Vidora cost backfill failed; recorded requests keep their unknown state: %v", err)
		return 0
	}
	return result.Estimated
}

// ResolveStalePending moves every pending row to unknown. Startup has no
// request in flight, so a pending row belongs to an interrupted run.
func (s *Service) ResolveStalePending(ctx context.Context) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	type group struct {
		owner, month string
		total        int64
	}
	groups := []group{}
	rows, err := tx.QueryContext(ctx,
		"SELECT owner, month, COUNT(*) FROM ai_cost_ledger WHERE state='pending' GROUP BY owner, month")
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var item group
		if err := rows.Scan(&item.owner, &item.month, &item.total); err != nil {
			rows.Close()
			return 0, err
		}
		groups = append(groups, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	var resolved int64
	for _, item := range groups {
		if _, err := tx.ExecContext(ctx,
			"UPDATE ai_cost_ledger SET state='unknown' WHERE state='pending' AND owner=? AND month=?",
			item.owner, item.month); err != nil {
			return 0, err
		}
		if err := s.adjust(ctx, tx, item.owner, item.month, delta{unknown: item.total, pending: -item.total}); err != nil {
			return 0, err
		}
		resolved += item.total
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return resolved, nil
}

// Reconcile brings the ledger up to date after an upgrade or a restart.
func (s *Service) Reconcile(ctx context.Context) (map[string]any, error) {
	resolved, err := s.ResolveStalePending(ctx)
	if err != nil {
		return nil, err
	}
	repriced, err := s.RepriceMissing(ctx, 20000)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"stale_pending": resolved,
		"repriced":      repriced.Repriced,
		"estimated":     repriced.Estimated,
	}, nil
}

// Reserve records the price snapshot and reserves a pending ledger row. Only
// call it inside usage's admission transaction, and only for admitted requests.
func (s *Service) Reserve(ctx context.Context, tx *sql.Tx, usageID, owner, month, serviceID, model string) error {
	price, err := s.snapshot(ctx, tx, serviceID, model)
	if err != nil {
		return err
	}
	var inputRate, outputRate any
	if price != nil {
		inputRate, outputRate = price.Input, price.Output
	}
	result, err := tx.ExecContext(ctx,
		"INSERT INTO ai_cost_ledger VALUES (?, ?, ?, ?, ?, 'pending', NULL) ON CONFLICT DO NOTHING",
		usageID, owner, month, inputRate, outputRate)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 0 {
		return nil
	}
	return s.adjust(ctx, tx, owner, month, delta{pending: 1})
}

// Finalize prices a finished request. Call it inside an IMMEDIATE transaction;
// finalizing twice is a no-op, even after usage retention pruned the request.
func (s *Service) Finalize(ctx context.Context, tx *sql.Tx, usageID string, inputTokens, outputTokens *int64) error {
	var owner, month, state string
	var inputRate, outputRate sql.NullString
	err := tx.QueryRowContext(ctx,
		"SELECT owner, month, input_rate, output_rate, state FROM ai_cost_ledger WHERE usage_id=?",
		usageID).Scan(&owner, &month, &inputRate, &outputRate, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state != "pending" {
		return nil
	}
	var micro *big.Int
	if input, hasInput := tokenCount(inputTokens); hasInput {
		if output, hasOutput := tokenCount(outputTokens); hasOutput && inputRate.Valid && outputRate.Valid {
			micro, err = microEstimate(inputRate.String, outputRate.String, input, output)
			if err != nil {
				return err
			}
		}
	}
	nextState, stored := "unknown", any(nil)
	if micro != nil {
		nextState, stored = "known", micro.String()
	}
	if _, err := tx.ExecContext(ctx,
		"UPDATE ai_cost_ledger SET state=?, cost_micro=? WHERE usage_id=?", nextState, stored, usageID); err != nil {
		return err
	}
	change := delta{pending: -1, known: boolCount(nextState == "known"), unknown: boolCount(nextState == "unknown")}
	if micro != nil {
		change.add(micro)
	}
	return s.adjust(ctx, tx, owner, month, change)
}
