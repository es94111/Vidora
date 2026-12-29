package web

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/store"
)

// listener answers the proofreading prompts like a model that knows what was
// really said in each cue.
type listener struct {
	said map[string]string // the cue as transcribed → what was said
	// unnoticed cues are judged correctly but never brought up by the reader.
	unnoticed []string
	people    []string
	// refuse returns an HTTP status to fail a request with, or 0.
	refuse func(kind string, call int) int

	mu    sync.Mutex
	asked []string // brief, read or judge, in the order they came in
}

func (l *listener) serve(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
			t.Errorf("unexpected proofreading request: %v", err)
			return
		}
		kind, content := l.answer(request.Messages[1].Content)
		l.mu.Lock()
		l.asked = append(l.asked, kind)
		call := len(l.asked)
		l.mu.Unlock()
		if l.refuse != nil {
			if status := l.refuse(kind, call); status != 0 {
				w.WriteHeader(status)
				return
			}
		}
		reply, _ := json.Marshal(content)
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": string(reply)}}},
		})
	}))
	t.Cleanup(server.Close)
	return server
}

func (l *listener) answer(prompt string) (string, map[string]any) {
	type row struct {
		ID   int64
		Text string
		N    int
		A, B string
	}
	rows := []row{}
	for line := range strings.Lines(prompt) {
		item := row{}
		if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &item) == nil {
			rows = append(rows, item)
		}
	}
	switch {
	case strings.Contains(prompt, "題目：\n"):
		plain := strings.NewReplacer("【", "", "】", "")
		right := map[string]bool{}
		for _, text := range l.said {
			right[text] = true
		}
		answers := []any{}
		for _, item := range rows {
			pick := "?"
			if right[plain.Replace(item.A)] {
				pick = "A"
			} else if right[plain.Replace(item.B)] {
				pick = "B"
			}
			answers = append(answers, map[string]any{"n": item.N, "pick": pick})
		}
		return "judge", map[string]any{"answers": answers}
	case strings.Contains(prompt, `"fixes"`):
		fixes := []any{}
		for _, item := range rows {
			if next, wrong := l.said[item.Text]; wrong && item.ID != 0 && !slices.Contains(l.unnoticed, item.Text) {
				fixes = append(fixes, map[string]any{"id": item.ID, "text": next, "why": "同音字"})
			}
		}
		return "read", map[string]any{"fixes": fixes, "doubts": []any{}}
	}
	return "brief", map[string]any{"topic": "機器學習課程", "terms": []any{}, "people": l.people}
}

func (l *listener) count(kind string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	total := 0
	for _, asked := range l.asked {
		if asked == kind {
			total++
		}
	}
	return total
}

func (f *translateJobFixture) sources() []string {
	f.t.Helper()
	segments, err := f.server.store.ListSegments(context.Background(), f.videoID, nil)
	if err != nil {
		f.t.Fatalf("list segments: %v", err)
	}
	texts := []string{}
	for _, segment := range segments {
		texts = append(texts, textValue(segment["source_text"]))
	}
	return texts
}

func (f *translateJobFixture) report() *proofread.Report {
	f.t.Helper()
	report := &proofread.Report{}
	if saved, err := f.server.store.Proofreading(context.Background(), f.videoID, report); err != nil || saved == "" {
		f.t.Fatalf("no proofreading report was stored: %v", err)
	}
	return report
}

var lectureCues = []string{"今天要談過渡擬合。", "訓練誤差很低。", "模型把雜訊背了下來。"}

func TestProofreadingRepairsTheTranscriptAndStopsEarly(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments(lectureCues...))
	model := &listener{said: map[string]string{lectureCues[0]: "今天要談過度擬合。"}}
	f.useChat(model.serve(t))
	finished, messages := f.run("ai_correct", nil, f.server.jobStepAICorrect)
	if finished["status"] != "completed" {
		t.Fatalf("job = %v (%v)", finished["status"], finished["error"])
	}
	if got, want := f.sources(), []string{"今天要談過度擬合。", lectureCues[1], lectureCues[2]}; !reflect.DeepEqual(got, want) {
		t.Fatalf("transcript = %v, want %v", got, want)
	}
	if model.count("brief") != 2 || model.count("read") != 2 || model.count("judge") != 2 {
		t.Fatalf("requests = %v, want two rounds and one repair judged twice", model.asked)
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	video, err := f.server.store.GetVideo(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if checkpoint["ai_correction_done"] != true || checkpoint["ai_correction_state"] != nil ||
		numberOf(checkpoint["subtitle_revision"]) != numberOf(video["current_subtitle_revision"]) {
		t.Fatalf("checkpoint = %v", checkpoint)
	}
	report := f.report()
	if report.Limit != 7 || report.Stopped != proofread.StoppedClean || len(report.Rounds) != 2 || len(report.Items) != 1 ||
		report.Items[0].Kind != proofread.KindChange || report.Items[0].Before != lectureCues[0] {
		t.Fatalf("report = %+v", report)
	}
	for _, fragment := range []string{"最多 7 輪", "第 1／7 輪完成：修正 1 處用字", "共 2 輪，已沒有新的線索可查", "校正前的原文已保留為字幕版本 r1"} {
		if !containsMessage(messages, fragment) {
			t.Errorf("the job log does not mention %q:\n%s", fragment, strings.Join(messages, "\n"))
		}
	}
	versions, err := f.server.store.ListTranscriptVersions(t.Context(), f.videoID, nil)
	if err != nil || len(versions) == 0 {
		t.Fatalf("the transcript before the run was not kept: %v (%v)", versions, err)
	}
}

func TestProofreadingContinuesAfterAnOutageWithoutPayingTwice(t *testing.T) {
	fastJobRetries(t)
	f := newTranslateJobFixture(t, plainSegments(lectureCues...))
	reads := 0
	model := &listener{said: map[string]string{lectureCues[0]: "今天要談過度擬合。"}}
	model.refuse = func(kind string, _ int) int {
		if kind == "read" {
			reads++
			if reads > 1 && reads <= 4 { // every try of the second round's reading
				return http.StatusBadGateway
			}
		}
		return 0
	}
	f.useChat(model.serve(t))
	finished, messages := f.run("transcribe", nil, func(ctx context.Context, job *jobs.Context) error {
		return f.server.runJobSteps(ctx, job, []string{"ai_correct"},
			map[string]func(context.Context, *jobs.Context) error{"ai_correct": f.server.jobStepAICorrect})
	})
	if finished["status"] != "completed" || f.sources()[0] != "今天要談過度擬合。" {
		t.Fatalf("job = %v (%v), transcript %v", finished["status"], finished["error"], f.sources())
	}
	if !containsMessage(messages, "自動從中斷處繼續") {
		t.Fatalf("the stage never stopped:\n%s", strings.Join(messages, "\n"))
	}
	if model.count("brief") != 2 || model.count("judge") != 2 || model.count("read") != 5 {
		t.Fatalf("requests = %v, want nothing repeated but the failed reading", model.asked)
	}
}

func TestProofreadingLeavesSettledCuesAlone(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments(lectureCues...))
	model := &listener{said: map[string]string{lectureCues[0]: "今天要談過度擬合。"}}
	f.useChat(model.serve(t))
	f.run("ai_correct", nil, f.server.jobStepAICorrect)
	segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A person prefers another wording and removes a repair.
	edit := func(index int, text string) {
		t.Helper()
		if _, err := f.server.store.UpdateSubtitles(t.Context(), f.videoID, []any{
			map[string]any{"type": "set_text", "id": segments[index]["id"], "source_text": text},
		}, nil, &f.owner, false); err != nil {
			t.Fatal(err)
		}
	}
	edit(0, lectureCues[0])
	model.said[lectureCues[1]] = "訓練誤差很滴。"
	finished, _ := f.run("ai_correct", nil, f.server.jobStepAICorrect)
	if got := f.sources(); finished["status"] != "completed" || got[0] != lectureCues[0] || got[1] != "訓練誤差很滴。" {
		t.Fatalf("a second run must keep what a person wrote and repair the rest: %v", got)
	}
	if settled := f.report().Settled; len(settled) != 1 || settled[0] != numberOf(segments[0]["id"]) {
		t.Fatalf("settled = %v", settled)
	}
}

func TestProofreadingRestartsWhenTheTranscriptMoved(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments(lectureCues...))
	model := &listener{}
	f.useChat(model.serve(t))
	finished, messages := f.run("ai_correct", nil, func(ctx context.Context, job *jobs.Context) error {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"ai_correction_state": map[string]any{"digest": "another transcript", "round": 3, "phase": "read"},
		}); err != nil {
			return err
		}
		return f.server.jobStepAICorrect(ctx, job)
	})
	if finished["status"] != "completed" || !containsMessage(messages, "從第一輪重新開始") {
		t.Fatalf("job = %v:\n%s", finished["status"], strings.Join(messages, "\n"))
	}
	if model.count("read") != 2 {
		t.Fatalf("requests = %v, want a full run", model.asked)
	}
}

func TestProofreadingSkips(t *testing.T) {
	cases := []struct {
		name, kind string
		chat       bool
		params     map[string]any
		segments   []map[string]any
		status     string
		skipped    string
		message    string
	}{
		{"no chat model after a transcription", "transcribe", false, nil, plainSegments("one"), "completed", "no_chat_provider", "未設定對話 AI"},
		{"no chat model on request", "ai_correct", false, nil, plainSegments("one"), "failed", "", ""},
		{"nothing to read in a pipeline", "pipeline", true, nil, nil, "completed", "no_subtitles", ""},
		{"nothing to read on request", "ai_correct", true, nil, nil, "failed", "", ""},
		{"switched off", "pipeline", true, map[string]any{"ai_correction": map[string]any{"passes": 0}}, plainSegments("one"), "completed", "disabled", "未啟用 AI 轉錄校正"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTranslateJobFixture(t, tc.segments)
			model := &listener{}
			if tc.chat {
				f.useChat(model.serve(t))
			}
			finished, messages := f.run(tc.kind, tc.params, f.server.jobStepAICorrect)
			if finished["status"] != tc.status {
				t.Fatalf("job = %v (%v), want %s", finished["status"], finished["error"], tc.status)
			}
			checkpoint, _ := finished["checkpoint"].(map[string]any)
			if textValue(checkpoint["ai_correction_skipped"]) != tc.skipped {
				t.Fatalf("checkpoint = %v, want skipped %q", checkpoint, tc.skipped)
			}
			if tc.message != "" && !containsMessage(messages, tc.message) {
				t.Errorf("the job log does not mention %q: %v", tc.message, messages)
			}
			if len(model.asked) != 0 {
				t.Errorf("a skipped stage asked the model: %v", model.asked)
			}
		})
	}
}

// The reader finds nothing odd in "雜訊" where the speaker said "雜音"; only
// another recogniser notices, and the judge settles which one is right.
func TestProofreadingHearsTheRecordingWithAnotherModel(t *testing.T) {
	if !speech.HasFFmpeg() {
		t.Skip("listening again requires ffmpeg")
	}
	recording := filepath.Join(t.TempDir(), "talk.m4a")
	if output, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=12", recording).CombinedOutput(); err != nil {
		t.Fatalf("generate recording: %v (%s)", err, output)
	}
	data, err := os.ReadFile(recording)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		backup, chosen string
		everything     string // VIDORA_AI_CORRECTION_LISTEN_ALL
		heardBy        string // who heard the clips, or "" when no other model could
		mentions       []string
	}{
		"all of it at once":            {backup: "second-model", everything: "1", heardBy: "second-model"},
		"a backup service":             {backup: "second-model", heardBy: "second-model", mentions: []string{"另一個辨識模型 second-model 重聽核對"}},
		"a model the deployment chose": {chosen: "chosen-model", heardBy: "chosen-model", mentions: []string{"另一個辨識模型 chosen-model 重聽核對"}},
		"a chosen model is refused": {backup: "second-model", chosen: "refused-model", heardBy: "second-model",
			mentions: []string{"辨識模型 refused-model 試聽失敗", "另一個辨識模型 second-model 重聽核對"}},
		"nobody else can listen": {chosen: "refused-model", mentions: []string{"辨識模型 refused-model 試聽失敗", "同一個辨識模型重聽"}},
	} {
		t.Run(name, func(t *testing.T) {
			hearWithAnotherModel(t, data, tc.backup, tc.chosen, tc.everything, tc.heardBy, tc.mentions)
		})
	}
}

func hearWithAnotherModel(t *testing.T, recording []byte, backup, chosen, everything, heardBy string, mentions []string) {
	var hearing sync.Mutex
	heard := []string{}
	speechService := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 22); err != nil {
			t.Errorf("read clip: %v", err)
		}
		if r.FormValue("model") == "refused-model" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		hearing.Lock()
		heard = append(heard, r.FormValue("model")+"/"+r.FormValue("language"))
		hearing.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"text": "今天要談音響的保養方式。喇叭一直有雜音。所以先檢查線材。"})
	}))
	t.Cleanup(speechService.Close)

	server, _, managed := adminTestServerWith(t, func(options *Options) { options.Store = store.New(options.DB) })
	storage, err := media.NewLocalStorage(filepath.Join(t.TempDir(), "media"))
	if err != nil {
		t.Fatal(err)
	}
	server.storage = storage
	segments := plainSegments("今天要談音響的保養方式。", "喇叭一直有雜訊。", "所以先檢查線材。")
	for i, segment := range segments {
		segment["start_ms"], segment["end_ms"] = i*4000, i*4000+3800
	}
	f := &translateJobFixture{t: t, server: server, owner: adminTestStaff, pool: jobs.NewService(server.store, 1, 30, 0.05, nil)}
	video, err := server.store.CreateVideo(t.Context(), "音響保養", nil, nil, f.owner, "")
	if err != nil {
		t.Fatal(err)
	}
	f.videoID = textValue(video["id"])
	if _, err := server.store.ReplaceSegments(t.Context(), f.videoID, segments, &f.owner, nil); err != nil {
		t.Fatal(err)
	}
	setAudioExportSource(t, server, f.videoID, recording)
	if _, err := server.db.ExecContext(t.Context(), "UPDATE videos SET duration_ms = 12000 WHERE id = ?", f.videoID); err != nil {
		t.Fatal(err)
	}
	key, err := managed.SaveKey(t.Context(), adminTestStaff, map[string]any{"name": "Speech", "secret": "fake-key-for-tests"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	service := func(name string, extra map[string]any) string {
		t.Helper()
		payload := map[string]any{"name": name, "kind": "transcription", "base_url": speechService.URL, "model": name, "key_id": textOf(key["id"])}
		for field, value := range extra {
			payload[field] = value
		}
		saved, err := managed.SaveService(t.Context(), adminTestStaff, payload, nil)
		if err != nil {
			t.Fatal(err)
		}
		return textOf(saved["id"])
	}
	main := map[string]any{"is_default": true}
	if backup != "" {
		main["backup_id"] = service(backup, nil)
	}
	service("first-model", main)

	model := &listener{said: map[string]string{"喇叭一直有雜訊。": "喇叭一直有雜音。"}, unnoticed: []string{"喇叭一直有雜訊。"}}
	f.useChat(model.serve(t))
	server.environment["VIDORA_AI_CORRECTION_LISTEN_MODEL"], server.environment["VIDORA_AI_CORRECTION_LISTEN_ALL"] = chosen, everything
	finished, messages := f.run("ai_correct", map[string]any{"language": map[string]any{"mode": "fixed", "ids": []any{"zh"}}}, f.server.jobStepAICorrect)
	if finished["status"] != "completed" {
		t.Fatalf("job = %v (%v)", finished["status"], finished["error"])
	}
	for _, fragment := range mentions {
		if !containsMessage(messages, fragment) {
			t.Errorf("the job log does not mention %q:\n%s", fragment, strings.Join(messages, "\n"))
		}
	}
	if left, _ := filepath.Glob(filepath.Join(server.dataDir, "vidora-job-proofread-*")); len(left) != 0 {
		t.Errorf("the recording was left behind: %v", left)
	}
	report := f.report()
	if heardBy == "" {
		if got := f.sources()[1]; got != "喇叭一直有雜訊。" || report.Independent || report.Clips != 0 || len(heard) != 0 {
			t.Fatalf("cue = %q, heard by %v, report %+v", got, heard, report)
		}
		return
	}
	if got := f.sources()[1]; got != "喇叭一直有雜音。" {
		t.Fatalf("cue = %q, want what %s heard\n%s", got, heardBy, strings.Join(messages, "\n"))
	}
	if slices.ContainsFunc(heard, func(by string) bool { return by != heardBy+"/zh" }) {
		t.Fatalf("clips went to %v, want only %s", heard, heardBy)
	}
	// One more request than clips: the model is tried before the run counts on it.
	if !report.Independent || report.Clips == 0 || report.Clips != len(heard)-1 || report.HeardMS == 0 || report.HeardMS > 12000 && everything == "" ||
		len(report.Items) != 1 || !report.Items[0].Edits[0].Heard {
		t.Fatalf("%d requests, report = %+v", len(heard), report)
	}
	// Otherwise the first round keeps some of the budget for what it will doubt.
	if all := report.Clips == 1 && report.HeardMS >= 12000; all != (everything == "1") {
		t.Fatalf("%d clips of %d ms in all", report.Clips, report.HeardMS)
	}
}

func TestOtherRecognisers(t *testing.T) {
	keyed := func(model string) ai.Provider {
		return ai.Provider{APIKey: "key", BaseURL: "https://" + path.Base(model) + ".example.test", Model: model}
	}
	openai := ai.Provider{APIKey: "key", BaseURL: ai.DefaultBaseURL, Model: ai.DefaultTranscriptionModel}
	keyless := ai.Provider{BaseURL: ai.DefaultBaseURL, Model: ai.DefaultTranscriptionModel}
	for name, tc := range map[string]struct {
		main      ai.Provider
		chosen    string
		fallbacks []ai.Provider
		want      []string
	}{
		"nothing else is known":     {keyed("openai/whisper-large-v3"), "", nil, nil},
		"same model elsewhere":      {keyed("openai/whisper-large-v3"), "Whisper-Large-v3", []ai.Provider{keyed("Whisper-Large-v3")}, nil},
		"backups in order":          {keyed("openai/whisper-large-v3"), "", []ai.Provider{keyed("whisper-large-v3"), keyed("gemini-3-flash"), keyed("third")}, []string{"gemini-3-flash", "third"}},
		"a backup without a key":    {keyed("openai/whisper-large-v3"), "", []ai.Provider{{BaseURL: "https://example.test", Model: "other"}}, nil},
		"the service has another":   {openai, "", nil, []string{"gpt-transcribe"}},
		"the deployment chose one":  {openai, " my-model ", []ai.Provider{keyed("backup")}, []string{"my-model", "backup", "gpt-transcribe"}},
		"only the backup has a key": {keyless, "my-model", []ai.Provider{keyed("backup")}, []string{"backup"}},
	} {
		tc.main.Fallbacks = tc.fallbacks
		got := []string(nil)
		for _, candidate := range otherRecognisers(tc.main, tc.chosen) {
			got = append(got, candidate.Model)
			if candidate.Fallbacks != nil {
				t.Errorf("%s: %s would fall back to another model", name, candidate.Model)
			}
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestListeningBudget(t *testing.T) {
	const minute = int64(60_000)
	for duration, want := range map[int64]int64{
		0: 0, 3 * minute: 3 * minute, 5 * minute: 5 * minute, 10 * minute: 5 * minute, 60 * minute: 21 * minute, 180 * minute: 30 * minute,
	} {
		if got := listeningBudget(duration, false); got != want {
			t.Errorf("listeningBudget(%d min) = %.1f min, want %d", duration/minute, float64(got)/float64(minute), want/minute)
		}
	}
}

func TestListeningToEverything(t *testing.T) {
	const hour = int64(3_600_000)
	if got := listeningBudget(2*hour, true); got < 2*hour*14/10 { // a clip reaches a second into its neighbours
		t.Errorf("two hours may only be heard for %.1f hours", float64(got)/float64(hour))
	}
}

func TestHearingLanguage(t *testing.T) {
	video := func(mode, code, detected string) map[string]any {
		return map[string]any{"language": map[string]any{"mode": mode, "code": code, "detected": detected}}
	}
	for name, tc := range map[string]struct {
		video map[string]any
		want  string
	}{
		"chosen Chinese":            {video(store.LanguageFixed, "zh", ""), "zh"},
		"detected Taiwanese script": {video(store.LanguageAuto, "", "zh-TW"), "zh"},
		"detected by name":          {video(store.LanguageAuto, "", "english"), "en"},
		"a name without a code":     {video(store.LanguageAuto, "", "japanese"), ""},
		"several candidates":        {video(store.LanguageCandidates, "", "zh"), ""},
		"unknown":                   {video(store.LanguageAuto, "", ""), ""},
	} {
		if got := hearingLanguage(tc.video, &jobs.Context{}); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestHeardTextReadsSegmentsWhenTheReplyHasNoText(t *testing.T) {
	if got := heardText(map[string]any{"text": " 你好 "}); got != "你好" {
		t.Errorf("text = %q", got)
	}
	reply := map[string]any{"segments": []any{
		map[string]any{"start": 0.0, "end": 1.0, "text": "first part"}, map[string]any{"start": 1.0, "end": 2.0, "text": "second part"},
	}}
	if got := heardText(reply); got != "first part second part" {
		t.Errorf("segments = %q", got)
	}
	if got := heardText(map[string]any{}); got != "" {
		t.Errorf("silence = %q", got)
	}
}

func TestCorrectionShareOnlyMovesForward(t *testing.T) {
	last := -1.0
	for round := 1; round <= 7; round++ {
		for _, step := range []string{"brief", "read", "judge", "listen", "study", "check"} {
			for done := range 4 {
				got := correctionShare(proofread.Progress{Round: round, Limit: 7, Step: step, Done: done, Total: 3})
				if got < last-1e-9 || got > 1+1e-9 {
					t.Fatalf("round %d %s %d/3: %.4f after %.4f", round, step, done, got, last)
				}
				last = got
			}
		}
	}
	if math.Abs(last-1) > 1e-9 {
		t.Fatalf("a finished run is at %.4f", last)
	}
	if got := correctionStepText(proofread.Progress{Round: 2, Limit: 7, Step: "listen", Done: 4, Total: 11}); got != "AI 轉錄校正：第 2／7 輪，重聽可疑片段 5／11" {
		t.Fatalf("step = %q", got)
	}
}

func TestCorrectionWorkers(t *testing.T) {
	server := &Server{}
	for value, want := range map[string]int{"": 4, "1": 1, "0": 1, "9": 9, "99": 16, "many": 4} {
		server.environment = map[string]string{correctionWorkersEnv: value}
		if got := server.correctionWorkers(); got != want {
			t.Errorf("%s=%q means %d, want %d", correctionWorkersEnv, value, got, want)
		}
	}
}

// The chosen limit travels with the job from every place that starts one.
func TestCorrectionPassesArePinnedToTheJob(t *testing.T) {
	server, manager := audioExportTestServer(t, nil, false)
	server.environment = map[string]string{"VIDORA_CHAT_API_KEY": "test-key", "VIDORA_TRANSCRIPTION_API_KEY": "test-key"}
	cookie := signedIn(t, manager, adminTestStaff)
	start := func(route string, body map[string]any) (int, map[string]any) {
		t.Helper()
		videoID, _ := seedVideo(t, server)
		setAudioExportSource(t, server, videoID, []byte("synthetic"))
		reply := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+route, cookie, "application/json", body)
		job, _ := decodeJSON(t, reply)["job"].(map[string]any)
		params, _ := job["params"].(map[string]any)
		correction, _ := params["ai_correction"].(map[string]any)
		return reply.Code, correction
	}
	for _, tc := range []struct {
		route string
		body  map[string]any
	}{
		{"/process", map[string]any{"correction_passes": 7}},
		{"/process", map[string]any{"correction_passes": 0}},
		{"/jobs", map[string]any{"kind": "pipeline", "correction_passes": 3}},
		{"/jobs", map[string]any{"kind": "transcribe", "correction_passes": json.Number("1.0")}},
		{"/jobs", map[string]any{"kind": "ai_correct", "passes": 7}},
	} {
		status, correction := start(tc.route, tc.body)
		want, chosen := tc.body["correction_passes"]
		if !chosen {
			want = tc.body["passes"]
		}
		if number, ok := want.(json.Number); ok {
			parsed, _ := number.Float64()
			want = int(parsed)
		}
		if status != http.StatusAccepted || correction == nil || int(numberOf(correction["passes"])) != want {
			t.Errorf("%s %v: status %d, pinned %v", tc.route, tc.body, status, correction)
		}
	}
	for _, body := range []map[string]any{{}, {"kind": "transcribe"}} {
		route := "/jobs"
		if body["kind"] == nil {
			route = "/process"
		}
		if status, correction := start(route, body); status != http.StatusAccepted || correction != nil {
			t.Errorf("%s without a choice: status %d, pinned %v; want the deployment default", route, status, correction)
		}
	}
	for _, invalid := range []any{8, -1, 2.5, "3", nil, true} {
		if status, _ := start("/process", map[string]any{"correction_passes": invalid}); status != http.StatusBadRequest {
			t.Errorf("correction_passes %v: status %d, want 400", invalid, status)
		}
	}
	if status, _ := start("/jobs", map[string]any{"kind": "ai_correct", "passes": 8}); status != http.StatusBadRequest {
		t.Errorf("passes 8: status %d, want 400", status)
	}
	config := decodeJSON(t, adminRequest(t, server, http.MethodGet, "/api/config", cookie, "", nil))
	if numberOf(config["correction_passes"]) != 7 {
		t.Errorf("published default = %v", config["correction_passes"])
	}
	server.environment["VIDORA_AI_CORRECTION_PASSES"] = "3"
	config = decodeJSON(t, adminRequest(t, server, http.MethodGet, "/api/config", cookie, "", nil))
	if numberOf(config["correction_passes"]) != 3 {
		t.Errorf("published default = %v, want the deployment's 3", config["correction_passes"])
	}
}

// crowded is a transcript of which some cues stand at a single moment.
func crowded(total, atOnce int) []map[string]any {
	segments := []map[string]any{}
	for i := range total {
		start, end := i*4000, i*4000+3800
		if at := i - 2; at >= 0 && at < atOnce {
			start, end = 8000+at, 8001+at
		} else if at == atOnce {
			start = 8000 + at
		}
		segments = append(segments, map[string]any{"start_ms": start, "end_ms": end, "source_text": fmt.Sprintf("這是第%d句，談的是喇叭的保養方式。", i)})
	}
	return segments
}

// Correcting a transcript against a recording needs times that belong together.
func TestCorrectionAsksForANewTranscriptWhenTheTimesAreOff(t *testing.T) {
	server, manager := audioExportTestServer(t, nil, false)
	server.environment = map[string]string{"VIDORA_CHAT_API_KEY": "test-key", "VIDORA_TRANSCRIPTION_API_KEY": "test-key"}
	cookie, owner := signedIn(t, manager, adminTestStaff), adminTestStaff
	for name, tc := range map[string]struct {
		segments []map[string]any
		passes   any
		media    bool
		status   int
	}{
		"most of it is off":          {crowded(60, 40), 7, true, http.StatusConflict},
		"the default listens too":    {crowded(60, 40), nil, true, http.StatusConflict},
		"one round only reads":       {crowded(60, 40), 1, true, http.StatusAccepted},
		"there is nothing to hear":   {crowded(60, 40), 7, false, http.StatusAccepted},
		"a single passage of many":   {crowded(400, 20), 7, true, http.StatusAccepted},
		"every sentence is in place": {crowded(60, 0), 7, true, http.StatusAccepted},
	} {
		videoID, _ := seedVideo(t, server)
		if _, err := server.store.ReplaceSegments(t.Context(), videoID, tc.segments, &owner, nil); err != nil {
			t.Fatal(err)
		}
		if tc.media {
			setAudioExportSource(t, server, videoID, []byte("synthetic"))
		}
		body := map[string]any{"kind": "ai_correct"}
		if tc.passes != nil {
			body["passes"] = tc.passes
		}
		reply := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/jobs", cookie, "application/json", body)
		if reply.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", name, reply.Code, tc.status, reply.Body)
		}
		if message := textValue(decodeJSON(t, reply)["error"]); tc.status == http.StatusConflict && message != "這份字幕有 40 句的時間對不上錄音，無法重聽核對。請先重新轉錄這部影片。" {
			t.Errorf("%s: %q", name, message)
		}
	}
}

// A repaired sentence says something else than its translation, which is made again.
func TestRepairedLinesLoseTheirOldTranslation(t *testing.T) {
	said := []string{"The model reads your files first.", "Then it runs the tests.", "Watch what it changes."}
	rows := plainSegments(said...)
	rows[0]["source_text"] = "The modal reads your files first."
	for i, text := range []string{"對話框會先讀你的檔案。", "接著它執行測試。", "留意它改了什麼。"} {
		rows[i]["translated_text"] = text
	}
	f := newTranslateJobFixture(t, rows)
	f.useChat((&listener{said: map[string]string{"The modal reads your files first.": said[0]}}).serve(t))
	f.run("ai_correct", nil, f.server.jobStepAICorrect)
	segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	cues, err := f.server.store.ListTranslationCues(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if segments[0]["source_text"] != said[0] || segments[0]["translated_text"] != "" || segments[1]["translated_text"] != "接著它執行測試。" || len(cues) != 2 {
		t.Errorf("segments %v\ncues %v", segments, cues)
	}
}

func TestPassagesOutOfPlaceAreNamedInTheJobLog(t *testing.T) {
	f := newTranslateJobFixture(t, crowded(400, 20))
	_, messages := f.run("ai_correct", nil, func(ctx context.Context, job *jobs.Context) error {
		segments, err := f.server.store.ListSegments(ctx, f.videoID, nil)
		warnMisplaced(ctx, job, correctionCues(segments))
		return err
	})
	if !containsMessage(messages, "有 20 句的時間對不上錄音（00:00:08），這些句子只看文字校正，不重聽。") {
		t.Errorf("the job log does not name the passage:\n%s", strings.Join(messages, "\n"))
	}
}

func TestSavedProofreadingFromAnOlderRelease(t *testing.T) {
	job := &jobs.Context{Checkpoint: map[string]any{"ai_correction_state": map[string]any{"round": "first", "texts": []any{}}}}
	state, err := savedProofreading(job)
	if err != nil || state == nil || state.Digest != "" {
		t.Fatalf("state = %+v (%v), want one that matches no transcript", state, err)
	}
	if state, err = savedProofreading(&jobs.Context{Checkpoint: map[string]any{}}); err != nil || state != nil {
		t.Fatalf("state = %+v (%v), want none", state, err)
	}
	if fmt.Sprint(proofread.Digest(nil, proofread.Options{})) == "" {
		t.Fatal("an empty digest would match a foreign state")
	}
}

func TestTraditionalChineseTitlesAreNotTranslated(t *testing.T) {
	for title, chinese := range map[string]bool{
		"機器學習入門":                            true,
		"用 Obsidian 整理筆記":                   true,
		"机器学习入门":                            false, // Simplified
		"機械学習の基礎":                           false, // Japanese
		"Introduction to Machine Learning":  false,
		"李宏毅 Introduction to Generative AI": false,
	} {
		if got := chineseTitle(title); got != chinese {
			t.Errorf("chineseTitle(%q) = %v", title, got)
		}
	}
}
