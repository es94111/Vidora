package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/store"
)

// translationStub is a fake OpenAI-compatible chat service for the translate
// job. It answers every cue it is asked about with 「譯文：<source>」, except
// that a source containing "stubborn" always comes back blank. The 統一譯法
// requests (待檢查片段／待修正片段) are answered from `mined` and `fixes`, or
// with an unreadable reply when breakUnify is set.
type translationStub struct {
	mu         sync.Mutex
	calls      int
	requested  []string
	prompts    []string
	onCall     func(call int)
	answers    map[string]string
	mined      string
	renderings string
	fixes      map[string]string
	breakUnify bool
}

func newTranslationStub(t *testing.T) (*translationStub, *httptest.Server) {
	t.Helper()
	stub := &translationStub{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &request)
		prompt := ""
		if len(request.Messages) > 0 {
			prompt = request.Messages[len(request.Messages)-1].Content
		}
		items := []map[string]any{}
		if index := strings.LastIndex(prompt, "待翻譯片段：\n"); index >= 0 {
			_ = json.Unmarshal([]byte(prompt[index+len("待翻譯片段：\n"):]), &items)
		}
		fixItems := []map[string]any{}
		hasFix := false
		if index := strings.LastIndex(prompt, "待修正片段：\n"); index >= 0 {
			hasFix = true
			_ = json.Unmarshal([]byte(prompt[index+len("待修正片段：\n"):]), &fixItems)
		}
		extract := strings.Contains(prompt, "待檢查片段：\n")
		mine := strings.Contains(prompt, "譯法清單：\n")
		stub.mu.Lock()
		stub.calls++
		call := stub.calls
		hook := stub.onCall
		stub.prompts = append(stub.prompts, prompt)
		content := ""
		switch {
		case hasFix:
			entries := []map[string]any{}
			for _, item := range fixItems {
				if corrected, ok := stub.fixes[textValue(item["text"])]; ok {
					entries = append(entries, map[string]any{"id": item["id"], "text": corrected})
				}
			}
			encoded, _ := json.Marshal(map[string]any{"fixes": entries})
			content = string(encoded)
		case mine:
			content = stub.mined
			if content == "" {
				content = `{"terms":[]}`
			}
		case extract:
			content = stub.renderings
			if content == "" {
				content = `{"renderings":[]}`
			}
		default:
			entries := []map[string]any{}
			for _, item := range items {
				source := textValue(item["text"])
				stub.requested = append(stub.requested, source)
				text := "譯文：" + source
				if answer, ok := stub.answers[source]; ok {
					text = answer
				}
				if strings.Contains(source, "stubborn") {
					text = ""
				}
				entries = append(entries, map[string]any{"id": item["id"], "text": text})
			}
			encoded, _ := json.Marshal(map[string]any{"translations": entries})
			content = string(encoded)
		}
		if stub.breakUnify && (hasFix || mine || extract) {
			content = "not json"
		}
		stub.mu.Unlock()
		if hook != nil {
			hook(call)
		}
		answer, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	}))
	t.Cleanup(server.Close)
	return stub, server
}

func (stub *translationStub) sources() []string {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	seen := map[string]bool{}
	sources := []string{}
	for _, source := range stub.requested {
		if !seen[source] {
			seen[source] = true
			sources = append(sources, source)
		}
	}
	sort.Strings(sources)
	return sources
}

// translateJobFixture is a video owned by adminTestStaff with the given
// segments, and a job runner wired to the server's real video job steps.
type translateJobFixture struct {
	t       *testing.T
	server  *Server
	videoID string
	owner   string
	pool    *jobs.Service
	manager *auth.Manager
}

func newTranslateJobFixture(t *testing.T, segments []map[string]any) *translateJobFixture {
	t.Helper()
	server, manager := videoTestServer(t)
	ctx := context.Background()
	owner := adminTestStaff
	video, err := server.store.CreateVideo(ctx, "翻譯測試", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID := textValue(video["id"])
	if _, err := server.store.ReplaceSegments(ctx, videoID, segments, &owner, nil); err != nil {
		t.Fatalf("replace segments: %v", err)
	}
	pool := jobs.NewService(server.store, 1, 30, 0.05, func(logging.Level, string, ...any) {})
	return &translateJobFixture{t: t, server: server, videoID: videoID, owner: owner, pool: pool, manager: manager}
}

func (f *translateJobFixture) useChat(stub *httptest.Server) {
	f.server.environment = map[string]string{
		"VIDORA_CHAT_API_KEY":  "test-key",
		"VIDORA_CHAT_BASE_URL": stub.URL,
	}
}

// run creates one job of kind and runs it to its end with handler.
func (f *translateJobFixture) run(kind string, params map[string]any, handler jobs.Handler) (map[string]any, []string) {
	f.t.Helper()
	ctx := context.Background()
	owner := f.owner
	job, err := f.server.store.CreateJob(ctx, store.JobOptions{
		VideoID: f.videoID, Owner: &owner, Kind: kind, Params: params,
	})
	if err != nil {
		f.t.Fatalf("create %s job: %v", kind, err)
	}
	f.pool.Register(kind, handler)
	jobID := textOf(job["id"])
	if _, err := f.pool.RunJob(ctx, jobID); err != nil {
		f.t.Fatalf("run %s job: %v", kind, err)
	}
	finished, err := f.server.store.GetJob(ctx, jobID, nil)
	if err != nil {
		f.t.Fatalf("read job: %v", err)
	}
	events, err := f.server.store.ListJobEvents(ctx, jobID, nil, 500)
	if err != nil {
		f.t.Fatalf("read job events: %v", err)
	}
	messages := make([]string, 0, len(events))
	for _, event := range events {
		messages = append(messages, textValue(event["message"]))
	}
	return finished, messages
}

func (f *translateJobFixture) translations() map[string]string {
	f.t.Helper()
	segments, err := f.server.store.ListSegments(context.Background(), f.videoID, nil)
	if err != nil {
		f.t.Fatalf("list segments: %v", err)
	}
	result := map[string]string{}
	for _, segment := range segments {
		result[textValue(segment["source_text"])] = textValue(segment["translated_text"])
	}
	return result
}

func plainSegments(sources ...string) []map[string]any {
	segments := make([]map[string]any, 0, len(sources))
	for index, source := range sources {
		segments = append(segments, map[string]any{
			"start_ms": index * 1750, "end_ms": index*1750 + 1000, "source_text": source,
		})
	}
	return segments
}

func containsMessage(messages []string, fragment string) bool {
	for _, message := range messages {
		if strings.Contains(message, fragment) {
			return true
		}
	}
	return false
}

// One cue the model never translates no longer fails the job: the rest of the
// video is translated, the cue is reported and stays marked as untranslated.
func TestTranslateJobSkipsStubbornSegmentAndCompletes(t *testing.T) {
	_, chat := newTranslationStub(t)
	f := newTranslateJobFixture(t, plainSegments("one", "two", "stubborn three", "four", "five"))
	f.useChat(chat)
	finished, messages := f.run("translate", nil, f.server.runVideoJob)
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("job status = %q (%v), want completed; log:\n%s", status, finished["error"], strings.Join(messages, "\n"))
	}
	want := map[string]string{
		"one": "譯文：one", "two": "譯文：two", "stubborn three": "",
		"four": "譯文：four", "five": "譯文：five",
	}
	if got := f.translations(); !reflect.DeepEqual(got, want) {
		t.Fatalf("translations = %v, want %v", got, want)
	}
	for _, fragment := range []string{"暫時無法取得譯文", "仍有 1 段字幕未取得譯文"} {
		if !containsMessage(messages, fragment) {
			t.Errorf("job log is missing %q:\n%s", fragment, strings.Join(messages, "\n"))
		}
	}
}

// The missing scope only sends the untranslated cues and keeps every existing
// translation.
func TestTranslateJobMissingScopeKeepsExistingTranslations(t *testing.T) {
	stub, chat := newTranslationStub(t)
	segments := plainSegments("one", "two", "three", "four")
	segments[0]["translated_text"] = "既有一"
	segments[2]["translated_text"] = "既有三"
	f := newTranslateJobFixture(t, segments)
	f.useChat(chat)
	finished, messages := f.run("translate", map[string]any{"scope": translateScopeMissing}, f.server.runVideoJob)
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("job status = %q (%v), want completed; log:\n%s", status, finished["error"], strings.Join(messages, "\n"))
	}
	want := map[string]string{"one": "既有一", "two": "譯文：two", "three": "既有三", "four": "譯文：four"}
	if got := f.translations(); !reflect.DeepEqual(got, want) {
		t.Fatalf("translations = %v, want %v", got, want)
	}
	if got := stub.sources(); !reflect.DeepEqual(got, []string{"four", "two"}) {
		t.Fatalf("requested sources = %v, want only the untranslated cues", got)
	}

	again, messages := f.run("translate", map[string]any{"scope": translateScopeMissing}, f.server.runVideoJob)
	if textValue(again["status"]) != "completed" || !containsMessage(messages, "所有字幕都已有譯文") {
		t.Fatalf("second fill = %v, log:\n%s", again["status"], strings.Join(messages, "\n"))
	}
}

// A check that is not satisfied must not leave a cue without a translation,
// neither in a full run nor in the fill pass that used to repeat the refusal.
func TestTranslateJobKeepsTextTheChecksDoubt(t *testing.T) {
	const doubted, changed = "We waited 45 minutes there.", "It cost 50 dollars."
	for _, params := range []map[string]any{
		{"review_rounds": 2}, {"review_rounds": 0}, {"review_rounds": 2, "scope": translateScopeMissing}, nil,
	} {
		stub, chat := newTranslationStub(t)
		stub.answers = map[string]string{doubted: "我們在那裡等了很久", changed: "花了 80 美元"}
		f := newTranslateJobFixture(t, plainSegments(doubted, changed))
		f.useChat(chat)
		finished, messages := f.run("translate", params, f.server.runVideoJob)
		if got := f.translations(); finished["status"] != "completed" || !reflect.DeepEqual(got, stub.answers) {
			t.Fatalf("%v: %v %v, log = %v", params, finished["status"], got, messages)
		}
		if !containsMessage(messages, "其中 1 段可能改變原意") {
			t.Errorf("%v: log = %v", params, messages)
		}
	}
}

// A retranslation the checks doubt does not replace text that is already there.
// A cue shared with another sentence stays complete.
func TestTranslateJobKeepsExistingTextOverDoubtedDraft(t *testing.T) {
	stub, chat := newTranslationStub(t)
	stub.answers = map[string]string{"It cost 50 dollars.": "花了 80 美元"}
	f := newTranslateJobFixture(t, plainSegments("It cost 50 dollars.", "Shared one.", "Alone."))
	f.useChat(chat)
	ctx := context.Background()
	segments, err := f.server.store.ListSegments(ctx, f.videoID, &f.owner)
	if err != nil {
		t.Fatal(err)
	}
	ids := []any{segments[0]["id"], segments[1]["id"]}
	if _, err := f.server.store.UpdateTranslations(ctx, f.videoID, []store.TranslationText{
		{ID: numberOf(segments[0]["id"]), Text: "人工修訂"}, {ID: numberOf(segments[1]["id"])}, {ID: numberOf(segments[2]["id"]), Text: "舊譯文"},
	}, &f.owner, nil, []any{
		map[string]any{"text": "人工修訂", "start_ms": 0, "end_ms": 2750, "source_segment_ids": ids},
		map[string]any{"text": "舊譯文", "start_ms": 3500, "end_ms": 4500, "source_segment_ids": []any{segments[2]["id"]}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	finished, messages := f.run("translate", map[string]any{"review_rounds": 1}, f.server.runVideoJob)
	want := map[string]string{"It cost 50 dollars.": "人工修訂", "Shared one.": "", "Alone.": "譯文：Alone."}
	if got := f.translations(); finished["status"] != "completed" || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v, log = %v", finished["status"], got, messages)
	}
	if !containsMessage(messages, "保留 2 段原有字幕") {
		t.Errorf("log = %v", messages)
	}
}

func TestTranslationPreviewKeepsDoubtedDraft(t *testing.T) {
	stub, chat := newTranslationStub(t)
	stub.answers = map[string]string{"It cost 50 dollars.": "花了 80 美元"}
	f := newTranslateJobFixture(t, plainSegments("It cost 50 dollars.", "Keep it."))
	f.useChat(chat)
	finished, messages := f.run("translate_preview", map[string]any{"review_rounds": 1}, f.server.runVideoJob)
	if finished["status"] != "completed" || !containsMessage(messages, "可能改變原意") {
		t.Fatalf("%v (%v), log = %v", finished["status"], finished["error"], messages)
	}
}

func TestTranslateJobKeepsFirstBatchWithSeveralBlankReplies(t *testing.T) {
	stub, chat := newTranslationStub(t)
	sources := []string{"stubborn a", "stubborn b", "stubborn c", "stubborn d"}
	for i := len(sources); i <= transcriptBatchSize; i++ {
		sources = append(sources, fmt.Sprintf("caption %d", i))
	}
	f := newTranslateJobFixture(t, plainSegments(sources...))
	f.useChat(chat)
	if _, err := f.server.store.DB().ExecContext(context.Background(),
		"UPDATE transcript_segments SET id = 16834 + ordinal WHERE video_id = ?", f.videoID); err != nil {
		t.Fatal(err)
	}
	finished, messages := f.run("translate", map[string]any{"scope": translateScopeMissing}, f.server.runVideoJob)
	if finished["status"] != "completed" {
		t.Fatalf("job = %v (%v), want completed", finished["status"], finished["error"])
	}
	translations := f.translations()
	for _, source := range sources[4:] {
		if got := translations[source]; got != "譯文："+source {
			t.Errorf("translation for %q = %q", source, got)
		}
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	wantRequests := append([]string{}, sources[:transcriptBatchSize]...)
	wantRequests = append(wantRequests, sources[:4]...)
	wantRequests = append(wantRequests, sources[:4]...)
	wantRequests = append(wantRequests, sources[transcriptBatchSize:]...)
	if !reflect.DeepEqual(stub.requested, wantRequests) {
		t.Errorf("requested = %v, want %v", stub.requested, wantRequests)
	}
	if !containsMessage(messages, "16834, 16835, 16836, 16837") || !containsMessage(messages, "仍有 4 段字幕未取得譯文") {
		t.Errorf("missing cue evidence: %v", messages)
	}
}

func TestTranslateJobEmptyBatchPolicy(t *testing.T) {
	for _, tt := range []struct {
		name     string
		batches  []bool
		status   string
		saved    int
		lastSeen int
	}{
		{"recovers and resets", []bool{false, true, false, true}, "completed", 40, 3},
		{"stops after two", []bool{true, false, false, true}, "failed", 20, 2},
		{"single with no results", []bool{false}, "failed", 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stub, chat := newTranslationStub(t)
			var sources []string
			for index, works := range tt.batches {
				prefix := "stubborn"
				if works {
					prefix = "caption"
				}
				for offset := range transcriptBatchSize {
					sources = append(sources, fmt.Sprintf("%s %d %d", prefix, index, offset))
				}
			}
			f := newTranslateJobFixture(t, plainSegments(sources...))
			f.useChat(chat)
			finished, messages := f.run("translate", map[string]any{"scope": translateScopeMissing}, f.server.runVideoJob)
			if finished["status"] != tt.status {
				t.Fatalf("job = %v (%v), want %s", finished["status"], finished["error"], tt.status)
			}
			saved := 0
			for _, translation := range f.translations() {
				if translation != "" {
					saved++
				}
			}
			if saved != tt.saved || len(stub.sources()) != (tt.lastSeen+1)*transcriptBatchSize {
				t.Fatalf("saved = %d, requested %d, log = %v", saved, len(stub.sources()), messages)
			}
		})
	}
}

func TestTranslateJobCancellationDuringRepairProtectsSubtitles(t *testing.T) {
	stub, chat := newTranslationStub(t)
	f := newTranslateJobFixture(t, plainSegments("first", "stubborn second"))
	f.useChat(chat)
	finished, _ := f.run("translate", map[string]any{"scope": translateScopeMissing}, func(ctx context.Context, job *jobs.Context) error {
		stub.mu.Lock()
		stub.onCall = func(call int) {
			if call == 2 {
				if _, err := f.server.store.RequestJobCancel(ctx, job.JobID, &f.owner); err != nil {
					t.Errorf("cancel job: %v", err)
				}
			}
		}
		stub.mu.Unlock()
		return f.server.runVideoJob(ctx, job)
	})
	if finished["status"] != "cancelled" || f.translations()["first"] != "" {
		t.Fatalf("job = %v, subtitles = %v", finished["status"], f.translations())
	}
}

func TestTranslateJobLostLeaseDuringRequestProtectsSubtitles(t *testing.T) {
	stub, chat := newTranslationStub(t)
	f := newTranslateJobFixture(t, plainSegments("first"))
	f.useChat(chat)
	finished, _ := f.run("translate", map[string]any{"scope": translateScopeMissing}, func(ctx context.Context, job *jobs.Context) error {
		stub.mu.Lock()
		stub.onCall = func(int) {
			if _, err := f.server.store.DB().ExecContext(ctx, "UPDATE processing_jobs SET lease_owner = ? WHERE id = ?", "next-worker", job.JobID); err != nil {
				t.Errorf("change worker: %v", err)
			}
		}
		stub.mu.Unlock()
		return f.server.runVideoJob(ctx, job)
	})
	if finished["status"] != "running" || f.translations()["first"] != "" {
		t.Fatalf("job = %v, subtitles = %v", finished["status"], f.translations())
	}
}

func TestTranslateJobFullSweepStopsWithWarnings(t *testing.T) {
	_, chat := newTranslationStub(t)
	var sources []string
	for index := range 3 {
		sources = append(sources, fmt.Sprintf("translated %d", index))
		for offset := range transcriptBatchSize - 1 {
			sources = append(sources, fmt.Sprintf("stubborn %d %d", index, offset))
		}
	}
	f := newTranslateJobFixture(t, plainSegments(sources...))
	f.useChat(chat)
	finished, messages := f.run("translate", nil, f.server.runVideoJob)
	if finished["status"] != "completed" || !containsMessage(messages, "連續兩批字幕未取得任何可用譯文") {
		t.Fatalf("job = %v (%v), log = %v", finished["status"], finished["error"], messages)
	}
	translated := f.translations()
	for index := range 3 {
		source := fmt.Sprintf("translated %d", index)
		if translated[source] != "譯文："+source {
			t.Errorf("%s = %q", source, translated[source])
		}
	}
}

func TestTranslateAutomaticStageDoesNotResumeAfterNoResults(t *testing.T) {
	fastJobRetries(t)
	for _, count := range []int{1, 2*transcriptBatchSize + 1} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			stub, chat := newTranslationStub(t)
			sources := make([]string, count)
			for i := range sources {
				sources[i] = fmt.Sprintf("stubborn %d", i)
			}
			f := newTranslateJobFixture(t, plainSegments(sources...))
			f.useChat(chat)
			resumes := 0
			finished, _ := f.run("pipeline", nil, func(ctx context.Context, job *jobs.Context) error {
				err := f.server.runStageWithResume(ctx, job, "translate", f.server.jobStepTranslate, &resumes)
				if numberOf(job.Checkpoint["translated_through_id"]) != 0 {
					t.Error("cursor advanced without a translation write")
				}
				return err
			})
			if finished["status"] != "failed" || resumes != 0 || len(stub.sources()) != min(count, 2*transcriptBatchSize) {
				t.Fatalf("job = %v (%v), resumes = %d, requests = %d", finished["status"], finished["error"], resumes, len(stub.sources()))
			}
		})
	}
}

func TestTranslateJobFullSweepProviderErrorRetainsMainResult(t *testing.T) {
	_, chat := newTranslationStub(t)
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 3 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"provider declined follow-up"}}`)
			return
		}
		chat.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(provider.Close)
	f := newTranslateJobFixture(t, plainSegments("first", "stubborn second"))
	f.useChat(provider)
	finished, messages := f.run("translate", nil, f.server.runVideoJob)
	if finished["status"] != "completed" || f.translations()["first"] != "譯文：first" ||
		!containsMessage(messages, "provider declined follow-up") || !containsMessage(messages, "仍有 1 段字幕未取得譯文") {
		t.Fatalf("job = %v (%v), translations = %v, log = %v", finished["status"], finished["error"], f.translations(), messages)
	}
}

// A batch whose source changed while it was translated is skipped instead of
// failing the job; the closing fill pass translates the new text.
func TestTranslateJobSkipsBatchWhoseSourceChanged(t *testing.T) {
	stub, chat := newTranslationStub(t)
	f := newTranslateJobFixture(t, plainSegments("one", "two", "three"))
	f.useChat(chat)
	segments, err := f.server.store.ListSegments(context.Background(), f.videoID, nil)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	edited := int64(numberOf(segments[1]["id"]))
	stub.onCall = func(call int) {
		if call != 1 {
			return
		}
		owner := f.owner
		if _, err := f.server.store.UpdateSegment(context.Background(), f.videoID, edited,
			map[string]any{"source_text": "two edited"}, &owner); err != nil {
			t.Errorf("edit segment: %v", err)
		}
	}
	finished, messages := f.run("translate", nil, f.server.runVideoJob)
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("job status = %q (%v), want completed; log:\n%s", status, finished["error"], strings.Join(messages, "\n"))
	}
	want := map[string]string{"one": "譯文：one", "two edited": "譯文：two edited", "three": "譯文：three"}
	if got := f.translations(); !reflect.DeepEqual(got, want) {
		t.Fatalf("translations = %v, want %v", got, want)
	}
	if !containsMessage(messages, "時字幕已變更，略過寫入") {
		t.Errorf("job log does not report the skipped batch:\n%s", strings.Join(messages, "\n"))
	}
}

// A transcription without a chat service still succeeds; its translate step
// is skipped and says so.
func TestTranscribeJobSkipsTranslationWithoutChatAI(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("one", "two"))
	f.server.environment = map[string]string{}
	finished, messages := f.run("transcribe", nil, f.server.jobStepTranslate)
	if status := textValue(finished["status"]); status != "completed" {
		t.Fatalf("job status = %q (%v), want completed", status, finished["error"])
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	if checkpoint["translate_skipped"] != "no_chat_provider" || checkpoint["translate"] != true {
		t.Fatalf("checkpoint = %v, want the translate step skipped", checkpoint)
	}
	if !containsMessage(messages, "未設定對話 AI，略過翻譯") {
		t.Errorf("job log does not explain the skip:\n%s", strings.Join(messages, "\n"))
	}
	if got := f.translations(); got["one"] != "" || got["two"] != "" {
		t.Fatalf("translations = %v, want none", got)
	}
}

// A transcription fills the translations of its fresh subtitles before the
// automatic chapters read them.
func TestTranscribeJobTranslatesBeforeChapters(t *testing.T) {
	steps, ok := jobStepSequence("transcribe")
	want := []string{"transcribe", "ai_correct", "tidy", "translate", "unify_terms", "automatic_chapters"}
	if !ok || !reflect.DeepEqual(steps, want) {
		t.Fatalf("transcribe steps = %v, want %v", steps, want)
	}
	job := &jobs.Context{Kind: "transcribe", Params: map[string]any{}}
	if translateScope(job) != translateScopeMissing {
		t.Fatal("the transcribe job must only fill missing translations")
	}
}

func TestReviewRoundJSONIntegers(t *testing.T) {
	for _, value := range []json.Number{"1.0", "1e0", "1", "0.1e1", "100e-2"} {
		params := map[string]any{}
		if err := pinBodyReviewRounds(params, map[string]any{"review_rounds": value}); err != nil || params["review_rounds"] != 1 {
			t.Fatalf("%v: %v %v", value, params, err)
		}
	}
}

func TestCreateTranslateJobValidatesScope(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID, _ := seedVideo(t, server)
	server.environment = map[string]string{"VIDORA_CHAT_API_KEY": "test-key"}
	if _, err := server.db.ExecContext(context.Background(),
		"UPDATE videos SET media_key = ? WHERE id = ?", "media/test.mkv", videoID); err != nil {
		t.Fatalf("set media key: %v", err)
	}
	bad := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/jobs", cookie,
		"application/json", map[string]any{"kind": "translate", "scope": "everything"})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("bad scope status = %d, want 400 (%s)", bad.Code, bad.Body)
	}
	if message := textValue(decodeJSON(t, bad)["error"]); message != messageTranslateScopeInvalid {
		t.Fatalf("bad scope error = %q", message)
	}
	server.environment["VIDORA_TRANSCRIPTION_API_KEY"] = "test-key"
	refetch := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/jobs", cookie,
		"application/json", map[string]any{"kind": "refetch", "review_rounds": 3})
	if refetch.Code != http.StatusBadRequest || !strings.Contains(refetch.Body.String(), "複審輪數") {
		t.Fatalf("refetch review validation: %d %s", refetch.Code, refetch.Body)
	}
	for _, endpoint := range []string{"jobs", "process"} {
		for _, invalid := range []any{3, -1, 1.5, nil, true, "1", "", json.Number("1.00000000000000001"), json.Number("1e-400")} {
			badRounds := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/"+endpoint, cookie,
				"application/json", map[string]any{"kind": "pipeline", "review_rounds": invalid})
			if badRounds.Code != http.StatusBadRequest || !strings.Contains(badRounds.Body.String(), "複審輪數") {
				t.Fatalf("%s accepted %#v or returned wrong error: %d %s", endpoint, invalid, badRounds.Code, badRounds.Body)
			}
		}
	}
	raw, err := os.ReadFile("../../tests/fixtures/dataset.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Request map[string]any `json:"translation_review_request"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	created := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/jobs", cookie,
		"application/json", fixture.Request)
	if created.Code != http.StatusAccepted {
		t.Fatalf("missing scope status = %d, want 202 (%s)", created.Code, created.Body)
	}
	job, _ := decodeJSON(t, created)["job"].(map[string]any)
	params, _ := job["params"].(map[string]any)
	if params["scope"] != translateScopeMissing || numberOf(params["review_rounds"]) != 2 {
		t.Fatalf("job params = %v, want scope missing with two reviews", params)
	}
}

func TestMissingTranslationSegmentsMatchesTheViewerRule(t *testing.T) {
	segments := []map[string]any{
		{"id": int64(1), "start_ms": 0, "end_ms": 1000, "source_text": "translated", "translated_text": "有"},
		{"id": int64(2), "start_ms": 1000, "end_ms": 2000, "source_text": "named by a cue", "translated_text": ""},
		{"id": int64(3), "start_ms": 2000, "end_ms": 3000, "source_text": "under an unlinked cue", "translated_text": ""},
		{"id": int64(4), "start_ms": 3000, "end_ms": 4000, "source_text": "  ", "translated_text": ""},
		{"id": int64(5), "start_ms": 4000, "end_ms": 5000, "source_text": "missing", "translated_text": " "},
	}
	cues := []map[string]any{
		{"start_ms": 1000, "end_ms": 2000, "text": "譯", "source_segment_ids": []any{"2"}},
		{"start_ms": 2500, "end_ms": 2800, "text": "獨立", "source_segment_ids": []any{}},
		{"start_ms": 4000, "end_ms": 5000, "text": "  ", "source_segment_ids": []any{json.Number("5")}},
	}
	got := []string{}
	for _, segment := range captions.Untranslated(segments, cues) {
		got = append(got, fmt.Sprint(segment["id"]))
	}
	if !reflect.DeepEqual(got, []string{"5"}) {
		t.Fatalf("missing = %v, want only segment 5", got)
	}
}
