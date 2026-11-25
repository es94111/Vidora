package jobs

import (
	"context"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/store"
)

const jobOwner = "owner@example.com"

func openJobStore(t *testing.T) *store.Store {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ctx := context.Background()
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return store.New(handle)
}

func createJobVideo(t *testing.T, records *store.Store) string {
	t.Helper()
	video, err := records.CreateVideo(context.Background(), "測試影片", nil, nil, jobOwner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	id, _ := video["id"].(string)
	if id == "" {
		t.Fatalf("created video has no id: %v", video)
	}
	return id
}

func createTestJob(t *testing.T, records *store.Store, videoID string) map[string]any {
	t.Helper()
	owner := jobOwner
	job, err := records.CreateJob(context.Background(), store.JobOptions{
		VideoID: videoID,
		Owner:   &owner,
		Params:  map[string]any{"model": "test"},
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	return job
}

// deadPID returns a process id that has exited, so the lease looks orphaned.
func deadPID(t *testing.T) int {
	t.Helper()
	command := exec.Command("true")
	if err := command.Run(); err != nil {
		t.Fatalf("run helper process: %v", err)
	}
	return command.Process.Pid
}

func newService(records *store.Store) *Service {
	service := NewService(records, 1, 30, 0.05, func(logging.Level, string, ...any) {})
	service.SetName("test")
	return service
}

// A restarted server must pick up jobs orphaned by a dead worker instead of
// leaving them running until the lease expires.
func TestReclaimAdoptsJobsFromDeadWorker(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)

	hostname, _ := os.Hostname()
	deadOwner := hostname + ":" + itoa(deadPID(t)) + ":deadworker"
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
	var ran atomic.Bool
	service.Register("pipeline", func(ctx context.Context, job *Context) error {
		ran.Store(true)
		if _, err := job.Report(ctx, "轉錄", intPtr(40), ""); err != nil {
			return err
		}
		return nil
	})
	requeued := service.Reclaim(ctx)
	if len(requeued) != 1 || requeued[0] != jobID {
		t.Fatalf("reclaim returned %v, want [%s]", requeued, jobID)
	}
	reclaimed, err := records.GetJob(ctx, jobID, nil)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}
	if status := reclaimed["status"]; status != "queued" {
		t.Fatalf("status after reclaim = %v, want queued", status)
	}
	if attempt := toInt(reclaimed["attempt"]); attempt != 1 {
		t.Fatalf("attempt after reclaim = %d, want 1", attempt)
	}

	finished, err := service.RunJob(ctx, jobID)
	if err != nil {
		t.Fatalf("run job: %v", err)
	}
	if !ran.Load() {
		t.Fatal("handler did not run after reclaim")
	}
	if finished == nil || finished["status"] != "completed" {
		t.Fatalf("finished job = %v, want completed", finished)
	}
	events, err := records.ListJobEvents(ctx, jobID, nil, 50)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if !containsEvent(events, "原 worker 已結束，工作由新的 worker 接續。") {
		t.Fatalf("reclaim reason missing from events: %v", events)
	}
}

// A worker whose lease expired must not overwrite the successor's result.
func TestExpiredWorkerCannotOverwriteNewResult(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	now := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	records.SetClock(func() time.Time { return now })
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)

	staleOwner := "worker-a"
	if _, err := records.ClaimJob(ctx, jobID, staleOwner, 1); err != nil {
		t.Fatalf("claim job: %v", err)
	}
	now = now.Add(2 * time.Second)
	reclaimed, err := records.ReclaimExpiredJobs(ctx)
	if err != nil {
		t.Fatalf("reclaim expired: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0] != jobID {
		t.Fatalf("reclaimExpiredJobs = %v, want [%s]", reclaimed, jobID)
	}
	if _, err := records.ClaimJob(ctx, jobID, "worker-b", 300); err != nil {
		t.Fatalf("claim job for worker-b: %v", err)
	}
	published, err := records.FinishJob(ctx, jobID, "worker-b", "completed", "新結果", "")
	if err != nil {
		t.Fatalf("finish for worker-b: %v", err)
	}
	if published == nil {
		t.Fatal("worker-b could not finish the job")
	}

	if stale, err := records.FinishJob(ctx, jobID, staleOwner, "completed", "舊結果", ""); err != nil {
		t.Fatalf("finish for stale worker: %v", err)
	} else if stale != nil {
		t.Fatalf("stale worker overwrote the result: %v", stale)
	}
	if stale, err := records.UpdateLeasedJob(ctx, jobID, staleOwner, map[string]any{"step": "舊步驟"}); err != nil {
		t.Fatalf("update for stale worker: %v", err)
	} else if stale != nil {
		t.Fatalf("stale worker updated the row: %v", stale)
	}
	if stale, err := records.SaveJobCheckpoint(ctx, jobID, staleOwner, map[string]any{"transcript": "舊"}); err != nil {
		t.Fatalf("checkpoint for stale worker: %v", err)
	} else if stale != nil {
		t.Fatalf("stale worker saved a checkpoint: %v", stale)
	}

	final, err := records.GetJob(ctx, jobID, nil)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}
	if final["step"] != "新結果" {
		t.Fatalf("final step = %v, want 新結果", final["step"])
	}
	checkpoint, _ := final["checkpoint"].(map[string]any)
	if len(checkpoint) != 0 {
		t.Fatalf("stale checkpoint leaked into the row: %v", checkpoint)
	}
}

// Cancelling stops the handler at its next checkpoint and publishes nothing.
func TestCancelStopsHandlerWithoutPublishing(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)
	asset := "asset-partial"
	service := newService(records)
	var iterations atomic.Int64
	service.Register("pipeline", func(ctx context.Context, job *Context) error {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{"transcript": "第一段"}); err != nil {
			return err
		}
		for {
			iterations.Add(1)
			if err := job.Check(ctx); err != nil {
				return err
			}
			if iterations.Load() == 1 {
				if _, err := job.MarkResult(ctx, &asset); err != nil {
					return err
				}
				if _, err := records.RequestJobCancel(ctx, jobID, nil); err != nil {
					return err
				}
			}
		}
	})
	if _, err := service.RunJob(ctx, jobID); err != nil {
		t.Fatalf("run job: %v", err)
	}

	final, err := records.GetJob(ctx, jobID, nil)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}
	if final["status"] != "cancelled" {
		t.Fatalf("status = %v, want cancelled", final["status"])
	}
	if final["error"] != "使用者取消工作。" {
		t.Fatalf("error = %v, want 使用者取消工作。", final["error"])
	}
	checkpoint, _ := final["checkpoint"].(map[string]any)
	if checkpoint["transcript"] != "第一段" {
		t.Fatalf("checkpoint lost on cancel: %v", checkpoint)
	}
	if iterations.Load() > 3 {
		t.Fatalf("handler kept running after cancel: %d iterations", iterations.Load())
	}
	events, err := records.ListJobEvents(ctx, jobID, nil, 50)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if !containsEvent(events, "工作已取消。") {
		t.Fatalf("cancel event missing: %v", events)
	}
}

// A queued row whose in-memory handoff was lost (restart window, a request
// served by a drained peer, a transient claim failure) is adopted by the
// reclaim sweep instead of staying queued forever.
func TestReclaimAdoptsStrandedQueuedJobs(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)
	service := newService(records)
	ran := false
	service.Register("pipeline", func(context.Context, *Context) error {
		ran = true
		return nil
	})
	// Deliberately no Submit: model the lost handoff. The next sweep must find
	// the row in the database and hand it to the pool anyway.
	service.Reclaim(ctx)
	if service.PendingCount() != 1 {
		t.Fatalf("pending = %d, want the stranded queued job adopted", service.PendingCount())
	}
	finished, err := service.RunJob(ctx, jobID)
	if err != nil {
		t.Fatalf("run job: %v", err)
	}
	if finished == nil || !ran {
		t.Fatalf("adopted job did not run: finished=%v ran=%v", finished, ran)
	}
	if status, _ := finished["status"].(string); status != "completed" {
		t.Fatalf("status = %v, want completed", finished["status"])
	}
}

// A restore intent leaves the job queued so it survives the database swap.
func TestRestoreIntentLeavesJobQueued(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)
	service := newService(records)
	service.RestoreIntent = func() bool { return true }
	ran := false
	service.Register("pipeline", func(context.Context, *Context) error {
		ran = true
		return nil
	})
	finished, err := service.RunJob(ctx, jobID)
	if err != nil {
		t.Fatalf("run job: %v", err)
	}
	if finished != nil || ran {
		t.Fatalf("job ran during a restore intent: finished=%v ran=%v", finished, ran)
	}
	row, err := records.GetJob(ctx, jobID, nil)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}
	if row["status"] != "queued" {
		t.Fatalf("status = %v, want queued", row["status"])
	}
}

// An unregistered kind fails the job instead of leaving it claimed.
func TestUnknownKindFailsJob(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)
	service := newService(records)
	finished, err := service.RunJob(ctx, jobID)
	if err != nil {
		t.Fatalf("run job: %v", err)
	}
	if finished["status"] != "failed" {
		t.Fatalf("status = %v, want failed", finished["status"])
	}
	if !strings.Contains(textOf(finished["error"]), "不支援的工作類型：pipeline") {
		t.Fatalf("error = %v", finished["error"])
	}
}

// Submitting the same job twice keeps one entry in the queue.
func TestSubmitDeduplicates(t *testing.T) {
	service := newService(nil)
	if !service.Submit("job-1") {
		t.Fatal("first submit was rejected")
	}
	if service.Submit("job-1") {
		t.Fatal("duplicate submit was accepted")
	}
	if service.PendingCount() != 1 {
		t.Fatalf("pending = %d, want 1", service.PendingCount())
	}
}

func TestLeaseOwnerAlive(t *testing.T) {
	hostname, _ := os.Hostname()
	dead := hostname + ":" + itoa(deadPID(t)) + ":tok"
	if LeaseOwnerAlive(dead) {
		t.Fatalf("%q reported alive", dead)
	}
	if !LeaseOwnerAlive("other-host:1:tok") {
		t.Fatal("a lease from another host must count as alive")
	}
	if LeaseOwnerAlive("malformed") {
		t.Fatal("a malformed lease must not count as alive")
	}
	if !LeaseOwnerAlive(hostname + ":" + itoa(os.Getpid()) + ":tok") {
		t.Fatal("this process must count as alive")
	}
}

func TestHeartbeatRenewsLeaseAndStops(t *testing.T) {
	ctx := context.Background()
	records := openJobStore(t)
	videoID := createJobVideo(t, records)
	job := createTestJob(t, records, videoID)
	jobID, _ := job["id"].(string)
	service := newService(records)
	service.LeaseSeconds = 5
	service.HeartbeatSeconds = 0.01
	done := make(chan struct{})
	service.Register("pipeline", func(ctx context.Context, job *Context) error {
		close(done)
		time.Sleep(60 * time.Millisecond)
		return job.Check(ctx)
	})
	if _, err := service.RunJob(ctx, jobID); err != nil {
		t.Fatalf("run job: %v", err)
	}
	<-done
	row, err := records.GetJob(ctx, jobID, nil)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}
	if row["status"] != "completed" {
		t.Fatalf("status = %v, want completed", row["status"])
	}
	if textOf(row["lease_owner"]) != "" {
		t.Fatalf("lease owner still set: %v", row["lease_owner"])
	}
}

func containsEvent(events []map[string]any, message string) bool {
	for _, event := range events {
		if textOf(event["message"]) == message {
			return true
		}
	}
	return false
}

func itoa(value int) string {
	digits := []byte{}
	if value == 0 {
		return "0"
	}
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

func intPtr(value int) *int { return &value }
func toInt(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	}
	return -1
}
