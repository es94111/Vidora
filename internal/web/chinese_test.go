package web

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/store"
)

func TestWriteTraditional(t *testing.T) {
	word := func(text string, start int) any {
		return map[string]any{"text": text, "start_ms": start, "end_ms": start + 100}
	}
	rows := []map[string]any{
		{"source_text": "他理发之后,用AI做分析.", "word_timings": []any{word("他", 0), word("理", 100), word("发", 200), word("之", 300), word("后", 400), word("AI", 500)}},
		{"source_text": "头发变短了。", "word_timings": []any{"not a word"}},
	}
	writeTraditional(rows)
	said := ""
	for _, item := range rows[0]["word_timings"].([]any) {
		said += item.(map[string]any)["text"].(string)
	}
	if rows[0]["source_text"] != "他理髮之後，用AI做分析。" || said != "他理髮之後AI" || rows[1]["source_text"] != "頭髮變短了。" {
		t.Errorf("%v", rows)
	}
	foreign := []map[string]any{{"source_text": "He said 发 is a character."}, {"source_text": "Then he left."}}
	if writeTraditional(foreign); foreign[0]["source_text"] != "He said 发 is a character." {
		t.Errorf("%v", foreign)
	}
}

// chineseLecture is a processed lecture as earlier releases left it: with a
// translation into its own language and an original summary in English.
func chineseLecture(t *testing.T) (*translateJobFixture, func(method, path string, body map[string]any) (int, map[string]any)) {
	t.Helper()
	rows := plainSegments("今天要談过度拟合。", "訓練誤差很低。", "模型把雜訊背了下來。")
	rows[1]["translated_text"] = "訓練時的誤差很小。"
	f := newTranslateJobFixture(t, rows)
	f.server.environment = map[string]string{"VIDORA_CHAT_API_KEY": "test-key", "VIDORA_TRANSCRIPTION_API_KEY": "test-key"}
	cookie := signedIn(t, f.manager, f.owner)
	return f, func(method, path string, body map[string]any) (int, map[string]any) {
		t.Helper()
		reply := adminRequest(t, f.server, method, "/api/videos/"+f.videoID+path, cookie, "application/json", body)
		return reply.Code, decodeJSON(t, reply)
	}
}

func TestChineseVideoHasOneVersion(t *testing.T) {
	f, request := chineseLecture(t)
	old := map[string]any{}
	for _, half := range []string{"intro", "summary", "summary_full"} {
		old[half+"_original"], old[half+"_zh"] = "An English text.", "一段中文。"
	}
	stale := int64(0)
	if _, err := f.server.store.SaveReadingAssets(t.Context(), f.videoID, old, &f.owner, &stale, "model"); err != nil {
		t.Fatal(err)
	}
	_, detail := request(http.MethodGet, "", nil)
	video := detail["video"].(map[string]any)
	shown := []string{}
	for _, cue := range mapsOf(video["translation_cues"].([]any)) {
		shown = append(shown, textOf(cue["text"]))
	}
	if video["chinese_only"] != true || strings.Join(shown, "|") != "今天要談過度擬合。|訓練時的誤差很小。|模型把雜訊背了下來。" {
		t.Errorf("chinese_only %v, subtitles %q", video["chinese_only"], shown)
	}
	_, reading := request(http.MethodGet, "/reading", nil)
	titles := []string{}
	for _, document := range mapsOf(reading["documents"].([]any)) {
		titles = append(titles, textOf(document["title"]))
	}
	if strings.Join(titles, "、") != "簡介、完整總結、總結、逐字稿" || len(reading["stale_kinds"].([]any)) != 3 || strings.Contains(textOf(reading["documents"].([]any)[3].(map[string]any)["body"]), "尚未翻譯") {
		t.Errorf("documents %q, stale %v", titles, reading["stale_kinds"])
	}
	revision := numberOf(video["current_subtitle_revision"])
	if _, err := f.server.store.SaveReadingAssets(t.Context(), f.videoID, map[string]any{"intro_zh": "新的簡介。", "summary_zh": "新的總結。", "summary_full_zh": "新的完整總結。"}, &f.owner, &revision, "model"); err != nil {
		t.Fatal(err)
	}
	if _, reading = request(http.MethodGet, "/reading", nil); reading["needs_update"] != false {
		t.Errorf("the English summaries nobody sees still count as outdated: %v", reading["stale_kinds"])
	}
	if _, err := f.server.db.ExecContext(t.Context(), "UPDATE videos SET media_key = 'media', filename = 'lecture.mp4' WHERE id = ?", f.videoID); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"translate_preview", "unify_terms"} {
		if status, reply := request(http.MethodPost, "/jobs", map[string]any{"kind": kind}); status != http.StatusConflict || reply["error"] != messageChineseNeedsNoTranslation {
			t.Errorf("%s: %d %v", kind, status, reply)
		}
	}
}

func TestChineseVideoIsNotTranslated(t *testing.T) {
	f, request := chineseLecture(t)
	run := func(kind string, params map[string]any) []string {
		finished, messages := f.run(kind, params, func(ctx context.Context, job *jobs.Context) error {
			return f.server.runJobSteps(ctx, job, []string{"translate", "unify_terms"}, f.server.jobStepHandlers())
		})
		if finished["status"] != "completed" || !containsMessage(messages, "不另外翻譯") {
			t.Fatalf("job = %v (%v):\n%s", finished["status"], finished["error"], strings.Join(messages, "\n"))
		}
		if numberOf(finished["progress"]) != 100 || textOf(finished["step"]) != "處理完成" {
			t.Errorf("the finished job stands at %v%%, %v", finished["progress"], finished["step"])
		}
		_, detail := request(http.MethodGet, "", nil)
		shown := []string{}
		for _, row := range mapsOf(detail["video"].(map[string]any)["segments"].([]any)) {
			shown = append(shown, textOf(row["translated_text"]))
		}
		return shown
	}
	if shown := run("translate", map[string]any{"scope": "missing"}); shown[1] != "訓練時的誤差很小。" {
		t.Errorf("filling gaps changed an existing line: %q", shown)
	}
	run("ai_correct", nil)
	if shown := run("translate", nil); strings.Join(shown, "|") != "今天要談過度擬合。|訓練誤差很低。|模型把雜訊背了下來。" {
		t.Errorf("subtitles %q, want the transcript", shown)
	}
}

// The transcript of a Chinese video is its subtitle track. Its lines were made to be
// read, not to fit the picture, and the iPhone shows them as they come.
func TestLongLinesOfAChineseVideoAreCutForThePlayer(t *testing.T) {
	line := "今天我們要談的是模型為什麼會把訓練資料裡的雜訊也一起背下來，然後我們再來看要怎麼樣避免這件事情發生。"
	rows := []map[string]any{{"id": int64(7), "ordinal": 0, "start_ms": int64(0), "end_ms": int64(15000), "source_text": line, "translated_text": line, "word_timings": []any{}},
		{"id": int64(8), "ordinal": 1, "start_ms": int64(15000), "end_ms": int64(17000), "source_text": "好，下課。", "translated_text": "好，下課。", "word_timings": []any{}}}
	payload := map[string]any{}
	attachCaptionTimeline(payload, rows, nil, captions.BudgetFromSettings(nil))
	timeline, _ := payload["caption_timeline"].(map[string]any)
	if timeline == nil || timeline["repaired"] != false || len(timeline["translation_cues"].([]map[string]any)) != 0 {
		t.Fatalf("timeline = %v", timeline)
	}
	text, ids := "", map[int64]bool{}
	for _, page := range timeline["segments"].([]map[string]any) {
		start, end := numberOf(page["start_ms"]), numberOf(page["end_ms"])
		if end-start > 7500 || page["source_text"] != page["translated_text"] {
			t.Errorf("page %v", page)
		}
		id, whole := page["id"].(int64)
		if !whole || ids[id] {
			t.Errorf("page id %v", page["id"])
		}
		ids[id] = true
		text += textOf(page["source_text"])
	}
	if !ids[7] || !ids[8] || len(ids) < 4 || strings.ReplaceAll(text, " ", "") != line+"好，下課。" {
		t.Errorf("pages %v: %s", ids, text)
	}
	if rows[0]["end_ms"] != int64(15000) || len(rows) != 2 {
		t.Error("the stored rows were changed")
	}
	payload = map[string]any{}
	if attachCaptionTimeline(payload, rows[1:], nil, captions.BudgetFromSettings(nil)); payload["caption_timeline"] != nil {
		t.Errorf("a line that fits needs no timeline: %v", payload)
	}
}

// Whoever changes the transcript of a Chinese video changes its subtitles.
func TestChineseSubtitlesFollowTheTranscript(t *testing.T) {
	f, request := chineseLecture(t)
	segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	shown := func(i int) string {
		t.Helper()
		_, detail := request(http.MethodGet, "", nil)
		return textOf(mapsOf(detail["video"].(map[string]any)["segments"].([]any))[i]["translated_text"])
	}
	edit := func(i int, values map[string]any) {
		t.Helper()
		values["type"], values["id"] = "set_text", segments[i]["id"]
		if _, err := f.server.store.UpdateSubtitles(t.Context(), f.videoID, []any{values}, nil, &f.owner, false); err != nil {
			t.Fatal(err)
		}
	}
	// An editor sends back the line it displayed as the translation.
	edit(2, map[string]any{"source_text": "模型把雜音背了下來。", "translated_text": "模型把雜訊背了下來。"})
	if got := shown(2); got != "模型把雜音背了下來。" {
		t.Errorf("after an edit: %q", got)
	}
	if _, err := f.server.store.UpdateSegment(t.Context(), f.videoID, numberOf(segments[2]["id"]),
		map[string]any{"source_text": "模型把噪音背了下來。", "translated_text": "模型把雜音背了下來。"}, &f.owner); err != nil {
		t.Fatal(err)
	}
	if got := shown(2); got != "模型把噪音背了下來。" {
		t.Errorf("after an edit in the app: %q", got)
	}
	// A confirmed word replaces a line an earlier release had reworded.
	revision, err := f.server.store.SubtitleRevision(t.Context(), f.videoID, &f.owner)
	if err != nil {
		t.Fatal(err)
	}
	state := &proofreadingState{segments: segments, texts: map[int64]string{numberOf(segments[1]["id"]): "訓練誤差很低。"}}
	if _, err := f.server.rewriteCues(t.Context(), f.videoID, f.owner,
		state.operations(&proofread.Item{}, map[int64]string{numberOf(segments[1]["id"]): "訓練誤差很滴。"}, nil), revision); err != nil {
		t.Fatal(err)
	}
	if got := shown(1); got != "訓練誤差很滴。" {
		t.Errorf("after a confirmed word: %q", got)
	}
}

// Files with subtitles inside show every sentence once, also when its translation
// belongs to several rows.
func TestVideoFilesCarryTheWholeTranslation(t *testing.T) {
	fixture := audioExportFixture(t, true)
	server, manager := audioExportTestServer(t, nil, true)
	cookie, owner := signedIn(t, manager, adminTestStaff), adminTestStaff
	at := func(ms int64) *int64 { return &ms }
	for name, tc := range map[string]struct {
		rows []map[string]any
		cues []store.TranslationCueInput
		want string
	}{
		"an English talk": {
			[]map[string]any{
				{"id": "a", "start_ms": 0, "end_ms": 400, "source_text": "We always check", "translated_text": "我們一定先看驗證誤差。"},
				{"id": "b", "start_ms": 400, "end_ms": 900, "source_text": "the validation error first."},
			},
			[]store.TranslationCueInput{{StartMs: at(0), EndMs: at(900), Text: "我們一定先看驗證誤差。", SourceSegmentIDs: []string{"a", "b"}}},
			"我們一定先看驗證誤差",
		},
		"a Chinese lecture": {[]map[string]any{{"start_ms": 0, "end_ms": 900, "source_text": "先看驗證誤差。"}}, nil, "先看驗證誤差"},
	} {
		videoID, _ := seedVideo(t, server)
		if _, err := server.store.ReplaceSegments(t.Context(), videoID, tc.rows, &owner, tc.cues); err != nil {
			t.Fatal(name, err)
		}
		setAudioExportSource(t, server, videoID, fixture)
		reply := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/jobs", cookie, "application/json", map[string]any{"kind": "export", "language": "bilingual"})
		if reply.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", name, reply.Code, reply.Body)
		}
		finished, err := server.jobs.RunJob(t.Context(), textOf(decodeJSON(t, reply)["job"].(map[string]any)["id"]))
		if err != nil || finished["status"] != "completed" {
			t.Fatalf("%s: %v %v", name, finished, err)
		}
		copied := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/embed-captions", cookie, "application/json", nil)
		if copied.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", name, copied.Code, copied.Body)
		}
		copyID := textOf(decodeJSON(t, copied)["video"].(map[string]any)["id"])
		segments, err := server.store.ListSegments(t.Context(), copyID, &owner)
		if err != nil {
			t.Fatal(err)
		}
		cues, err := server.store.ListTranslationCues(t.Context(), copyID, &owner)
		if err != nil {
			t.Fatal(err)
		}
		if missing := captions.Untranslated(segments, cues); len(segments) != len(tc.rows) || len(missing) != 0 {
			t.Errorf("%s: the copy lost the translation of %v", name, missing)
		}
		file := filepath.Join(t.TempDir(), "export.mp4")
		if err := os.WriteFile(file, adminRequest(t, server, http.MethodGet, "/api/videos/"+videoID+"/exports/"+textOf(finished["result_asset_id"]), cookie, "", nil).Body.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		shown, err := exec.Command("ffmpeg", "-v", "error", "-i", file, "-map", "0:s:0", "-f", "srt", "-").Output()
		if err != nil || strings.Contains(string(shown), captions.MissingTranslation) || strings.Count(string(shown), tc.want) != 1 {
			t.Errorf("%s: %v\n%s", name, err, shown)
		}
	}
}

// Before its long passages are cut into subtitles, an interview can look like a recording
// in Chinese, whose lines are their own subtitles. Those must not be stored as
// translations: the English would count as translated and stay English.
func TestInterviewThatLookedChineseIsTranslated(t *testing.T) {
	_, chat := newTranslationStub(t)
	rows := plainSegments("今天的來賓談他的研究。", "他先說明背景。", "接著回答主持人的問題。", "最後談未來的計畫。", "")
	rows[4]["source_text"] = "We started with a very small team in the spring. The first results were not good at all. So we had to build everything again."
	rows[4]["end_ms"] = 20000
	f := newTranslateJobFixture(t, rows)
	f.useChat(chat)
	finished, messages := f.run("transcribe", nil, func(ctx context.Context, job *jobs.Context) error {
		if err := f.server.applyJobCorrections(ctx, job, nil); err != nil {
			return err
		}
		var stored int
		if err := f.server.store.DB().QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM translation_cues WHERE video_id = ?) + "+
			"(SELECT COUNT(*) FROM transcript_segments WHERE video_id = ? AND translated_text <> '')", f.videoID, f.videoID).Scan(&stored); err != nil {
			return err
		}
		if stored != 0 {
			t.Errorf("a transcript nobody translated has %d stored translations", stored)
		}
		return f.server.runJobSteps(ctx, job, []string{"translate"}, f.server.jobStepHandlers())
	})
	if finished["status"] != "completed" {
		t.Fatalf("job = %v (%v):\n%s", finished["status"], finished["error"], strings.Join(messages, "\n"))
	}
	segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	cues, err := f.server.store.ListTranslationCues(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if captions.ChineseTalk(segments) || len(segments) < 7 {
		t.Fatalf("%d segments, the passage was not cut", len(segments))
	}
	if left := captions.Untranslated(segments, cues); len(left) != 0 {
		t.Errorf("not translated: %v", left)
	}
	for _, cue := range cues {
		if text := textOf(cue["text"]); !strings.HasPrefix(text, "譯文：") {
			t.Errorf("shown as a translation: %q", text)
		}
	}
}
