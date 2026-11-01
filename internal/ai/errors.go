package ai

import "fmt"

// PlainError is a failure the operator can be shown as-is. It stands in for the
// RuntimeError the Python service raised on the same paths.
type PlainError struct {
	Message string
	// Status is the provider's HTTP status when the failure came from a
	// response rather than from the network; 0 means no response arrived.
	Status int
}

func (e *PlainError) Error() string { return e.Message }

// HTTPStatus lets the usage recorder describe the failure without quoting the
// response, which routinely carries user content.
func (e *PlainError) HTTPStatus() int { return e.Status }

func runtimeErrorf(format string, args ...any) error {
	return &PlainError{Message: fmt.Sprintf(format, args...)}
}

// TranslationFormatError reports a translation reply that did not cover every
// subtitle; Detail carries the evidence an operator needs to see why.
type TranslationFormatError struct {
	Message string
	Detail  string
}

func (e *TranslationFormatError) Error() string { return e.Message }

// TranscriptCorrectionFormatError reports a correction reply that did not
// cover every cue; Detail carries the evidence.
type TranscriptCorrectionFormatError struct {
	Message string
	Detail  string
}

func (e *TranscriptCorrectionFormatError) Error() string { return e.Message }
