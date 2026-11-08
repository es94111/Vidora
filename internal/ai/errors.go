package ai

import (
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
