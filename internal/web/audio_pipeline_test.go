package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/media"
)

type disconnectAfterSave struct {
	media.Storage
	disconnect context.CancelFunc
	entered    chan struct{}
	resume     chan struct{}
}

func (s disconnectAfterSave) Save(key, source, contentType string) (string, error) {
	close(s.entered)
	<-s.resume
	saved, err := s.Storage.Save(key, source, contentType)
	s.disconnect()
	return saved, err
}

func TestAudioUploadRunsSharedPipeline(t *testing.T) {
	for _, scenario := range []struct {
		name, extension string
		manual          bool
	}{
		{"mp3", "mp3", false}, {"m4a", "m4a", false}, {"wav", "wav", false}, {"saved-without-ai", "wav", true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var calls audioModelCalls
			model := audioPipelineModel(t, &calls)
			server, sessions := uploadTestServer(t)
			providers := map[string]string{
				"VIDORA_TRANSCRIPTION_API_KEY":  "test-key",
				"VIDORA_TRANSCRIPTION_BASE_URL": model.URL,
				"VIDORA_CHAT_API_KEY":           "test-key",
				"VIDORA_CHAT_BASE_URL":          model.URL,
				"VIDORA_AI_CORRECTION_PASSES":   "1",
			}
			server.environment = providers
			if scenario.manual {
				server.environment = nil
			}
			owner := signedIn(t, sessions, adminTestStaff)
			video, err := server.store.CreateVideo(t.Context(), "Audio pipeline", nil, nil, adminTestStaff, "")
			if err != nil {
				t.Fatal(err)
			}
			id := textOf(video["id"])
			base := "/api/videos/" + id
			recording := audioUploadFixture(t, scenario.extension)
			draft := adminRequest(t, server, http.MethodPost, base+"/uploads", owner, "application/json",
				map[string]any{"filename": "recording." + scenario.extension, "size": len(recording), "content_type": "application/octet-stream"})
			if draft.Code != http.StatusCreated {
				t.Fatalf("create upload = %d %s", draft.Code, draft.Body)
			}
			upload := base + "/uploads/" + textOf(decodeJSON(t, draft)["upload"].(map[string]any)["upload_id"])
			half := len(recording) / 2
			for _, chunk := range [][2]int{{0, half}, {half, len(recording)}} {
				written := uploadRequest(t, server, http.MethodPut, upload+"?offset="+strconv.Itoa(chunk[0]),
					owner, "application/octet-stream", recording[chunk[0]:chunk[1]])
				if written.Code != http.StatusOK {
					t.Fatalf("transfer audio = %d %s", written.Code, written.Body)
				}
			}
			query := url.Values{"auto_process": {"1"}, "language_selection": {`{"mode":"fixed","ids":["en"]}`}}
			completeURL := upload + "/complete?" + query.Encode()
			ctx, disconnect := context.WithCancel(t.Context())
			defer disconnect()
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, completeURL, nil)
			request.Host = "localhost"
			request.RemoteAddr = "127.0.0.1:43210"
			request.AddCookie(owner)
			complete := httptest.NewRecorder()
			if scenario.extension == "wav" && !scenario.manual {
				entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				server.storage = disconnectAfterSave{Storage: server.storage, disconnect: disconnect,
					entered: entered, resume: resume}
				go func() {
					defer close(done)
					server.Handler().ServeHTTP(complete, request)
				}()
				select {
				case <-entered:
					legacyStatus := adminRequest(t, server, http.MethodGet, upload, owner, "", nil)
					status := adminRequest(t, server, http.MethodGet, upload+"?include_finalizing=1", owner, "", nil)
					retry := adminRequest(t, server, http.MethodPost, completeURL, owner, "application/json", nil)
					close(resume)
					<-done
					if legacyStatus.Code != http.StatusNotFound || status.Code != http.StatusOK || retry.Code != http.StatusNotFound ||
						decodeJSON(t, status)["upload"].(map[string]any)["finalizing"] != true {
						t.Errorf("concurrent confirmation: legacy GET %d, opted-in GET %d %s, POST %d %s",
							legacyStatus.Code, status.Code, status.Body, retry.Code, retry.Body)
					}
				case <-done:
					t.Fatalf("completion did not reach storage: %d %s", complete.Code, complete.Body)
				}
			} else {
				server.Handler().ServeHTTP(complete, request)
			}
			if complete.Code != http.StatusCreated {
				t.Fatalf("complete upload = %d %s", complete.Code, complete.Body)
			}
			job, _ := decodeJSON(t, complete)["job"].(map[string]any)
			if scenario.manual {
				if job != nil {
					t.Fatalf("auto-processing without AI = %v", job)
				}
				server.environment = providers
				manual := adminRequest(t, server, http.MethodPost, base+"/process", owner, "application/json",
					map[string]any{"language_selection": map[string]any{"mode": "fixed", "ids": []string{"en"}}})
				if manual.Code != http.StatusAccepted {
					t.Fatalf("manual processing = %d %s", manual.Code, manual.Body)
				}
				job, _ = decodeJSON(t, manual)["job"].(map[string]any)
			}
			if job["kind"] != "pipeline" || job["status"] != "queued" {
				t.Fatalf("queued audio job = %v", job)
			}
			jobID := textOf(job["id"])
			repeat := adminRequest(t, server, http.MethodPost, completeURL, owner, "application/json", nil)
			latest := adminRequest(t, server, http.MethodGet, base+"/job", owner, "", nil)
			if repeat.Code != http.StatusConflict || latest.Code != http.StatusOK ||
				decodeJSON(t, latest)["job"].(map[string]any)["id"] != jobID {
				t.Fatalf("recovery did not retain job %s: POST %d, GET %d %s", jobID, repeat.Code, latest.Code, latest.Body)
			}
			pool := jobs.NewService(server.store, 1, 30, 0.05, nil)
			pool.Register("pipeline", server.runVideoJob)
			finished, err := pool.RunJob(t.Context(), jobID)
			if err != nil || finished["status"] != "completed" {
				t.Fatalf("audio pipeline = %v (%v)", finished, err)
			}
			checkpoint, _ := finished["checkpoint"].(map[string]any)
			for _, stage := range []string{"repair_corrections", "transcribe", "ai_correction_done", "translate", "unify_terms", "automatic_chapters", "assets"} {
				if checkpoint[stage] != true {
					t.Fatalf("stage %s did not complete: %v", stage, checkpoint)
				}
			}
			scope := adminTestStaff
			segments, err := server.store.ListSegments(t.Context(), id, &scope)
			if err != nil || len(segments) == 0 || segments[0]["source_text"] != "Test early." {
				t.Fatalf("corrected seekable transcript = %v (%v)", segments, err)
			}
			assets, err := server.store.GetReadingAssets(t.Context(), id, &scope)
			if err != nil || len(assets) == 0 {
				t.Fatalf("reading assets = %v (%v)", assets, err)
			}
			if calls.transcripts.Load() != 1 || calls.translations.Load() != 3 || calls.readings.Load() != 3 {
				t.Fatalf("expected one transcription and two reviews of each draft, got %d/%d/%d", calls.transcripts.Load(), calls.translations.Load(), calls.readings.Load())
			}
			if scenario.manual {
				for _, tc := range []struct {
					query    string
					status   int
					requests int32
				}{
					{"", 200, 3}, {"?review_rounds=0", 200, 1}, {"?review_rounds=1", 200, 2}, {"?review_rounds=2", 200, 3},
					{"?review_rounds=3", 400, 0}, {"?review_rounds=0&review_rounds=2", 400, 0}, {"?review_rounds=", 400, 0},
				} {
					prior := calls.readings.Load()
					resp := adminRequest(t, server, http.MethodPost, base+"/reading"+tc.query, owner, "", nil)
					if resp.Code != tc.status || calls.readings.Load()-prior != tc.requests {
						t.Errorf("reading %q: status %d, requests %d", tc.query, resp.Code, calls.readings.Load()-prior)
					}
				}
			}
		})
	}
}

type audioModelCalls struct {
	transcripts, translations, readings atomic.Int32
}

func audioPipelineModel(t *testing.T, calls *audioModelCalls) *httptest.Server {
	t.Helper()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/audio/transcriptions") {
			calls.transcripts.Add(1)
			_, _ = w.Write([]byte(`{"text":"test early","language":"en","segments":[{"start":0,"end":1,"text":"test early"}]}`))
			return
		}
		var request struct {
			Messages []ai.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) == 0 {
			t.Error("missing model prompt")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		prompt := textOf(request.Messages[len(request.Messages)-1].Content)
		var content any
		for _, batch := range []struct{ marker, field, text string }{
			{"待校正片段：\n", "corrections", "Test early."},
			{"待翻譯片段：\n", "translations", "盡早測試。"},
		} {
			if _, raw, ok := strings.Cut(prompt, batch.marker); ok {
				if batch.field == "translations" {
					calls.translations.Add(1)
				}
				var items []map[string]any
				_ = json.Unmarshal([]byte(raw), &items)
				for _, item := range items {
					item["text"] = batch.text
				}
				content = map[string]any{batch.field: items}
				break
			}
		}
		if content == nil {
			switch {
			case strings.HasPrefix(textOf(request.Messages[0].Content), "你是影片小節編輯"):
				var input struct {
					Transcript []struct {
						SegmentID int64 `json:"segment_id"`
					} `json:"transcript"`
				}
				if err := json.Unmarshal([]byte(prompt), &input); err != nil || len(input.Transcript) == 0 {
					t.Error("missing chapter transcript")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				content = map[string]any{"chapters": []map[string]any{{
					"title": "盡早測試", "start_segment_id": input.Transcript[0].SegmentID,
					"end_segment_id": input.Transcript[len(input.Transcript)-1].SegmentID, "points": []any{},
				}}}
			case strings.Contains(textOf(request.Messages[0].Content), "你是影片學習編輯"):
				calls.readings.Add(1)
				content = map[string]string{
					"intro_original": "This recording is about testing.", "intro_zh": "這段錄音談測試。",
					"summary_original": "The speaker recommends testing early.", "summary_zh": "講者建議盡早測試。",
					"summary_full_original": "## Core conclusion\nTest early.\n\n## Chapter highlights\n- [00:00:00] Setup\n\n## Key quotes\nTest early.\n\n## Action items\n- Add tests.",
					"summary_full_zh":       "## 核心結論\n盡早測試。\n\n## 章節重點\n- [00:00:00] 事前設定\n\n## 關鍵引述\n盡早測試。\n\n## 行動項目\n- 補齊測試。",
				}
			default:
				content = map[string]any{"renderings": []any{}, "terms": []any{}, "fixes": []any{}}
			}
		}
		reply, _ := json.Marshal(content)
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": string(reply)}}},
		})
	}))
	t.Cleanup(model.Close)
	return model
}
