package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/chapters"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/speech"
)

// fastJobRetries removes the retry waits for one test.
func fastJobRetries(t *testing.T) {
	t.Helper()
	calls, resumes := jobCallRetryDelays, jobResumeDelays
	jobCallRetryDelays = []time.Duration{0, 0}
	jobResumeDelays = []time.Duration{0, 0}
	t.Cleanup(func() {
		jobCallRetryDelays, jobResumeDelays = calls, resumes
	})
}

// scriptedComplete answers each call with the next scripted outcome.
type scriptedComplete struct {
	mu       sync.Mutex
	outcomes []error
	calls    int
	onCall   func(call int)
}

func (s *scriptedComplete) complete(messages []ai.Message, jsonMode bool) (string, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	var outcome error
	if call <= len(s.outcomes) {
		outcome = s.outcomes[call-1]
	}
	hook := s.onCall
	s.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	if outcome != nil {
		return "", outcome
	}
	return "答覆", nil
}

func TestTransientAIFailureClassification(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"no answer", &ai.PlainError{Message: "連線逾時"}, true},
		{"500", &ai.PlainError{Message: "500", Status: 500}, true},
		{"502", &ai.PlainError{Message: "502", Status: 502}, true},
		{"504", &ai.PlainError{Message: "504", Status: 504}, true},
		{"529", &ai.PlainError{Message: "529", Status: 529}, true},
		{"429 already retried by HTTP", &ai.PlainError{Message: "429", Status: 429}, false},
		{"503 already retried by HTTP", &ai.PlainError{Message: "503", Status: 503}, false},
		{"400", &ai.PlainError{Message: "400", Status: 400}, false},
		{"401", &ai.PlainError{Message: "401", Status: 401}, false},
		{"request side", &ai.PlainError{Message: "無法讀取音訊", RequestSide: true}, false},
		{"overflow", &ai.PlainError{Message: "too long", Status: 400, Overflow: true}, false},
		{"ledger refusal", reservationRefused{err: errors.New("已達本月 AI 用量上限")}, false},
		{"cancel", jobs.ErrCancelled, false},
		{"plain error", errors.New("尚未設定 AI"), false},
	}
	for _, testCase := range cases {
		if got := transientAIFailure(ctx, testCase.err); got != testCase.want {
			t.Errorf("%s: transientAIFailure = %v, want %v", testCase.name, got, testCase.want)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if transientAIFailure(cancelled, &ai.PlainError{Message: "x", Status: 502}) {
		t.Error("a stopped context must never be retried")
	}
}

func TestResumableStageErrorClassification(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"throttled", &ai.PlainError{Message: "429", Status: 429}, true},
		{"unavailable", &ai.PlainError{Message: "503", Status: 503}, true},
		{"no answer", &ai.PlainError{Message: "逾時"}, true},
		{"clip", &speech.TranscriptionClipError{Cause: &ai.PlainError{Message: "502", Status: 502}}, true},
		{"clip refused", &speech.TranscriptionClipError{Cause: &ai.PlainError{Message: "x", RequestSide: true}}, false},
		{"translation format", &ai.TranslationFormatError{Message: "x"}, true},
		{"correction format", &ai.TranscriptCorrectionFormatError{Message: "x"}, true},
		{"chapter format", &chapters.GenerationError{Err: errors.New("x")}, true},
		{"chapter conflict", &chapters.Conflict{Message: chapters.ConflictSource}, false},
		{"configuration", errors.New("尚未設定 AI"), false},
		{"auth", &ai.PlainError{Message: "401", Status: 401}, false},
		{"overflow", &ai.PlainError{Message: "x", Status: 400, Overflow: true}, false},
		{"ledger refusal", reservationRefused{err: &ai.PlainError{Message: "上限"}}, false},
		{"cancel", jobs.ErrCancelled, false},
		{"lease", jobs.ErrLeaseLostCheckpoint, false},
	}
	for _, testCase := range cases {
		if got := resumableStageError(ctx, testCase.err); got != testCase.want {
			t.Errorf("%s: resumableStageError = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

func TestRetryingJobCompleteRepeatsTransientFailures(t *testing.T) {
	fastJobRetries(t)
	ctx := context.Background()
	script := &scriptedComplete{outcomes: []error{&ai.PlainError{Message: "AI 服務回應 502", Status: 502}}}
	reply, err := retryingJobComplete(ctx, nil, script.complete)(nil, true)
	if err != nil || reply != "答覆" || script.calls != 2 {
		t.Fatalf("reply = %q, err = %v, calls = %d; want a success on the second call", reply, err, script.calls)
	}

	script = &scriptedComplete{outcomes: []error{
		&ai.PlainError{Message: "a"}, &ai.PlainError{Message: "b"}, &ai.PlainError{Message: "c"},
	}}
	if _, err := retryingJobComplete(ctx, nil, script.complete)(nil, true); err == nil || script.calls != 3 {
		t.Fatalf("err = %v, calls = %d; want the third failure after two retries", err, script.calls)
	}

	for _, refused := range []error{
		&ai.PlainError{Message: "400", Status: 400},
		&ai.PlainError{Message: "overflow", Status: 400, Overflow: true},
		reservationRefused{err: errors.New("上限")},
	} {
		script = &scriptedComplete{outcomes: []error{refused}}
		if _, err := retryingJobComplete(ctx, nil, script.complete)(nil, true); err == nil || script.calls != 1 {
			t.Fatalf("%v: err = %v, calls = %d; want no retry", refused, err, script.calls)
		}
	}
}

func TestRetryingJobCompleteStopsWhenCancelledDuringTheWait(t *testing.T) {
	calls := jobCallRetryDelays
	jobCallRetryDelays = []time.Duration{time.Minute}
	t.Cleanup(func() { jobCallRetryDelays = calls })
	f := newTranslateJobFixture(t, plainSegments("one"))
	var got error
	var callCount int
	started := time.Now()
	finished, messages := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
		script := &scriptedComplete{
			outcomes: []error{&ai.PlainError{Message: "AI 服務回應 502", Status: 502}},
			onCall: func(int) {
				_, _ = f.server.store.RequestJobCancel(ctx, job.JobID, nil)
			},
		}
		_, got = retryingJobComplete(ctx, job, script.complete)(nil, true)
		callCount = script.calls
		return got
	})
	if !errors.Is(got, jobs.ErrCancelled) || callCount != 1 {
		t.Fatalf("err = %v, calls = %d; want a cancel before the retry", got, callCount)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatal("the cancel did not interrupt the wait")
	}
	if status := textValue(finished["status"]); status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", status)
	}
	if containsMessage(messages, "處理失敗") {
		t.Errorf("a cancel was reported as a failure:\n%s", strings.Join(messages, "\n"))
	}
}

func TestRetryingJobCompleteLogsTheRetry(t *testing.T) {
	fastJobRetries(t)
	f := newTranslateJobFixture(t, plainSegments("one"))
	finished, messages := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
		script := &scriptedComplete{outcomes: []error{&ai.PlainError{Message: "AI 服務回應 504", Status: 504}}}
		_, err := retryingJobComplete(ctx, job, script.complete)(nil, true)
		return err
	})
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("status = %q (%v), want completed", status, finished["error"])
	}
	if !containsMessage(messages, "AI 服務暫時沒有回應（AI 服務回應 504）") ||
		!containsMessage(messages, "重送同一個請求（第 1／2 次重試）") {
		t.Errorf("job log does not announce the retry:\n%s", strings.Join(messages, "\n"))
	}
}

// stepRecorder counts how often each fake stage ran.
type stepRecorder struct {
	mu    sync.Mutex
	order []string
}

func (r *stepRecorder) step(name string, failures ...error) func(context.Context, *jobs.Context) error {
	return func(ctx context.Context, job *jobs.Context) error {
		r.mu.Lock()
		r.order = append(r.order, name)
		runs := 0
		for _, done := range r.order {
			if done == name {
				runs++
			}
		}
		r.mu.Unlock()
		if runs <= len(failures) {
			return failures[runs-1]
		}
		return nil
	}
}

func (r *stepRecorder) runs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.order...)
}

func TestAutomaticJobResumesATransientStageFailure(t *testing.T) {
	fastJobRetries(t)
	f := newTranslateJobFixture(t, plainSegments("one"))
	recorder := &stepRecorder{}
	handlers := map[string]func(context.Context, *jobs.Context) error{
		"transcribe": recorder.step("transcribe", &ai.PlainError{Message: "AI 服務回應 429", Status: 429}),
		"translate":  recorder.step("translate"),
	}
	finished, messages := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
		return f.server.runJobSteps(ctx, job, []string{"transcribe", "translate"}, handlers)
	})
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("status = %q (%v), want completed", status, finished["error"])
	}
	if got, want := recorder.runs(), []string{"transcribe", "transcribe", "translate"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("runs = %v, want %v", got, want)
	}
	if !containsMessage(messages, "「轉錄語音」暫時失敗") || !containsMessage(messages, "自動從中斷處繼續（第 1／2 次）") {
		t.Errorf("job log does not explain the resume:\n%s", strings.Join(messages, "\n"))
	}
}

func TestAutomaticJobResumeIsBounded(t *testing.T) {
	fastJobRetries(t)
	f := newTranslateJobFixture(t, plainSegments("one"))
	transient := &ai.PlainError{Message: "AI 服務回應 502", Status: 502}
	recorder := &stepRecorder{}
	handlers := map[string]func(context.Context, *jobs.Context) error{
		"translate": recorder.step("translate", transient, transient, transient, transient),
	}
	finished, _ := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
		return f.server.runJobSteps(ctx, job, []string{"translate"}, handlers)
	})
	if status := textValue(finished["status"]); status != "failed" {
		t.Fatalf("status = %q, want failed", status)
	}
	if runs := len(recorder.runs()); runs != 3 {
		t.Fatalf("runs = %d, want the first run and two resumes", runs)
	}
}

func TestJobDoesNotResumeWhatCannotRecover(t *testing.T) {
	fastJobRetries(t)
	cases := []struct {
		name string
		kind string
		step string
		err  error
	}{
		{"configuration", "pipeline", "translate", errors.New("尚未設定 AI")},
		{"download", "pipeline", "download", &ai.PlainError{Message: "逾時"}},
		{"manual job", "translate", "translate", &ai.PlainError{Message: "逾時"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			f := newTranslateJobFixture(t, plainSegments("one"))
			recorder := &stepRecorder{}
			handlers := map[string]func(context.Context, *jobs.Context) error{
				testCase.step: recorder.step(testCase.step, testCase.err),
			}
			finished, _ := f.run(testCase.kind, nil, func(ctx context.Context, job *jobs.Context) error {
				return f.server.runJobSteps(ctx, job, []string{testCase.step}, handlers)
			})
			if status := textValue(finished["status"]); status != "failed" {
				t.Fatalf("status = %q, want failed", status)
			}
			if runs := len(recorder.runs()); runs != 1 {
				t.Fatalf("runs = %d, want 1", runs)
			}
		})
	}
}

func TestJobResumeWaitHonoursACancel(t *testing.T) {
	resumes := jobResumeDelays
	jobResumeDelays = []time.Duration{time.Minute}
	t.Cleanup(func() { jobResumeDelays = resumes })
	f := newTranslateJobFixture(t, plainSegments("one"))
	started := time.Now()
	finished, _ := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
		return f.server.runJobSteps(ctx, job, []string{"translate"}, map[string]func(context.Context, *jobs.Context) error{
			"translate": func(ctx context.Context, job *jobs.Context) error {
				_, _ = f.server.store.RequestJobCancel(ctx, job.JobID, nil)
				return &ai.PlainError{Message: "AI 服務回應 502", Status: 502}
			},
		})
	})
	if status := textValue(finished["status"]); status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", status)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatal("the cancel did not interrupt the wait")
	}
}

func TestPipelineCompletesWhenOnlyTheSummaryFails(t *testing.T) {
	fastJobRetries(t)
	f := newTranslateJobFixture(t, plainSegments("one"))
	recorder := &stepRecorder{}
	handlers := map[string]func(context.Context, *jobs.Context) error{
		"automatic_chapters": recorder.step("automatic_chapters"),
		"assets":             recorder.step("assets", errors.New("沒有字幕資料，無法生成簡介與摘要。")),
	}
	finished, messages := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
		return f.server.runJobSteps(ctx, job, []string{"automatic_chapters", "assets"}, handlers)
	})
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("status = %q (%v), want completed", status, finished["error"])
	}
	if numberOf(finished["progress"]) != 100 || textValue(finished["step"]) != "處理完成" {
		t.Fatalf("progress = %v, step = %v", finished["progress"], finished["step"])
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	if checkpoint["assets_skipped"] != "failed" {
		t.Fatalf("checkpoint = %v, want the summary marked as skipped", checkpoint)
	}
	if !containsMessage(messages, "簡介與摘要產生失敗") {
		t.Errorf("job log does not explain the skipped summary:\n%s", strings.Join(messages, "\n"))
	}
}

func TestPipelineStillFailsWhenChaptersFail(t *testing.T) {
	fastJobRetries(t)
	f := newTranslateJobFixture(t, plainSegments("one"))
	recorder := &stepRecorder{}
	handlers := map[string]func(context.Context, *jobs.Context) error{
		"automatic_chapters": recorder.step("automatic_chapters", errors.New("影片需要有效的長度才能產生小節。")),
		"assets":             recorder.step("assets"),
	}
	finished, _ := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
		return f.server.runJobSteps(ctx, job, []string{"automatic_chapters", "assets"}, handlers)
	})
	if status := textValue(finished["status"]); status != "failed" {
		t.Fatalf("status = %q, want failed", status)
	}
	if got := recorder.runs(); !reflect.DeepEqual(got, []string{"automatic_chapters"}) {
		t.Fatalf("runs = %v, want the summary skipped after the chapters failed", got)
	}
}

func TestPipelineRunsChaptersBeforeTheSummary(t *testing.T) {
	steps, ok := jobStepSequence("pipeline")
	want := []string{"download", "transcribe", "ai_correct", "translate", "unify_terms", "automatic_chapters", "assets"}
	if !ok || !reflect.DeepEqual(steps, want) {
		t.Fatalf("pipeline steps = %v, want %v", steps, want)
	}
}

// newChapterStub answers chapter requests with one chapter over every cue it
// was given and refuses every boundary merge.
func newChapterStub(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &request)
		reply := `{"merge":false}`
		if len(request.Messages) > 1 && request.Messages[0].Content == chapters.ChapterSystem {
			var prompt struct {
				Transcript []struct {
					SegmentID int `json:"segment_id"`
				} `json:"transcript"`
			}
			_ = json.Unmarshal([]byte(request.Messages[1].Content), &prompt)
			first := prompt.Transcript[0].SegmentID
			last := prompt.Transcript[len(prompt.Transcript)-1].SegmentID
			reply = fmt.Sprintf(`{"chapters":[{"title":"全片","start_segment_id":%d,"end_segment_id":%d,"points":[]}]}`,
				first, last)
		}
		answer, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": reply}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	}))
	t.Cleanup(server.Close)
	return server
}

// The automatic chapters publish no longer completes the job: the summary still
// runs after them and the worker finishes the job, so the finish observer hears
// about it and no lost-lease warning is logged.
func TestPipelineChaptersLeaveTheJobRunningForTheSummary(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("one", "two"))
	f.useChat(newChapterStub(t))
	if _, err := f.server.db.ExecContext(context.Background(),
		"UPDATE videos SET media_key = 'media/test.mp4', duration_ms = 2000 WHERE id = ?", f.videoID); err != nil {
		t.Fatalf("seed media: %v", err)
	}
	var observed []map[string]any
	f.pool.SetOnFinished(func(job map[string]any) { observed = append(observed, job) })
	summaryRan := false
	finished, messages := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
		return f.server.runJobSteps(ctx, job, []string{"automatic_chapters", "assets"},
			map[string]func(context.Context, *jobs.Context) error{
				"automatic_chapters": f.server.jobStepAutomaticChapters,
				"assets": func(ctx context.Context, job *jobs.Context) error {
					summaryRan = true
					if !checkpointBool(job, "automatic_chapters") {
						return errors.New("the chapter checkpoint was not adopted")
					}
					return report(ctx, job, "處理完成", progressOf(100), "")
				},
			})
	})
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("status = %q (%v), want completed", status, finished["error"])
	}
	if !summaryRan {
		t.Fatal("the summary did not run after the chapters")
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	if checkpoint["automatic_chapters"] != true || checkpoint["chapters_revision"] == nil {
		t.Fatalf("checkpoint = %v, want the published chapters recorded", checkpoint)
	}
	saved, err := f.server.store.GetChapters(context.Background(), f.videoID, nil)
	if err != nil {
		t.Fatalf("read chapters: %v", err)
	}
	if list, _ := saved["chapters"].([]any); len(list) != 1 {
		t.Fatalf("chapters = %v, want the generated one", saved["chapters"])
	}
	if containsMessage(messages, "執行權已失效") {
		t.Errorf("the job lost its lease after publishing:\n%s", strings.Join(messages, "\n"))
	}
	if !containsMessage(messages, "已自動產生影片小節") {
		t.Errorf("job log does not report the chapters:\n%s", strings.Join(messages, "\n"))
	}
	if len(observed) != 1 || textValue(observed[0]["status"]) != "completed" {
		t.Fatalf("finish observer saw %v, want one completed job", observed)
	}
}

// A correction batch the model keeps answering unusably keeps its text and
// the job carries on instead of failing.
func TestAICorrectionKeepsTextWhenTheModelCannotAnswer(t *testing.T) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "抱歉，無法處理。"}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	}))
	t.Cleanup(stub.Close)
	f := newTranslateJobFixture(t, plainSegments("one", "two"))
	f.useChat(stub)
	finished, messages := f.run("ai_correct", map[string]any{"ai_correction": map[string]any{"passes": 1}},
		f.server.jobStepAICorrect)
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("status = %q (%v), want completed", status, finished["error"])
	}
	if !containsMessage(messages, "保留這批原字幕並繼續") {
		t.Errorf("job log does not explain the kept batch:\n%s", strings.Join(messages, "\n"))
	}
	segments, err := f.server.store.ListSegments(context.Background(), f.videoID, nil)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	if textValue(segments[0]["source_text"]) != "one" || textValue(segments[1]["source_text"]) != "two" {
		t.Fatalf("segments changed: %v", segments)
	}
}

// A provider configured after startup is picked up at once: the published
// capabilities and URL imports see it without a restart.
func TestAutoProcessFollowsProvidersConfiguredAfterStartup(t *testing.T) {
	server, manager := importTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	server.aiAvailable, server.transcriptionAvailable = false, false

	server.environment = map[string]string{}
	config := decodeJSON(t, adminRequest(t, server, http.MethodGet, "/api/config", cookie, "", nil))
	if config["ai_available"] != false || config["transcription_available"] != false {
		t.Fatalf("config without keys = %v", config)
	}
	before := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie,
		"application/json", map[string]any{"url": "https://example.com/before.mp4"})
	if before.Code != http.StatusAccepted {
		t.Fatalf("status = %d (%s)", before.Code, before.Body)
	}
	if job, _ := decodeJSON(t, before)["job"].(map[string]any); job["auto_process"] != false {
		t.Fatalf("job without keys = %v, want auto_process false", job)
	}

	server.environment = map[string]string{"VIDORA_CHAT_API_KEY": "added-later"}
	config = decodeJSON(t, adminRequest(t, server, http.MethodGet, "/api/config", cookie, "", nil))
	if config["ai_available"] != true || config["transcription_available"] != true {
		t.Fatalf("config after adding a key = %v", config)
	}
	after := adminRequest(t, server, http.MethodPost, "/api/videos/import-url", cookie,
		"application/json", map[string]any{"url": "https://example.com/after.mp4"})
	if after.Code != http.StatusAccepted {
		t.Fatalf("status = %d (%s)", after.Code, after.Body)
	}
	job, _ := decodeJSON(t, after)["job"].(map[string]any)
	if job["auto_process"] != true || job["kind"] != "pipeline" {
		t.Fatalf("job after adding a key = %v, want an auto-processing pipeline", job)
	}
}
