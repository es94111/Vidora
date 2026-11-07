package archive

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/es94111/vidora/internal/admin"
)

// RestoreBackup is backups.restore_backup: the destructive admin path that
// re-verifies the stored archive before an online restore. Refusals carry the
// exact operator-facing text, and an unexpected failure is recorded as a
// service error before the generic 500 is returned.
func (s *Service) RestoreBackup(ctx context.Context, actor, backupID string, payload map[string]any) (map[string]any, error) {
	// A confirmed destructive restore runs to completion (or journals its
	// rollback) even when the operator's connection drops mid-way: the request
	// context dies with the response, and a half-swapped database whose
	// failure record was also lost is the worst outcome.
	ctx = context.WithoutCancel(ctx)
	if payload == nil {
		return nil, admin.New(400, "要求格式不正確。")
	}
	if confirm, _ := payload["confirm"].(string); confirm != "RESTORE" {
		return nil, admin.New(400, "必須確認還原操作（confirm 必須為 'RESTORE'）。")
	}
	if acknowledge, _ := payload["acknowledge_separate_secrets"].(bool); !acknowledge {
		return nil, admin.New(400, "必須確認已知悉外置金鑰與外部密鑰需求。")
	}
	row, err := s.Registered(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if row.Status != "complete" {
		return nil, admin.New(409, "備份狀態不完整，無法執行還原。")
	}
	path, err := s.ArchivePath(backupID)
	if err != nil {
		return nil, err
	}
	if info, statErr := os.Lstat(path); statErr != nil || !info.Mode().IsRegular() {
		return nil, admin.New(404, "找不到備份封存檔案。")
	}
	digest, err := DigestFile(path)
	if err != nil {
		return nil, err
	}
	if digest != row.SHA256 {
		return nil, admin.New(409, "備份雜湊值不符，檔案可能已損毀。")
	}
	result, err := s.Restore(ctx, path, RestoreOptions{
		Confirmed:                  true,
		AcknowledgeSeparateSecrets: true,
		Online:                     true,
		Actor:                      actor,
	})
	if err != nil {
		var refusal *Refusal
		if errors.As(err, &refusal) {
			return nil, admin.New(400, refusal.Message)
		}
		var typed *admin.Error
		if errors.As(err, &typed) {
			return nil, err
		}
		detail := s.redactRestoreDetail(fmt.Sprintf("%T: %v", err, err))
		if s.ErrorID != nil {
			_, _ = s.ErrorID("restore", detail, actor, "backup.restore")
		}
		return nil, admin.New(500, "線上還原失敗，詳細資料請查看服務錯誤紀錄。")
	}
	return map[string]any{
		"restored":           result.Restored,
		"rollback_directory": result.RollbackDirectory,
		"warning":            result.Warning,
	}, nil
}

// redactRestoreDetail applies the configured credential redactor and the same
// 2000 character cap Python uses before a failure may reach service_errors.
func (s *Service) redactRestoreDetail(detail string) string {
	if s.Redact != nil {
		detail = s.Redact(detail)
	}
	if len(detail) > 2000 {
		detail = detail[:2000]
	}
	return detail
}
