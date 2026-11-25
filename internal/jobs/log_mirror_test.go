package jobs

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

type loggedEntry struct{ level, message string }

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

	var mu sync.Mutex
	logged := []loggedEntry{}
	service := NewService(records, 1, 30, 0.05, func(level, message string) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, loggedEntry{level, message})
	})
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

	mu.Lock()
	defer mu.Unlock()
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

	var mu sync.Mutex
	logged := []loggedEntry{}
	service := NewService(records, 1, 30, 0.05, func(level, message string) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, loggedEntry{level, message})
	})
	service.SetName("diagnostic")
	service.Register(kind, func(ctx context.Context, job *Context) error {
		job.Diagnostic(ctx, "管理員專用細節")
		return nil
	})

	if _, err := service.RunJob(ctx, jobID); err != nil {
		t.Fatalf("run job %s: %v", jobID, err)
	}
	waitForJobStatus(t, records, jobID, "completed")

	mu.Lock()
	defer mu.Unlock()
	for _, entry := range logged {
		if strings.Contains(entry.message, "管理員專用細節") {
			t.Fatalf("diagnostic text mirrored to the process log: %+v", entry)
		}
	}
}

func assertLogged(t *testing.T, logged []loggedEntry, level, want string) {
	t.Helper()
	for _, entry := range logged {
		if entry.level == level && strings.Contains(entry.message, want) {
			return
		}
	}
	t.Fatalf("no %s-level log containing %q in %+v", level, want, logged)
}
