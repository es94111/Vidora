// Package share ports vidora/sharing.py and vidora/share_ai.py: revocable,
// video-scoped guest links that are deliberately separate from application
// login sessions.
//
// The Python module is the contract. Every user-facing message below is copied
// verbatim, because the frontend and the tests both match on it, and the status
// codes drive the same HTTP responses as the Flask handlers.
package share

import (
	"errors"
	"fmt"
)

// Status codes reused by the HTTP layer. They are the ones vidora/sharing.py
// raises through ShareError, nothing more.
const (
	StatusBadRequest   = 400
	StatusUnauthorized = 401
	StatusForbidden    = 403
	StatusNotFound     = 404
	StatusConflict     = 409
	StatusGone         = 410
	StatusTooMany      = 429
	StatusUnavailable  = 503
)

// Error is a ShareError: an HTTP status plus the message shown to the caller.
// It never wraps an internal error, so handlers can render it directly.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// newError builds a ShareError the way Python's ShareError(status, message) does.
func newError(status int, message string) *Error {
	return &Error{Status: status, Message: message}
}

func errorf(status int, format string, args ...any) *Error {
	return &Error{Status: status, Message: fmt.Sprintf(format, args...)}
}

// NewError builds a ShareError for callers outside this package that need to
// answer with a share-style status and message.
func NewError(status int, message string) *Error {
	return newError(status, message)
}

// StatusOf unwraps err into its status and message. A non-ShareError reports
// status 0, which tells the HTTP layer to answer 500 without leaking details.
func StatusOf(err error) (int, string) {
	var failure *Error
	if errors.As(err, &failure) {
		return failure.Status, failure.Message
	}
	return 0, ""
}

var errDisabled = newError(StatusUnavailable,
	"對外分享需要先設定完整的 Google 登入，才能確保訪客僅有觀看權限。")

var errSessionRequired = newError(StatusUnauthorized, "請先通過分享驗證以觀看影片。")

var errViewInvalid = newError(StatusUnauthorized, "觀看授權已到期或分享設定已變更，請重新開啟分享連結。")

var errLinkUnavailable = newError(StatusGone, "這個分享連結已無法使用。")
