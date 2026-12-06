package usage

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/costs"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

// Service records AI requests: quota, ledger reservation, token capture and the
// final outcome.
type Service struct {
	DB    *sql.DB
	Share *share.Service
	Costs *costs.Service
	Now   func() string
	Epoch func() int64
	NewID func() string
	// RecordError writes one admin service-error row; nil disables it.
	RecordError func(ctx context.Context, exec admin.Execer, source, message string, fields admin.ServiceError) (string, error)
}

// New wires the service to the store. Both collaborators are optional, so a
// test can exercise quota decisions without a ledger.
func New(db *sql.DB, shares *share.Service, ledger *costs.Service) *Service {
	return &Service{
		DB:          db,
		Share:       shares,
		Costs:       ledger,
		Now:         store.Now,
		Epoch:       func() int64 { return time.Now().Unix() },
		NewID:       store.NewUUID,
		RecordError: admin.RecordError,
	}
}

// Reserve charges one request before it is sent, so a quota can never be
// overrun by concurrent callers. It returns the ai_usage row id, and it is the
// only place a request may be refused for quota: the row is written as blocked
// and committed first, so the refusal is auditable.
func (s *Service) Reserve(ctx context.Context, c *Context, provider Provider, kind string) (string, error) {
	return s.reserve(ctx, c, provider, kind, true)
}

// reserve records one attempt. chargeQuestion is true only for the first
// attempt of a logical call: the question's share claim, anonymous spend and
// monthly quota are charged exactly once, while every attempt keeps its own
// usage row, cost reservation and key attribution.
func (s *Service) reserve(ctx context.Context, c *Context, provider Provider, kind string, chargeQuestion bool) (string, error) {
	usageID := s.NewID()
	now := s.Now()
	month := monthOf(now)
	epoch := s.Epoch()

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	billed := c.Owner
	if c.ShareID != "" {
		owner, err := s.shareOwner(ctx, tx, c, !chargeQuestion && c.anonymousCharged)
		if err != nil {
			return "", err
		}
		billed = owner
	}

	found, enabled, limit, err := s.accountAllowance(ctx, tx, c.Owner)
	if err != nil {
		return "", err
	}
	used, err := s.monthUsage(ctx, tx, c.Owner, month)
	if err != nil {
		return "", err
	}
	blocked := s.refusal(c, provider, found, enabled, limit, used)
	if !chargeQuestion {
		// A follow-up attempt was already admitted by the first attempt of the
		// same logical call: quota and policy refusals answer the question, not
		// one service, and must not stop the 備援 switch.
		blocked = nil
	}
	status := "running"
	message := ""
	if blocked != nil {
		status = "blocked"
		message = blocked.Message
	}

	actor := c.Owner
	viewer := "account"
	if c.Anonymous {
		actor = ""
		viewer = "anonymous"
	}
	operation := c.Operation
	if operation == "" {
		operation = kind
	}
	// The logical action this attempt belongs to: the client's own id when
	// it supplied one, else the share fingerprint, else the job — so retries
	// and failovers group under one request in the admin log.
	requestRef := c.RequestID
	if requestRef == "" {
		requestRef = c.RequestHash
	}
	if requestRef == "" {
		requestRef = c.JobID
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO ai_usage(id, owner, service_id, service_name, kind, model, operation, "+
			"video_id, job_id, status, error, created_at, activity_actor, activity_share_id, activity_viewer_type, request_id) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		usageID, billed, provider.ServiceIDFor(kind), provider.ServiceNameFor(kind), kind, provider.Model,
		operation, c.VideoID, c.JobID, status, message, now, actor, c.ShareID, viewer, requestRef); err != nil {
		return "", err
	}
	if c.AskActivityID != "" {
		// The accepted question merges into the usage row instead of adding a
		// second activity event.
		moved, err := tx.ExecContext(ctx,
			"UPDATE ai_activity_questions SET activity_id = ? WHERE activity_id = ?", usageID, c.AskActivityID)
		if err != nil {
			return "", err
		}
		rows, err := moved.RowsAffected()
		if err != nil {
			return "", err
		}
		if rows > 0 {
			if _, err := tx.ExecContext(ctx, "DELETE FROM ai_activity WHERE id = ?", c.AskActivityID); err != nil {
				return "", err
			}
		}
	}

	if blocked == nil {
		if err := s.charge(ctx, tx, c, provider, kind, billed, month, usageID, now, epoch, chargeQuestion); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	c.ActivityRecorded = true
	if blocked != nil {
		return "", blocked
	}
	if chargeQuestion && c.Anonymous && c.ShareID != "" {
		c.anonymousCharged = true
	}
	return usageID, nil
}

// shareOwner re-reads the live share policy inside the charging transaction and
// returns the account to bill.
func (s *Service) shareOwner(ctx context.Context, tx *sql.Tx, c *Context, alreadyCharged bool) (string, error) {
	if s.Share == nil {
		return "", errors.New("usage: 已設定分享連結，但沒有可用的分享服務")
	}
	if err := s.Share.RequireOpen(ctx, tx, c.ShareID, s.Epoch(), c.Anonymous, alreadyCharged); err != nil {
		return "", err
	}
	var owner string
	if err := tx.QueryRowContext(ctx, "SELECT owner FROM video_shares WHERE id = ?", c.ShareID).Scan(&owner); err != nil {
		return "", err
	}
	return owner, nil
}

// accountAllowance reads the quota columns; an account with no row is unlimited.
func (s *Service) accountAllowance(ctx context.Context, tx *sql.Tx, email string) (bool, int64, *int64, error) {
	var enabled sql.NullInt64
	var limit sql.NullInt64
	err := tx.QueryRowContext(ctx,
		"SELECT enabled, monthly_limit FROM admin_users WHERE email = ?", email).Scan(&enabled, &limit)
	if errors.Is(err, sql.ErrNoRows) {
		return false, 0, nil, nil
	}
	if err != nil {
		return false, 0, nil, err
	}
	var resolved *int64
	if limit.Valid {
		value := limit.Int64
		resolved = &value
	}
	return true, enabled.Int64, resolved, nil
}

// monthUsage is how many requests the account already made this UTC month.
func (s *Service) monthUsage(ctx context.Context, tx *sql.Tx, email, month string) (int64, error) {
	var used int64
	err := tx.QueryRowContext(ctx,
		"SELECT requests FROM ai_monthly_usage WHERE owner = ? AND month = ?", email, month).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return used, nil
}

// refusal decides whether the request may not run. Every signed-in member —
// user or guest — draws on the same per-account monthly quota. An anonymous
// share request is already charged against the link at this point, so it skips
// the account quota. A missing API key refuses first, before identity: charging
// an anonymous question against the link and then failing on the key would
// burn the link's free allowance for nothing (review 低風險 #8).
func (s *Service) refusal(c *Context, provider Provider, found bool, enabled int64, limit *int64, used int64) *admin.Error {
	switch {
	case provider.APIKey == "":
		return admin.New(503, "AI 服務尚未設定金鑰，或服務／金鑰已停用。")
	case c.Anonymous:
		return nil
	case found && enabled == 0 && access.Role(c.Owner) == "":
		return admin.New(403, "此帳號已停用，無法使用 AI 服務。")
	case found && limit != nil && used >= *limit:
		return admin.New(429, "已達本月 AI 請求配額，請聯絡管理員或等待下個月（UTC）重置。")
	}
	return nil
}

// charge records what the request costs before it is sent. The question-level
// entries (share claim, anonymous spend, monthly quota) run only for the first
// attempt of a logical call; per-attempt costs and key attribution run for
// every attempt, so a 備援 that actually answers is billed on its own.
func (s *Service) charge(ctx context.Context, tx *sql.Tx, c *Context, provider Provider, kind, billed, month, usageID, now string, epoch int64, chargeQuestion bool) error {
	if chargeQuestion && c.ShareID != "" {
		scope := "personal"
		if c.Anonymous {
			scope = "anonymous"
		}
		fresh, err := s.Share.Claim(ctx, tx, c.ShareID, c.RequestHash, scope, billed, month, usageID, epoch)
		if err != nil {
			return err
		}
		if !fresh {
			return &share.Error{Status: share.StatusConflict, Message: "這個問題已送出，請勿重複送出；請稍候取得結果。"}
		}
		if c.Anonymous {
			if err := share.SpendAnonymous(ctx, tx, c.ShareID); err != nil {
				return err
			}
		}
	}
	if s.Costs != nil {
		if err := s.Costs.Reserve(ctx, tx, usageID, billed, month, provider.ServiceIDFor(kind), provider.Model); err != nil {
			return err
		}
	}
	if chargeQuestion && !c.Anonymous {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO ai_monthly_usage(owner, month, requests) VALUES (?, ?, 1) "+
				"ON CONFLICT(owner, month) DO UPDATE SET requests = ai_monthly_usage.requests + 1", c.Owner, month); err != nil {
			return err
		}
	}
	if key := provider.keyID(); key != "" {
		if _, err := tx.ExecContext(ctx, "UPDATE ai_keys SET last_used_at = ? WHERE id = ?", now, key); err != nil {
			return err
		}
	}
	return nil
}

// Call runs one inference inside a charged, recorded request. It replaces the
// Python try/finally: the deferred settle writes the outcome even when the
// callback fails, and the callback's own error is returned unchanged.
func (s *Service) Call(ctx context.Context, c *Context, provider Provider, kind string, callback func() (any, error)) (result any, failure error) {
	return s.call(ctx, c, provider, kind, true, callback)
}

// CallFollowUp runs one follow-up attempt of an already-charged logical call —
// a retry against a 備援 service after the primary failed, or the shortened
// prompt retry. The attempt is recorded on its own (per-provider attribution,
// tokens, outcome, costs), but the question's share claim, anonymous spend and
// monthly quota were charged by the first attempt and must never be charged
// twice.
func (s *Service) CallFollowUp(ctx context.Context, c *Context, provider Provider, kind string, callback func() (any, error)) (result any, failure error) {
	return s.call(ctx, c, provider, kind, false, callback)
}

func (s *Service) call(ctx context.Context, c *Context, provider Provider, kind string, chargeQuestion bool, callback func() (any, error)) (result any, failure error) {
	if c == nil {
		return callback()
	}
	usageID, err := s.reserve(ctx, c, provider, kind, chargeQuestion)
	if err != nil {
		return nil, err
	}
	c.ClearLast()
	tracker := &Tracker{}
	started := time.Now()
	defer func() {
		// A panic skips token capture but must not leave the row running.
		// The settle runs on a detached, bounded context: when the browser
		// disconnects mid-answer the request context is already cancelled,
		// and settling with it would strand the row in "running" until the
		// stale-row repair — the outcome is known either way, so it is
		// written regardless.
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
		defer cancel()
		s.settle(settleCtx, c, provider, kind, usageID, tracker, time.Since(started), failure)
	}()
	result, failure = callback()
	// Some providers charge for a decoded response even if they refuse to
	// return an answer. Keep the usage alongside the failed outcome.
	if result != nil {
		tracker.Capture(result)
	}
	return result, failure
}

// staleUsageAge bounds RepairStale: rows younger than this may still belong to
// a live request on another process, so only long-running rows are declared
// dead.
const staleUsageAge = time.Hour

// settleTimeout bounds the detached settle context in call: long enough for
// the cost ledger plus the row update on a loaded database, short enough
// that a wedged database cannot hold the request goroutine.
const settleTimeout = 10 * time.Second

// RepairStale closes usage rows a crash left "running" for ever. settle can no
// longer finish them after the process died mid-request. Safe to run at
// startup and periodically: the age guard keeps live requests untouched.
func (s *Service) RepairStale(ctx context.Context) error {
	cutoff := store.FormatTimestamp(time.Now().UTC().Add(-staleUsageAge))
	if _, err := s.DB.ExecContext(ctx,
		"UPDATE ai_usage SET status = 'error', error = ?, finished_at = ? "+
			"WHERE status = 'running' AND finished_at IS NULL AND created_at < ?",
		"服務中斷，請求結果未記錄。", s.Now(), cutoff); err != nil {
		log.Printf("AI 用量修復失敗：%v", store.Redact(err.Error()))
		return err
	}
	return nil
}

// settle writes the tokens, outcome and duration the callback produced. Every
// step is best effort: telemetry must never replace the result the caller
// already has.
func (s *Service) settle(ctx context.Context, c *Context, provider Provider, kind, usageID string, tracker *Tracker, elapsed time.Duration, failure error) {
	input, output := tracker.tokens()
	c.lastUsage = tracker.details()
	c.lastMetadata = map[string]any{
		"usage_id":   usageID,
		"provider":   provider.DisplayName(kind),
		"service_id": provider.ServiceIDFor(kind),
		"model":      provider.Model,
	}
	message := ""
	if failure != nil {
		message = SafeError(failure)
	}
	status := "success"
	if failure != nil {
		status = "error"
	}
	millis := int64(elapsed / time.Millisecond)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("AI 用量紀錄失敗：%v", store.Redact(err.Error()))
		return
	}
	defer func() { _ = tx.Rollback() }()
	if s.Costs != nil {
		// Best effort like every step here — but never half-applied: wrap the
		// cost ledger in a savepoint so a failure part-way cannot commit the
		// ledger state without its monthly aggregate (審查 C). The usage
		// outcome below still lands either way.
		if _, saveErr := tx.ExecContext(ctx, "SAVEPOINT settle_costs"); saveErr == nil {
			if err := s.Costs.Finalize(ctx, tx, usageID, input, output); err != nil {
				_, _ = tx.ExecContext(ctx, "ROLLBACK TO settle_costs")
				log.Printf("AI 成本結算失敗：%v", store.Redact(err.Error()))
			}
			_, _ = tx.ExecContext(ctx, "RELEASE settle_costs")
		}
	}
	result, err := tx.ExecContext(ctx,
		"UPDATE ai_usage SET status = ?, duration_ms = ?, input_tokens = ?, output_tokens = ?, "+
			"error = ?, finished_at = ? WHERE id = ?",
		status, millis, input, output, message, s.Now(), usageID)
	if err != nil {
		log.Printf("AI 用量紀錄失敗：%v", store.Redact(err.Error()))
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		log.Printf("AI 用量紀錄失敗：%v", store.Redact(err.Error()))
		return
	}
	if affected == 0 {
		// The usage row was pruned by retention; the activity row survives it.
		if _, err := tx.ExecContext(ctx,
			"UPDATE ai_activity SET status = ?, duration_ms = ?, input_tokens = ?, output_tokens = ?, "+
				"updated_at = ? WHERE id = ?",
			status, millis, input, output, s.Now(), usageID); err != nil {
			log.Printf("AI 用量紀錄失敗：%v", store.Redact(err.Error()))
			return
		}
	}
	if failure != nil && s.RecordError != nil {
		if _, err := s.RecordError(ctx, tx, "ai", message, admin.ServiceError{
			Owner:     c.Owner,
			Operation: c.Operation,
			ServiceID: provider.ServiceIDFor(kind),
			JobID:     c.JobID,
			VideoID:   c.VideoID,
		}); err != nil {
			log.Printf("AI 錯誤紀錄失敗：%v", store.Redact(err.Error()))
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("AI 用量紀錄失敗：%v", store.Redact(err.Error()))
	}
}

// monthOf is the UTC month a request is charged to, so quotas reset at the
// same instant in every timezone.
func monthOf(now string) string {
	if len(now) < 7 {
		return now
	}
	return now[:7]
}
