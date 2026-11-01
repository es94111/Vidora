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
	if len(target) > 320 {
		target = target[:320]
	}
	redacted := store.Redact(detail)
	if len(redacted) > 2000 {
		redacted = redacted[:2000]
	}
	_, err := tx.ExecContext(ctx,
		"INSERT INTO admin_audit(id, actor, action, target, detail, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		identifier, actor, action, target, redacted, store.Now())
	return err
}
