package account

import (
	"context"
	"database/sql"

	"github.com/es94111/vidora/internal/store"
)

// Audit records one administrative action. Detail passes through store.Redact
// first, exactly like vidora.admin._audit: an audit row must never become the
// place a share token or a signed cookie survives.
func Audit(ctx context.Context, tx *sql.Tx, actor, action, target, detail string) error {
	identifier := NewAuditID()
	// 截斷以 rune 計（truncateRunes）：byte 切片會把多位元組字元切成非法 UTF-8。
	target = truncateRunes(target, 320)
	redacted := truncateRunes(store.Redact(detail), 2000)
	_, err := tx.ExecContext(ctx,
		"INSERT INTO admin_audit(id, actor, action, target, detail, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		identifier, actor, action, target, redacted, store.Now())
	return err
}
