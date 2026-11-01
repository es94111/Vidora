package ai

import "fmt"

// PlainError is a failure the operator can be shown as-is. It stands in for the
// RuntimeError the Python service raised on the same paths.
type PlainError struct {
	Message string
}

func (e *PlainError) Error() string { return e.Message }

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
