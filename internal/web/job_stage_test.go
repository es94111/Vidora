package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
)

func createStageTestJob(t *testing.T, s *Server, videoID, kind string) string {
	t.Helper()
	job, err := s.store.CreateJob(t.Context(), store.JobOptions{VideoID: videoID, Kind: kind})
	if err != nil || job == nil {
		t.Fatalf("create %s job: %v (%v)", kind, job, err)
	}
	return textOf(job["id"])
}

func waitForMediaQueue(t *testing.T, description string, predicate func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ok, err := predicate()
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func waitForMediaJob(t *testing.T, s *Server, jobID, status, step string) {
	t.Helper()
	waitForMediaQueue(t, status+" "+step, func() (bool, error) {
		job, err := s.store.GetJob(t.Context(), jobID, nil)
		return job != nil && job["status"] == status && (step == "" || job["step"] == step), err
	})
}

func TestVideoJobsOverlapOnlyAcrossMediaStages(t *testing.T) {
	server, _ := videoTestServer(t)
	videoA, _ := seedVideo(t, server)
	videoB, _ := seedVideo(t, server)
	videoC, _ := seedVideo(t, server)
	a := createStageTestJob(t, server, videoA, "transcribe")
	b := createStageTestJob(t, server, videoB, "transcribe")
	c := createStageTestJob(t, server, videoC, "transcribe")

	type stageEvent struct{ stage, jobID string }
	entered := make(chan stageEvent, 12)
	release := map[stageEvent]chan struct{}{}
	for _, id := range []string{a, b, c} {
		for _, stage := range []string{"transcribe", "ai_correct"} {
			release[stageEvent{stage, id}] = make(chan struct{})
		}
	}
	handlerFor := func(stage, checkpoint string) jobs.Handler {
		return func(ctx context.Context, job *jobs.Context) error {
			if checkpointBool(job, checkpoint) {
				return nil
			}
			if stage == string(store.StageAICorrect) {
				if err := job.UseStage(ctx, store.StageAICorrect); err != nil {
					return err
				}
			}
			event := stageEvent{stage, job.JobID}
			entered <- event
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release[event]:
			}
			_, err := job.SaveCheckpoint(ctx, map[string]any{checkpoint: true})
			return err
		}
	}
	handlers := map[string]func(context.Context, *jobs.Context) error{
		"transcribe": handlerFor("transcribe", "transcribe"),
		"ai_correct": handlerFor("ai_correct", "ai_correction_done"),
	}
	pool := jobs.NewService(server.store, 2, 30, 0.01, nil)
	pool.Register("transcribe", func(ctx context.Context, job *jobs.Context) error {
		return server.runJobSteps(ctx, job, []string{"transcribe", "ai_correct"}, handlers)
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer func() {
		cancel()
		pool.Stop(2 * time.Second)
	}()
	expect := func(wanted ...stageEvent) {
		t.Helper()
		for len(wanted) > 0 {
			select {
			case event := <-entered:
				index := -1
				for i, candidate := range wanted {
					if candidate == event {
						index = i
						break
					}
				}
				if index < 0 {
					t.Fatalf("entered %+v; expected one of %+v", event, wanted)
				}
				wanted = append(wanted[:index], wanted[index+1:]...)
			case <-time.After(5 * time.Second):
				t.Fatalf("waiting for %+v", wanted)
			}
		}
	}
	pool.Start(ctx, true)
	expect(stageEvent{"transcribe", a})
	close(release[stageEvent{"transcribe", a}])
	expect(stageEvent{"ai_correct", a}, stageEvent{"transcribe", b})
	close(release[stageEvent{"transcribe", b}])
	waitForMediaJob(t, server, b, "queued", "等待 AI 校正")
	expect(stageEvent{"transcribe", c})
	close(release[stageEvent{"transcribe", c}])
	waitForMediaJob(t, server, c, "queued", "等待 AI 校正")
	close(release[stageEvent{"ai_correct", a}])
	expect(stageEvent{"ai_correct", b})
	close(release[stageEvent{"ai_correct", b}])
	expect(stageEvent{"ai_correct", c})
	close(release[stageEvent{"ai_correct", c}])
	for _, id := range []string{a, b, c} {
		waitForMediaJob(t, server, id, "completed", "")
		job, err := server.store.GetJob(ctx, id, nil)
		if err != nil || numberOf(job["attempt"]) != 1 {
			t.Fatalf("job %s must keep its attempt across stages: %v (%v)", id, job, err)
		}
	}
}

func TestMediaStageRecoveryResumesSavedTranscription(t *testing.T) {
	server, _ := videoTestServer(t)
	videoA, _ := seedVideo(t, server)
	videoB, _ := seedVideo(t, server)
	correction := createStageTestJob(t, server, videoA, "ai_correct")
	transcription := createStageTestJob(t, server, videoB, "transcribe")
	if job, err := server.store.ClaimJob(t.Context(), correction, "stale-worker", 30); err != nil || job == nil {
		t.Fatalf("claim standalone correction: %v (%v)", job, err)
	}
	if admission, err := server.store.SetJobStage(t.Context(), correction, "stale-worker", store.StageAICorrect); err != nil || admission != store.StageAdmitted {
		t.Fatalf("admit standalone correction: %v (%v)", admission, err)
	}

	oldPool := jobs.NewService(server.store, 1, 30, 0.01, nil)
	oldPool.Register("transcribe", func(ctx context.Context, job *jobs.Context) error {
		return server.runJobSteps(ctx, job, []string{"transcribe", "ai_correct"},
			map[string]func(context.Context, *jobs.Context) error{
				"transcribe": func(ctx context.Context, job *jobs.Context) error {
					cues, err := server.store.ReplaceSegments(ctx, job.VideoID, plainSegments("Helo world."), nil, nil)
					if err != nil || len(cues) != 1 {
						return fmt.Errorf("save raw subtitles: %v (%v)", cues, err)
					}
					_, err = job.SaveCheckpoint(ctx, map[string]any{"transcribe": true})
					return err
				},
				"ai_correct": func(ctx context.Context, job *jobs.Context) error {
					if err := job.UseStage(ctx, store.StageAICorrect); err != nil {
						return err
					}
					return errors.New("correction must wait for the standalone job")
				},
			})
	})
	if result, err := oldPool.RunJob(t.Context(), transcription); err != nil || result != nil {
		t.Fatalf("waiting job must yield: %v (%v)", result, err)
	}
	waitForMediaJob(t, server, transcription, "queued", "等待 AI 校正")
	raw, err := server.store.ListSegments(t.Context(), videoB, nil)
	if err != nil || len(raw) != 1 || raw[0]["source_text"] != "Helo world." {
		t.Fatalf("raw subtitles were not saved: %v (%v)", raw, err)
	}
	reply := fmt.Sprintf(`{"corrections":[{"id":%d,"text":"Hello world."}]}`, numberOf(raw[0]["id"]))
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": reply}}},
		})
	}))
	t.Cleanup(model.Close)
	server.environment = map[string]string{
		"VIDORA_CHAT_API_KEY": "test-key", "VIDORA_CHAT_BASE_URL": model.URL, "VIDORA_AI_CORRECTION_PASSES": "1",
	}
	pool := jobs.NewService(server.store, 2, 30, 0.01, nil)
	pool.Register("ai_correct", func(context.Context, *jobs.Context) error {
		return errors.New("test provider failure")
	})
	pool.Register("transcribe", func(ctx context.Context, job *jobs.Context) error {
		return server.runJobSteps(ctx, job, []string{"transcribe", "ai_correct"},
			map[string]func(context.Context, *jobs.Context) error{
				"transcribe": server.jobStepTranscribe,
				"ai_correct": server.jobStepAICorrect,
			})
	})
	pool.Start(t.Context(), true)
	defer pool.Stop(2 * time.Second)
	waitForMediaJob(t, server, correction, "failed", "")
	waitForMediaJob(t, server, transcription, "completed", "")
	corrected, err := server.store.ListSegments(t.Context(), videoB, nil)
	if err != nil || len(corrected) != 1 || corrected[0]["source_text"] != "Hello world." {
		t.Fatalf("corrected subtitles = %v (%v)", corrected, err)
	}
}

func TestMediaStageKeepsPlaceDuringAutomaticRetry(t *testing.T) {
	server, _ := videoTestServer(t)
	videoA, _ := seedVideo(t, server)
	videoB, _ := seedVideo(t, server)
	a := createStageTestJob(t, server, videoA, "transcribe")
	b := createStageTestJob(t, server, videoB, "transcribe")
	fastJobRetries(t)
	jobResumeDelays = []time.Duration{100 * time.Millisecond}
	sleep := jobRetrySleep
	t.Cleanup(func() { jobRetrySleep = sleep })
	checkedWait := false
	jobRetrySleep = func(ctx context.Context, delay time.Duration) error {
		checkedWait = true
		if candidate, err := server.store.ClaimJob(ctx, b, "other-worker", 30); err != nil || candidate != nil {
			return fmt.Errorf("retry wait released its stage: %v (%v)", candidate, err)
		}
		return sleep(ctx, delay)
	}
	tried := false
	pool := jobs.NewService(server.store, 1, 30, 0.01, nil)
	pool.Register("transcribe", func(ctx context.Context, job *jobs.Context) error {
		return server.runJobSteps(ctx, job, []string{"transcribe"},
			map[string]func(context.Context, *jobs.Context) error{
				"transcribe": func(ctx context.Context, job *jobs.Context) error {
					if !tried {
						tried = true
						return &ai.PlainError{Message: "AI 服務回應 429", Status: 429}
					}
					return nil
				},
			})
	})
	finished, err := pool.RunJob(t.Context(), a)
	if err != nil || finished == nil || finished["status"] != "completed" || !checkedWait {
		t.Fatalf("automatic retry did not complete: %v (%v)", finished, err)
	}
}

func TestLegacyTranscriptionSharesFIFOAndRemovesCancelledWaiter(t *testing.T) {
	fixture := audioExportFixture(t, true)
	server, manager := audioExportTestServer(t, nil, false)
	server.logger = slog.New(slog.NewTextHandler(t.Output(), nil))
	firstVideo, _ := seedVideo(t, server)
	syncVideo, _ := seedVideo(t, server)
	lastVideo, _ := seedVideo(t, server)
	setAudioExportSource(t, server, syncVideo, fixture)
	first := createStageTestJob(t, server, firstVideo, "transcribe")
	if job, err := server.store.ClaimJob(t.Context(), first, "first-worker", 30); err != nil || job == nil {
		t.Fatalf("could not claim first transcription: %v (%v)", job, err)
	}
	providerCalled := make(chan struct{}, 1)
	reply := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/audio/transcriptions") {
			http.NotFound(w, r)
			return
		}
		providerCalled <- struct{}{}
		select {
		case <-reply:
			_, _ = fmt.Fprint(w, `{"text":"Queued legacy subtitle.","segments":[{"start":0,"end":1,"text":"Queued legacy subtitle."}]}`)
		case <-ctx.Done():
		}
	}))
	defer model.Close()
	defer cancel()
	server.environment = map[string]string{
		"VIDORA_TRANSCRIPTION_API_KEY": "test-key", "VIDORA_TRANSCRIPTION_BASE_URL": model.URL,
	}
	cookie := signedIn(t, manager, adminTestStaff)
	request := func(ctx context.Context) <-chan *httptest.ResponseRecorder {
		done := make(chan *httptest.ResponseRecorder, 1)
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/api/videos/"+syncVideo+"/transcribe", nil)
		r.RemoteAddr = "127.0.0.1:43210"
		r.AddCookie(cookie)
		go func() {
			w := httptest.NewRecorder()
			server.Handler().ServeHTTP(w, r)
			done <- w
		}()
		return done
	}
	waitUntilQueued := func(done <-chan *httptest.ResponseRecorder) {
		t.Helper()
		waitForMediaQueue(t, "synchronous queue ticket", func() (bool, error) {
			select {
			case w := <-done:
				return false, fmt.Errorf("legacy route returned before admission: %d %s", w.Code, w.Body)
			default:
			}
			var count int
			err := server.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM job_stage_queue WHERE sync_video_id = ?", syncVideo).Scan(&count)
			return count == 1, err
		})
	}
	awaitResponse := func(done <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		t.Helper()
		select {
		case w := <-done:
			return w
		case <-time.After(5 * time.Second):
			t.Fatal("legacy route did not finish")
			return nil
		}
	}
	cancelledContext, stopWaiting := context.WithCancel(ctx)
	defer stopWaiting()
	cancelled := request(cancelledContext)
	waitUntilQueued(cancelled)
	stopWaiting()
	awaitResponse(cancelled)
	var count int
	if err := server.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM job_stage_queue WHERE sync_video_id = ?", syncVideo).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cancelled request left %d tickets (%v)", count, err)
	}
	done := request(ctx)
	waitUntilQueued(done)
	last := createStageTestJob(t, server, lastVideo, "transcribe")
	if _, err := server.store.FinishJob(ctx, first, "first-worker", "completed", "轉錄完成", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-providerCalled:
	case <-time.After(5 * time.Second):
		t.Fatal("legacy transcription did not reach the provider")
	}
	if job, err := server.store.ClaimJob(ctx, last, "last-worker", 30); err != nil || job != nil {
		t.Fatalf("later background job overtook legacy transcription: %v (%v)", job, err)
	}
	close(reply)
	w := awaitResponse(done)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Queued legacy subtitle.") {
		t.Fatalf("legacy response code = %d, response = %s", w.Code, w.Body)
	}
	if job, err := server.store.ClaimJob(ctx, last, "last-worker", 30); err != nil || job == nil {
		t.Fatalf("legacy transcription did not release its stage: %v (%v)", job, err)
	}
}

func TestDisabledCorrectionDoesNotWaitForAnActiveCorrection(t *testing.T) {
	server, _ := videoTestServer(t)
	server.environment = map[string]string{"VIDORA_CHAT_API_KEY": "test-key", "VIDORA_AI_CORRECTION_PASSES": "0"}
	videoA, _ := seedVideo(t, server)
	videoB, _ := seedVideo(t, server)
	first := createStageTestJob(t, server, videoA, "ai_correct")
	if job, err := server.store.ClaimJob(t.Context(), first, "active-worker", 30); err != nil || job == nil {
		t.Fatalf("claim active correction: %v (%v)", job, err)
	}
	if admission, err := server.store.SetJobStage(t.Context(), first, "active-worker", store.StageAICorrect); err != nil || admission != store.StageAdmitted {
		t.Fatalf("admit active correction: %v (%v)", admission, err)
	}
	second := createStageTestJob(t, server, videoB, "transcribe")
	pool := jobs.NewService(server.store, 1, 30, 0.01, nil)
	pool.Register("transcribe", func(ctx context.Context, job *jobs.Context) error {
		return server.runJobSteps(ctx, job, []string{"transcribe", "ai_correct"}, map[string]func(context.Context, *jobs.Context) error{
			"transcribe": func(ctx context.Context, job *jobs.Context) error {
				_, err := job.SaveCheckpoint(ctx, map[string]any{"transcribe": true})
				return err
			},
			"ai_correct": server.jobStepAICorrect,
		})
	})
	finished, err := pool.RunJob(t.Context(), second)
	if err != nil || finished == nil || finished["status"] != "completed" {
		t.Fatalf("disabled correction waited in queue: %v (%v)", finished, err)
	}
}
