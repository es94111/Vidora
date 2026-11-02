package admin

import (
	"context"
	"fmt"

	"github.com/es94111/vidora/internal/account"
)

// MembershipSettings returns the global product-membership policy. Only a full
// administrator may read it.
func (s *Service) MembershipSettings(ctx context.Context, actor string) (map[string]any, error) {
	if !account.IsFullAdmin(ctx, s.Store, actor) {
		return nil, New(403, "只有完整管理員可以檢視會員政策。")
	}
	policy, err := account.Settings(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	return membershipView(policy), nil
}

// SaveMembershipSettings validates a complete policy patch, persists it and
// writes the audit row. The Python route accepts POST only.
func (s *Service) SaveMembershipSettings(ctx context.Context, actor string, payload map[string]any) (map[string]any, error) {
	if !account.IsFullAdmin(ctx, s.Store, actor) {
		return nil, New(403, "只有完整管理員可以變更會員政策。")
	}
	if payload == nil || len(payload) != 1 {
		return nil, New(400, "會員政策格式不正確。")
	}
	rawOpen, present := payload["registration_open"]
	if !present {
		return nil, New(400, "會員政策格式不正確。")
	}
	open, ok := rawOpen.(bool)
	if !ok {
		return nil, New(400, "註冊狀態必須是布林值。")
	}
	now := s.Store.Timestamp()
	transaction, err := s.Store.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer transaction.Rollback()
	if _, err := transaction.ExecContext(ctx,
		"UPDATE membership_settings SET registration_open = ?, updated_at = ? WHERE id = 1",
		booleanInt(open), now); err != nil {
		return nil, err
	}
	detail := fmt.Sprintf("registration_open=%d", booleanInt(open))
	if err := Audit(ctx, transaction, actor, "membership.settings.update", "global", detail); err != nil {
		return nil, err
	}
	if err := transaction.Commit(); err != nil {
		return nil, err
	}
	policy, err := account.Settings(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	return membershipView(policy), nil
}

func membershipView(policy account.Policy) map[string]any {
	return map[string]any{"registration_open": policy.RegistrationOpen}
}

func booleanInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
