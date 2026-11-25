package media

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// tailBuffer keeps only the last bytes written to it, so a chatty tool cannot
// grow the capture without bound while its final error lines survive.
func TestTailBufferKeepsOnlyTheTail(t *testing.T) {
	buffer := newTailBuffer(8)
	if _, err := buffer.Write([]byte("0123456789")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := buffer.tail(100); got != "23456789" {
		t.Fatalf("tail = %q, want %q", got, "23456789")
	}
}

func TestTailRunesTruncatesFromTheFront(t *testing.T) {
	if got := tailRunes("abcdefgh", 3); got != "fgh" {
		t.Fatalf("tailRunes = %q, want %q", got, "fgh")
	}
	if got := tailRunes("abc", 10); got != "abc" {
		t.Fatalf("tailRunes short = %q, want %q", got, "abc")
	}
	if got := tailRunes("中文測試", 2); got != "測試" {
		t.Fatalf("tailRunes runes = %q, want %q", got, "測試")
	}
}

// A failing encode must surface ffmpeg's stderr tail in the process log while
// the user-visible failure keeps its fixed wording.
func TestPlaybackLogsFFmpegStderrTailOnFailure(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	directory := t.TempDir()
	encoder := filepath.Join(directory, "ffmpeg")
	script := "#!/bin/sh\necho 'ffmpeg: Invalid data found when processing input' >&2\nexit 1\n"
	if err := os.WriteFile(encoder, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake encoder: %v", err)
	}
	cache.SetFFmpeg(func() (string, error) { return encoder, nil })
	stubProbe(cache, SourceInfo{}, errors.New("no ffprobe"))
	var mu sync.Mutex
	logged := []string{}
	cache.Logf = func(level, format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, level+":"+fmt.Sprintf(format, args...))
	}

	if status := cache.Describe("video-1/a.mp4", 1, true); status.State != StatePreparing {
		t.Fatalf("status = %+v", status)
	}
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, false)
	})
	if settled.State != StateFailed {
		t.Fatalf("settled = %+v", settled)
	}

	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, line := range logged {
		if strings.Contains(line, "Invalid data found") {
			found = true
			if !strings.HasPrefix(line, "error:") {
				t.Fatalf("failure tail should log at error level: %q", line)
			}
		}
	}
	if !found {
		t.Fatalf("no log carries the ffmpeg stderr tail: %v", logged)
	}
	// Tool output is operator-facing only: the recorded failure code that
	// Describe returns must not grow the raw tool output.
	if settled.Error != "" && strings.Contains(settled.Error, "Invalid data found") {
		t.Fatalf("ffmpeg stderr leaked into the user-visible failure: %q", settled.Error)
	}
}

// logTool forwards the level and formatted message to the sink.
func TestLogToolForwardsLevelAndFormat(t *testing.T) {
	gotLevel, gotMessage := "", ""
	logTool(func(level, format string, args ...any) {
		gotLevel, gotMessage = level, fmt.Sprintf(format, args...)
	}, "warn", "工具 %s 失敗", "ffmpeg")
	if gotLevel != "warn" {
		t.Fatalf("level = %q, want warn", gotLevel)
	}
	if !strings.Contains(gotMessage, "ffmpeg") {
		t.Fatalf("message = %q, want it to name ffmpeg", gotMessage)
	}
}
