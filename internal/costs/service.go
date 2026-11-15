package costs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"strings"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/store"
)

// Budgets are the warning settings. They never block inference: enforcement is
// always warn_only, so an estimate that overruns a budget still serves.
type Budgets struct {
	Currency    string            `json:"currency"`
	GlobalUSD   *string           `json:"global_usd"`
	PerOwnerUSD map[string]string `json:"per_owner_usd"`
	WarnPercent string            `json:"warn_percent"`
	Enforcement string            `json:"enforcement"`
}

// defaultBudgets is what a database without saved settings reports.
func defaultBudgets() *Budgets {
	return &Budgets{Currency: "USD", PerOwnerUSD: map[string]string{}, WarnPercent: "80", Enforcement: "warn_only"}
}

// record is one row of the manual price table.
type record struct {
	ID, ServiceID, Model, Input, Output, UpdatedAt string
}

// pricingFilterColumns are the only columns list_pricing filters on.
var pricingFilterColumns = []string{"service_id", "model"}

// ListPricing pages the manual price table.
func (s *Service) ListPricing(ctx context.Context, filters map[string]any) (map[string]any, error) {
	size, offset, err := paging(filters)
	if err != nil {
		return nil, err
	}
	where := []string{}
	args := []any{}
	for _, column := range pricingFilterColumns {
		value, ok := filters[column]
		if !ok {
			continue
		}
		text, err := admin.Text(value, column, 160)
		if err != nil {
			return nil, err
		}
		where = append(where, column+"=?")
		args = append(args, text)
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM ai_pricing"+clause, args...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx,
		"SELECT * FROM ai_pricing"+clause+" ORDER BY service_id, model LIMIT ? OFFSET ?",
		append(append([]any{}, args...), size, offset)...)
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for rows.Next() {
		item, err := scanRecord(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	var catalog map[string]any
	if s.Catalog != nil {
		catalog, err = s.Catalog.Status(ctx)
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"items":    items,
		"total":    total,
		"limit":    size,
		"offset":   offset,
		"currency": "USD",
		"unit":     "per_million_tokens",
		"catalog":  catalog,
	}, nil
}

// scanRecord reads one ai_pricing row in table order.
func scanRecord(rows *sql.Rows) (map[string]any, error) {
	item := record{}
	if err := rows.Scan(&item.ID, &item.ServiceID, &item.Model, &item.Input, &item.Output, &item.UpdatedAt); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":                     item.ID,
		"service_id":             item.ServiceID,
		"model":                  item.Model,
		"input_usd_per_million":  item.Input,
		"output_usd_per_million": item.Output,
		"updated_at":             item.UpdatedAt,
	}, nil
}

// SavePricing creates or replaces one manual price, then re-estimates the
// requests that had no price at the time.
func (s *Service) SavePricing(ctx context.Context, actor string, payload map[string]any, priceID *string) (map[string]any, error) {
	if currency, ok := payload["currency"]; ok && currency != "USD" {
		return nil, admin.New(400, "Expected USD pricing object")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	values := map[string]any{}
	if priceID != nil {
		var old record
		err := tx.QueryRowContext(ctx, "SELECT * FROM ai_pricing WHERE id=?", *priceID).
			Scan(&old.ID, &old.ServiceID, &old.Model, &old.Input, &old.Output, &old.UpdatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, admin.New(404, "Pricing not found")
		}
		if err != nil {
			return nil, err
		}
		values = map[string]any{
			"id":                     old.ID,
			"service_id":             old.ServiceID,
			"model":                  old.Model,
			"input_usd_per_million":  old.Input,
			"output_usd_per_million": old.Output,
			"updated_at":             old.UpdatedAt,
		}
	}
	for key, value := range payload {
		values[key] = value
	}
	serviceID, err := admin.Text(values["service_id"], "service_id", 160)
	if err != nil {
		return nil, err
	}
	model, err := admin.Text(values["model"], "model", 160)
	if err != nil {
		return nil, err
	}
	rates := make([]string, 2)
	for index, key := range []string{"input_usd_per_million", "output_usd_per_million"} {
		rates[index], err = decimalValue(values[key], key, maxValue)
		if err != nil {
			return nil, err
		}
	}
	id := store.NewUUID()
	if priceID != nil {
		id = *priceID
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO ai_pricing VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET service_id=excluded.service_id, "+
			"model=excluded.model, input_usd_per_million=excluded.input_usd_per_million, "+
			"output_usd_per_million=excluded.output_usd_per_million, updated_at=excluded.updated_at",
		id, serviceID, model, rates[0], rates[1], s.Now()); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique constraint") {
			return nil, admin.New(409, "Exact service/model pricing already exists")
		}
		return nil, err
	}
	if err := admin.Audit(ctx, tx, actor, "pricing.save", id, ""); err != nil {
		return nil, err
	}
	saved := record{}
	if err := tx.QueryRowContext(ctx, "SELECT * FROM ai_pricing WHERE id=?", id).
		Scan(&saved.ID, &saved.ServiceID, &saved.Model, &saved.Input, &saved.Output, &saved.UpdatedAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.Backfill()
	return map[string]any{
		"id":                     saved.ID,
		"service_id":             saved.ServiceID,
		"model":                  saved.Model,
		"input_usd_per_million":  saved.Input,
		"output_usd_per_million": saved.Output,
		"updated_at":             saved.UpdatedAt,
	}, nil
}

// DeletePricing removes one manual price.
func (s *Service) DeletePricing(ctx context.Context, actor, priceID string) (map[string]any, error) {
	result, err := s.DB.ExecContext(ctx, "DELETE FROM ai_pricing WHERE id=?", priceID)
	if err != nil {
		return nil, err
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if deleted == 0 {
		return nil, admin.New(404, "Pricing not found")
	}
	if err := admin.Audit(ctx, s.DB, actor, "pricing.delete", priceID, ""); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true}, nil
}

// GetBudgets reads the saved warning settings.
func (s *Service) GetBudgets(ctx context.Context) (*Budgets, error) {
	var payload string
	err := s.DB.QueryRowContext(ctx, "SELECT payload FROM ai_cost_settings WHERE id=1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultBudgets(), nil
	}
	if err != nil {
		return nil, err
	}
	stored := defaultBudgets()
	if err := json.Unmarshal([]byte(payload), stored); err != nil {
		return nil, err
	}
	if stored.Currency == "" {
		stored.Currency = "USD"
	}
	if stored.PerOwnerUSD == nil {
		stored.PerOwnerUSD = map[string]string{}
	}
	if stored.WarnPercent == "" {
		stored.WarnPercent = "80"
	}
	if stored.Enforcement == "" {
		stored.Enforcement = "warn_only"
	}
	return stored, nil
}

// SaveBudgets validates and stores the warning settings.
func (s *Service) SaveBudgets(ctx context.Context, actor string, payload map[string]any) (*Budgets, error) {
	owners := map[string]any{}
	if raw, ok := payload["per_owner_usd"]; ok {
		typed, ok := raw.(map[string]any)
		if !ok {
			return nil, admin.New(400, "Expected USD warn-only budget object")
		}
		owners = typed
	}
	if currency, ok := payload["currency"]; ok && currency != "USD" {
		return nil, admin.New(400, "Expected USD warn-only budget object")
	}
	if enforcement, ok := payload["enforcement"]; ok && enforcement != "warn_only" {
		return nil, admin.New(400, "Expected USD warn-only budget object")
	}
	if len(owners) > 10000 {
		return nil, admin.New(400, "Too many owner budgets")
	}
	result := defaultBudgets()
	if raw, ok := payload["global_usd"]; ok && raw != nil {
		global, err := decimalValue(raw, "global_usd", maxValue)
		if err != nil {
			return nil, err
		}
		result.GlobalUSD = &global
	}
	names := make([]string, 0, len(owners))
	for name := range owners {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		owner, err := admin.Text(name, "owner", 320)
		if err != nil {
			return nil, err
		}
		budget, err := decimalValue(owners[name], "budget", maxValue)
		if err != nil {
			return nil, err
		}
		result.PerOwnerUSD[owner] = budget
	}
	if raw, ok := payload["warn_percent"]; ok {
		percent, err := decimalValue(raw, "warn_percent", exact{mantissa: big.NewInt(100)})
		if err != nil {
			return nil, err
		}
		result.WarnPercent = percent
	} else {
		percent, err := decimalValue("80", "warn_percent", exact{mantissa: big.NewInt(100)})
		if err != nil {
			return nil, err
		}
		result.WarnPercent = percent
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.ExecContext(ctx,
		"INSERT INTO ai_cost_settings VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload",
		string(encoded)); err != nil {
		return nil, err
	}
	if err := admin.Audit(ctx, s.DB, actor, "budgets.save", "monthly", ""); err != nil {
		return nil, err
	}
	return result, nil
}

// coverage is _coverage: how much of a month is actually measured.
func coverage(known, unknown, pending int64, micro *big.Int) map[string]any {
	return map[string]any{
		"known":             known,
		"unknown":           unknown,
		"pending":           pending,
		"requests":          known + unknown + pending,
		"estimated_usd":     usd(micro),
		"estimate_complete": unknown == 0 && pending == 0,
	}
}

// warning is _warning: the budget comparison for one scope.
func warning(covered map[string]any, budget, percent *string) map[string]any {
	complete, _ := covered["estimate_complete"].(bool)
	if budget == nil {
		return map[string]any{
			"budget_usd":          nil,
			"threshold_usd":       nil,
			"reached":             false,
			"exceeded":            false,
			"enforcement":         "warn_only",
			"coverage_incomplete": !complete,
		}
	}
	limit, ok := parsePlain(*budget)
	if !ok {
		limit = exact{mantissa: new(big.Int)}
	}
	share, ok := parsePlain("100")
	if percent != nil {
		if parsed, valid := parsePlain(*percent); valid {
			share = parsed
		}
	}
	// share 可能帶小數指數（如 "80.0"／"80.5"）；乘積指數必須是兩者之和，
	// 只保留 limit 的指數會把門檻放大 10^k 倍，讓 reached 永遠晚於 exceeded。
	product := exact{
		mantissa: new(big.Int).Mul(limit.mantissa, share.mantissa),
		exponent: limit.exponent + share.exponent,
	}
	threshold, exactThreshold := divideExact(product, exact{mantissa: big.NewInt(100)})
	thresholdText := ""
	if exactThreshold {
		thresholdText = threshold.String()
	}
	spent, _ := parsePlain(covered["estimated_usd"].(string))
	reached := compareExact(spent, threshold) >= 0
	return map[string]any{
		"budget_usd":          *budget,
		"threshold_usd":       thresholdText,
		"reached":             reached,
		"exceeded":            compareExact(spent, limit) >= 0,
		"enforcement":         "warn_only",
		"coverage_incomplete": !complete,
	}
}

// Report summarises a month: per-owner totals, budget warnings and the
// requests that still have no price.
func (s *Service) Report(ctx context.Context, filters map[string]any) (map[string]any, error) {
	month, err := monthValue(filters["month"], s.Month)
	if err != nil {
		return nil, err
	}
	budgets, err := s.GetBudgets(ctx)
	if err != nil {
		return nil, err
	}
	type monthly struct {
		known, unknown, pending int64
		micro                   string
	}
	byOwner := map[string]monthly{}
	rows, err := s.DB.QueryContext(ctx,
		"SELECT owner, known, unknown, pending, cost_micro FROM ai_cost_monthly WHERE month=? ORDER BY owner", month)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var owner, micro string
		var item monthly
		if err := rows.Scan(&owner, &item.known, &item.unknown, &item.pending, &micro); err != nil {
			rows.Close()
			return nil, err
		}
		item.micro = micro
		byOwner[owner] = item
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	unpriced := []map[string]any{}
	detail, err := s.DB.QueryContext(ctx,
		"SELECT COALESCE(u.service_id, '') AS service_id, COALESCE(u.model, '') AS model, COUNT(*) AS requests "+
			"FROM ai_cost_ledger l LEFT JOIN ai_usage u ON u.id = l.usage_id "+
			"WHERE l.month=? AND l.state='unknown' AND (l.input_rate IS NULL OR l.output_rate IS NULL) "+
			"GROUP BY 1, 2 ORDER BY requests DESC, model LIMIT 20", month)
	if err != nil {
		return nil, err
	}
	for detail.Next() {
		var serviceID, model string
		var requests int64
		if err := detail.Scan(&serviceID, &model, &requests); err != nil {
			detail.Close()
			return nil, err
		}
		unpriced = append(unpriced, map[string]any{"service_id": serviceID, "model": model, "requests": requests})
	}
	if err := detail.Err(); err != nil {
		detail.Close()
		return nil, err
	}
	detail.Close()
	owners := make([]string, 0, len(byOwner)+len(budgets.PerOwnerUSD))
	seen := map[string]bool{}
	for owner := range byOwner {
		seen[owner] = true
		owners = append(owners, owner)
	}
	for owner := range budgets.PerOwnerUSD {
		if !seen[owner] {
			owners = append(owners, owner)
		}
	}
	sort.Strings(owners)
	totalKnown, totalUnknown, totalPending := int64(0), int64(0), int64(0)
	totalMicro := new(big.Int)
	items := []map[string]any{}
	for _, owner := range owners {
		item, ok := byOwner[owner]
		if !ok {
			item = monthly{micro: "0"}
		}
		micro := new(big.Int)
		if parsed, valid := new(big.Int).SetString(item.micro, 10); valid {
			micro = parsed
		}
		totalKnown += item.known
		totalUnknown += item.unknown
		totalPending += item.pending
		totalMicro.Add(totalMicro, micro)
		covered := coverage(item.known, item.unknown, item.pending, micro)
		var budget *string
		if value, ok := budgets.PerOwnerUSD[owner]; ok {
			budget = &value
		}
		entry := map[string]any{"owner": owner}
		for key, value := range covered {
			entry[key] = value
		}
		entry["budget"] = warning(covered, budget, &budgets.WarnPercent)
		items = append(items, entry)
	}
	total := coverage(totalKnown, totalUnknown, totalPending, totalMicro)
	total["budget"] = warning(total, budgets.GlobalUSD, &budgets.WarnPercent)
	return map[string]any{
		"month":    month,
		"currency": "USD",
		"source":   "estimate_not_provider_bill",
		"rounding": "half_up_per_request_microdollar",
		"totals":   total,
		"owners":   items,
		"unpriced": unpriced,
		"budgets":  budgets,
		"coverage": "Durable since cost schema installation. Requests recorded without a price are estimated from the current price once one exists; " +
			"rows that already carry a price snapshot are never recalculated. Earlier pruned usage is not recoverable.",
	}, nil
}

// Alert is one persistent operational warning.
type Alert struct {
	Key      string         `json:"key"`
	Title    string         `json:"title"`
	Message  string         `json:"message"`
	Severity string         `json:"severity"`
	Metadata map[string]any `json:"metadata"`
}

// BudgetAlerts reports the budgets whose warning threshold the estimate has
// reached. Inference stays enabled: these are warnings only.
func (s *Service) BudgetAlerts(ctx context.Context) ([]Alert, error) {
	report, err := s.Report(ctx, nil)
	if err != nil {
		return nil, err
	}
	month := report["month"].(string)
	alerts := []Alert{}
	type scope struct {
		name     string
		owner    string
		ownerAny any
		covered  map[string]any
	}
	scopes := []scope{{name: "global", covered: report["totals"].(map[string]any)}}
	for _, item := range report["owners"].([]map[string]any) {
		owner := item["owner"].(string)
		scopes = append(scopes, scope{name: "owner", owner: owner, ownerAny: owner, covered: item})
	}
	for _, item := range scopes {
		budget, _ := item.covered["budget"].(map[string]any)
		if reached, _ := budget["reached"].(bool); !reached {
			continue
		}
		label := item.owner
		if label == "" {
			label = "site"
		}
		metadata := map[string]any{
			"month":         month,
			"scope":         item.name,
			"owner":         item.ownerAny,
			"estimated_usd": item.covered["estimated_usd"],
		}
		for key, value := range budget {
			metadata[key] = value
		}
		alerts = append(alerts, Alert{
			Key:      "ai-budget:" + month + ":" + item.name + ":" + label,
			Title:    "AI budget warning",
			Message:  "Estimated AI spending reached the configured monthly warning threshold; inference remains enabled.",
			Severity: "warning",
			Metadata: metadata,
		})
	}
	return alerts, nil
}
