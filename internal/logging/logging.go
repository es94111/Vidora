// Package logging holds the shared operator-log plumbing: one levelled sink
// type for every internal package that reports diagnostics, its slog adapter,
// and the bounded tail capture used for external tool output. Everything here
// is process-log only — user-visible text never flows through these sinks.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// Level names a process-log severity. The values match the job-event levels.
type Level string

const (
	LevelInfo  Level = "info"
	LevelWarn  Level = "warn"
	LevelError Level = "error"
)

// Sink receives one operator-facing diagnostic: a level, a format and its
// arguments. It is the levelled logging seam for media caches, the job pool
// and the web server. (downloader.Fetcher keeps a deliberately level-less
// failure-only Logf per its own contract: extractor runs only log failures.)
type Sink func(level Level, format string, args ...any)

// Forward adapts a slog logger to a Sink and keeps the logger's redaction.
func Forward(logger *slog.Logger) Sink {
	return func(level Level, format string, args ...any) {
		message := fmt.Sprintf(format, args...)
		switch level {
		case LevelError:
			logger.Error(message)
		case LevelWarn:
			logger.Warn(message)
		default:
			logger.Info(message)
		}
	}
}

// Emit sends one diagnostic to the sink. A nil sink logs nothing: logging is
// opt-in for every caller with an optional sink.
func Emit(sink Sink, level Level, format string, args ...any) {
	if sink == nil {
		return
	}
	sink(level, format, args...)
}

// TailNote renders a tool-output tail as one log-line suffix: "：tail", or a
// fixed marker when the tool produced nothing.
func TailNote(tail string) string {
	if tail == "" {
		return "（無工具輸出）"
	}
	return "：" + tail
}

// TailRunes returns the last limit characters of value; longer output keeps
// its tail, where tools print the final error.
func TailRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[len(runes)-limit:])
}

// RedactWriter wraps w so every Write is masked through the given redactor.
// The standard log package writes through it (panic recoveries, signal-handler
// notes), keeping the "every string is redacted" promise for non-slog paths.
func RedactWriter(w io.Writer, redact func(string) string) io.Writer {
	return &redactWriter{w: w, redact: redact}
}

type redactWriter struct {
	w      io.Writer
	redact func(string) string
}

func (r *redactWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(r.w, r.redact(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Tool-output capture policy shared by every external tool: keep at most
// MaxCaptureBytes of output, and put at most MaxTailRunes of its tail in one
// log line.
const (
	MaxCaptureBytes = 8 << 10
	MaxTailRunes    = 500
)

// TailBuffer keeps only the last limit bytes written to it, so a chatty tool
// cannot grow the capture without bound while its final error lines survive.
// One buffer can take both tool streams: when Stdout and Stderr are the same
// writer, the exec package serializes Write calls, and callers read the tail
// only after Wait/Run has joined the copiers.
type TailBuffer struct {
	data  []byte
	limit int
}

// NewTailBuffer builds a capture that keeps at most limit bytes.
func NewTailBuffer(limit int) *TailBuffer { return &TailBuffer{limit: limit} }

func (b *TailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if excess := len(b.data) - b.limit; excess > 0 {
		b.data = append(b.data[:0], b.data[excess:]...)
	}
	return len(p), nil
}

// Tail returns the last limit runes of the capture, trimmed for one log line.
func (b *TailBuffer) Tail(limit int) string {
	return TailRunes(strings.TrimSpace(string(b.data)), limit)
}
