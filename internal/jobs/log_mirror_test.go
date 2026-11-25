package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/logging"
)

type loggedEntry struct {
	level   logging.Level
	message string
}

// logCapture records mirrored log lines for assertions.
type logCapture struct {
	mu    sync.Mutex
	lines []loggedEntry
}

func (c *logCapture) sink() logging.Sink {
	return func(level logging.Level, format string, args ...any) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.lines = append(c.lines, loggedEntry{level, fmt.Sprintf(format, args...)})
	}
}

// snapshot copies the recorded lines so assertions need no lock.
func (c *logCapture) snapshot() []loggedEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]loggedEntry(nil), c.lines...)
}

// TestJobLogsMirrorToTheProcessLogWithLevels is the container-log contract:
// job notes, warnings and failures reach the process logger with their level,
// so docker logs (and Synology Container Manager's log tab) show job progress
// and errors instead of staying silent.
func TestJobLogsMirrorToTheProcessLogWithLevels(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)
	kind, _ := job["kind"].(string)

	capture := &logCapture{}
	service := NewService(records, 1, 30, 0.05, capture.sink())
	service.SetName("mirror")
	service.Register(kind, func(ctx context.Context, job *Context) error {
		job.Note(ctx, "進度訊息")
		job.Warn(ctx, "警告訊息")
		return errors.New("背景壞掉了")
	})

	if _, err := service.RunJob(ctx, jobID); err != nil {
		t.Fatalf("run job %s: %v", jobID, err)
	}
	waitForJobStatus(t, records, jobID, "failed")

	logged := capture.snapshot()
	assertLogged(t, logged, "info", "進度訊息")
	assertLogged(t, logged, "warn", "警告訊息")
	assertLogged(t, logged, "error", "背景壞掉了")
}

// Diagnostic events stay out of the process log: they hold admin-only detail
// that owner-scoped job logs hide, and only the downloadable report carries it.
func TestDiagnosticEventsDoNotMirrorToTheProcessLog(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)
	kind, _ := job["kind"].(string)

	capture := &logCapture{}
	service := NewService(records, 1, 30, 0.05, capture.sink())
	service.SetName("diagnostic")
	service.Register(kind, func(ctx context.Context, job *Context) error {
		job.Diagnostic(ctx, "管理員專用細節")
		return nil
	})

	if _, err := service.RunJob(ctx, jobID); err != nil {
		t.Fatalf("run job %s: %v", jobID, err)
	}
	waitForJobStatus(t, records, jobID, "completed")

	for _, entry := range capture.snapshot() {
		if strings.Contains(entry.message, "管理員專用細節") {
			t.Fatalf("diagnostic text mirrored to the process log: %+v", entry)
		}
	}
}

// A very long note is truncated in the mirror like every other log line, so a
// chatty job cannot flood the container log unbounded (spec: truncateRunes
// 2000). The mirror also happens even when the job-event write fails.
func TestMirrorTruncatesAndSurvivesJobEventFailure(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)
	kind, _ := job["kind"].(string)

	capture := &logCapture{}
	service := NewService(records, 1, 30, 0.05, capture.sink())
	service.SetName("truncate")
	service.Register(kind, func(ctx context.Context, job *Context) error {
		job.Note(ctx, strings.Repeat("長", 5000))
		// A cancelled context makes the AddJobEvent write fail; the mirror
		// must still reach the process log.
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		job.Note(cancelled, "寫入失敗仍要鏡像")
		return nil
	})

	if _, err := service.RunJob(ctx, jobID); err != nil {
		t.Fatalf("run job %s: %v", jobID, err)
	}

	logged := capture.snapshot()
	assertLogged(t, logged, "info", "寫入失敗仍要鏡像")
	for _, entry := range logged {
		if strings.Count(entry.message, "長") > 2000 {
			t.Fatalf("mirror not truncated to 2000 runes: %d", strings.Count(entry.message, "長"))
		}
	}
}

func assertLogged(t *testing.T, logged []loggedEntry, level logging.Level, want string) {
	t.Helper()
	for _, entry := range logged {
		if entry.level == level && strings.Contains(entry.message, want) {
			return
		}
	}
	t.Fatalf("no %s-level log containing %q in %+v", level, want, logged)
}
