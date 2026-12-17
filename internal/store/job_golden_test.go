package store_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

// The fixture was captured from the Python store during the port and is frozen
// from v1.46.0 on. Every scenario below replays the same script, so a lease,
// cancel, requeue or retry rule that drifts from the recorded behaviour fails
// here before it can strand a real job.
const (
	jobFixturePath = "testdata/jobs.json"
	jobOwner       = "owner@example.com"
)

var jobFixed = time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)

type jobHarness struct {
	t       *testing.T
	store   *store.Store
	now     time.Time
	scrub   map[string]string
	lexicon int
	payload func(...map[string]any) any
}

func newJobHarness(t *testing.T) *jobHarness {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ctx := context.Background()
	handle, err := testpg.OpenForParity(t, ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	harness := &jobHarness{
		t:     t,
		store: store.New(handle),
		now:   jobFixed,
		scrub: map[string]string{},
	}
	harness.store.SetClock(func() time.Time { return harness.now })
	harness.payload = func(rows ...map[string]any) any {
		return canonical(payloadRows(rows), harness.scrub)
	}
	return harness
}

// payloadRows mirrors the exporter, which unwraps a single row because Python
// callers get one dict rather than a one-element list.
func payloadRows(rows []map[string]any) any {
	if len(rows) == 1 {
		if rows[0] == nil {
			return nil
		}
		return rows[0]
	}
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, row)
	}
	return out
}

func (h *jobHarness) remember(placeholder, value string) {
	if value != "" {
		h.scrub[value] = "<" + placeholder + ">"
	}
}

func (h *jobHarness) newVideo(title string) string {
	h.t.Helper()
	video, err := h.store.CreateVideo(context.Background(), title, nil, nil, jobOwner, "")
	if err != nil {
		h.t.Fatalf("create video: %v", err)
	}
	id, _ := video["id"].(string)
	h.remember("video", id)
	return id
}

func (h *jobHarness) createJob(videoID string, opts store.JobOptions) map[string]any {
	h.t.Helper()
	owner := jobOwner
	opts.VideoID = videoID
	if opts.Owner == nil {
		opts.Owner = &owner
	}
	job, err := h.store.CreateJob(context.Background(), opts)
	if err != nil {
		h.t.Fatalf("create job: %v", err)
	}
	if job != nil {
		h.remember("job", textValue(job["id"]))
	}
	return job
}

func (h *jobHarness) seedLexicon(entries []map[string]any) {
	h.t.Helper()
	ctx := context.Background()
	now := store.FormatTimestamp(h.now)
	for _, entry := range entries {
		id := fmt.Sprintf("lex-%d", h.lexicon)
		h.lexicon++
		if _, err := h.store.DB().ExecContext(ctx,
			"INSERT INTO lexicon(id, owner, source, target, note, revision, created_at, updated_at) "+
				"VALUES (?, ?, ?, ?, ?, 1, ?, ?)",
			id, jobOwner, textValue(entry["source"]), textValue(entry["target"]),
			textValue(entry["note"]), now, now); err != nil {
			h.t.Fatalf("seed lexicon: %v", err)
		}
	}
}

// seedDefaultLexicon mirrors the account glossary the exporter installs in its
// glossary scenario; every later scenario inherits it because they share one
// database.
func (h *jobHarness) seedDefaultLexicon() {
	h.t.Helper()
	h.seedLexicon([]map[string]any{
		{"source": "Vidora", "target": "維多拉", "note": "品牌"},
		{"source": "GPU", "target": "圖形處理器", "note": ""},
	})
}

func TestJobsGolden(t *testing.T) {
	fixture := loadJobsFixture(t)
	t.Run("constants", func(t *testing.T) {
		h := newJobHarness(t)
		got := canonical(map[string]any{
			"statuses":             store.JobStatuses,
			"max_job_event_bytes":  store.MaxJobEventBytes,
			"max_job_detail_bytes": store.MaxJobDetailBytes,
			"lease_seconds":        store.LeaseSeconds,
			"max_lexicon_entries":  store.MaxLexiconEntries,
			"max_lexicon_source":   store.MaxLexiconSource,
		}, h.scrub)
		compareFixture(t, "constants", fixture, got)
	})
	t.Run("create", func(t *testing.T) {
		h := newJobHarness(t)
		videoID := h.newVideo("測試影片")
		job := h.createJob(videoID, store.JobOptions{
			Language: "zh-TW", AutoProcess: true, Kind: "pipeline",
			Params:      map[string]any{"model": "small", "translate": true},
			Corrections: map[string]any{"seg-1": "校正"},
		})
		latest, err := h.store.LatestJob(context.Background(), videoID, nil)
		if err != nil {
			t.Fatalf("latest job: %v", err)
		}
		active, err := h.store.ListJobs(context.Background(), true, nil)
		if err != nil {
			t.Fatalf("list active jobs: %v", err)
		}
		all, err := h.store.ListJobs(context.Background(), false, nil)
		if err != nil {
			t.Fatalf("list jobs: %v", err)
		}
		events, err := h.store.ListJobEvents(context.Background(), textValue(job["id"]), nil, 200)
		if err != nil {
			t.Fatalf("list events: %v", err)
		}
		compareFixture(t, "create", fixture, canonical(map[string]any{
			"created":    job,
			"latest":     latest,
			"active_ids": []any{"<job>"},
			"all_count":  len(all),
			"event":      events[0],
		}, h.scrub))
		if len(active) != 1 {
			t.Fatalf("active jobs = %d, want 1", len(active))
		}
	})
	t.Run("language_limits", func(t *testing.T) {
		h := newJobHarness(t)
		videoID := h.newVideo("長語言代碼")
		job := h.createJob(videoID, store.JobOptions{
			Language: strings.Repeat("x", 40), Kind: strings.Repeat("k", 60), Attempt: -5,
		})
		compareFixture(t, "language_limits", fixture, h.payload(job))
	})
	t.Run("glossary", func(t *testing.T) {
		h := newJobHarness(t)
		videoID := h.newVideo("詞彙")
		h.seedDefaultLexicon()
		if _, err := h.store.UpdateSettings(context.Background(), videoID, map[string]any{
			"glossary": []any{map[string]any{"source": "gpu", "target": "顯示卡"}},
		}, nil); err != nil {
			t.Fatalf("update settings: %v", err)
		}
		job := h.createJob(videoID, store.JobOptions{})
		compareFixture(t, "glossary", fixture, h.payload(job))
	})
	t.Run("conflict", func(t *testing.T) {
		h := newJobHarness(t)
		videoID := h.newVideo("重複")
		h.createJob(videoID, store.JobOptions{})
		message := ""
		if _, err := h.store.CreateJob(context.Background(), store.JobOptions{
			VideoID: videoID, Owner: jobOwnerPointer(),
		}); err != nil {
			message = err.Error()
		}
		compareFixture(t, "conflict", fixture, message)
	})
	t.Run("lease", func(t *testing.T) {
		h := newJobHarness(t)
		h.seedDefaultLexicon()
		videoID := h.newVideo("租約")
		job := h.createJob(videoID, store.JobOptions{})
		jobID := textValue(job["id"])
		claimed := h.claim(jobID, "worker-a", 120)
		second := h.claim(jobID, "worker-b", 120)
		alive := h.heartbeat(jobID, "worker-a", 120)
		staleHeartbeat := h.heartbeat(jobID, "worker-b", 120)
		reported := h.update(jobID, "worker-a", map[string]any{"step": "轉錄", "progress": 40})
		staleUpdate := h.update(jobID, "worker-b", map[string]any{"step": "接管"})
		checkpoint := h.checkpoint(jobID, "worker-a", map[string]any{"transcript": "第一段"})
		staleCheckpoint := h.checkpoint(jobID, "worker-b", map[string]any{"transcript": "接管"})
		marked := h.update(jobID, "worker-a", map[string]any{"result_asset_id": "asset-1"})
		leases, err := h.store.RunningJobLeases(context.Background())
		if err != nil {
			t.Fatalf("running leases: %v", err)
		}
		h.now = h.now.Add(121 * time.Second)
		reclaimed, err := h.store.ReclaimExpiredJobs(context.Background())
		if err != nil {
			t.Fatalf("reclaim expired: %v", err)
		}
		after, err := h.store.GetJob(context.Background(), jobID, nil)
		if err != nil {
			t.Fatalf("read job: %v", err)
		}
		leaseRows := make([]any, 0, len(leases))
		for _, lease := range leases {
			leaseRows = append(leaseRows, []any{"<job>", lease[1]})
		}
		compareFixture(t, "lease", fixture, canonical(map[string]any{
			"claimed":          claimed,
			"second_claim":     second,
			"heartbeat":        alive,
			"stale_heartbeat":  staleHeartbeat,
			"reported":         reported,
			"stale_update":     staleUpdate,
			"checkpoint":       checkpoint,
			"stale_checkpoint": staleCheckpoint,
			"marked":           marked,
			"leases":           leaseRows,
			"reclaimed":        []any{"<job>"},
			"after_reclaim":    after,
		}, h.scrub))
		if len(reclaimed) != 1 {
			t.Fatalf("reclaimed = %v, want one id", reclaimed)
		}
	})
	t.Run("finish", func(t *testing.T) {
		h := newJobHarness(t)
		h.seedDefaultLexicon()
		videoID := h.newVideo("完成")
		job := h.createJob(videoID, store.JobOptions{})
		jobID := textValue(job["id"])
		h.claim(jobID, "worker-a", 120)
		finished, err := h.store.FinishJob(context.Background(), jobID, "worker-a", "completed", "處理完成", "")
		if err != nil {
			t.Fatalf("finish: %v", err)
		}
		stale, err := h.store.FinishJob(context.Background(), jobID, "worker-b", "completed", "舊結果", "")
		if err != nil {
			t.Fatalf("stale finish: %v", err)
		}
		events, err := h.store.ListJobEvents(context.Background(), jobID, nil, 10)
		if err != nil {
			t.Fatalf("list events: %v", err)
		}
		compareFixture(t, "finish", fixture, canonical(map[string]any{
			"finished": finished, "stale": stale, "events": events,
		}, h.scrub))
	})
	t.Run("cancel", func(t *testing.T) {
		h := newJobHarness(t)
		h.seedDefaultLexicon()
		videoID := h.newVideo("取消")
		job := h.createJob(videoID, store.JobOptions{})
		jobID := textValue(job["id"])
		requested, err := h.store.RequestJobCancel(context.Background(), jobID, nil)
		if err != nil {
			t.Fatalf("request cancel: %v", err)
		}
		flag, err := h.store.JobCancelRequested(context.Background(), jobID)
		if err != nil {
			t.Fatalf("cancel requested: %v", err)
		}
		claimed := h.claim(jobID, "worker-a", 120)
		cancelled, err := h.store.FinishJob(context.Background(), jobID, "worker-a", "cancelled", "已取消", "使用者取消工作。")
		if err != nil {
			t.Fatalf("finish cancelled: %v", err)
		}
		compareFixture(t, "cancel", fixture, canonical(map[string]any{
			"requested": requested, "flag": flag, "claimed": claimed, "cancelled": cancelled,
		}, h.scrub))
	})
	t.Run("requeue", func(t *testing.T) {
		h := newJobHarness(t)
		h.seedDefaultLexicon()
		videoID := h.newVideo("重新排入")
		job := h.createJob(videoID, store.JobOptions{})
		jobID := textValue(job["id"])
		h.claim(jobID, "worker-a", 120)
		ids, err := h.store.RequeueJobs(context.Background(), []string{jobID, jobID, ""},
			"原 worker 已結束，工作由新的 worker 接續。")
		if err != nil {
			t.Fatalf("requeue: %v", err)
		}
		after, err := h.store.GetJob(context.Background(), jobID, nil)
		if err != nil {
			t.Fatalf("read job: %v", err)
		}

		otherVideo := h.newVideo("會員降級")
		other := h.createJob(otherVideo, store.JobOptions{})
		otherID := textValue(other["id"])
		h.claim(otherID, "worker-b", 120)
		if _, err := h.store.DB().ExecContext(context.Background(),
			"UPDATE processing_jobs SET membership_cancel_on_requeue = 1 WHERE id = ?", otherID); err != nil {
			t.Fatalf("set membership flag: %v", err)
		}
		cancelledIDs, err := h.store.RequeueJobs(context.Background(), []string{otherID}, "會員資格變更，工作已取消。")
		if err != nil {
			t.Fatalf("requeue cancelled: %v", err)
		}
		otherAfter, err := h.store.GetJob(context.Background(), otherID, nil)
		if err != nil {
			t.Fatalf("read other job: %v", err)
		}
		requeued := make([]any, 0, len(ids))
		for range ids {
			requeued = append(requeued, "<job>")
		}
		cancelled := make([]any, 0, len(cancelledIDs))
		for range cancelledIDs {
			cancelled = append(cancelled, "<job>")
		}
		compareFixture(t, "requeue", fixture, canonical(map[string]any{
			"requeued": requeued, "after": after,
			"cancelled": cancelled, "cancelled_after": otherAfter,
		}, h.scrub))
	})
	t.Run("retry", func(t *testing.T) {
		h := newJobHarness(t)
		h.seedDefaultLexicon()
		videoID := h.newVideo("重試")
		revision := int64(3)
		job := h.createJob(videoID, store.JobOptions{
			Params: map[string]any{"model": "small"}, Checkpoint: map[string]any{"transcript": "已完成"},
			Kind: "pipeline", InputRevision: &revision,
		})
		jobID := textValue(job["id"])
		h.claim(jobID, "worker-a", 120)
		if _, err := h.store.FinishJob(context.Background(), jobID, "worker-a", "failed", "處理失敗", "模型逾時"); err != nil {
			t.Fatalf("finish failed: %v", err)
		}
		retried, err := h.store.RetryJob(context.Background(), jobID, nil)
		if err != nil {
			t.Fatalf("retry: %v", err)
		}
		if retried == nil {
			t.Fatal("retry returned no job")
		}
		h.remember("source", textValue(retried["id"]))
		events, err := h.store.ListJobEvents(context.Background(), textValue(retried["id"]), nil, 200)
		if err != nil {
			t.Fatalf("list events: %v", err)
		}
		compareFixture(t, "retry", fixture, canonical(map[string]any{
			"retried": retried, "events": events,
		}, h.scrub))
	})
	t.Run("retry_rules", func(t *testing.T) {
		h := newJobHarness(t)
		h.seedDefaultLexicon()
		videoID := h.newVideo("重試規則")
		job := h.createJob(videoID, store.JobOptions{})
		jobID := textValue(job["id"])
		missing := "00000000-0000-4000-8000-000000000000"
		compareFixture(t, "retry_rules", fixture, canonical(map[string]any{
			"queued_job": h.rule(func() (bool, error) {
				job, err := h.store.RetryJob(context.Background(), jobID, nil)
				return job != nil, err
			}),
			"missing_job": h.rule(func() (bool, error) {
				job, err := h.store.RetryJob(context.Background(), missing, nil)
				return job != nil, err
			}),
			"bad_finish_status": h.rule(func() (bool, error) {
				job, err := h.store.FinishJob(context.Background(), jobID, "worker-a", "running", "", "")
				return job != nil, err
			}),
			"missing_video": h.rule(func() (bool, error) {
				job, err := h.store.CreateJob(context.Background(), store.JobOptions{VideoID: missing, Owner: jobOwnerPointer()})
				return job != nil, err
			}),
		}, h.scrub))
	})
	t.Run("events", func(t *testing.T) {
		h := newJobHarness(t)
		h.seedDefaultLexicon()
		videoID := h.newVideo("事件")
		job := h.createJob(videoID, store.JobOptions{})
		jobID := textValue(job["id"])
		ctx := context.Background()
		add := func(message, level, stage string, maxBytes int) map[string]any {
			event, err := h.store.AddJobEvent(ctx, jobID, message, level, stage, maxBytes)
			if err != nil {
				t.Fatalf("add event: %v", err)
			}
			return event
		}
		add("  第一行  ", "info", "", store.MaxJobEventBytes)
		add("", "warn", "", store.MaxJobEventBytes)
		add("sk-"+"a"+strings.Repeat("a", 23), "warn", "", store.MaxJobEventBytes)
		add("/s/"+strings.Repeat("A", 43), "info", "", store.MaxJobEventBytes)
		add(strings.Repeat("字", 1500), "error", "", store.MaxJobEventBytes)
		detail := add(strings.Repeat("詳", 9000), "detail", "錯誤詳細資料", store.MaxJobDetailBytes)
		listed, err := h.store.ListJobEvents(ctx, jobID, nil, 50)
		if err != nil {
			t.Fatalf("list events: %v", err)
		}
		ordered := make([]any, 0, len(listed))
		lengths := make([]any, 0, len(listed))
		for _, event := range listed {
			ordered = append(ordered, map[string]any{
				"length": len([]rune(textValue(event["message"]))),
				"level":  event["level"],
				"stage":  event["stage"],
			})
			lengths = append(lengths, len([]rune(textValue(event["message"]))))
		}
		clamped := func(limit int) int {
			events, err := h.store.ListJobEvents(ctx, jobID, nil, limit)
			if err != nil {
				t.Fatalf("list events: %v", err)
			}
			return len(events)
		}
		orphan, err := h.store.AddJobEvent(ctx, "00000000-0000-4000-8000-000000000000", "孤立訊息", "info", "", store.MaxJobEventBytes)
		if err != nil {
			t.Fatalf("add orphan event: %v", err)
		}
		compareFixture(t, "events", fixture, canonical(map[string]any{
			"count":         len(listed),
			"ordered":       ordered,
			"event_lengths": lengths,
			"detail_length": len([]rune(textValue(detail["message"]))),
			"detail_stage":  detail["stage"],
			"limits":        map[string]any{"event": store.MaxJobEventBytes, "detail": store.MaxJobDetailBytes},
			"limit_clamp":   []any{clamped(0), clamped(5000)},
			"missing_job":   orphan,
		}, h.scrub))
	})
	t.Run("lease_expiry", func(t *testing.T) {
		h := newJobHarness(t)
		offsets := make([]any, 0, 4)
		for _, seconds := range []float64{0, 1, 120, 0.5} {
			expiry := h.store.LeaseExpiry(seconds)
			parsed, err := time.Parse("2006-01-02T15:04:05.000000+00:00", expiry)
			if err != nil {
				t.Fatalf("parse lease expiry %q: %v", expiry, err)
			}
			offsets = append(offsets, parsed.Sub(jobFixed).Seconds())
		}
		compareFixture(t, "lease_expiry", fixture, canonical(offsets, h.scrub))
	})
	t.Run("release", func(t *testing.T) {
		h := newJobHarness(t)
		h.seedDefaultLexicon()
		videoID := h.newVideo("釋放")
		job := h.createJob(videoID, store.JobOptions{})
		jobID := textValue(job["id"])
		h.claim(jobID, "worker-a", 120)
		released, err := h.store.ReleaseJob(context.Background(), jobID, "worker-a", "等待處理")
		if err != nil {
			t.Fatalf("release: %v", err)
		}
		stale, err := h.store.ReleaseJob(context.Background(), jobID, "worker-b", "等待處理")
		if err != nil {
			t.Fatalf("stale release: %v", err)
		}
		row, err := h.store.GetJob(context.Background(), jobID, nil)
		if err != nil {
			t.Fatalf("read job: %v", err)
		}
		compareFixture(t, "release", fixture, canonical(map[string]any{
			"released": released, "stale": stale, "job": row,
		}, h.scrub))
	})
}

func TestListJobEventsHidesDiagnosticsFromOwners(t *testing.T) {
	h := newJobHarness(t)
	videoID := h.newVideo("診斷紀錄")
	job := h.createJob(videoID, store.JobOptions{})
	jobID := textValue(job["id"])
	ctx := context.Background()
	if _, err := h.store.AddJobEvent(ctx, jobID, "一般工作訊息", "info", "轉錄語音", store.MaxJobEventBytes); err != nil {
		t.Fatalf("add regular event: %v", err)
	}
	if _, err := h.store.AddJobEvent(ctx, jobID, "MAI 原始回應", store.JobEventLevelDiagnostic, "轉錄語音", store.MaxJobDetailBytes); err != nil {
		t.Fatalf("add diagnostic event: %v", err)
	}

	ownerEvents, err := h.store.ListJobEvents(ctx, jobID, jobOwnerPointer(), 50)
	if err != nil {
		t.Fatalf("list owner events: %v", err)
	}
	adminEvents, err := h.store.ListJobEvents(ctx, jobID, nil, 50)
	if err != nil {
		t.Fatalf("list admin events: %v", err)
	}
	if len(ownerEvents) != 2 || textValue(ownerEvents[1]["message"]) != "一般工作訊息" {
		t.Fatalf("owner events = %#v, want queued and regular events", ownerEvents)
	}
	for _, event := range ownerEvents {
		if event["level"] == store.JobEventLevelDiagnostic {
			t.Fatalf("owner events exposed diagnostic: %#v", ownerEvents)
		}
	}
	if len(adminEvents) != 3 || adminEvents[2]["level"] != store.JobEventLevelDiagnostic {
		t.Fatalf("admin events = %#v, want all events", adminEvents)
	}
}

func (h *jobHarness) claim(jobID, owner string, seconds float64) map[string]any {
	h.t.Helper()
	job, err := h.store.ClaimJob(context.Background(), jobID, owner, seconds)
	if err != nil {
		h.t.Fatalf("claim %s: %v", jobID, err)
	}
	return job
}

func (h *jobHarness) heartbeat(jobID, owner string, seconds float64) bool {
	h.t.Helper()
	alive, err := h.store.HeartbeatJob(context.Background(), jobID, owner, seconds)
	if err != nil {
		h.t.Fatalf("heartbeat %s: %v", jobID, err)
	}
	return alive
}

func (h *jobHarness) update(jobID, owner string, values map[string]any) map[string]any {
	h.t.Helper()
	job, err := h.store.UpdateLeasedJob(context.Background(), jobID, owner, values)
	if err != nil {
		h.t.Fatalf("update %s: %v", jobID, err)
	}
	return job
}

func (h *jobHarness) checkpoint(jobID, owner string, values map[string]any) map[string]any {
	h.t.Helper()
	job, err := h.store.SaveJobCheckpoint(context.Background(), jobID, owner, values)
	if err != nil {
		h.t.Fatalf("checkpoint %s: %v", jobID, err)
	}
	return job
}

func (h *jobHarness) rule(action func() (bool, error)) map[string]any {
	h.t.Helper()
	returned, err := action()
	if err != nil {
		return map[string]any{"raised": err.Error()}
	}
	return map[string]any{"raised": nil, "returned": returned}
}

func jobOwnerPointer() *string {
	owner := jobOwner
	return &owner
}

func textValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	}
	return ""
}

func loadJobsFixture(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(jobFixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	document := map[string]any{}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return document
}

func compareFixture(t *testing.T, section string, fixture map[string]any, got any) {
	t.Helper()
	want, ok := fixture[section]
	if !ok {
		t.Fatalf("fixture has no section %q", section)
	}
	wantCanonical := canonical(want, nil)
	if !reflect.DeepEqual(wantCanonical, got) {
		t.Fatalf("section %q diverged from Python:\n%s", section,
			strings.Join(diffValues(section, wantCanonical, got), "\n"))
	}
}

// diffValues reports the leaf paths that differ, which is far more readable than
// dumping both payloads when a single job field drifts.
func diffValues(path string, want, got any) []string {
	switch wantTyped := want.(type) {
	case map[string]any:
		gotTyped, ok := got.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: want object, got %s", path, kindOf(got))}
		}
		out := []string{}
		keys := make([]string, 0, len(wantTyped))
		for key := range wantTyped {
			keys = append(keys, key)
		}
		for key := range gotTyped {
			if _, found := wantTyped[key]; !found {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			wantItem, wantFound := wantTyped[key]
			gotItem, gotFound := gotTyped[key]
			if !wantFound {
				out = append(out, fmt.Sprintf("%s.%s: unexpected %s", path, key, compact(gotItem)))
				continue
			}
			if !gotFound {
				out = append(out, fmt.Sprintf("%s.%s: missing, want %s", path, key, compact(wantItem)))
				continue
			}
			out = append(out, diffValues(path+"."+key, wantItem, gotItem)...)
		}
		return out
	case []any:
		gotTyped, ok := got.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s: want list, got %s", path, kindOf(got))}
		}
		if len(wantTyped) != len(gotTyped) {
			return []string{fmt.Sprintf("%s: want %d items, got %d", path, len(wantTyped), len(gotTyped))}
		}
		out := []string{}
		for index := range wantTyped {
			out = append(out, diffValues(fmt.Sprintf("%s[%d]", path, index), wantTyped[index], gotTyped[index])...)
		}
		return out
	default:
		if !reflect.DeepEqual(want, got) {
			return []string{fmt.Sprintf("%s: want %s, got %s", path, compact(want), compact(got))}
		}
		return nil
	}
}

func kindOf(value any) string {
	if value == nil {
		return "null"
	}
	return fmt.Sprintf("%T", value)
}

func compact(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}

// jobTimestampFields become "<ts>" on both sides so a clock value never appears
// in a comparison, while the format itself is covered by its own test.
var jobTimestampFields = map[string]bool{
	"created_at": true, "updated_at": true, "finished_at": true,
	"started_at": true, "lease_expires_at": true,
}

// jobJSONText is dropped because Go writes compact JSON while Python writes
// json.dumps spacing; the decoded params/glossary/checkpoint are compared instead.
var jobJSONText = map[string]bool{
	"params_json": true, "glossary_json": true, "checkpoint_json": true,
}

// canonical rewrites any decoded JSON or store row into the one shape both sides
// can compare: timestamps masked, ids scrubbed, numbers as float64.
func canonical(value any, scrub map[string]string) any {
	switch typed := value.(type) {
	case map[string]any:
		if typed == nil {
			return nil
		}
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if jobJSONText[key] {
				continue
			}
			if jobTimestampFields[key] && item != nil && item != "" {
				out[key] = "<ts>"
				continue
			}
			// Event ids are integers in SQLite but strings in the fixture; the
			// exporter masks both, so an unrecognised id becomes a placeholder.
			if scrub != nil && (key == "id" || key == "job_id") {
				if text, ok := item.(string); ok {
					if placeholder, found := scrub[text]; found {
						out[key] = placeholder
						continue
					}
				}
				if key == "id" {
					out[key] = "<event>"
				} else {
					out[key] = "<id>"
				}
				continue
			}
			out[key] = canonical(item, scrub)
		}
		return out
	case []map[string]any:
		if typed == nil {
			return nil
		}
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, canonical(item, scrub))
		}
		return out
	case []any:
		if typed == nil {
			return nil
		}
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, canonical(item, scrub))
		}
		return out
	case []string:
		if typed == nil {
			return nil
		}
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, scrubText(item, scrub))
		}
		return out
	case string:
		return scrubText(typed, scrub)
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	case float64:
		return typed
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return value
		}
		return parsed
	case bool:
		return typed
	case nil:
		return nil
	}
	return value
}

func scrubText(value string, scrub map[string]string) string {
	if len(scrub) == 0 {
		return value
	}
	// Longest first so a prefix of another id cannot win the replacement.
	keys := make([]string, 0, len(scrub))
	for key := range scrub {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, key := range keys {
		value = strings.ReplaceAll(value, key, scrub[key])
	}
	return value
}

func TestCorrectionRepairPinnedIndependentlyOfTranslationReview(t *testing.T) {
	for _, tc := range []struct {
		name   string
		legacy bool
		rounds int
	}{{"zero", false, 0}, {"two", false, 2}, {"legacy", true, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newJobHarness(t)
			opts := store.JobOptions{VideoID: h.newVideo("原文校正"), Owner: jobOwnerPointer(), Kind: "pipeline", Params: map[string]any{"review_rounds": tc.rounds}}
			create := h.store.CreateProcessingJob
			if tc.legacy {
				create = h.store.CreateJob
			}
			j, err := create(t.Context(), opts)
			if err != nil || j == nil {
				t.Fatal(err)
			}
			id := textValue(j["id"])
			h.claim(id, "worker-a", 120)
			if _, err = h.store.FinishJob(t.Context(), id, "worker-a", "failed", "處理失敗", "模型逾時"); err != nil {
				t.Fatal(err)
			}
			retry, err := h.store.RetryJob(t.Context(), id, nil)
			if err != nil || retry == nil {
				t.Fatal(err)
			}
			for _, job := range []map[string]any{j, retry} {
				checkpoint := job["checkpoint"].(map[string]any)
				params := job["params"].(map[string]any)
				if (checkpoint["repair_corrections"] == true) == tc.legacy || fmt.Sprint(params["review_rounds"]) != fmt.Sprint(tc.rounds) {
					t.Fatalf("unexpected retry settings %v %v", checkpoint, params)
				}
			}
		})
	}
}
