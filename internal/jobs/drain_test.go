package jobs

import (
	"context"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/store"
)

func waitForJobStatus(t *testing.T, records *store.Store, jobID, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, err := records.GetJob(context.Background(), jobID, nil)
		if err != nil {
			t.Fatalf("read job %s: %v", jobID, err)
		}
		if job["status"] == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	job, _ := records.GetJob(context.Background(), jobID, nil)
	t.Fatalf("job %s status = %v, want %s", jobID, job["status"], want)
}

// A drained pool stops taking new jobs while the running one finishes under its
// lease; Activate adopts what is still queued. This is the deployment
// candidate/draining handover contract from PR-00.
func TestDrainStopsNewClaimsAndLetsRunningFinish(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	otherVideoID := createJobVideo(t, records)
	first := createTestJob(t, records, videoID)
	second := createTestJob(t, records, otherVideoID)
	firstID, _ := first["id"].(string)
	secondID, _ := second["id"].(string)
	kind, _ := second["kind"].(string)

	service := NewService(records, 2, 30, 0.05, func(logging.Level, string, ...any) {})
	service.SetName("drain")
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var secondRan atomic.Bool
	service.Register(kind, func(ctx context.Context, job *Context) error {
		if job.JobID == secondID {
			secondRan.Store(true)
			return nil
		}
		started <- struct{}{}
		<-release
		return nil
	})
	service.Start(ctx, false)
	defer service.Stop(2 * time.Second)
	if !service.Submit(firstID) {
		t.Fatal("first job was not queued")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first job did not start")
	}

	service.Drain()
	service.Submit(secondID)
	// PollSeconds is 0.05s; an undrained worker would claim within this window.
	time.Sleep(300 * time.Millisecond)
	if secondRan.Load() {
		t.Fatal("drained pool claimed a new job")
	}
	job, err := records.GetJob(ctx, secondID, nil)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}
	if job["status"] != "queued" {
		t.Fatalf("second job status = %v, want queued", job["status"])
	}

	close(release)
	waitForJobStatus(t, records, firstID, "completed")
	service.Activate(ctx)
	waitForJobStatus(t, records, secondID, "completed")
	if !secondRan.Load() {
		t.Fatal("activated pool never ran the adopted job")
	}
}

// While drained, Reclaim leaves stale leases for the next active instance to
// recover; Activate recovers and runs them, even on a pool that never started.
func TestReclaimIsInertWhileDrainedAndActivateRecovers(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	created := createTestJob(t, records, videoID)
	jobID, _ := created["id"].(string)
	kind, _ := created["kind"].(string)

	hostname, _ := os.Hostname()
	deadOwner := hostname + ":" + strconv.Itoa(deadPID(t)) + ":deadworker"
	if LeaseOwnerAlive(deadOwner) {
		t.Fatalf("lease owner %q still looks alive", deadOwner)
	}
	claimed, err := records.ClaimJob(ctx, jobID, deadOwner, 300)
	if err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if claimed == nil {
		t.Fatal("claim returned no job")
	}

	service := newService(records)
	service.Register(kind, func(ctx context.Context, job *Context) error { return nil })
	service.Drain()
	if requeued := service.Reclaim(ctx); len(requeued) != 0 {
		t.Fatalf("drained reclaim requeued %v", requeued)
	}
	job, err := records.GetJob(ctx, jobID, nil)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}
	if job["status"] != "running" {
		t.Fatalf("job status = %v, want running (untouched while drained)", job["status"])
	}

	service.Activate(ctx) // starts the never-started pool and adopts queued work
	defer service.Stop(2 * time.Second)
	waitForJobStatus(t, records, jobID, "completed")
}
