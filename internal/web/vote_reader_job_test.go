package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/store"
)

// voteReader answers the reader's requests and hands all others to the proofreading stub.
type voteReader struct {
	mu       sync.Mutex
	requests []map[string]any
	status   func(call int) int // an HTTP status to fail a request with, or 0
	answers  int                // the sentences it answers in one request, or 0 for all
}

func (v *voteReader) serve(t *testing.T) *httptest.Server {
	t.Helper()
	rest := (&listener{}).serve(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		messages := body["messages"].([]any)
		if !strings.Contains(fmt.Sprint(messages[0]), ai.VoteReaderFormat) {
			data, _ := json.Marshal(body)
			reply, err := http.Post(rest.URL+r.URL.Path, "application/json", strings.NewReader(string(data)))
			if err != nil {
				t.Error(err)
				return
			}
			defer reply.Body.Close()
			var content any
			_ = json.NewDecoder(reply.Body).Decode(&content)
			writeJSON(w, reply.StatusCode, content)
			return
		}
		v.mu.Lock()
		v.requests = append(v.requests, body)
		call := len(v.requests)
		v.mu.Unlock()
		if v.status != nil {
			if status := v.status(call); status != 0 {
				writeJSON(w, status, map[string]any{"error": map[string]any{"message": "model not found"}})
				return
			}
		}
		sentences := []any{}
		for n := 1; strings.Contains(fmt.Sprint(messages[1]), fmt.Sprintf("第 %d 句\n", n)); n++ {
			sentences = append(sentences, map[string]any{"n": n, "edits": []any{map[string]any{"old": "代了", "new": "待了"}}})
		}
		if v.answers > 0 {
			sentences = sentences[:min(v.answers, len(sentences))]
		}
		content, _ := json.Marshal(map[string]any{"sentences": sentences})
		writeJSON(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
	}))
	t.Cleanup(server.Close)
	return server
}

// votedFixture is a video whose Mac heard the given number of sentences three ways.
func votedFixture(t *testing.T, chat *httptest.Server, sentences int, olderMac ...int) *translateJobFixture {
	t.Helper()
	f := newTranslateJobFixture(t, plainSegments("舊版字幕"))
	storage, err := media.NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.server.storage = storage
	path := filepath.Join(t.TempDir(), "fixture.wav")
	if err := os.WriteFile(path, audioUploadFixture(t, "wav"), 0600); err != nil {
		t.Fatal(err)
	}
	key, err := storage.Save("original.wav", path, "audio/wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.store.UpdateVideo(t.Context(), f.videoID, map[string]any{"duration_ms": 2000, "media_key": key, "filename": "original.wav"}, &f.owner); err != nil {
		t.Fatal(err)
	}
	mac := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		segments := []any{}
		for i := range sentences {
			at, text := float64(i)*2/float64(sentences), fmt.Sprintf("第%d位代了三年", i+1)
			vote := map[string]any{"text": "", "complete": true, "others": []any{
				map[string]any{"model": "mlx-local/qwen3-asr-1.7b", "text": strings.Replace(text, "代", "待", 1)},
				map[string]any{"model": "mlx-local/blackbear-asr", "text": text}}}
			if slices.Contains(olderMac, i) {
				delete(vote, "others")
			}
			segments = append(segments, map[string]any{"text": text, "start": at, "end": at + 1.8/float64(sentences), "vote": vote})
		}
		writeJSON(w, 200, map[string]any{"language": "zh", "transcript_mode": "verbatim", "segments": segments})
	}))
	t.Cleanup(mac.Close)
	f.useChat(chat)
	f.server.environment["VIDORA_TRANSCRIPTION_BASE_URL"] = mac.URL
	f.server.environment["VIDORA_TRANSCRIPTION_MODEL"] = ai.LocalMLXModel
	f.server.environment["VIDORA_TRANSCRIPTION_API_KEY"] = "fixture"
	return f
}

func (f *translateJobFixture) readerOn(extra map[string]any) {
	f.t.Helper()
	payload := map[string]any{"enabled": true}
	for name, value := range extra {
		payload[name] = value
	}
	if _, err := f.server.admin.SaveVoteReaderSettings(f.t.Context(), f.owner, payload); err != nil {
		f.t.Fatal(err)
	}
}

func (f *translateJobFixture) transcribeAndCorrect(passes int) (map[string]any, string) {
	finished, messages := f.run("transcribe", map[string]any{"ai_correction": map[string]any{"passes": passes}}, func(ctx context.Context, job *jobs.Context) error {
		if err := f.server.jobStepTranscribe(ctx, job); err != nil {
			return err
		}
		return f.server.jobStepAICorrect(ctx, job)
	})
	if finished["status"] != "completed" {
		f.t.Fatal(finished["error"])
	}
	return finished, strings.Join(messages, "\n")
}

func TestTheReaderDecidesWhatTheRecognisersHeardDifferently(t *testing.T) {
	reader := &voteReader{}
	f := votedFixture(t, reader.serve(t), 7)
	f.readerOn(map[string]any{"prompt": "自己寫的規則", "terms": "示範詞"})
	finished, log := f.transcribeAndCorrect(1)
	text := strings.Join(f.sources(), "")
	if strings.Count(text, "待了三年") != 7 || strings.Contains(text, "代了") {
		t.Errorf("transcript = %s", text)
	}
	if len(reader.requests) != 2 {
		t.Fatalf("%d requests for 7 sentences", len(reader.requests))
	}
	request := reader.requests[0]
	if request["model"] != "gpt-6.1-terra" || request["reasoning_effort"] != "high" || !strings.Contains(fmt.Sprint(request["messages"]), "自己寫的規則") ||
		!strings.Contains(fmt.Sprint(request["messages"]), "可能出現的詞：示範詞") {
		t.Errorf("request = %v", request)
	}
	if !strings.Contains(log, "判讀了 7 句，建議修改其中 7 句") {
		t.Error(log)
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	if checkpoint[voteReadingsKey] != nil || checkpoint[voteReadKey] != nil {
		t.Errorf("the texts stayed with the job: %v", checkpoint)
	}
	archive, _, raw, err := f.server.store.STTSource(t.Context(), f.videoID, f.owner, 1)
	if err != nil || !raw || !strings.Contains(fmt.Sprint(archive), "代了三年") {
		t.Errorf("verbatim transcript = %v, %v", archive, err)
	}
}

func TestTheReaderAsksNothingWhenItIsNotWanted(t *testing.T) {
	for name, c := range map[string]struct {
		on     bool
		passes int
	}{"switched off": {false, 1}, "no AI correction": {true, 0}} {
		t.Run(name, func(t *testing.T) {
			reader := &voteReader{}
			f := votedFixture(t, reader.serve(t), 2)
			if c.on {
				f.readerOn(nil)
			}
			finished, _ := f.transcribeAndCorrect(c.passes)
			if checkpoint, _ := finished["checkpoint"].(map[string]any); checkpoint[voteReadingsKey] != nil {
				t.Error("the texts stayed with the job")
			}
			if text := strings.Join(f.sources(), ""); len(reader.requests) != 0 || strings.Contains(text, "待了") {
				t.Errorf("%d requests, transcript %s", len(reader.requests), text)
			}
		})
	}
}

func TestAReaderThatCannotWorkLeavesTheVote(t *testing.T) {
	reader := &voteReader{status: func(int) int { return http.StatusNotFound }}
	f := votedFixture(t, reader.serve(t), 3)
	f.readerOn(map[string]any{"model": "no-such-model"})
	_, log := f.transcribeAndCorrect(1)
	if text := strings.Join(f.sources(), ""); strings.Count(text, "代了") != 3 {
		t.Errorf("transcript = %s", text)
	}
	if !strings.Contains(log, "有 3 句沒有判讀成功，沿用投票結果") {
		t.Error(log)
	}
}

func TestOnlyWhatTheReaderNeedsIsKept(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("字幕"))
	heard := func(texts ...string) []ai.VoteHeard {
		all := []ai.VoteHeard{}
		for _, text := range texts {
			all = append(all, ai.VoteHeard{Model: "m", Text: text})
		}
		return all
	}
	readings := []ai.VoteReading{{ID: 1, Voted: "一樣", Heard: heard("一樣", "一樣。", "一樣")}, {ID: 2, Voted: "代了", Heard: heard("代了", "待了", "代了")}}
	if kept, err := f.server.readingsToKeep(t.Context(), readings); err != nil || kept != nil {
		t.Errorf("kept while off: %v, %v", kept, err)
	}
	f.readerOn(nil)
	kept, err := f.server.readingsToKeep(t.Context(), readings)
	if err != nil || len(kept) != 2 || kept[0].Heard != nil || kept[0].Voted != "一樣" || len(kept[1].Heard) != 3 {
		t.Errorf("kept = %v, %v", kept, err)
	}
}

func TestAnOlderMacIsNamed(t *testing.T) {
	reader := &voteReader{}
	f := votedFixture(t, reader.serve(t), 3, 0) // the first of three sentences came from it
	f.readerOn(nil)
	_, log := f.transcribeAndCorrect(1)
	if text := strings.Join(f.sources(), ""); strings.Count(text, "待了") != 2 || !strings.Contains(log, "有 1 句來自較舊的 Mac") {
		t.Errorf("transcript %s, %s", text, log)
	}
}

func TestASentenceLeftOutIsAskedOnceMore(t *testing.T) {
	reader := &voteReader{answers: 2}
	f := votedFixture(t, reader.serve(t), 3)
	f.readerOn(nil)
	_, log := f.transcribeAndCorrect(1)
	if text := strings.Join(f.sources(), ""); len(reader.requests) != 2 || strings.Count(text, "待了") != 2 || !strings.Contains(log, "有 1 句沒有判讀成功") {
		t.Errorf("%d requests, transcript %s, %s", len(reader.requests), text, log)
	}
}

func TestARefusedBatchLeavesTheOthers(t *testing.T) {
	reader := &voteReader{status: func(call int) int {
		if call == voteReaderWorkers+2 { // after the first answers
			return http.StatusBadRequest
		}
		return 0
	}}
	sentences := (voteReaderWorkers + 6) * ai.VoteReaderBatch
	f := votedFixture(t, reader.serve(t), sentences)
	f.readerOn(nil)
	_, log := f.transcribeAndCorrect(1)
	if text := strings.Join(f.sources(), ""); strings.Count(text, "待了") != sentences-ai.VoteReaderBatch || !strings.Contains(log, "有 5 句沒有判讀成功") {
		t.Errorf("%d read, %s", strings.Count(text, "待了"), log[max(0, len(log)-800):])
	}
}

func TestAServiceThatStaysDownDoesNotCostTheTranscript(t *testing.T) {
	delays := jobCallRetryDelays
	jobCallRetryDelays = nil
	t.Cleanup(func() { jobCallRetryDelays = delays })
	reader := &voteReader{status: func(int) int { return http.StatusInternalServerError }}
	f := votedFixture(t, reader.serve(t), 2)
	f.readerOn(nil)
	first := error(nil)
	finished, messages := f.run("transcribe", map[string]any{"ai_correction": map[string]any{"passes": 1}}, func(ctx context.Context, job *jobs.Context) error {
		if err := f.server.jobStepTranscribe(ctx, job); err != nil {
			return err
		}
		if first = f.server.jobStepAICorrect(ctx, job); !resumableStageError(ctx, first) {
			return fmt.Errorf("first failure: %v", first)
		}
		if _, err := job.SaveCheckpoint(ctx, map[string]any{store.AutomaticStageResumesKey: 1}); err != nil {
			return err
		}
		return f.server.jobStepAICorrect(ctx, job)
	})
	if finished["status"] != "completed" || !strings.Contains(strings.Join(messages, "\n"), "有 2 句沒有判讀成功") {
		t.Errorf("%v, %v", finished["error"], messages)
	}
}

func TestAnInterruptedReaderPaysForNoBatchTwice(t *testing.T) {
	reader := &voteReader{}
	f := votedFixture(t, reader.serve(t), 7)
	f.readerOn(nil)
	stopped := false
	finished, _ := f.run("transcribe", map[string]any{"ai_correction": map[string]any{"passes": 1}}, func(ctx context.Context, job *jobs.Context) error {
		if err := f.server.jobStepTranscribe(ctx, job); err != nil {
			return err
		}
		video, err := f.server.jobVideo(ctx, job, false)
		if err != nil {
			return err
		}
		if _, err := f.server.readVotes(ctx, job, video); err != nil { // stopped before it was written
			return err
		}
		stopped = true
		if err := f.server.jobStepAICorrect(ctx, job); err != nil {
			return err
		}
		// The next restart finds the result in the transcript already.
		video, err = f.server.jobVideo(ctx, job, false)
		if err != nil {
			return err
		}
		again, err := f.server.readVotes(ctx, job, video)
		if len(again) != 0 {
			t.Errorf("read again: %v", again)
		}
		return err
	})
	if finished["status"] != "completed" || !stopped {
		t.Fatal(finished["error"])
	}
	if text := strings.Join(f.sources(), ""); len(reader.requests) != 2 || strings.Count(text, "待了三年") != 7 {
		t.Errorf("%d requests, transcript %s", len(reader.requests), text)
	}
}

func TestVoteReaderSettingsRoute(t *testing.T) {
	s, m, _ := adminTestServerWith(t, func(*Options) {})
	staff, viewer := signedIn(t, m, adminTestStaff), signedIn(t, m, adminTestViewer)
	const path = "/api/admin/vote-reader"
	if code := adminRequest(t, s, http.MethodPut, path, viewer, "application/json", map[string]any{"enabled": true}).Code; code != http.StatusForbidden {
		t.Errorf("a viewer's change = %d", code)
	}
	saved := adminRequest(t, s, http.MethodPut, path, staff, "application/json", map[string]any{"enabled": true, "prompt": "自己寫的規則"})
	got := adminRequest(t, s, http.MethodGet, path, staff, "", nil)
	if saved.Code != 200 || got.Code != 200 || got.Body.String() != saved.Body.String() || !strings.Contains(got.Body.String(), "自己寫的規則") {
		t.Errorf("saved %d %s, read %d %s", saved.Code, saved.Body, got.Code, got.Body)
	}
}
