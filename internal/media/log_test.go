package media

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/logging"
)

// logCapture records "level:message" lines for assertions.
type logCapture struct {
	mu    sync.Mutex
	lines []string
}

func (c *logCapture) sink() logging.Sink {
	return func(level logging.Level, format string, args ...any) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.lines = append(c.lines, string(level)+":"+fmt.Sprintf(format, args...))
	}
}

func (c *logCapture) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.lines...)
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
	capture := &logCapture{}
	cache.Logf = capture.sink()

	if status := cache.Describe("video-1/a.mp4", 1, true); status.State != StatePreparing {
		t.Fatalf("status = %+v", status)
	}
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, false)
	})
	if settled.State != StateFailed {
		t.Fatalf("settled = %+v", settled)
	}

	logged := capture.snapshot()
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

// A failed remux is a handled path (the encode falls back to a full
// transcode): it must log one Warn, never an error-level line, when the
// fallback then succeeds.
func TestPlaybackRemuxFallbackLogsWarnNotError(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	// Fail only the remux attempt ("-c:v copy"); the full-transcode fallback
	// falls through to scriptedEncoder's artifact write and succeeds.
	binary, _ := scriptedEncoder(t,
		"if printf '%s' \"$*\" | grep -q -- '-c:v copy'; then echo 'ffmpeg: moov atom not found' >&2; exit 1; fi")
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	// A probed H.264/AAC source plans a remux ("-c:v copy"); the fallback runs
	// without it and succeeds.
	stubProbe(cache, SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p", AudioCodec: "aac"}, nil)
	capture := &logCapture{}
	cache.Logf = capture.sink()

	if status := cache.Describe("video-1/a.mp4", 1, true); status.State != StatePreparing {
		t.Fatalf("status = %+v", status)
	}
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, false)
	})
	if settled.State != StateReady {
		t.Fatalf("settled = %+v", settled)
	}

	logged := capture.snapshot()
	warned := false
	for _, line := range logged {
		if strings.HasPrefix(line, "error:") {
			t.Fatalf("handled remux fallback logged at error level: %q", line)
		}
		if strings.HasPrefix(line, "warn:") && strings.Contains(line, "完整轉檔") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("no warn line for the remux fallback: %v", logged)
	}
}
