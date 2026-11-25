package logging

import (
	"fmt"
	"strings"
	"testing"
)

// TailBuffer keeps only the last bytes written to it, so a chatty tool cannot
// grow the capture without bound while its final error lines survive.
func TestTailBufferKeepsOnlyTheTail(t *testing.T) {
	buffer := NewTailBuffer(8)
	if _, err := buffer.Write([]byte("0123456789")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := buffer.Tail(100); got != "23456789" {
		t.Fatalf("tail = %q, want %q", got, "23456789")
	}
}

func TestTailRunesTruncatesFromTheFront(t *testing.T) {
	if got := TailRunes("abcdefgh", 3); got != "fgh" {
		t.Fatalf("TailRunes = %q, want %q", got, "fgh")
	}
	if got := TailRunes("abc", 10); got != "abc" {
		t.Fatalf("TailRunes short = %q, want %q", got, "abc")
	}
	if got := TailRunes("中文測試", 2); got != "測試" {
		t.Fatalf("TailRunes runes = %q, want %q", got, "測試")
	}
}

func TestTailNoteMarksMissingOutput(t *testing.T) {
	if got := TailNote(""); got != "（無工具輸出）" {
		t.Fatalf("TailNote empty = %q", got)
	}
	if got := TailNote("boom"); got != "：boom" {
		t.Fatalf("TailNote = %q", got)
	}
}

// Emit forwards the level and formatted message to the sink.
func TestEmitForwardsLevelAndFormat(t *testing.T) {
	gotLevel, gotMessage := Level(""), ""
	Emit(func(level Level, format string, args ...any) {
		gotLevel, gotMessage = level, fmt.Sprintf(format, args...)
	}, LevelWarn, "工具 %s 失敗", "ffmpeg")
	if gotLevel != LevelWarn {
		t.Fatalf("level = %q, want %q", gotLevel, LevelWarn)
	}
	if !strings.Contains(gotMessage, "ffmpeg") {
		t.Fatalf("message = %q, want it to name ffmpeg", gotMessage)
	}
}
