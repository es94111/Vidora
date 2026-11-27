package usage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/costs"
	"github.com/es94111/vidora/internal/db"

	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

const (
	scenarioOwner   = "owner@example.com"
	scenarioGuest   = "guest@example.com"
	scenarioService = "svc-1"
	scenarioModel   = "model-1"
)

// harness is one migrated, encrypted database plus a frozen clock, so quota
// months and durations are decided by the test and not by the wall clock.
type harness struct {
	t     *testing.T
	ctx   context.Context
	db    *sql.DB
	store *store.Store
	usage *Service
	share *share.Service
	costs *costs.Service
	clock time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("7a", 32))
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
	handleStore := store.New(handle)
	shares := share.New(handleStore)
	catalog := &pricing.Service{DB: handle, Store: handleStore, Getenv: func(string) string { return "" }}
	ledger := costs.New(handle, catalog)
	if err := ledger.InstallSchema(ctx); err != nil {
		t.Fatalf("install schema: %v", err)
	}
	service := New(handle, shares, ledger)
	harness := &harness{
		t:     t,
		ctx:   ctx,
		db:    handle,
		store: handleStore,
		usage: service,
		share: shares,
		costs: ledger,
		clock: time.Date(2024, 5, 17, 9, 30, 0, 0, time.UTC),
	}
	service.Now = func() string { return store.FormatTimestamp(harness.clock) }
	service.Epoch = func() int64 { return harness.clock.Unix() }
	ledger.Month = func() string { return store.FormatTimestamp(harness.clock)[:7] }
	shares.SetClock(func() int64 { return harness.clock.Unix() })
	return harness
}

// account creates one admin_users row; a nil limit means unlimited.
func (h *harness) account(email string, enabled int, limit *int64) {
	h.t.Helper()
	if _, err := h.db.ExecContext(h.ctx,
		"INSERT INTO admin_users(email, enabled, monthly_limit, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
		email, enabled, limit, store.Now(), store.Now()); err != nil {
		h.t.Fatalf("insert account: %v", err)
	}
}

// role sets the product membership role of an existing account.
func (h *harness) role(email, role string) {
	h.t.Helper()
	if _, err := h.db.ExecContext(h.ctx,
		"UPDATE admin_users SET membership_role = ? WHERE email = ?", role, email); err != nil {
		h.t.Fatalf("set role: %v", err)
	}
}

// monthUsage seeds the number of requests an account already made this month.
func (h *harness) monthUsage(email, month string, requests int64) {
	h.t.Helper()
	if _, err := h.db.ExecContext(h.ctx,
		"INSERT INTO ai_monthly_usage(owner, month, requests) VALUES (?, ?, ?) "+
			"ON CONFLICT(owner, month) DO UPDATE SET requests = excluded.requests",
		email, month, requests); err != nil {
		h.t.Fatalf("seed month usage: %v", err)
	}
}

// sharedVideo publishes one video link with the given AI allowance; a nil limit
// closes the link to anonymous viewers.
func (h *harness) sharedVideo(owner string, anonymousLimit *int) string {
	h.t.Helper()
	video, err := h.store.CreateVideo(h.ctx, "示範影片", nil, nil, owner, "")
	if err != nil {
		h.t.Fatalf("create video: %v", err)
	}
	videoID, _ := video["id"].(string)
	shareID := store.NewUUID()
	if _, err := h.db.ExecContext(h.ctx,
		"INSERT INTO video_shares(id, video_id, owner, token_hash, source_version, allow_ai, "+
			"ai_anonymous_limit, created_at) VALUES (?, ?, ?, ?, 0, 1, ?, ?)",
		shareID, videoID, owner, "hash-"+shareID, anonymousLimit, h.clock.Unix()); err != nil {
		h.t.Fatalf("insert share: %v", err)
	}
	return shareID
}

// price saves a manual price so the ledger can settle the reserved cost.
func (h *harness) price() {
	h.t.Helper()
	if _, err := h.db.ExecContext(h.ctx,
		"INSERT INTO ai_pricing(id, service_id, model, input_usd_per_million, output_usd_per_million, updated_at) "+
			"VALUES (?, ?, ?, '1', '2', ?)",
		store.NewUUID(), scenarioService, scenarioModel, store.Now()); err != nil {
		h.t.Fatalf("insert price: %v", err)
	}
}

func (h *harness) provider() Provider {
	service := scenarioService
	name := "測試服務"
	return Provider{ServiceID: &service, ServiceName: &name, APIKey: "key", Model: scenarioModel}
}

// ask runs one attributed call whose callback reports the given usage block.
func (h *harness) ask(c *Context, provider Provider, response any) (any, error) {
	return h.usage.Call(h.ctx, c, provider, "chat", func() (any, error) { return response, nil })
}

// usageRow is what the interface shows for one request.
type usageRow struct {
	Owner        string
	Status       string
	Operation    string
	Error        string
	Viewer       string
	BilledInput  sql.NullInt64
	BilledOutput sql.NullInt64
	Duration     sql.NullInt64
	Finished     sql.NullString
}

func (h *harness) row(usageID string) usageRow {
	h.t.Helper()
	var row usageRow
	err := h.db.QueryRowContext(h.ctx,
		"SELECT owner, status, operation, error, activity_viewer_type, input_tokens, output_tokens, "+
			"duration_ms, finished_at FROM ai_usage WHERE id = ?", usageID).Scan(
		&row.Owner, &row.Status, &row.Operation, &row.Error, &row.Viewer,
		&row.BilledInput, &row.BilledOutput, &row.Duration, &row.Finished)
	if errors.Is(err, sql.ErrNoRows) {
		return usageRow{Status: "missing"}
	}
	if err != nil {
		h.t.Fatalf("read usage: %v", err)
	}
	return row
}

// latest is the most recent usage row, which is the one the test just made.
func (h *harness) latest() (string, usageRow) {
	h.t.Helper()
	var usageID string
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT id FROM ai_usage ORDER BY created_at DESC, "+db.Ordinal(h.db)+" DESC LIMIT 1").Scan(&usageID); err != nil {
		h.t.Fatalf("read latest usage: %v", err)
	}
	return usageID, h.row(usageID)
}

func (h *harness) count(query string, args ...any) int64 {
	h.t.Helper()
	var total int64
	if err := h.db.QueryRowContext(h.ctx, query, args...).Scan(&total); err != nil {
		h.t.Fatalf("count: %v", err)
	}
	return total
}

func (h *harness) anonymousUsed(shareID string) int64 {
	h.t.Helper()
	var used int64
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT ai_anonymous_used FROM video_shares WHERE id = ?", shareID).Scan(&used); err != nil {
		h.t.Fatalf("read anonymous allowance: %v", err)
	}
	return used
}

// statusOf is the refusal's HTTP status and message, or 0 for anything else.
func statusOf(err error) (int, string) {
	var failure *admin.Error
	if errors.As(err, &failure) {
		return failure.Status, failure.Message
	}
	var refused *share.Error
	if errors.As(err, &refused) {
		return refused.Status, refused.Message
	}
	return 0, ""
}

func int64p(value int64) *int64 { return &value }
func intp(value int) *int       { return &value }

// TestScenarioSuccessRecordsTokensAndCost keeps the whole charge path honest:
// the request is counted, the tokens and duration land on the row and the ledger
// settles the reserved cost.
func TestScenarioSuccessRecordsTokensAndCost(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	h.price()
	c, err := NewContext(scenarioOwner, "ask", "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	response := map[string]any{
		"usage": map[string]any{
			"prompt_tokens":     float64(1000),
			"completion_tokens": float64(500),
			"total_tokens":      float64(1500),
		},
	}
	if _, err := h.ask(c, h.provider(), response); err != nil {
		t.Fatalf("call: %v", err)
	}
	usageID, row := h.latest()
	if row.Status != "success" {
		t.Fatalf("wanted success, got %q", row.Status)
	}
	if !row.BilledInput.Valid || row.BilledInput.Int64 != 1000 {
		t.Fatalf("wanted 1000 input tokens, got %v", row.BilledInput)
	}
	if !row.BilledOutput.Valid || row.BilledOutput.Int64 != 500 {
		t.Fatalf("wanted 500 output tokens, got %v", row.BilledOutput)
	}
	if !row.Finished.Valid || row.Finished.String != store.FormatTimestamp(h.clock) {
		t.Fatalf("wanted finished_at %q, got %v", store.FormatTimestamp(h.clock), row.Finished)
	}
	if !row.Duration.Valid || row.Duration.Int64 < 0 {
		t.Fatalf("wanted a duration, got %v", row.Duration)
	}
	if row.Operation != "ask" || row.Owner != scenarioOwner || row.Viewer != "account" {
		t.Fatalf("wanted the attribution on the row, got %+v", row)
	}
	if got := h.count("SELECT requests FROM ai_monthly_usage WHERE owner = ? AND month = ?", scenarioOwner, "2024-05"); got != 1 {
		t.Fatalf("wanted one charged request, got %d", got)
	}
	var state, cost string
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT state, cost_micro FROM ai_cost_ledger WHERE usage_id = ?", usageID).Scan(&state, &cost); err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if state != "known" || cost != "2000" {
		t.Fatalf("wanted known/2000, got %s/%s", state, cost)
	}
	if got := c.LastUsage(); got["input_tokens"] != 1000 || got["total_tokens"] != 1500 {
		t.Fatalf("wanted the reported usage, got %v", got)
	}
	metadata := c.LastMetadata()
	if metadata["usage_id"] != usageID || metadata["provider"] != "測試服務" || metadata["model"] != scenarioModel {
		t.Fatalf("wanted the request metadata, got %v", metadata)
	}
	if !c.ActivityRecorded {
		t.Fatalf("wanted the activity flag set")
	}
}

// TestScenarioNoUsageBlockLeavesTokensUnknown keeps an unmeasured request out of
// the spend figures instead of billing it as zero.
func TestScenarioNoUsageBlockLeavesTokensUnknown(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	c, err := NewContext(scenarioOwner, "ask", "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if _, err := h.ask(c, h.provider(), map[string]any{"text": "answer"}); err != nil {
		t.Fatalf("call: %v", err)
	}
	_, row := h.latest()
	if row.BilledInput.Valid || row.BilledOutput.Valid {
		t.Fatalf("wanted unknown tokens, got %v/%v", row.BilledInput, row.BilledOutput)
	}
	if details := c.LastUsage(); len(details) != 0 {
		t.Fatalf("wanted no reported usage, got %v", details)
	}
}

// TestScenarioQuotaBlocksBeforeSending proves a refused request is never sent,
// is recorded as blocked and does not consume quota.
func TestScenarioQuotaBlocksBeforeSending(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, int64p(1))
	h.monthUsage(scenarioOwner, "2024-05", 1)
	c, err := NewContext(scenarioOwner, "ask", "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	sent := false
	_, err = h.usage.Call(h.ctx, c, h.provider(), "chat", func() (any, error) {
		sent = true
		return map[string]any{}, nil
	})
	status, message := statusOf(err)
	if status != 429 || message != "已達本月 AI 請求配額，請聯絡管理員或等待下個月（UTC）重置。" {
		t.Fatalf("wanted the quota refusal, got %d %q", status, message)
	}
	if sent {
		t.Fatalf("a blocked request must not reach the provider")
	}
	_, row := h.latest()
	if row.Status != "blocked" || row.Error != message {
		t.Fatalf("wanted a blocked row, got %+v", row)
	}
	if got := h.count("SELECT requests FROM ai_monthly_usage WHERE owner = ? AND month = ?", scenarioOwner, "2024-05"); got != 1 {
		t.Fatalf("wanted the quota untouched, got %d", got)
	}
	if got := h.count("SELECT COUNT(*) FROM ai_cost_ledger"); got != 0 {
		t.Fatalf("wanted no reserved cost, got %d", got)
	}
}

// TestScenarioDisabledAccountIsRefused keeps a suspended account out of the
// provider, and lets a deployment admin back in.
func TestScenarioDisabledAccountIsRefused(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 0, nil)
	c, err := NewContext(scenarioOwner, "ask", "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	_, err = h.ask(c, h.provider(), map[string]any{})
	status, message := statusOf(err)
	if status != 403 || message != "此帳號已停用，無法使用 AI 服務。" {
		t.Fatalf("wanted the disabled refusal, got %d %q", status, message)
	}
	_, row := h.latest()
	if row.Status != "blocked" {
		t.Fatalf("wanted a blocked row, got %+v", row)
	}
}

// TestScenarioGuestUsesTheAccountQuota pins parity: a signed-in guest draws on
// the same per-account monthly quota a user has, wherever the question runs.
func TestScenarioGuestUsesTheAccountQuota(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioGuest, 1, int64p(1))
	h.role(scenarioGuest, "guest")
	first, err := NewContext(scenarioGuest, "ask", "", "", "", "guest-question-1", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if _, err = h.ask(first, h.provider(), map[string]any{}); err != nil {
		t.Fatalf("a guest under the account quota may ask: %v", err)
	}
	second, err := NewContext(scenarioGuest, "ask", "", "", "", "guest-question-2", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	_, err = h.ask(second, h.provider(), map[string]any{})
	status, message := statusOf(err)
	if status != 429 || message != "已達本月 AI 請求配額，請聯絡管理員或等待下個月（UTC）重置。" {
		t.Fatalf("wanted the account quota refusal a user gets, got %d %q", status, message)
	}
}

// TestScenarioGuestShareQuotaIsTheAccountQuota refuses a guest question on a
// share through the account quota and leaves the link's anonymous allowance
// untouched.
func TestScenarioGuestShareQuotaIsTheAccountQuota(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	h.account(scenarioGuest, 1, int64p(1))
	h.role(scenarioGuest, "guest")
	h.monthUsage(scenarioGuest, "2024-05", 1)
	shareID := h.sharedVideo(scenarioOwner, intp(5))
	requestID := "guest-question-1"
	c, err := NewContext(scenarioGuest, "ask", "", "", shareID, requestID, false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	_, err = h.ask(c, h.provider(), map[string]any{})
	status, message := statusOf(err)
	if status != 429 || message != "已達本月 AI 請求配額，請聯絡管理員或等待下個月（UTC）重置。" {
		t.Fatalf("wanted the account quota refusal, got %d %q", status, message)
	}
	if got := h.anonymousUsed(shareID); got != 0 {
		t.Fatalf("wanted the anonymous allowance untouched, got %d", got)
	}
}

// TestScenarioShareRequestBillsTheShareOwner keeps the share owner's quota out
// of a viewer's question: the link pays.
func TestScenarioShareRequestBillsTheShareOwner(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	h.account(scenarioGuest, 1, nil)
	h.role(scenarioGuest, "guest")
	shareID := h.sharedVideo(scenarioOwner, nil)
	c, err := NewContext(scenarioGuest, "ask", "", "", shareID, "guest-question-2", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if _, err := h.ask(c, h.provider(), map[string]any{}); err != nil {
		t.Fatalf("call: %v", err)
	}
	usageID, row := h.latest()
	if row.Owner != scenarioOwner {
		t.Fatalf("wanted the share owner billed, got %q", row.Owner)
	}
	if row.Status != "success" {
		t.Fatalf("wanted success, got %q", row.Status)
	}
	// The viewer's own counter moves, the link's anonymous allowance does not.
	if got := h.count("SELECT requests FROM ai_monthly_usage WHERE owner = ?", scenarioGuest); got != 1 {
		t.Fatalf("wanted one guest request counted, got %d", got)
	}
	if got := h.anonymousUsed(shareID); got != 0 {
		t.Fatalf("wanted the link allowance untouched, got %d", got)
	}
	if got := h.count("SELECT COUNT(*) FROM share_ai_requests WHERE usage_id = ?", usageID); got != 1 {
		t.Fatalf("wanted the question claimed, got %d", got)
	}
}

// TestScenarioAnonymousSpendsTheLinkAllowance covers a signed-out viewer: the
// link's allowance pays and the viewer has no account to bill.
func TestScenarioAnonymousSpendsTheLinkAllowance(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	shareID := h.sharedVideo(scenarioOwner, intp(2))
	c, err := NewContext("", "ask", "", "", shareID, "anon-question-1", true)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if _, err := h.ask(c, h.provider(), map[string]any{}); err != nil {
		t.Fatalf("call: %v", err)
	}
	_, row := h.latest()
	if row.Owner != scenarioOwner || row.Viewer != "anonymous" {
		t.Fatalf("wanted an anonymous request billed to the owner, got %+v", row)
	}
	if got := h.anonymousUsed(shareID); got != 1 {
		t.Fatalf("wanted the link allowance spent, got %d", got)
	}
	if got := h.count("SELECT COUNT(*) FROM ai_monthly_usage"); got != 0 {
		t.Fatalf("wanted no account quota consumed, got %d", got)
	}
}

// TestScenarioAnonymousAllowanceRunsOut keeps the Nth+1 anonymous question out.
func TestScenarioAnonymousAllowanceRunsOut(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	shareID := h.sharedVideo(scenarioOwner, intp(1))
	if _, err := h.db.ExecContext(h.ctx,
		"UPDATE video_shares SET ai_anonymous_used = 1 WHERE id = ?", shareID); err != nil {
		t.Fatalf("spend allowance: %v", err)
	}
	c, err := NewContext("", "ask", "", "", shareID, "anon-question-2", true)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	_, err = h.ask(c, h.provider(), map[string]any{})
	status, message := statusOf(err)
	if status != 429 || message != "這個分享連結的匿名 AI 次數已用完。" {
		t.Fatalf("wanted the anonymous refusal, got %d %q", status, message)
	}
	if got := h.count("SELECT COUNT(*) FROM ai_usage"); got != 0 {
		t.Fatalf("wanted no usage row for a closed link, got %d", got)
	}
}

// TestScenarioDuplicateQuestionIsRefusedOnce proves a resend is answered with a
// refusal and leaves nothing behind: the whole charging transaction rolls back.
func TestScenarioDuplicateQuestionIsRefusedOnce(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	shareID := h.sharedVideo(scenarioOwner, nil)
	first, err := NewContext(scenarioOwner, "ask", "", "", shareID, "same-question-1", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if _, err := h.ask(first, h.provider(), map[string]any{}); err != nil {
		t.Fatalf("first call: %v", err)
	}
	before := h.count("SELECT COUNT(*) FROM ai_usage")
	second, err := NewContext(scenarioOwner, "ask", "", "", shareID, "same-question-1", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	_, err = h.ask(second, h.provider(), map[string]any{})
	status, message := statusOf(err)
	if status != 409 || message != "這個問題已送出，請勿重複送出；請稍候取得結果。" {
		t.Fatalf("wanted the duplicate refusal, got %d %q", status, message)
	}
	if got := h.count("SELECT COUNT(*) FROM ai_usage"); got != before {
		t.Fatalf("wanted the refused row rolled back, got %d rows", got)
	}
	if got := h.count("SELECT requests FROM ai_monthly_usage WHERE owner = ?", scenarioOwner); got != 1 {
		t.Fatalf("wanted one charged request, got %d", got)
	}
}

// TestScenarioFollowUpChargesOnce: a 備援 retry of the same logical call is
// recorded on its own but never re-claims the share dedup or the monthly
// quota — and it still runs at the quota boundary the first attempt's charge
// just reached.
func TestScenarioFollowUpChargesOnce(t *testing.T) {
	h := newHarness(t)
	limit := int64(1)
	h.account(scenarioOwner, 1, &limit)
	shareID := h.sharedVideo(scenarioOwner, nil)
	c, err := NewContext(scenarioOwner, "ask", "", "", shareID, "same-question-follow-up", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if _, err := h.usage.Call(h.ctx, c, h.provider(), "chat", func() (any, error) {
		return nil, errors.New("primary down")
	}); err == nil {
		t.Fatal("the primary attempt must fail")
	}
	backup := "svc-2"
	backupName := "備援服務"
	ran := false
	if _, err := h.usage.CallFollowUp(h.ctx, c,
		Provider{ServiceID: &backup, ServiceName: &backupName, APIKey: "key", Model: scenarioModel},
		"chat", func() (any, error) {
			ran = true
			return map[string]any{"choices": []any{map[string]any{
				"message": map[string]any{"content": "備援回覆"}}}}, nil
		}); err != nil || !ran {
		t.Fatalf("follow-up = %v, ran %v; want it to run at the quota boundary", err, ran)
	}
	if got := h.count("SELECT requests FROM ai_monthly_usage WHERE owner = ? AND month = ?", scenarioOwner, "2024-05"); got != 1 {
		t.Fatalf("monthly quota charged %d times for one logical call", got)
	}
	if got := h.count("SELECT COUNT(*) FROM share_ai_requests WHERE share_id = ?", shareID); got != 1 {
		t.Fatalf("share claims = %d, want exactly one", got)
	}
	if got := h.count("SELECT COUNT(*) FROM ai_usage WHERE status = 'error'"); got != 1 {
		t.Fatalf("failed attempt records = %d, want the primary's", got)
	}
	if got := h.count("SELECT COUNT(*) FROM ai_usage WHERE status = 'success' AND service_id = ?", backup); got != 1 {
		t.Fatalf("backup records = %d, want the follow-up attributed to it", got)
	}
}

func TestScenarioAnonymousFollowUpUsesItsOwnCharge(t *testing.T) {
	h := newHarness(t)
	shareID := h.sharedVideo(scenarioOwner, intp(1))
	first, err := NewContext("", "ask", "", "", shareID, "first-question", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.ask(first, h.provider(), map[string]any{}); err != nil {
		t.Fatalf("first call: %v", err)
	}
	if _, err := h.usage.CallFollowUp(h.ctx, first, h.provider(), "chat", func() (any, error) {
		return map[string]any{}, nil
	}); err != nil {
		t.Fatalf("follow-up at the limit: %v", err)
	}
	if got := h.anonymousUsed(shareID); got != 1 {
		t.Fatalf("anonymous allowance charged %d times, want 1", got)
	}

	second, err := NewContext("", "ask", "", "", shareID, "second-question", true)
	if err != nil {
		t.Fatal(err)
	}
	ran := false
	_, err = h.usage.CallFollowUp(h.ctx, second, h.provider(), "chat", func() (any, error) {
		ran = true
		return map[string]any{}, nil
	})
	if code, message := statusOf(err); code != 429 || ran {
		t.Fatalf("auxiliary call without a charge = %d %q, ran %v", code, message, ran)
	}
}

// TestScenarioMissingKeyIsRefused reports the unconfigured service instead of
// sending a request that cannot be authenticated.
func TestScenarioMissingKeyIsRefused(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	c, err := NewContext(scenarioOwner, "ask", "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	provider := h.provider()
	provider.APIKey = ""
	_, err = h.ask(c, provider, map[string]any{})
	status, message := statusOf(err)
	if status != 503 || message != "AI 服務尚未設定金鑰，或服務／金鑰已停用。" {
		t.Fatalf("wanted the key refusal, got %d %q", status, message)
	}
}

// httpFailure stands in for a provider error that carries an HTTP status.
type httpFailure struct{ status int }

func (e *httpFailure) Error() string   { return "provider said no" }
func (e *httpFailure) HTTPStatus() int { return e.status }

// TestScenarioFailureIsRecordedSafely keeps the provider's answer out of the
// record while still naming the failure: a 429 becomes a status, not a quote.
func TestScenarioFailureIsRecordedSafely(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	c, err := NewContext(scenarioOwner, "ask", "", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	_, err = h.usage.Call(h.ctx, c, h.provider(), "chat", func() (any, error) {
		return nil, &wrappedFailure{cause: &httpFailure{status: 429}}
	})
	if err == nil {
		t.Fatalf("wanted the callback failure back")
	}
	_, row := h.latest()
	if row.Status != "error" {
		t.Fatalf("wanted an error row, got %q", row.Status)
	}
	if row.Error != "AI 供應商回應 HTTP 429；未保存供應商回應內容。" {
		t.Fatalf("wanted the safe description, got %q", row.Error)
	}
	if strings.Contains(row.Error, "provider said no") {
		t.Fatalf("the provider text leaked into %q", row.Error)
	}
	var recorded string
	if err := h.db.QueryRowContext(h.ctx,
		"SELECT message FROM service_errors WHERE source = 'ai' ORDER BY created_at DESC LIMIT 1").Scan(&recorded); err != nil {
		t.Fatalf("read service error: %v", err)
	}
	if recorded != row.Error {
		t.Fatalf("wanted the same description in service_errors, got %q", recorded)
	}
}

// wrappedFailure is an error chain, like the ones internal/ai returns.
type wrappedFailure struct{ cause error }

func (e *wrappedFailure) Error() string { return "AI 請求失敗" }
func (e *wrappedFailure) Unwrap() error { return e.cause }

// TestScenarioAskActivityMergesIntoTheUsageRow keeps one question from showing
// as two activity events.
func TestScenarioAskActivityMergesIntoTheUsageRow(t *testing.T) {
	h := newHarness(t)
	h.account(scenarioOwner, 1, nil)
	activityID := store.NewUUID()
	now := store.FormatTimestamp(h.clock)
	if _, err := h.db.ExecContext(h.ctx,
		"INSERT INTO ai_activity(id, owner, viewer_type, created_at, updated_at, status, video_id, operation, kind, model, service_name) "+
			"VALUES (?, ?, 'account', ?, ?, 'accepted', 'video-1', 'ask', 'chat', ?, '測試服務')",
		activityID, scenarioOwner, now, now, scenarioModel); err != nil {
		t.Fatalf("insert activity: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		"INSERT INTO ai_activity_questions(activity_id, request_key, question, snapshot_time_ms) "+
			"VALUES (?, ?, ?, 0)", activityID, "key-1", "問題內容"); err != nil {
		t.Fatalf("insert question: %v", err)
	}
	c, err := NewContext(scenarioOwner, "ask", "video-1", "", "", "", false)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	c.AskActivityID = activityID
	if _, err := h.ask(c, h.provider(), map[string]any{}); err != nil {
		t.Fatalf("call: %v", err)
	}
	usageID, _ := h.latest()
	if got := h.count("SELECT COUNT(*) FROM ai_activity_questions WHERE activity_id = ?", usageID); got != 1 {
		t.Fatalf("wanted the question merged, got %d", got)
	}
	if got := h.count("SELECT COUNT(*) FROM ai_activity WHERE id = ?", activityID); got != 0 {
		t.Fatalf("wanted the accepted placeholder replaced, got %d", got)
	}
}

// TestScenarioUntrackedCallRunsTheCallback keeps the no-attribution path usable,
// which is how a background job calls the provider.
func TestScenarioUntrackedCallRunsTheCallback(t *testing.T) {
	h := newHarness(t)
	result, err := h.usage.Call(h.ctx, nil, h.provider(), "chat", func() (any, error) {
		return "answer", nil
	})
	if err != nil || result != "answer" {
		t.Fatalf("wanted the callback result, got %v %v", result, err)
	}
	if got := h.count("SELECT COUNT(*) FROM ai_usage"); got != 0 {
		t.Fatalf("wanted nothing recorded, got %d", got)
	}
}
