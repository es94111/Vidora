package media

import (
	"log"
	"strings"
	"sync"
)

// Tool-output capture limits: a failing ffmpeg run may chatter at length, so
// only the tail — where tools print the final error — reaches the process log.
const (
	logCaptureBytes = 8 << 10
	logTailRunes    = 500
)

// tailBuffer keeps only the last limit bytes written to it, so a chatty tool
// cannot grow the capture without bound while its final error lines survive.
// The exec package copies each stream in one goroutine, so writes are already
// serialized; the mutex also makes tail safe alongside a still-running copy.
type tailBuffer struct {
	mu    sync.Mutex
	data  []byte
	limit int
}

func newTailBuffer(limit int) *tailBuffer { return &tailBuffer{limit: limit} }

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if excess := len(b.data) - b.limit; excess > 0 {
		b.data = append(b.data[:0], b.data[excess:]...)
	}
	return len(p), nil
}

// tail returns the last limit runes of the capture, trimmed for one log line.
func (b *tailBuffer) tail(limit int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return tailRunes(strings.TrimSpace(string(b.data)), limit)
}

// tailRunes returns the last limit characters of value; longer output keeps
// its tail, where tools print the final error.
func tailRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[len(runes)-limit:])
}

// logTool forwards an operator-facing diagnostic to the process log with its
// level ("info" / "warn" / "error"), falling back to the standard logger when
// no sink is wired. Tool output tails are operator-facing only; they never
// enter user-visible error text.
func logTool(sink func(level, format string, args ...any), level, format string, args ...any) {
	if sink == nil {
		log.Printf(format, args...)
		return
	}
	sink(level, format, args...)
}
