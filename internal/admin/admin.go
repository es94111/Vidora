// Package admin ports the operator-facing server (vidora/admin.py), starting
// with the pieces the encrypted-archive port needs: the error type every
// handler propagates verbatim and the audit trail that records who did what.
package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/es94111/vidora/internal/store"
)

// Error is an operator-visible failure carrying the HTTP status the API layer
// must return. Handlers return it unchanged; anything else becomes a 500.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// StatusCode exposes the carried HTTP status through the error interface, so
// API layers can map refusals (403/429/…) onto real response codes instead of
// treating every failure as 502.
func (e *Error) StatusCode() int { return e.Status }

// New builds an Error with a fixed status and message.
func New(status int, message string) *Error {
	return &Error{Status: status, Message: message}
}

// Errorf builds an Error with a formatted message.
func Errorf(status int, format string, args ...any) *Error {
	return &Error{Status: status, Message: fmt.Sprintf(format, args...)}
}

// StatusOf reports the HTTP status an error carries, defaulting to 500.
func StatusOf(err error) int {
	var target *Error
	if errors.As(err, &target) {
		return target.Status
	}
	return 500
}

// Execer is the subset of *sql.DB and *sql.Tx the audit trail needs, so a
// caller inside a transaction writes on the connection it already holds.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// auditTargetLimit matches the admin_audit target column's practical bound.
const auditTargetLimit = 320

// auditDetailLimit matches the admin_audit detail column's practical bound.
const auditDetailLimit = 2000

// Audit appends one operator action to the audit trail. Redaction happens
// before truncation so a secret near the cut still cannot survive.
func Audit(ctx context.Context, exec Execer, actor, action, target, detail string) error {
	if len(target) > auditTargetLimit {
		target = target[:auditTargetLimit]
	}
	redacted := store.Redact(detail)
	if len(redacted) > auditDetailLimit {
		redacted = redacted[:auditDetailLimit]
	}
	_, err := exec.ExecContext(ctx,
		"INSERT INTO admin_audit(id, actor, action, target, detail, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		store.NewUUID(), actor, action, target, redacted, store.Now())
	return err
}
