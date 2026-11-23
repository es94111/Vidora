package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

func TestStageQueueCoordinatesIndependentDatabaseConnections(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "stages.sqlite3")
	openConnection := func() *store.Store {
		t.Helper()
		handle, err := db.Open(ctx, path, testKey, db.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { handle.Close() })
		return store.New(handle)
	}
	first := openConnection()
	if _, err := store.Apply(ctx, first.DB()); err != nil {
		t.Fatal(err)
	}
	second := openConnection()
	create := func(kind string, params map[string]any) string {
		t.Helper()
		video, err := first.CreateVideo(ctx, "影片", nil, nil, "owner@example.com", "")
		if err != nil {
			t.Fatal(err)
		}
		job, err := first.CreateJob(ctx, store.JobOptions{
			VideoID: textValue(video["id"]), Kind: kind, Params: params, AutoProcess: true,
		})
		if err != nil || job == nil {
			t.Fatalf("create %s = %v (%v)", kind, job, err)
		}
		return textValue(job["id"])
	}
	claim := func(records *store.Store, jobID, lease string, wanted bool) {
		t.Helper()
		job, err := records.ClaimJob(ctx, jobID, lease, 30)
		if err != nil || (job != nil) != wanted {
			t.Fatalf("claim %s = %v (%v), want claimable %t", jobID, job, err, wanted)
		}
	}
	type worker struct {
		records   *store.Store
		id, owner string
	}
	pendingDownload := map[string]any{"source_url": "https://example.com/video"}
	a := worker{first, create("pipeline", pendingDownload), "instance-a"}
	b := worker{second, create("pipeline", pendingDownload), "instance-b"}
	claim(a.records, a.id, a.owner, true)
	claim(b.records, b.id, b.owner, true)

	type result struct {
		worker
		admission store.StageAdmission
		err       error
	}
	results := make(chan result, 2)
	for _, participant := range []worker{a, b} {
		go func() {
			admission, err := participant.records.SetJobStage(ctx, participant.id, participant.owner, store.StageTranscribe)
			results <- result{participant, admission, err}
		}()
	}
	active, parked := <-results, <-results
	if active.admission != store.StageAdmitted {
		active, parked = parked, active
	}
	if active.admission != store.StageAdmitted || parked.admission != store.StageParked || active.err != nil || parked.err != nil {
		t.Fatalf("parallel stage entry = %+v, %+v", active, parked)
	}
	claim(parked.records, parked.id, parked.owner, false)

	manual := create("ai_correct", nil)
	claim(second, manual, "manual-worker", true)
	if status, err := second.SetJobStage(ctx, manual, "manual-worker", store.StageAICorrect); err != nil || status != store.StageAdmitted {
		t.Fatalf("admit standalone correction: %v (%v)", status, err)
	}
	if status, err := active.records.SetJobStage(ctx, active.id, active.owner, store.StageAICorrect); err != nil || status != store.StageParked {
		t.Fatalf("automatic correction must queue behind manual correction: %v (%v)", status, err)
	}
	cancelled, err := second.RequestJobCancel(ctx, manual, nil)
	if err != nil || cancelled["status"] != "running" || cancelled["cancel_requested"] != true {
		t.Fatalf("cancel running correction = %v (%v)", cancelled, err)
	}
	claim(active.records, active.id, active.owner, false)
	claim(parked.records, parked.id, parked.owner, true)
	cancelled, err = first.RequestJobCancel(ctx, active.id, nil)
	if err != nil || cancelled["status"] != "cancelled" {
		t.Fatalf("cancel parked correction = %v (%v)", cancelled, err)
	}
	if job, err := second.FinishJob(ctx, manual, "manual-worker", "cancelled", "已取消", ""); err != nil || job == nil {
		t.Fatalf("finish standalone correction = %v (%v)", job, err)
	}
	if status, err := parked.records.SetJobStage(ctx, parked.id, parked.owner, store.StageAICorrect); err != nil || status != store.StageAdmitted {
		t.Fatalf("cancelled job blocked the next correction: %v (%v)", status, err)
	}
}

func TestExpiredSyncTicketCannotOvertakeBackgroundTranscription(t *testing.T) {
	ctx := t.Context()
	handle, records := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	records.SetClock(func() time.Time { return now })
	legacy, err := records.CreateVideo(ctx, "同步影片", nil, nil, "owner@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	position, err := records.EnqueueSyncTranscription(ctx, textValue(legacy["id"]))
	if err != nil || position == 0 {
		t.Fatalf("enqueue sync transcription = %d (%v)", position, err)
	}
	queued, err := records.CreateVideo(ctx, "背景處理影片", nil, nil, "owner@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	job, err := records.CreateJob(ctx, store.JobOptions{VideoID: textValue(queued["id"]), Kind: "transcribe"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add((store.LeaseSeconds + 1) * time.Second)
	claimed, err := records.ClaimJob(ctx, textValue(job["id"]), "background-worker", 30)
	if err != nil || claimed == nil {
		t.Fatalf("expired synchronous request blocked the queue: %v (%v)", claimed, err)
	}
	alive, ready, err := records.RenewSyncTranscription(ctx, position)
	if err != nil || alive || ready {
		t.Fatalf("expired ticket renewed: alive %t, ready %t (%v)", alive, ready, err)
	}
}

func TestStaleLeaseCannotRequeueOrWriteTheNextWorkersJob(t *testing.T) {
	ctx := t.Context()
	handle, records := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}
	video, err := records.CreateVideo(ctx, "影片", nil, nil, "owner@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	videoID := textValue(video["id"])
	job, err := records.CreateJob(ctx, store.JobOptions{VideoID: videoID, Kind: "transcribe"})
	if err != nil || job == nil {
		t.Fatalf("create: %v (%v)", job, err)
	}
	jobID := textValue(job["id"])
	if claim, err := records.ClaimJob(ctx, jobID, "next-worker", 30); err != nil || claim == nil {
		t.Fatalf("claim: %v (%v)", claim, err)
	}
	if ids, err := records.RequeueJobLeases(ctx, [][2]string{{jobID, "last-worker"}}, "stale snapshot"); err != nil || len(ids) != 0 {
		t.Fatalf("stale lease requeued a live job: %v (%v)", ids, err)
	}
	segments := []map[string]any{{"start_ms": 0, "end_ms": 1000, "source_text": "字幕"}}
	if _, err := records.ReplaceSegments(ctx, videoID, segments, nil, nil,
		store.SubtitleWriteLease{JobID: jobID, Owner: "last-worker"}); err != store.ErrSubtitleWriteLeaseLost {
		t.Fatalf("stale worker can still replace subtitles: %v", err)
	}
	if _, err := records.ReplaceSegments(ctx, videoID, segments, nil, nil,
		store.SubtitleWriteLease{JobID: jobID, Owner: "next-worker"}); err != nil {
		t.Fatal(err)
	}
}
