package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/store"
)

func TestSTTReviewOwnerArchiveConcurrencyAndAudio(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
	ctx := t.Context()
	storage, err := media.NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, m, _ := adminTestServerWith(t, func(o *Options) { o.Media = storage; o.Store = o.Admin.Store })
	who := adminTestStaff
	cookie := signedIn(t, m, who)
	video, err := s.store.CreateVideo(ctx, "逐字稿", nil, nil, who, "")
	if err != nil {
		t.Fatal(err)
	}
	id := textOf(video["id"])
	path := filepath.Join(t.TempDir(), "source.wav")
	if err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=500:duration=9", path).Run(); err != nil {
		t.Fatal(err)
	}
	key, err := storage.Save("speech.wav", path, "audio/wav")
	if err != nil {
		t.Fatal(err)
	}
	video, err = s.store.UpdateVideo(ctx, id, map[string]any{"media_key": key, "filename": "original.wav", "duration_ms": 9000}, &who)
	if err != nil {
		t.Fatal(err)
	}
	original := "嗯，我我想先说明这里的时间是十二点，不是两点。"
	rows := []map[string]any{{"start_ms": 500, "end_ms": 7600, "source_text": original}}
	if _, err := s.store.ReplaceSegments(ctx, id, rows, &who, nil); err != nil {
		t.Fatal(err)
	}
	request := func(method, route string, payload any, code int) *httptest.ResponseRecorder {
		t.Helper()
		rec := adminRequest(t, s, method, "/api/admin/stt"+route, cookie, "application/json", payload)
		if rec.Code != code {
			t.Fatalf("%s %s status %d want %d: %.256s", method, route, rec.Code, code, rec.Body.String())
		}
		return rec
	}
	samples := "/samples?video_id=" + id
	download := "/export?video_id=" + id
	if resp := adminRequest(t, s, "GET", "/api/admin/stt"+samples, signedIn(t, m, adminTestViewer), "", nil); resp.Code != 403 {
		t.Fatal(resp.Code)
	}
	other, err := s.store.CreateVideo(ctx, "其他人", nil, nil, adminTestViewer, "")
	if err != nil {
		t.Fatal(err)
	}
	request("GET", "/samples?video_id="+textOf(other["id"]), nil, 404)
	list := request("GET", "", nil, 200)
	if !strings.Contains(list.Body.String(), id) || strings.Contains(list.Body.String(), "其他人") {
		t.Fatal("wrong library", list.Body)
	}
	if !strings.Contains(request("GET", samples, nil, 200).Body.String(), `"raw":false`) {
		t.Fatal("old captions presented as raw")
	}
	position, err := s.store.EnqueueSyncTranscription(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	lease := store.SubtitleWriteLease{SyncPosition: position}
	if _, err = s.store.SaveVerbatim(ctx, id, rows, &who, ai.LocalMLXModel, lease); err != nil {
		t.Fatal(err)
	}
	revision, err := s.store.SubtitleRevision(ctx, id, &who)
	if err != nil {
		t.Fatal(err)
	}
	rows[0]["source_text"] = "現在看到的字幕已經過修改。"
	if _, err = s.store.PrepareTranscript(ctx, id, rows, &who, revision, lease); err != nil {
		t.Fatal(err)
	}
	if err = s.store.ReleaseSyncTranscription(ctx, position); err != nil {
		t.Fatal(err)
	}
	var data struct {
		Raw     bool
		Model   string
		Samples []reviewSample
	}
	resp := request("GET", samples, nil, 200)
	if err := json.Unmarshal(resp.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if !data.Raw || data.Model != ai.LocalMLXModel || len(data.Samples) != 1 || data.Samples[0].Hint != original || data.Samples[0].Review.Text != "" {
		t.Fatalf("bad raw archive: %s", resp.Body)
	}
	request("GET", download, nil, 422)
	payload := map[string]any{"revision": 0, "id": data.Samples[0].ID, "status": "approved", "language": "zh", "text": ""}
	request("PUT", samples, payload, 400)
	payload["text"] = "⋯⋯"
	request("PUT", samples, payload, 400)
	payload["text"] = "嗯，我我想先說明這裡的時間是十二點，不是兩點。"
	request("PUT", samples, payload, 200)
	request("PUT", samples, payload, 409)
	result := request("GET", download, nil, 200)
	if !strings.Contains(result.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("private audio may be cached")
	}
	archive, err := zip.NewReader(bytes.NewReader(result.Body.Bytes()), int64(result.Body.Len()))
	if err != nil || len(archive.File) != 2 {
		t.Fatal("expected WAV + manifest", err)
	}
	for _, file := range archive.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if file.Name == "manifest.jsonl" {
			var item map[string]any
			if json.Unmarshal(body, &item) != nil || item["text"] != payload["text"] || item["approved"] != true || bytes.Contains(body, []byte(who)) {
				t.Fatal("training manifest is not verified")
			}
		} else if !bytes.HasPrefix(body, []byte("RIFF")) || len(body) < 7*32000 {
			t.Fatal("missing audio")
		}
	}
	current, err := s.store.ListSegments(ctx, id, &who)
	if err != nil || current[0]["source_text"] != rows[0]["source_text"] {
		t.Fatal("review modified active subtitles")
	}
	payload["revision"], payload["status"] = 1, "rejected"
	request("PUT", samples, payload, 200)
	request("GET", download, nil, 422)
}

func TestLocalMLXIsolation(t *testing.T) {
	if ai.LocalMLXEndpoint("https://example.org/v1") || !ai.LocalMLXEndpoint("http://100.69.12.4:8766/v1") {
		t.Fatal("wrong local network")
	}
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("audio sent to backup service") }))
	defer fallback.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("transcript_mode") != "verbatim" || r.FormValue("prompt") != "" {
			t.Error("unexpected mode or prompt")
		}
		http.Redirect(w, r, fallback.URL, http.StatusTemporaryRedirect)
	}))
	defer local.Close()
	s := &Server{}
	_, err := s.transcribeAudioTracked(t.Context(), nil, ai.Provider{Model: ai.LocalMLXModel, BaseURL: local.URL, APIKey: "fixture", Fallbacks: []ai.Provider{{BaseURL: fallback.URL, Model: "other", APIKey: "unused"}}}, "admin_stt_test.go", "zh", nil)
	if err == nil {
		t.Fatal("redirect must fail")
	}
}

func TestLocalMLXUsesAnotherMacWhenOneIsGone(t *testing.T) {
	var calls atomic.Int32
	mac := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeJSON(w, 200, map[string]any{"transcript_mode": "verbatim", "segments": []any{map[string]any{"text": "好", "start": 0, "end": 1}}})
	}))
	defer mac.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	provider := func(peers string) ai.Provider {
		return ai.EnvironmentTranscriptionProvider(map[string]string{"VIDORA_TRANSCRIPTION_MODEL": ai.LocalMLXModel,
			"VIDORA_TRANSCRIPTION_API_KEY": "fixture", "VIDORA_TRANSCRIPTION_BASE_URL": gone.URL, ai.LocalMLXMoreEnv: peers})
	}
	s := &Server{}
	if _, err := s.transcribeAudioTracked(t.Context(), nil, provider(mac.URL+"/v1"), "admin_stt_test.go", "zh", nil); err != nil || calls.Load() != 1 {
		t.Fatalf("%d calls, %v", calls.Load(), err)
	}
	// One public address among them, and no Mac gets the recording.
	if _, err := s.transcribeAudioTracked(t.Context(), nil, provider(mac.URL+"/v1, https://example.org/v1"), "admin_stt_test.go", "zh", nil); err == nil || calls.Load() != 1 {
		t.Fatalf("%d calls, %v", calls.Load(), err)
	}
}

// Audio meant for a Mac stays off the cloud whichever way the Mac was set up, and a Mac
// chosen on the page counts even when the environment names one too.
func TestMacChosenOnThePageComesFirst(t *testing.T) {
	s, _, managed := adminTestServerWith(t, func(opts *Options) {
		opts.Environment = map[string]string{"VIDORA_TRANSCRIPTION_MODEL": ai.LocalMLXModel, "VIDORA_TRANSCRIPTION_API_KEY": "fixture",
			"VIDORA_TRANSCRIPTION_BASE_URL": "http://100.64.0.10:8766/v1", ai.LocalMLXMoreEnv: "http://100.64.0.11:8766/v1"}
	})
	if err := managed.SyncUsers(t.Context()); err != nil {
		t.Fatal(err)
	}
	key, err := managed.SaveKey(t.Context(), adminTestStaff, map[string]any{"name": "Speech", "secret": "fake-key-for-tests"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	save := func(payload map[string]any) {
		t.Helper()
		payload["name"], payload["kind"], payload["key_id"] = "Speech", "transcription", textOf(key["id"])
		if _, err := managed.SaveService(t.Context(), adminTestStaff, payload, nil); err != nil {
			t.Fatal(err)
		}
	}
	uses := func(baseURL, voters string) {
		t.Helper()
		provider, err := s.transcriptionProvider(t.Context())
		if err != nil || provider.BaseURL != baseURL || provider.Voters != voters || len(provider.Peers) != 1 || len(provider.Fallbacks) != 0 {
			t.Fatalf("uses %s, voters %q, peers %v, backups %d, %v", provider.BaseURL, provider.Voters, provider.Peers, len(provider.Fallbacks), err)
		}
	}
	uses("http://100.64.0.10:8766/v1", "")
	save(map[string]any{"base_url": "https://api.example.com/v1", "model": "whisper-1", "is_default": true})
	uses("http://100.64.0.10:8766/v1", "")
	save(map[string]any{"base_url": "http://100.64.0.12:8766/v1", "model": ai.LocalMLXModel, "voters": ai.VotersOff, "is_default": true})
	uses("http://100.64.0.12:8766/v1", ai.VotersOff)
}

// The Mac gets the models chosen for the service and must say it used them.
func TestLocalMLXUsesTheChosenModels(t *testing.T) {
	const voters = "mlx-local/qwen3-asr-1.7b,mlx-local/blackbear-asr"
	var asked atomic.Value
	old := false
	mac := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.FormValue("model") + "|" + r.FormValue("voters"))
		reply := map[string]any{"transcript_mode": "verbatim", "segments": []any{map[string]any{"text": "好", "start": 0, "end": 1}}}
		if !old {
			reply["models"] = []string{r.FormValue("model")}
			if v := r.FormValue("voters"); v != "off" {
				reply["models"] = append([]string{r.FormValue("model")}, strings.Split(v, ",")...)
			}
		}
		writeJSON(w, 200, reply)
	}))
	defer mac.Close()
	s := &Server{}
	try := func(voters string) error {
		_, err := s.transcribeAudioTracked(t.Context(), nil, ai.Provider{Model: ai.LocalMLXModel, BaseURL: mac.URL, APIKey: "fixture", Voters: voters}, "admin_stt_test.go", "zh", nil)
		return err
	}
	for _, choice := range []string{voters, ai.VotersOff, ""} {
		if err := try(choice); err != nil || asked.Load() != ai.LocalMLXModel+"|"+choice {
			t.Fatalf("%q: asked for %v, %v", choice, asked.Load(), err)
		}
	}
	old = true
	if err := try(voters); err == nil || !strings.Contains(err.Error(), "更新 Mac") {
		t.Fatalf("an older worker passed: %v", err)
	}
	if providerSignature(ai.Provider{Voters: voters}) == providerSignature(ai.Provider{}) {
		t.Error("clips heard by other models would be reused")
	}
}

// The vote becomes the working transcript, with or without proofreading after it. What
// the main recogniser heard stays in the archive.
func TestLocalMLXVoteKeepsTheVerbatimTranscript(t *testing.T) {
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
	video, err := f.server.store.UpdateVideo(t.Context(), f.videoID, map[string]any{"duration_ms": 2000, "media_key": key, "filename": "original.wav"}, &f.owner)
	if err != nil {
		t.Fatal(err)
	}
	mac := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"language": "zh", "transcript_mode": "verbatim", "segments": []any{
			map[string]any{"text": "先看公寓流量", "start": 0, "end": 0.8, "vote": map[string]any{"text": "先看公域流量", "complete": true},
				"words": []any{map[string]any{"word": "先看", "start": 0, "end": 0.3}, map[string]any{"word": "公寓", "start": 0.3, "end": 0.6}}},
			map[string]any{"text": "再看下一頁", "start": 1, "end": 1.8, "vote": map[string]any{"text": "", "complete": false}},
		}})
	}))
	defer mac.Close()
	f.useChat((&listener{}).serve(t))
	f.server.environment["VIDORA_TRANSCRIPTION_BASE_URL"] = mac.URL
	f.server.environment["VIDORA_TRANSCRIPTION_MODEL"] = ai.LocalMLXModel
	f.server.environment["VIDORA_TRANSCRIPTION_API_KEY"] = "fixture"
	finished, messages := f.run("transcribe", map[string]any{"ai_correction": map[string]any{"passes": 0}}, func(ctx context.Context, job *jobs.Context) error {
		if err := f.server.jobStepTranscribe(ctx, job); err != nil {
			return err
		}
		return f.server.jobStepAICorrect(ctx, job)
	})
	if finished["status"] != "completed" {
		t.Fatal(finished["error"])
	}
	rows, err := f.server.store.ListSegments(t.Context(), f.videoID, &f.owner)
	if err != nil || len(rows) != 2 || rows[0]["source_text"] != "先看公域流量" || rows[1]["source_text"] != "再看下一頁" {
		t.Fatalf("live transcript %v, %v", rows, err)
	}
	if words, _ := rows[0]["word_timings"].([]any); len(words) == 0 {
		t.Error("the vote lost the word times")
	}
	archive, _, raw, err := f.server.store.STTSource(t.Context(), f.videoID, f.owner, sourceVersion(video))
	if err != nil || !raw || len(archive) != 2 || archive[0]["source_text"] != "先看公寓流量" {
		t.Fatalf("archive %v, %v", archive, err)
	}
	if log := fmt.Sprint(messages); !strings.Contains(log, "核對了 2 句，其中 1 句") || !strings.Contains(log, "有 1 句沒有取得") {
		t.Error(log)
	}
}

func TestLocalMLXTranscribeBeforeAnyCorrection(t *testing.T) {
	for _, passes := range []int{0, 1} {
		t.Run(fmt.Sprint(passes), func(t *testing.T) {
			f := newTranslateJobFixture(t, plainSegments("舊版字幕"))
			ctx := t.Context()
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
			video, err := f.server.store.UpdateVideo(ctx, f.videoID, map[string]any{"duration_ms": 2000, "media_key": key, "filename": "original.wav"}, &f.owner)
			if err != nil {
				t.Fatal(err)
			}
			original := "嗯，我我想说王小名。"
			var calls atomic.Int32
			local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.FormValue("transcript_mode") != "verbatim" || r.FormValue("model") != ai.LocalMLXModel || r.FormValue("prompt") != "" {
					t.Error("unexpected decoding mode")
				}
				writeJSON(w, 200, map[string]any{"language": "zh", "transcript_mode": "verbatim", "segments": []any{map[string]any{"text": original, "start": 0, "end": 1.8}}})
			}))
			defer local.Close()
			chat := &listener{}
			f.useChat(chat.serve(t))
			f.server.environment["VIDORA_TRANSCRIPTION_BASE_URL"] = local.URL
			f.server.environment["VIDORA_TRANSCRIPTION_MODEL"] = ai.LocalMLXModel
			f.server.environment["VIDORA_TRANSCRIPTION_API_KEY"] = "fixture"
			first := int64(0)
			if _, err := f.server.store.SaveCorrectionLexicon(ctx, f.owner, []any{map[string]any{"source": "王小名", "target": "王曉明"}}, &first); err != nil {
				t.Fatal(err)
			}
			snapshot, err := f.server.store.CorrectionSnapshot(ctx, f.owner)
			if err != nil {
				t.Fatal(err)
			}
			params := map[string]any{"corrections": snapshot, "ai_correction": map[string]any{"passes": passes}}
			check := func(want string) error {
				rows, err := f.server.store.ListSegments(ctx, f.videoID, &f.owner)
				if err != nil {
					return err
				}
				if len(rows) != 1 || rows[0]["source_text"] != want {
					return fmt.Errorf("live transcript %v, want %q", rows, want)
				}
				archive, model, raw, err := f.server.store.STTSource(ctx, f.videoID, f.owner, sourceVersion(video))
				if err != nil {
					return err
				}
				if !raw || model != ai.LocalMLXModel || len(archive) != 1 || archive[0]["source_text"] != original {
					return fmt.Errorf("wrong STT archive %v", archive)
				}
				return nil
			}
			finished, messages := f.run("transcribe", params, func(ctx context.Context, job *jobs.Context) error {
				if err := f.server.jobStepTranscribe(ctx, job); err != nil {
					return err
				}
				if err := check(original); err != nil {
					return err
				}
				if !checkpointBool(job, "transcribe") || chat.count("read") != 0 {
					return fmt.Errorf("chat ran before checkpoint")
				}
				if err := f.server.jobStepAICorrect(ctx, job); err != nil {
					return err
				}
				if passes == 0 {
					return check(original)
				}
				return check("嗯，我我想說王曉明。")
			})
			if finished["status"] != "completed" || calls.Load() != 1 || chat.count("read") != passes {
				t.Fatalf("STT %d/chat %d: %v, %v", calls.Load(), chat.count("read"), finished["error"], messages)
			}
		})
	}
}

func TestLocalMLXMustConfirmModeAndUseSeparateCredentials(t *testing.T) {
	provider := ai.EnvironmentTranscriptionProvider(map[string]string{
		"VIDORA_CHAT_API_KEY": "chat-only", "VIDORA_CHAT_BASE_URL": "https://example.invalid",
		"VIDORA_TRANSCRIPTION_MODEL": ai.LocalMLXModel + "@123456789abc",
	})
	if ai.HasAPIKey(provider) || provider.BaseURL != "" || !ai.IsLocalMLX(provider.Model) {
		t.Fatal("local STT inherited a chat credential or endpoint")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"text": "unexpected clean transcript"})
	}))
	defer server.Close()
	provider.BaseURL = server.URL
	provider.APIKey = "fixture"
	_, err := ai.TranscribeAudio(t.Context(), server.Client(), provider, "admin_stt_test.go", "zh")
	if err == nil || !strings.Contains(err.Error(), "逐字轉錄") {
		t.Fatal("missing confirmation accepted", err)
	}
}
