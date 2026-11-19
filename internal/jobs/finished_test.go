package jobs

import (
	"context"
	"errors"
	"testing"
)

// TestOnFinishedSeesEverySettledJob pins the observer contract the push
// notifier relies on: it sees the final row of completed, failed and cancelled
// jobs, after the row is written, and a panicking observer cannot change it.
func TestOnFinishedSeesEverySettledJob(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	service := newService(records)
	seen := []map[string]any{}
	service.SetOnFinished(func(job map[string]any) {
		seen = append(seen, job)
		panic("observer bug")
	})

	outcomes := []struct {
		handler Handler
		status  string
	}{
		{func(context.Context, *Context) error { return nil }, "completed"},
		{func(context.Context, *Context) error { return errors.New("轉錄服務逾時") }, "failed"},
		{func(context.Context, *Context) error { return ErrCancelled }, "cancelled"},
	}
	for _, outcome := range outcomes {
		service.Register("pipeline", outcome.handler)
		job := createTestJob(t, records, videoID)
		jobID, _ := job["id"].(string)
		finished, err := service.RunJob(ctx, jobID)
		if err != nil {
			t.Fatalf("run job: %v", err)
		}
		if finished["status"] != outcome.status {
			t.Fatalf("status = %v, want %s", finished["status"], outcome.status)
		}
		stored, err := records.GetJob(ctx, jobID, nil)
		if err != nil || stored["status"] != outcome.status {
			t.Fatalf("stored status = %v (%v), want %s despite the observer panic", stored["status"], err, outcome.status)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("observer saw %d jobs, want 3", len(seen))
	}
	for index, outcome := range outcomes {
		if seen[index]["status"] != outcome.status || seen[index]["kind"] != "pipeline" ||
			seen[index]["owner"] != jobOwner || seen[index]["video_id"] != videoID {
			t.Fatalf("observer row %d = %v", index, seen[index])
		}
	}
}
