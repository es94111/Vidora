package costs

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

const (
	scenarioOwner   = "owner@example.com"
	scenarioOther   = "other@example.com"
	scenarioService = "svc-1"
	scenarioModel   = "model-1"
)

// harness is the ledger seam tests use: the same Service the server wires, but
// with the caller's transaction boundaries spelled out.
type harness struct {
	t     *testing.T
	ctx   context.Context
	db    *sql.DB
	svc   *Service
	month string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("4d", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ctx := context.Background()
	handle, err := testpg.OpenForParity(t, ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	catalog := &pricing.Service{DB: handle, Store: store.New(handle), Getenv: func(string) string { return "" }}
	service := New(handle, catalog)
	if err := service.InstallSchema(ctx); err != nil {
		t.Fatalf("install schema: %v", err)
	}
	return &harness{t: t, ctx: ctx, db: handle, svc: service, month: service.Month()}
}

// price saves one manual price for the scenario service/model, creating it
// unless an id is given.
func (h *harness) price(priceID *string, values map[string]any) map[string]any {
	h.t.Helper()
	payload := map[string]any{
		"service_id":             scenarioService,
		"model":                  scenarioModel,
		"input_usd_per_million":  "1",
		"output_usd_per_million": "2",
	}
	for key, value := range values {
		payload[key] = value
	}
	saved, err := h.svc.SavePricing(h.ctx, scenarioOwner, payload, priceID)
	if err != nil {
		h.t.Fatalf("save pricing: %v", err)
	}
	return saved
}

// reserve mirrors what usage does inside its admission transaction: record the
// request, then reserve its ledger row.
func (h *harness) reserve(serviceID, model string, input, output *int64) string {
	h.t.Helper()
	usageID := store.NewUUID()
	tx, err := h.db.BeginTx(h.ctx, nil)
	if err != nil {
		h.t.Fatalf("begin: %v", err)
	}
	if _, err := tx.ExecContext(h.ctx,
		"INSERT INTO ai_usage(id, owner, service_id, service_name, kind, model, operation, status, input_tokens, output_tokens, created_at) "+
			"VALUES (?, ?, ?, 'test service', 'chat', ?, 'ask', 'running', ?, ?, ?)",
		usageID, scenarioOwner, serviceID, model, input, output, h.svc.Now()); err != nil {
		tx.Rollback()
		h.t.Fatalf("insert usage: %v", err)
	}
	if err := h.svc.Reserve(h.ctx, tx, usageID, scenarioOwner, h.month, serviceID, model); err != nil {
		tx.Rollback()
		h.t.Fatalf("reserve: %v", err)
	}
	if err := tx.Commit(); err != nil {
		h.t.Fatalf("commit: %v", err)
	}
	return usageID
}

// finish prices a request the way usage's finalization transaction does.
func (h *harness) finish(usageID string, input, output *int64) {
	h.t.Helper()
	if err := h.finishErr(usageID, input, output); err != nil {
		h.t.Fatalf("finalize: %v", err)
	}
}

func (h *harness) finishErr(usageID string, input, output *int64) error {
	tx, err := h.db.BeginTx(h.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := h.svc.Finalize(h.ctx, tx, usageID, input, output); err != nil {
		return err
	}
	if _, err := tx.ExecContext(h.ctx,
		"UPDATE ai_usage SET status='success', input_tokens=?, output_tokens=? WHERE id=?", input, output, usageID); err != nil {
		return err
	}
	return tx.Commit()
}

// seedUsage records a request the ledger only sees when the schema installs.
func (h *harness) seedUsage(status, serviceID, model string, input, output *int64) string {
	h.t.Helper()
	usageID := store.NewUUID()
	if _, err := h.db.ExecContext(h.ctx,
		"INSERT INTO ai_usage(id, owner, service_id, service_name, kind, model, operation, status, input_tokens, output_tokens, created_at) "+
			"VALUES (?, ?, ?, 'test service', 'chat', ?, 'ask', ?, ?, ?, ?)",
		usageID, scenarioOwner, serviceID, model, status, input, output, h.svc.Now()); err != nil {
		h.t.Fatalf("seed usage: %v", err)
	}
	return usageID
}

func (h *harness) totals() map[string]any {
	h.t.Helper()
	report, err := h.svc.Report(h.ctx, nil)
	if err != nil {
		h.t.Fatalf("report: %v", err)
	}
	return report["totals"].(map[string]any)
}

func (h *harness) unpriced() []map[string]any {
	h.t.Helper()
	report, err := h.svc.Report(h.ctx, nil)
	if err != nil {
		h.t.Fatalf("report: %v", err)
	}
	return report["unpriced"].([]map[string]any)
}

func (h *harness) auditCount() int {
	h.t.Helper()
	var total int
	if err := h.db.QueryRowContext(h.ctx, "SELECT COUNT(*) FROM admin_audit").Scan(&total); err != nil {
		h.t.Fatalf("count audit: %v", err)
	}
	return total
}

func count(value int64) *int64 { return &value }

func wantState(t *testing.T, totals map[string]any, known, unknown, pending int64, estimate string) {
	t.Helper()
	for name, want := range map[string]int64{"known": known, "unknown": unknown, "pending": pending} {
		if got := totals[name].(int64); got != want {
			t.Fatalf("%s = %d, want %d (%v)", name, got, want, totals)
		}
	}
	if got := totals["estimated_usd"].(string); got != estimate {
		t.Fatalf("estimated_usd = %q, want %q", got, estimate)
	}
}

func wantStatus(t *testing.T, err error, status int) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected status %d, got no error", status)
	}
	if got := admin.StatusOf(err); got != status {
		t.Fatalf("status = %d, want %d (%v)", got, status, err)
	}
}

// A request that reports only zeros is measured; a request that leaves a count
// out stays unknown, and rounding happens once per request.
func TestScenarioRoundingAndMissingTokens(t *testing.T) {
	h := newHarness(t)
	h.price(nil, map[string]any{"input_usd_per_million": "0.5", "output_usd_per_million": "0"})
	h.finish(h.reserve(scenarioService, scenarioModel, count(1), count(0)), count(1), count(0))
	h.finish(h.reserve(scenarioService, scenarioModel, count(0), count(0)), count(0), count(0))
	h.finish(h.reserve(scenarioService, scenarioModel, count(1), nil), count(1), nil)
	wantState(t, h.totals(), 2, 1, 0, "0.000001")
}

func TestScenarioMissingPricingIsUnknownEvenForZeroTokens(t *testing.T) {
	h := newHarness(t)
	h.finish(h.reserve(scenarioService, scenarioModel, count(0), count(0)), count(0), count(0))
	totals := h.totals()
	wantState(t, totals, 0, 1, 0, "0.000000")
	if complete, _ := totals["estimate_complete"].(bool); complete {
		t.Fatalf("estimate_complete must stay false: %v", totals)
	}
}

func TestScenarioPriceNeedsExactServiceAndModel(t *testing.T) {
	h := newHarness(t)
	h.price(nil, map[string]any{"model": "different"})
	h.finish(h.reserve(scenarioService, scenarioModel, count(1), count(1)), count(1), count(1))
	wantState(t, h.totals(), 0, 1, 0, "0.000000")
}

// The price a request ran under is frozen on its ledger row: updating and even
// deleting the price afterwards cannot change what it cost.
func TestScenarioSnapshotIsImmutable(t *testing.T) {
	h := newHarness(t)
	saved := h.price(nil, nil)
	priceID := saved["id"].(string)
	usageID := h.reserve(scenarioService, scenarioModel, count(1000000), count(1000000))
	wantState(t, h.totals(), 0, 0, 1, "0.000000")
	h.price(&priceID, map[string]any{"input_usd_per_million": "999"})
	if _, err := h.svc.DeletePricing(h.ctx, scenarioOwner, priceID); err != nil {
		t.Fatalf("delete pricing: %v", err)
	}
	h.finish(usageID, count(1000000), count(1000000))
	wantState(t, h.totals(), 1, 0, 0, "3.000000")
}

// Usage retention prunes finished requests; the ledger must still price the one
// that was in flight, and repeated finalization must not count it twice.
func TestScenarioRetentionAndRepeatedFinalization(t *testing.T) {
	h := newHarness(t)
	h.price(nil, nil)
	usageID := h.reserve(scenarioService, scenarioModel, count(1000000), count(0))
	h.finish(usageID, count(1000000), count(0))
	wantState(t, h.totals(), 1, 0, 0, "1.000000")
	if _, err := h.db.ExecContext(h.ctx, "DELETE FROM ai_usage"); err != nil {
		t.Fatalf("prune usage: %v", err)
	}
	var wait sync.WaitGroup
	for index := 0; index < 12; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := h.finishErr(usageID, count(999999999), count(999999999)); err != nil {
				t.Errorf("repeated finalize: %v", err)
			}
		}()
	}
	wait.Wait()
	wantState(t, h.totals(), 1, 0, 0, "1.000000")
	if err := h.svc.InstallSchema(h.ctx); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	wantState(t, h.totals(), 1, 0, 0, "1.000000")
}

func TestScenarioConcurrentPendingFinalization(t *testing.T) {
	h := newHarness(t)
	h.price(nil, nil)
	usageID := h.reserve(scenarioService, scenarioModel, nil, nil)
	var wait sync.WaitGroup
	for index := 0; index < 12; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := h.finishErr(usageID, count(1), count(1)); err != nil {
				t.Errorf("finalize: %v", err)
			}
		}()
	}
	wait.Wait()
	wantState(t, h.totals(), 1, 0, 0, "0.000003")
}

func TestScenarioLargeValuesStayExact(t *testing.T) {
	h := newHarness(t)
	h.price(nil, map[string]any{"input_usd_per_million": "1000000000", "output_usd_per_million": "1000000000"})
	huge := int64(9223372036854775807)
	h.finish(h.reserve(scenarioService, scenarioModel, count(huge), count(huge)), count(huge), count(huge))
	wantState(t, h.totals(), 1, 0, 0, "18446744073709551614000.000000")
}

func TestScenarioValidationIsAtomicAndAuditCarriesNoPayload(t *testing.T) {
	h := newHarness(t)
	saved := h.price(nil, nil)
	priceID := saved["id"].(string)
	bad := []any{true, "-1", "NaN", "Infinity", "1e10000", "0.0000001", map[string]any{}, nil, 1.5e300}
	for _, value := range bad {
		_, err := h.svc.SavePricing(h.ctx, scenarioOwner,
			map[string]any{"input_usd_per_million": value}, &priceID)
		wantStatus(t, err, 400)
	}
	listed, err := h.svc.ListPricing(h.ctx, nil)
	if err != nil {
		t.Fatalf("list pricing: %v", err)
	}
	items := listed["items"].([]map[string]any)
	if len(items) != 1 || items[0]["input_usd_per_million"] != "1" {
		t.Fatalf("pricing changed by a rejected save: %v", items)
	}
	if _, err := h.svc.SavePricing(h.ctx, scenarioOwner, map[string]any{
		"service_id": scenarioService, "model": scenarioModel,
		"input_usd_per_million": "1", "output_usd_per_million": "2",
	}, nil); err == nil {
		t.Fatalf("duplicate service/model must conflict")
	} else {
		wantStatus(t, err, 409)
	}
	if got := h.auditCount(); got != 1 {
		t.Fatalf("audit rows = %d, want 1", got)
	}
	var detail string
	if err := h.db.QueryRowContext(h.ctx, "SELECT detail FROM admin_audit").Scan(&detail); err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if strings.Contains(detail, "input_usd_per_million") {
		t.Fatalf("audit leaked the payload: %q", detail)
	}
	for _, value := range []any{true, -1, "NaN", "Infinity"} {
		_, err := h.svc.SaveBudgets(h.ctx, scenarioOwner,
			map[string]any{"global_usd": "1", "per_owner_usd": map[string]any{scenarioOwner: value}})
		wantStatus(t, err, 400)
	}
	budgets, err := h.svc.GetBudgets(h.ctx)
	if err != nil {
		t.Fatalf("get budgets: %v", err)
	}
	if budgets.GlobalUSD != nil {
		t.Fatalf("rejected budgets were saved: %v", budgets)
	}
}

// Budgets warn and never gate inference, and an incomplete estimate is reported
// as such rather than silently treated as complete.
func TestScenarioBudgetAlertsWarnOnly(t *testing.T) {
	h := newHarness(t)
	h.price(nil, nil)
	if _, err := h.svc.SaveBudgets(h.ctx, scenarioOwner, map[string]any{
		"global_usd": "1",
		"per_owner_usd": map[string]any{
			scenarioOwner: "1",
			scenarioOther: "2",
		},
		"warn_percent": "80",
	}); err != nil {
		t.Fatalf("save budgets: %v", err)
	}
	h.finish(h.reserve(scenarioService, scenarioModel, count(800000), count(0)), count(800000), count(0))
	h.finish(h.reserve(scenarioService, scenarioModel, nil, nil), nil, nil)
	alerts, err := h.svc.BudgetAlerts(h.ctx)
	if err != nil {
		t.Fatalf("budget alerts: %v", err)
	}
	if len(alerts) != 2 {
		t.Fatalf("alerts = %d, want 2: %v", len(alerts), alerts)
	}
	keys := map[string]bool{}
	for _, alert := range alerts {
		if complete, _ := alert.Metadata["coverage_incomplete"].(bool); !complete {
			t.Fatalf("alert must report incomplete coverage: %v", alert)
		}
		keys[alert.Key] = true
	}
	if len(keys) != 2 {
		t.Fatalf("alert keys are not distinct: %v", keys)
	}
	h.finish(h.reserve(scenarioService, scenarioModel, count(2000000), count(0)), count(2000000), count(0))
	if got := h.totals()["requests"].(int64); got != 3 {
		t.Fatalf("requests = %d, want 3", got)
	}
	budgets, err := h.svc.GetBudgets(h.ctx)
	if err != nil {
		t.Fatalf("get budgets: %v", err)
	}
	if budgets.Enforcement != "warn_only" {
		t.Fatalf("enforcement = %q", budgets.Enforcement)
	}
}

// A request recorded before the schema installed must not inherit today's
// price: only a price matching its own service and model may estimate it.
func TestScenarioInstalledHistoryWaitsForAMatchingPrice(t *testing.T) {
	h := newHarness(t)
	h.price(nil, nil)
	h.seedUsage("success", "env-chat", "test-model", count(10), count(10))
	h.seedUsage("running", "env-chat", "test-model", nil, nil)
	h.seedUsage("blocked", "env-chat", "test-model", nil, nil)
	if err := h.svc.InstallSchema(h.ctx); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := h.svc.InstallSchema(h.ctx); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	wantState(t, h.totals(), 0, 1, 1, "0.000000")
	if _, err := h.svc.Reconcile(h.ctx); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	wantState(t, h.totals(), 0, 2, 0, "0.000000")
}

func TestScenarioMonthAndPaginationValidation(t *testing.T) {
	h := newHarness(t)
	h.price(nil, nil)
	listed, err := h.svc.ListPricing(h.ctx, map[string]any{"limit": 1, "offset": 1})
	if err != nil {
		t.Fatalf("list pricing: %v", err)
	}
	if items := listed["items"].([]map[string]any); len(items) != 0 {
		t.Fatalf("offset past the only row returned %v", items)
	}
	report, err := h.svc.Report(h.ctx, map[string]any{"month": "9999-12"})
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if got := report["totals"].(map[string]any)["requests"].(int64); got != 0 {
		t.Fatalf("requests in an empty month = %d", got)
	}
	for _, value := range []any{"2026-1", "0000-01", "2026-13", "2026-01-01", true} {
		_, err := h.svc.Report(h.ctx, map[string]any{"month": value})
		wantStatus(t, err, 400)
	}
	_, err = h.svc.ListPricing(h.ctx, map[string]any{"limit": true})
	wantStatus(t, err, 400)
}

// Two sub-cent inputs must be added before rounding, or every cheap request
// rounds down to nothing.
func TestScenarioCombinedCostRoundsOncePerRequest(t *testing.T) {
	h := newHarness(t)
	h.price(nil, map[string]any{"input_usd_per_million": "0.3", "output_usd_per_million": "0.3"})
	h.finish(h.reserve(scenarioService, scenarioModel, count(1), count(1)), count(1), count(1))
	wantState(t, h.totals(), 1, 0, 0, "0.000001")
}

func TestScenarioPriceAddedLaterEstimatesRecordedRequest(t *testing.T) {
	h := newHarness(t)
	h.finish(h.reserve(scenarioService, scenarioModel, count(1000000), count(0)), count(1000000), count(0))
	wantState(t, h.totals(), 0, 1, 0, "0.000000")
	unpriced := h.unpriced()
	if len(unpriced) != 1 || unpriced[0]["requests"].(int64) != 1 ||
		unpriced[0]["service_id"] != scenarioService || unpriced[0]["model"] != scenarioModel {
		t.Fatalf("unpriced = %v", unpriced)
	}
	h.price(nil, map[string]any{"input_usd_per_million": "1", "output_usd_per_million": "2"})
	wantState(t, h.totals(), 1, 0, 0, "1.000000")
	if unpriced := h.unpriced(); len(unpriced) != 0 {
		t.Fatalf("unpriced after pricing = %v", unpriced)
	}
}

func TestScenarioCatalogPriceEstimatesRecordedRequestsOnce(t *testing.T) {
	h := newHarness(t)
	for range 2 {
		h.finish(h.reserve(scenarioService, scenarioModel, count(1000000), count(1000000)), count(1000000), count(1000000))
	}
	if result, err := h.svc.RepriceMissing(h.ctx, 20000); err != nil || result != (RepriceResult{}) {
		t.Fatalf("reprice without a catalog price: %+v, %v", result, err)
	}
	wantState(t, h.totals(), 0, 2, 0, "0.000000")
	if _, err := h.db.ExecContext(h.ctx,
		"INSERT INTO ai_pricing_catalog (model_key, model, deployment, input_usd_per_million,"+
			" cached_input_usd_per_million, output_usd_per_million, batch_usd_per_million, updated_at)"+
			" VALUES (?, ?, 'Global', '1', '1', '2', NULL, ?)",
		scenarioModel, scenarioModel, h.svc.Now()); err != nil {
		t.Fatalf("insert catalog: %v", err)
	}
	first, err := h.svc.RepriceMissing(h.ctx, 20000)
	if err != nil {
		t.Fatalf("reprice: %v", err)
	}
	if first.Repriced != 2 || first.Estimated != 2 {
		t.Fatalf("first reprice = %+v", first)
	}
	wantState(t, h.totals(), 2, 0, 0, "6.000000")
	second, err := h.svc.RepriceMissing(h.ctx, 20000)
	if err != nil {
		t.Fatalf("reprice again: %v", err)
	}
	if second.Repriced != 0 || second.Estimated != 0 {
		t.Fatalf("second reprice = %+v", second)
	}
	wantState(t, h.totals(), 2, 0, 0, "6.000000")
}

// Startup cannot have a request in flight: a pending row belongs to an
// interrupted run, and installed history is estimated only when priced.
func TestScenarioStartupSettlesInterruptedRequests(t *testing.T) {
	h := newHarness(t)
	h.price(nil, nil)
	h.seedUsage("success", scenarioService, scenarioModel, count(1000000), count(0))
	h.seedUsage("running", scenarioService, scenarioModel, nil, nil)
	if err := h.svc.InstallSchema(h.ctx); err != nil {
		t.Fatalf("install: %v", err)
	}
	wantState(t, h.totals(), 0, 1, 1, "0.000000")
	if _, err := h.svc.Reconcile(h.ctx); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	wantState(t, h.totals(), 1, 1, 0, "1.000000")
}

func TestScenarioMissingTokenCountsStayUnknownAndLeaveUnpriced(t *testing.T) {
	h := newHarness(t)
	h.finish(h.reserve(scenarioService, scenarioModel, nil, nil), nil, nil)
	wantState(t, h.totals(), 0, 1, 0, "0.000000")
	h.price(nil, nil)
	wantState(t, h.totals(), 0, 1, 0, "0.000000")
	if unpriced := h.unpriced(); len(unpriced) != 0 {
		t.Fatalf("a priced request must leave the unpriced list: %v", unpriced)
	}
}

// The report is the operator surface; it must not carry provider text.
func TestScenarioReportSerializesWithoutProviderText(t *testing.T) {
	h := newHarness(t)
	h.price(nil, nil)
	h.seedUsage("error", scenarioService, scenarioModel, nil, nil)
	if err := h.svc.InstallSchema(h.ctx); err != nil {
		t.Fatalf("install: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx, "UPDATE ai_usage SET error='private secret'"); err != nil {
		t.Fatalf("set error: %v", err)
	}
	report, err := h.svc.Report(h.ctx, nil)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "private secret") {
		t.Fatalf("report leaked provider text: %s", encoded)
	}
}
