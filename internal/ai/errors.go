package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// PlainError is a failure the operator can be shown as-is. It stands in for the
// RuntimeError the Python service raised on the same paths.
type PlainError struct {
	Message string
	// Status is the provider's HTTP status when the failure came from a
	// response rather than from the network; 0 means no response arrived.
	Status int
	// Overflow marks a request the provider refused for exceeding its model's
	// window, so a caller may rebuild the prompt shorter and retry. Only the
	// marker travels: the provider's body is never kept.
	Overflow bool
	// RequestSide marks a failure of the request itself — an unreadable clip,
	// a payload that cannot be built — where every service would refuse the
	// same input and a backup must not be tried for it.
	RequestSide bool
	// Info is operator-only diagnostic text surfaced through Detail; it never
	// changes Message.
	Info string
}

func (e *PlainError) Error() string { return e.Message }

// Detail exposes Info to the job log without altering the message shown to
// users.
func (e *PlainError) Detail() string { return e.Info }

// HTTPStatus lets the usage recorder describe the failure without quoting the
// response, which routinely carries user content.
func (e *PlainError) HTTPStatus() int { return e.Status }

func runtimeErrorf(format string, args ...any) error {
	return &PlainError{Message: fmt.Sprintf(format, args...)}
}

// requestErrorf is runtimeErrorf for a failure of the request itself: the same
// input fails on every service, so Failover must not switch over it.
func requestErrorf(format string, args ...any) error {
	return &PlainError{Message: fmt.Sprintf(format, args...), RequestSide: true}
}

// Failover reports whether a failure means the service could not serve the call
// at all, so a configured backup service should be tried instead: no response
// ever arrived (連線失敗、逾時), the key was refused (401／403), the model was
// missing (404), the provider gave up waiting (408), the service throttled
// (429) or the service itself failed (5xx). Request-side refusals — a prompt
// past the model's window and other 4xx answers — do not switch services,
// because the backup would refuse the same request.
func Failover(err error) bool {
	if err == nil || IsContextOverflow(err) {
		return false
	}
	var plain *PlainError
	if !errors.As(err, &plain) {
		return !errors.Is(err, context.Canceled)
	}
	if plain.RequestSide {
		return false
	}
	if plain.Status == 0 {
		return true
	}
	switch plain.Status {
	case 401, 403, 404, 408, 429:
		return true
	}
	return plain.Status >= 500
}

// IsContextOverflow reports a failure that says the request was longer than
// the model's window. Such a request may succeed rebuilt shorter.
func IsContextOverflow(err error) bool {
	if err == nil {
		return false
	}
	var plain *PlainError
	if errors.As(err, &plain) && plain.Overflow {
		return true
	}
	text := strings.ToLower(err.Error())
	for _, marker := range contextOverflowMarkers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// TranslationFormatError reports a translation reply that did not cover every
// subtitle; Detail carries the evidence an operator needs to see why.
type TranslationFormatError struct {
	Message string
	Detail  string
}

func (e *TranslationFormatError) Error() string { return e.Message }

// Evidence returns Detail for the job log. The field keeps the name the
// golden fixtures read, so the accessor needs another one.
func (e *TranslationFormatError) Evidence() string { return e.Detail }

// TranscriptCorrectionFormatError reports a correction reply that did not
// cover every cue; Detail carries the evidence.
type TranscriptCorrectionFormatError struct {
	Message string
	Detail  string
}

func (e *TranscriptCorrectionFormatError) Error() string { return e.Message }

// Evidence returns Detail for the job log. The field keeps the name the
// golden fixtures read, so the accessor needs another one.
func (e *TranscriptCorrectionFormatError) Evidence() string { return e.Detail }
