package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/share"
)

// TestVideoCaptionsDownloadFormats pins what the subtitle download serves end
// to end: a real ASS document whose style line is built from the stored
// caption style, and a WebVTT whose markup characters are escaped.
func TestVideoCaptionsDownloadFormats(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	ctx := context.Background()
	if _, err := server.store.ReplaceSegments(ctx, videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 1000, "source_text": "A <b> & y", "translated_text": "譯"},
	}, &owner, nil); err != nil {
		t.Fatalf("replace segments: %v", err)
	}
	if _, err := server.store.UpdateSettings(ctx, videoID, map[string]any{"font_size": 25}, &owner); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	cookie := signedIn(t, manager, adminTestStaff)

	ass := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/captions?format=ass&language=bilingual", cookie, "", nil)
	if ass.Code != http.StatusOK {
		t.Fatalf("ass status = %d (%s)", ass.Code, ass.Body)
	}
	if got := ass.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("ass content-type = %q", got)
	}
	body := ass.Body.String()
	for _, want := range []string{
		"[Script Info]", "ScriptType: v4.00+", "WrapStyle: 2", "ScaledBorderAndShadow: yes",
		"PlayResX: 1920", "PlayResY: 1080",
		// font_size 25 renders as 48-point type (25 x 1.9 rounded), while
		// the independent English style keeps its schema default.
		"Style: Default,Arial,48,",
		"Style: English,Arial,30,",
		`Dialogue: 0,0:00:00.00,0:00:01.00,Default,,0,0,0,,譯`,
		`Dialogue: 0,0:00:00.00,0:00:01.00,English,,0,0,0,,A <b> & y`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("ass body misses %q:\n%s", want, body)
		}
	}

	vtt := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/captions?format=vtt&language=bilingual", cookie, "", nil)
	if vtt.Code != http.StatusOK {
		t.Fatalf("vtt status = %d (%s)", vtt.Code, vtt.Body)
	}
	if got := vtt.Header().Get("Content-Type"); got != "text/vtt; charset=utf-8" {
		t.Errorf("vtt content-type = %q", got)
	}
	text := vtt.Body.String()
	if !strings.Contains(text, "A &lt;b&gt; &amp; y") {
		t.Errorf("vtt body must escape markup:\n%s", text)
	}
	if strings.Contains(text, "<b>") {
		t.Errorf("vtt body leaks raw markup:\n%s", text)
	}

	// A brand new video inherits the remembered caption parameters: the
	// font_size 25 saved above must reach its ASS style line too.
	created, err := server.store.CreateVideo(ctx, "新影片", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	inherited := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+textValue(created["id"])+"/captions?format=ass&language=bilingual", cookie, "", nil)
	if inherited.Code != http.StatusOK {
		t.Fatalf("inherited ass status = %d (%s)", inherited.Code, inherited.Body)
	}
	if !strings.Contains(inherited.Body.String(), "Style: Default,Arial,48,") {
		t.Errorf("a new video must inherit the remembered style:\n%s", inherited.Body.String())
	}
}

// TestVideoCaptionsDownloadSplitsParagraphCues pins the one-sentence-per-cue
// promise (一句一段) end to end: a paragraph cue that was stored before
// sentence segmentation existed is cut on the way out of every download, and
// its translation travels with the sentence it belongs to.
func TestVideoCaptionsDownloadSplitsParagraphCues(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	ctx := context.Background()
	if _, err := server.store.ReplaceSegments(ctx, videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 20000,
			"source_text":     "第一句の原文です。第二句の原文です。",
			"translated_text": "第一句翻譯在這裡。第二句翻譯在這裡。",
		},
	}, &owner, nil); err != nil {
		t.Fatalf("replace segments: %v", err)
	}
	cookie := signedIn(t, manager, adminTestStaff)

	vtt := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/captions?format=vtt&language=bilingual", cookie, "", nil)
	if vtt.Code != http.StatusOK {
		t.Fatalf("vtt status = %d (%s)", vtt.Code, vtt.Body)
	}
	text := vtt.Body.String()
	if got := strings.Count(text, " --> "); got != 2 {
		t.Fatalf("vtt cues = %d, want 2:\n%s", got, text)
	}
	for _, want := range []string{
		"00:00:00.000 --> 00:00:10.000\n第一句の原文です。\n第一句翻譯在這裡\n",
		"00:00:10.000 --> 00:00:20.000\n第二句の原文です。\n第二句翻譯在這裡\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("vtt misses %q:\n%s", want, text)
		}
	}

	data := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/captions?format=json", cookie, "", nil)
	if data.Code != http.StatusOK {
		t.Fatalf("json status = %d (%s)", data.Code, data.Body)
	}
	payload := decodeJSON(t, data)
	segments, _ := payload["segments"].([]any)
	if len(segments) != 2 {
		t.Fatalf("json segments = %d, want 2", len(segments))
	}
	if first := segments[0].(map[string]any); first["source_text"] != "第一句の原文です。" {
		t.Errorf("first segment source = %v", first["source_text"])
	}
	cues, _ := payload["translation_cues"].([]any)
	if len(cues) != 2 {
		t.Fatalf("json cues = %d, want 2", len(cues))
	}

	bundle := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/bundle?kind=captions", cookie, "", nil)
	if bundle.Code != http.StatusOK {
		t.Fatalf("bundle status = %d (%s)", bundle.Code, bundle.Body)
	}
	entries := zipEntries(t, bundle.Body.Bytes())
	zh, ok := entries["captions/transcript-zh.vtt"]
	if !ok {
		t.Fatalf("bundle misses captions/transcript-zh.vtt: %v", keysOf(entries))
	}
	if len(entries) != 10 {
		t.Errorf("expected nine tracks and JSON, got %v", keysOf(entries))
	}
	if got := strings.Count(zh, " --> "); got != 2 {
		t.Errorf("bundle zh cues = %d, want 2:\n%s", got, zh)
	}
	var doc struct {
		Segments []any `json:"segments"`
	}
	if err := json.Unmarshal([]byte(entries["captions/transcript.json"]), &doc); err != nil {
		t.Fatalf("decode transcript.json: %v", err)
	}
	if len(doc.Segments) != 2 {
		t.Errorf("bundle transcript.json segments = %d, want 2", len(doc.Segments))
	}
}

// zipEntries reads every text entry of a downloaded bundle.
func zipEntries(t *testing.T, body []byte) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("open bundle: %v", err)
	}
	entries := make(map[string]string, len(reader.File))
	for _, file := range reader.File {
		opened, err := file.Open()
		if err != nil {
			t.Fatalf("open %s: %v", file.Name, err)
		}
		raw, err := io.ReadAll(opened)
		opened.Close()
		if err != nil {
			t.Fatalf("read %s: %v", file.Name, err)
		}
		entries[file.Name] = string(raw)
	}
	return entries
}

func keysOf(entries map[string]string) []string {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// TestVideoCaptionsDownloadFollowsCaptionBudget pins that downloads cut cues
// to the video's own caption budget: one 16-character line by default, and
// fewer, longer cues once the owner allows more text per page.
func TestVideoCaptionsDownloadFollowsCaptionBudget(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	ctx := context.Background()
	if _, err := server.store.ReplaceSegments(ctx, videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 9000, "source_text": "", "translated_text": strings.Repeat("字", 50)},
	}, &owner, nil); err != nil {
		t.Fatalf("replace segments: %v", err)
	}
	cookie := signedIn(t, manager, adminTestStaff)
	cues := func() int {
		t.Helper()
		vtt := adminRequest(t, server, http.MethodGet,
			"/api/videos/"+videoID+"/captions?format=vtt&language=translated", cookie, "", nil)
		if vtt.Code != http.StatusOK {
			t.Fatalf("vtt status = %d (%s)", vtt.Code, vtt.Body)
		}
		return strings.Count(vtt.Body.String(), " --> ")
	}
	if got := cues(); got != 3 {
		t.Errorf("default budget cues = %d, want 3", got)
	}
	if _, err := server.store.UpdateSettings(ctx, videoID,
		map[string]any{"max_line_chars": 30, "max_lines": 2}, &owner); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if got := cues(); got != 1 {
		t.Errorf("two 30-character lines cues = %d, want 1", got)
	}
}

func TestCaptionTimelineContract(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/dataset.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Case struct {
			Rows []map[string]any `json:"segments"`
			End  int              `json:"first_playback_end_ms"`
		} `json:"caption_timeline_case"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	if _, err = server.store.ReplaceSegments(context.Background(), videoID, fixture.Case.Rows, &owner, nil); err != nil {
		t.Fatal(err)
	}
	cookie := signedIn(t, manager, owner)
	get := func(path string) []byte {
		resp := adminRequest(t, server, http.MethodGet, "/api/videos/"+videoID+path, cookie, "", nil)
		if resp.Code != 200 {
			t.Fatalf("%s: %d %s", path, resp.Code, resp.Body)
		}
		return resp.Body.Bytes()
	}
	type track struct {
		Repaired bool `json:"repaired"`
		Segments []struct {
			End int `json:"end_ms"`
		} `json:"segments"`
		Cues []any `json:"translation_cues"`
	}
	var detail struct {
		Video struct {
			track
			Display track `json:"caption_timeline"`
		} `json:"video"`
	}
	if err = json.Unmarshal(get(""), &detail); err != nil {
		t.Fatal(err)
	}
	display := detail.Video.Display
	if !display.Repaired || len(display.Segments) != 4 || display.Segments[0].End != fixture.Case.End || display.Cues == nil || len(detail.Video.Segments) != 4 || detail.Video.Segments[0].End != 1 {
		t.Fatalf("detail=%+v", detail)
	}
	// The rows are in Chinese, so there is one version whatever a client asks for.
	files := zipEntries(t, get("/bundle?kind=captions"))
	if len(files) != 4 {
		t.Fatalf("expected three tracks and JSON, got %v", keysOf(files))
	}
	all := zipEntries(t, get("/bundle?kind=all"))
	for _, format := range []string{"vtt", "srt", "ass"} {
		for _, language := range []string{"original", "translated", "bilingual"} {
			name := "captions/transcript." + format
			want := string(get("/captions?format=" + format + "&language=" + language))
			if want == "" || files[name] != want || all[name] != want {
				t.Errorf("bundle entry differs from standalone export: %s", name)
			}
		}
	}
	for _, data := range [][]byte{get("/captions?format=json"), []byte(files["captions/transcript.json"])} {
		var original track
		if err = json.Unmarshal(data, &original); err != nil || len(original.Segments) != 4 || original.Segments[0].End != 1 {
			t.Fatalf("JSON changed original timeline %v: %s", err, data)
		}
	}
}

func TestBundleOriginalTimestamps(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	rows := []map[string]any{{"start_ms": 0, "end_ms": 5000, "source_text": "First sentence. Second sentence."}}
	if _, err := server.store.ReplaceSegments(context.Background(), videoID, rows, &owner, nil); err != nil {
		t.Fatal(err)
	}
	resp := adminRequest(t, server, http.MethodGet, "/api/videos/"+videoID+"/bundle?kind=text", signedIn(t, manager, owner), "", nil)
	if resp.Code != 200 {
		t.Fatalf("bundle: %d %s", resp.Code, resp.Body)
	}
	body := zipEntries(t, resp.Body.Bytes())["reading/transcript_original.txt"]
	if strings.Count(body, "[00:") != 2 {
		t.Fatalf("expected two timestamps, got %s", body)
	}
}

func TestPhrasePlaybackAndDownload(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	const translation = "大家對這項研究感興趣的原因很明顯，因為現有工具還不夠好"
	rows := []map[string]any{
		englishSource(1, 200, 1800, "People are interested in this research"),
		englishSource(2, 1800, 3600, "for an obvious reason,"),
		englishSource(3, 3600, 6200, "because current tools are inadequate."),
	}
	rows[0]["translated_text"] = translation
	track := translationCueInputs([]map[string]any{{"start_ms": 200, "end_ms": 6200, "source_segment_ids": []any{"1", "2", "3"}, "text": translation}})
	if _, err := server.store.ReplaceSegments(context.Background(), videoID, rows, &owner, track); err != nil {
		t.Fatal(err)
	}
	cookie := signedIn(t, manager, owner)
	path := "/api/videos/" + videoID
	resp := adminRequest(t, server, http.MethodGet, path, cookie, "", nil)
	video := decodeJSON(t, resp)["video"].(map[string]any)
	original := mapsOf(video["translation_cues"].([]any))
	playback := video["caption_timeline"].(map[string]any)
	if playback["repaired"] != false || playback["seek_cues"] != nil {
		t.Fatal("pagination alone must keep the original editor clock")
	}
	guest, err := server.shareCaptionPayload(context.Background(), &share.Share{VideoID: &videoID, Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	if len(original) != 1 || original[0]["text"] != translation || numberOf(original[0]["end_ms"]) != 6200 {
		t.Fatalf("original changed: %+v", original)
	}
	for _, view := range []map[string]any{playback, guest} {
		pages := mapsOf(view["translation_cues"].([]any))
		if len(pages) != 2 || numberOf(pages[0]["end_ms"]) != 3600 || numberOf(pages[1]["start_ms"]) != 3600 ||
			numberOf(pages[0]["id"]) != numberOf(original[0]["id"]) || numberOf(pages[1]["id"]) >= 0 ||
			textValue(pages[0]["text"])+"，"+textValue(pages[1]["text"]) != translation {
			t.Fatalf("playback: %+v", pages)
		}
	}
	if mapsOf(guest["translation_cues"].([]any))[0]["source_segment_ids"] != nil {
		t.Fatal("guest received private mapping")
	}
	vtt := adminRequest(t, server, http.MethodGet, path+"/captions?format=vtt&language=translated", cookie, "", nil)
	if !strings.Contains(vtt.Body.String(), "00:00:03.600 --> 00:00:06.200\n因為現有工具還不夠好") {
		t.Fatal(vtt.Body)
	}

	// A second part with damaged timestamps needs a repaired clock, but the
	// first cue must still cover both of its pages in the editor.
	for i, word := range []string{"這是", "中文", "測試", "內容"} {
		end := 8001 + i
		if i == 3 {
			end = 32000
		}
		rows = append(rows, map[string]any{"id": 4 + i, "source_text": word, "start_ms": 8000 + i, "end_ms": end})
	}
	if _, err = server.store.ReplaceSegments(context.Background(), videoID, rows, &owner, track); err != nil {
		t.Fatal(err)
	}
	resp = adminRequest(t, server, http.MethodGet, path, cookie, "", nil)
	video = decodeJSON(t, resp)["video"].(map[string]any)
	playback = video["caption_timeline"].(map[string]any)
	whole := mapsOf(playback["seek_cues"].([]any))
	if playback["repaired"] != true || len(whole) == 0 || whole[0]["text"] != translation || numberOf(whole[0]["end_ms"]) != 6200 {
		t.Fatalf("expected complete cue on repaired clock: %v", playback)
	}
}

func TestSplitPreservesPagedTranslation(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	const translation = "大家對這項研究感興趣的原因很明顯，因為現有工具還不夠好"
	rows := []map[string]any{
		englishSource(1, 200, 3600, "People are interested in this research for an obvious reason,"),
		englishSource(2, 3600, 6200, "because current tools are inadequate."),
		englishSource(3, 6500, 12000, "First sentence. Another sentence."),
	}
	rows[0]["translated_text"] = translation
	track := translationCueInputs([]map[string]any{{"start_ms": 200, "end_ms": 6200, "source_segment_ids": []any{"1", "2"}, "text": translation}})
	if _, err := server.store.ReplaceSegments(context.Background(), videoID, rows, &owner, track); err != nil {
		t.Fatal(err)
	}
	resp := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/subtitles", signedIn(t, manager, owner), "application/json", map[string]any{
		"operations": []any{map[string]any{"type": " SPLIT_LONG "}},
	})
	data := decodeJSON(t, resp)
	if data["applied"] != true || len(mapsOf(data["segments"].([]any))) != 4 {
		t.Fatalf("only the unrelated row should split: %v", data)
	}
	cues := mapsOf(data["translation_cues"].([]any))
	if len(cues) != 1 || cues[0]["text"] != translation || numberOf(cues[0]["end_ms"]) != 6200 || len(cues[0]["source_segment_ids"].([]any)) != 2 {
		t.Fatalf("lost original mapping: %v", cues)
	}
	timeline, ok := data["caption_timeline"].(map[string]any)
	if !ok || len(mapsOf(timeline["translation_cues"].([]any))) != 2 {
		t.Fatalf("lost playback pages: %v", timeline)
	}
	// Updating a different sentence should also return the current pages.
	last := mapsOf(data["segments"].([]any))[3]
	resp = adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/subtitles", signedIn(t, manager, owner), "application/json", map[string]any{
		"operations": []any{map[string]any{"type": "set_text", "id": last["id"], "source_text": "One more sentence."}},
	})
	updated := decodeJSON(t, resp)
	timeline, ok = updated["caption_timeline"].(map[string]any)
	if updated["applied"] != true || !ok || len(mapsOf(timeline["translation_cues"].([]any))) != 2 {
		t.Fatalf("lost pages after unrelated batch edit: %v", updated)
	}
}
