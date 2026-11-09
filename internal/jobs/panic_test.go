package jobs

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestRunJobPanicFailsJobInsteadOfProcess pins review 高風險 #2: a panicking
// handler must surface as a failed job with the panic site in its detail —
// never as a dying process.
func TestRunJobPanicFailsJobInsteadOfProcess(t *testing.T) {
	records := openJobStore(t)
	video := createJobVideo(t, records)
	job := createTestJob(t, records, video)
	id := textOf(job["id"])
	service := newService(records)
	service.Register("pipeline", func(ctx context.Context, job *Context) error {
		panic("handler blew up")
	})

	finished, err := service.RunJob(context.Background(), id)
	if err != nil {
		t.Fatalf("runJob must convert the panic into a failed job, got %v", err)
	}
	if finished == nil || textOf(finished["status"]) != "failed" {
		t.Fatalf("job after panic = %v, want status failed", finished)
	}
	if message := textOf(finished["error"]); !strings.Contains(message, "handler blew up") {
		t.Fatalf("failure message = %q, want the panic value", message)
	}
}

// TestRunJobStopsHeartbeatWhenFinishFails pins review 高風險 #1: when FinishJob
// itself errors, runJob must still stop the heartbeat — the old early return
// left it renewing the lease for ever and leaked the goroutine.
func TestRunJobStopsHeartbeatWhenFinishFails(t *testing.T) {
	records := openJobStore(t)
	video := createJobVideo(t, records)
	job := createTestJob(t, records, video)
	id := textOf(job["id"])
	service := newService(records)
	service.HeartbeatSeconds = 0.01
	service.Register("pipeline", func(ctx context.Context, job *Context) error {
		// Sabotage every later write: the finishing update finds no table.
		if _, err := records.DB().ExecContext(ctx,
			"ALTER TABLE processing_jobs RENAME TO processing_jobs_hidden"); err != nil {
			t.Fatalf("rename: %v", err)
		}
		return errors.New("boom")
	})

	baseline := runtime.NumGoroutine()
	if _, err := service.RunJob(context.Background(), id); err != nil {
		t.Fatalf("runJob: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("heartbeat goroutine leaked after FinishJob failure: %d > baseline %d",
		runtime.NumGoroutine(), baseline)
}
