package share

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/account"
)

// AI counting scopes. A logged-in viewer is charged against their own monthly
// allowance and never falls back to the anonymous pool.
const (
	ScopeAnonymous = "anonymous"
	ScopePersonal  = "personal"
	// MaximumAnonymousLimit caps the cumulative anonymous allowance per link.
	MaximumAnonymousLimit = 1_000_000
)

var aiScopes = map[string]bool{ScopeAnonymous: true, ScopePersonal: true}

// AISettings is the owner-controlled Ask AI policy for one link.
type AISettings struct {
	AllowAI        bool
	AnonymousLimit *int64
}

// Policy is what the owner sees about a link's AI state.
type Policy struct {
	AllowAI        bool
	AnonymousLimit *int64
	AnonymousUsed  int64
	Revision       int64
}

// Remaining is the allowance a viewer can still spend, clamped at zero.
func (p Policy) Remaining() *int64 {
	if p.AnonymousLimit == nil {
		return nil
	}
	remaining := *p.AnonymousLimit - p.AnonymousUsed
	if remaining < 0 {
		remaining = 0
	}
	return &remaining
}

// ViewerPayload is what a guest may know: whether Ask AI is open and how much
// anonymous allowance is left.
func (p Policy) ViewerPayload() map[string]any {
	return map[string]any{
		"enabled": p.AllowAI,
		"anonymous": map[string]any{
			"configured": p.AnonymousLimit != nil,
			"limit":      nullableInt(p.AnonymousLimit),
			"remaining":  p.Remaining(),
		},
		"revision": p.Revision,
	}
}

// normaliseAI merges a payload's AI fields without inventing a default for the
// limit: absent keeps the stored value, null clears it.
func normaliseAI(payload map[string]any) AISettings {
	return mergeAI(payload, AISettings{})
}

func mergeAI(payload map[string]any, base AISettings) AISettings {
	result := base
	if raw, present := payload["allow_ai"]; present {
		if typed, ok := raw.(bool); ok {
			result.AllowAI = typed
		} else {
			// The caller validates; a wrong type keeps the stored policy so a bad
			// value can never widen access.
			result.AllowAI = base.AllowAI
		}
	}
	if raw, present := payload["ai_anonymous_limit"]; present {
		if raw == nil {
			result.AnonymousLimit = nil
		} else if value, ok := anonymousLimit(raw); ok {
			result.AnonymousLimit = &value
		} else {
			result.AnonymousLimit = base.AnonymousLimit
		}
	}
	return result
}

// ValidateAIPayload reports the user-facing error for a malformed AI request.
func ValidateAIPayload(payload map[string]any) error {
	if raw, present := payload["allow_ai"]; present {
		if _, ok := raw.(bool); !ok {
			return newError(StatusBadRequest, "allow_ai 必須是布林值。")
		}
	}
	if raw, present := payload["ai_anonymous_limit"]; present && raw != nil {
		if _, ok := anonymousLimit(raw); !ok {
			return newError(StatusBadRequest, "匿名 AI 上限需為 0–1000000 的整數，或留空表示不開放匿名使用。")
		}
	}
	return nil
}

func anonymousLimit(value any) (int64, bool) {
	parsed, ok := integer(value)
	if !ok || parsed < 0 || parsed > MaximumAnonymousLimit {
		return 0, false
	}
	return parsed, true
}

// PolicyFor reads one link's AI state.
func (s *Service) PolicyFor(ctx context.Context, shareID string) (Policy, error) {
	entry, found, err := queryOne(ctx, s.store.DB(),
		"SELECT allow_ai, ai_anonymous_limit, ai_anonymous_used, ai_revision FROM video_shares WHERE id = ?",
		shareID)
	if err != nil {
		return Policy{}, err
	}
	if !found {
		return Policy{}, newError(StatusNotFound, "找不到這個分享連結。")
	}
	return policyFrom(entry), nil
}

func policyFrom(entry row) Policy {
	return Policy{
		AllowAI:        boolOf(entry["allow_ai"]),
		AnonymousLimit: intPtr(entry["ai_anonymous_limit"]),
		AnonymousUsed:  intOf(entry["ai_anonymous_used"]),
		Revision:       intOf(entry["ai_revision"]),
	}
}

// UpdateAI changes the AI policy with an optional revision check, and audits the
// change in the same transaction.
func (s *Service) UpdateAI(ctx context.Context, scope Scope, shareID, owner string, payload map[string]any) (map[string]any, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	if payload == nil {
		return nil, newError(StatusBadRequest, "分享 AI 設定格式不正確。")
	}
	if err := ValidateAIPayload(payload); err != nil {
		return nil, err
	}
	var result Policy
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		entry, found, err := queryOne(ctx, tx,
			"SELECT owner, revoked_at, allow_ai, ai_anonymous_limit, ai_anonymous_used, ai_revision "+
				"FROM video_shares WHERE id = ? AND "+scope.subject()+" = ? AND owner = ?",
			shareID, scope.value(), owner)
		if err != nil {
			return err
		}
		if !found {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		if entry["revoked_at"] != nil {
			return newError(StatusGone, "這個分享連結已取消。")
		}
		if raw, present := payload["expected_revision"]; present && raw != nil {
			expected, ok := integer(raw)
			if !ok || expected != intOf(entry["ai_revision"]) {
				return newError(StatusConflict, "分享 AI 設定已變更，請重新整理後再儲存。")
			}
		}
		merged := mergeAI(payload, AISettings{
			AllowAI:        boolOf(entry["allow_ai"]),
			AnonymousLimit: intPtr(entry["ai_anonymous_limit"]),
		})
		if _, err := tx.ExecContext(ctx,
			"UPDATE video_shares SET allow_ai = ?, ai_anonymous_limit = ?, ai_revision = ai_revision + 1 "+
				"WHERE id = ?", boolInt(merged.AllowAI), nullableInt(merged.AnonymousLimit), shareID); err != nil {
			return err
		}
		if err := account.Audit(ctx, tx, owner, "share.ai.policy", shareID,
			"allow_ai="+boolText(merged.AllowAI)+"; ai_anonymous_limit="+limitText(merged.AnonymousLimit)); err != nil {
			return err
		}
		updated, found, err := queryOne(ctx, tx,
			"SELECT allow_ai, ai_anonymous_limit, ai_anonymous_used, ai_revision FROM video_shares WHERE id = ?",
			shareID)
		if err != nil {
			return err
		}
		if !found {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		result = policyFrom(updated)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return aiPolicyPayload(result), nil
}

func aiPolicyPayload(policy Policy) map[string]any {
	return map[string]any{
		"allow_ai":               policy.AllowAI,
		"ai_anonymous_limit":     nullableInt(policy.AnonymousLimit),
		"ai_anonymous_used":      policy.AnonymousUsed,
		"ai_anonymous_remaining": nullableInt(policy.Remaining()),
		"ai_revision":            policy.Revision,
	}
}

func boolText(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func limitText(value *int64) string {
	if value == nil {
		return "None"
	}
	return itoa(*value)
}

// RequireOpen re-reads the live policy inside the charging transaction. An
// admitted question can finish even when it used the last anonymous slot.
func (s *Service) RequireOpen(ctx context.Context, tx *sql.Tx, shareID string, now int64, anonymous, alreadyCharged bool) error {
	entry, found, err := queryOne(ctx, tx,
		"SELECT owner, allow_ai, ai_anonymous_limit, ai_anonymous_used, revoked_at, expires_at "+
			"FROM video_shares WHERE id = ?", shareID)
	if err != nil {
		return err
	}
	if !found {
		return newError(StatusNotFound, "找不到這個分享連結。")
	}
	if entry["revoked_at"] != nil {
		return newError(StatusGone, "這個分享連結已取消。")
	}
	if entry["expires_at"] != nil && intOf(entry["expires_at"]) <= now {
		return newError(StatusGone, "這個分享連結已到期。")
	}
	if !boolOf(entry["allow_ai"]) {
		return newError(StatusForbidden, "分享者未開放這個連結使用 AI。")
	}
	if !anonymous {
		return nil
	}
	limit := intPtr(entry["ai_anonymous_limit"])
	if limit == nil || *limit <= 0 {
		return newError(StatusForbidden, "這個分享連結只開放給已登入的觀看者使用 AI。")
	}
	if !alreadyCharged && intOf(entry["ai_anonymous_used"]) >= *limit {
		return newError(StatusTooMany, "這個分享連結的匿名 AI 次數已用完。")
	}
	return nil
}

// CheckSearchAllowance checks the optional search before keyword generation.
// The first model call rechecks and reserves the quota. This check is read-only.
func (s *Service) CheckSearchAllowance(ctx context.Context, shareID, viewer string) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		now := s.now()
		if err := s.RequireOpen(ctx, tx, shareID, now, viewer == "", false); err != nil {
			return err
		}
		if viewer == "" {
			return nil
		}
		// Match the usage ledger: an account without a row has no monthly cap.
		entry, found, err := queryOne(ctx, tx,
			"SELECT u.enabled, u.monthly_limit, COALESCE(m.requests, 0) AS used "+
				"FROM admin_users u LEFT JOIN ai_monthly_usage m ON m.owner = u.email AND m.month = ? "+
				"WHERE u.email = ?", UTCMonth(now), viewer)
		if err != nil || !found {
			return err
		}
		if !boolOf(entry["enabled"]) && access.Role(viewer) == "" {
			return newError(StatusForbidden, "此帳號已停用，無法使用 AI 服務。")
		}
		if limit := intPtr(entry["monthly_limit"]); limit != nil && intOf(entry["used"]) >= *limit {
			return newError(StatusTooMany, "已達本月 AI 請求配額，請聯絡管理員或等待下個月（UTC）重置。")
		}
		return nil
	})
}

// Claim records one logical question exactly once, so a resent request is never
// charged twice. It reports whether this call created the row.
func (s *Service) Claim(ctx context.Context, tx *sql.Tx, shareID, requestHash, scope, owner, month, usageID string, now int64) (bool, error) {
	if !aiScopes[scope] {
		return false, newError(StatusBadRequest, "分享 AI 計次範圍不正確。")
	}
	result, err := tx.ExecContext(ctx,
		"INSERT INTO share_ai_requests(share_id, request_hash, scope, owner, month, usage_id, created_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING", shareID, requestHash, scope, owner, month, usageID, strconv.FormatInt(now, 10))
	if err != nil {
		return false, err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return inserted > 0, nil
}

// SpendAnonymous charges one anonymous question against the link's lifetime
// allowance.
func SpendAnonymous(ctx context.Context, tx *sql.Tx, shareID string) error {
	_, err := tx.ExecContext(ctx,
		"UPDATE video_shares SET ai_anonymous_used = ai_anonymous_used + 1 WHERE id = ?", shareID)
	return err
}

// Cancel marks one logical question as stopped while its answer is pending.
// It was already charged and is deliberately not refunded.
func Cancel(ctx context.Context, tx *sql.Tx, shareID, requestHash string) (bool, error) {
	result, err := tx.ExecContext(ctx,
		"UPDATE share_ai_requests SET cancelled = 1 WHERE share_id = ? AND request_hash = ? AND NOT EXISTS ("+
			"SELECT 1 FROM share_chat_messages WHERE share_id = ? AND request_hash = ? AND role = 'assistant')",
		shareID, requestHash, shareID, requestHash)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// Cancelled reports whether a logical question was stopped.
func Cancelled(ctx context.Context, db querier, shareID, requestHash string) (bool, error) {
	entry, found, err := queryOne(ctx, db,
		"SELECT cancelled FROM share_ai_requests WHERE share_id = ? AND request_hash = ?", shareID, requestHash)
	if err != nil || !found {
		return false, err
	}
	return boolOf(entry["cancelled"]), nil
}

// UTCMonth is the quota month a request belongs to, so quotas reset at the same
// instant in every timezone.
func UTCMonth(epoch int64) string {
	return time.Unix(epoch, 0).UTC().Format("2006-01")
}
