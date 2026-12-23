package web

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/jobs"
)

func englishSource(id, start, end int, text string) map[string]any {
	return map[string]any{"id": id, "start_ms": start, "end_ms": end, "source_text": text}
}

func TestSubtitleTranslationGroupsBeforeBatching(t *testing.T) {
	segments := make([]map[string]any, 0, transcriptBatchSize+3)
	for i := 0; i < transcriptBatchSize-1; i++ {
		segments = append(segments, englishSource(i+1, i*1000, i*1000+800, fmt.Sprintf("Sentence %d.", i+1)))
	}
	segments = append(segments,
		englishSource(20, 19000, 19500, "I think the Neo,"),
		englishSource(21, 19500, 21000, "it's a weak spot in Apple's lineup."),
		englishSource(22, 21000, 22000, "Speaking personally, I use the Blade."))
	units := subtitleTranslationUnits(segments, "", nil)
	if len(units) != 21 || len(units[19].sources) != 2 {
		t.Fatalf("expected the sentence spanning raw batches to stay intact: %#v", units)
	}
	context := units[19].input[ai.TranslationContextKey].(map[string]string)
	if context["before"] != "Sentence 19." || context["after"] != "Speaking personally, I use the Blade." {
		t.Fatalf("context at batch boundary = %#v", context)
	}
	existing := []map[string]any{{"source_segment_ids": []any{"20", "22"}}}
	if got := translationBatchBoundaries(units, existing); !reflect.DeepEqual(got, []int{21}) {
		t.Fatalf("boundaries = %v; a previous cross-batch cue must be written together", got)
	}
	results, unresolved := protectIncompleteTranslations(units, existing, []map[string]any{{"id": 1}, {"id": 20}},
		[]map[string]any{{"id": 22}})
	if len(results) != 1 || len(unresolved) != 2 {
		t.Fatalf("results = %v, unresolved = %v; keep the previous cue if a member failed", results, unresolved)
	}
}

func TestSubtitleTranslationGroupsRespectSourceAndMissingBoundaries(t *testing.T) {
	t.Run("speaker pause overlap abbreviation and punctuation", func(t *testing.T) {
		rows := []map[string]any{
			englishSource(1, 0, 300, "Dr."),
			englishSource(2, 300, 750, "Chen,"),
			englishSource(3, 750, 1700, "can you hear me?"),
			englishSource(4, 1700, 1900, "Yes,"),
			englishSource(5, 1900, 2300, "I can"),
			englishSource(6, 2801, 3300, "hear this"),
			englishSource(7, 3200, 3400, "too"),
			englishSource(8, 3400, 3800, " "),
			englishSource(9, 3800, 4400, "separately."),
		}
		rows[3]["speaker"], rows[4]["speaker"] = "second", "first"
		units := subtitleTranslationUnits(rows, "en", nil)
		got := []string{}
		for _, unit := range units {
			got = append(got, strings.TrimSpace(textValue(unit.input["source_text"])))
		}
		want := []string{"Dr. Chen, can you hear me?", "Yes,", "I can", "hear this", "too", "", "separately."}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("groups = %q, want %q", got, want)
		}
	})

	t.Run("existing translations provide context only", func(t *testing.T) {
		rows := []map[string]any{
			englishSource(1, 0, 500, "I have"),
			englishSource(2, 500, 1200, "a Windows laptop"),
			englishSource(3, 1200, 1800, "and a MacBook."),
		}
		units := subtitleTranslationUnits(rows, "", map[int64]bool{2: true, 3: true})
		if len(units) != 1 || len(units[0].sources) != 2 {
			t.Fatalf("fill must group only the untranslated sources: %#v", units)
		}
		if before := units[0].input[ai.TranslationContextKey].(map[string]string)["before"]; before != "I have" {
			t.Fatalf("before = %q", before)
		}
		// Without spaces between its words a joined text cannot be cut again.
		rows = []map[string]any{englishSource(1, 0, 500, "結局のところ誰も"), englishSource(2, 500, 1200, "その仕組みを"), englishSource(3, 1200, 1800, "説明できなかった。")}
		other := subtitleTranslationUnits(rows, "ja", nil)
		if len(other) != len(rows) || other[0].input[ai.TranslationContextKey] == nil || rows[0][ai.TranslationContextKey] != nil {
			t.Fatal("a Japanese review must keep source boundaries and leave the editor untouched")
		}
		for language, lines := range map[string][]string{"fr": {"Nous avons décidé", "de tout", "recommencer."}, "ru": {"Мы решили", "начать всё", "сначала."}, "": {"I met", "王小明 yesterday", "at noon."}, "en": {"The answer", "is", "42."}} {
			sentence := []map[string]any{englishSource(1, 0, 500, lines[0]), englishSource(2, 500, 1200, lines[1]), englishSource(3, 1200, 1800, lines[2])}
			if units := subtitleTranslationUnits(sentence, language, nil); len(units) != 1 || units[0].input["source_text"] != strings.Join(lines, " ") {
				t.Errorf("%q: %+v", language, units)
			}
		}
		rows[0]["word_timings"] = []any{map[string]any{"text": "結局"}}
		if timed := subtitleTranslationUnits(rows, "ja", nil); timed[0].input[ai.TranslationContextKey] != nil {
			t.Fatal("timed fragments must retain their word mapping")
		}
	})
}

func TestGroupedTranslationCandidatePlaysReadsAndExportsOnce(t *testing.T) {
	stub, chat := newTranslationStub(t)
	stub.answers = map[string]string{
		"Windows versus Mac, the battle of the ages.":            "Windows 和 Mac 的世紀對決",
		"and if you have a good experience, well, you buy more.": "如果用得順手，你就會多買幾樣",
		"I think the Neo, it's a weak spot in Apple's lineup.":   "Neo 是 Apple 產品線的弱點",
	}
	rows := []map[string]any{
		englishSource(1, 280, 640, "Windows"),
		englishSource(2, 640, 920, "versus"),
		englishSource(3, 920, 1280, "Mac,"),
		englishSource(4, 1280, 3240, "the battle of the ages."),
		englishSource(5, 20520, 21880, "and if you have a good experience,"),
		englishSource(6, 21880, 23400, "well, you buy more."),
		englishSource(7, 637922, 638661, "I think the Neo,"),
		englishSource(8, 638661, 641242, "it's a weak spot in Apple's lineup."),
	}
	rows[0]["translated_text"] = "舊譯文"
	fixture := newTranslateJobFixture(t, rows)
	fixture.useChat(chat)
	finished, logs := fixture.run("translate_preview", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("preview job: %v (%v)", finished["error"], logs)
	}
	if got := fixture.translations()["Windows"]; got != "舊譯文" {
		t.Fatalf("preview wrote live text: %q", got)
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	previewID := textValue(checkpoint["translation_preview_id"])
	if previewID == "" {
		t.Fatalf("preview missing from finished job: %v", finished["status"])
	}
	cookie := signedIn(t, fixture.server.sessions, fixture.owner)
	base := "/api/videos/" + fixture.videoID
	get := func(suffix string) map[string]any {
		t.Helper()
		resp := adminRequest(t, fixture.server, http.MethodGet, base+suffix, cookie, "", nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", suffix, resp.Code, resp.Body)
		}
		return decodeJSON(t, resp)
	}
	comparison := get("/translation-previews/" + previewID)
	items, _ := comparison["comparison_items"].([]any)
	if len(items) != 3 || mapsOf(items)[0]["source_text"] != "Windows versus Mac, the battle of the ages." {
		t.Fatalf("comparison items = %+v", items)
	}
	applied := adminRequest(t, fixture.server, http.MethodPost, base+"/translation-previews/"+previewID+"/apply", cookie, "", nil)
	if applied.Code != http.StatusOK {
		t.Fatalf("apply returned %d: %s", applied.Code, applied.Body)
	}
	video := get("")["video"]
	videoData, _ := video.(map[string]any)
	cues := mapsOf(videoData["translation_cues"].([]any))
	if len(cues) != 3 || cues[1]["source_text"] != "and if you have a good experience, well, you buy more." ||
		numberOf(cues[1]["start_ms"]) != 20520 || numberOf(cues[1]["end_ms"]) != 23400 {
		t.Fatalf("workspace cues = %+v", cues)
	}
	segments := mapsOf(videoData["segments"].([]any))
	if len(segments) != len(rows) || segments[1]["translated_text"] != "" ||
		len(missingTranslationSegments(segments, cues)) != 0 {
		t.Fatalf("group members were not covered through the cue: %+v", segments)
	}
	bilingual := adminRequest(t, fixture.server, http.MethodGet, base+"/captions?format=vtt&language=bilingual", cookie, "", nil)
	original := adminRequest(t, fixture.server, http.MethodGet, base+"/captions?format=vtt&language=original", cookie, "", nil)
	for _, text := range []string{"如果用得順手，你就會多買幾樣", "Neo 是 Apple 產品線的弱點"} {
		if bilingual.Code != http.StatusOK || strings.Count(bilingual.Body.String(), text) != 1 {
			t.Fatalf("bilingual VTT must emit %q once: %s", text, bilingual.Body)
		}
	}
	if original.Code != http.StatusOK || !strings.Contains(original.Body.String(), "00:00:00.640 --> 00:00:00.920\nversus") ||
		!strings.Contains(original.Body.String(), "00:10:38.661 --> 00:10:41.242\nit's a weak spot") {
		t.Fatalf("original VTT changed the original timing: %s", original.Body)
	}
	reading := get("/reading")
	documents := mapsOf(reading["documents"].([]any))
	for _, document := range documents {
		if document["kind"] == "transcript_zh" {
			if body := textValue(document["body"]); strings.Count(body, "Neo 是 Apple 產品線的弱點") != 1 || strings.Contains(body, "尚未翻譯") {
				t.Fatalf("reading transcript = %q", body)
			}
		}
	}

	retimed := adminRequest(t, fixture.server, http.MethodPut, fmt.Sprintf("%s/translation-cues/%d", base, numberOf(cues[2]["id"])),
		cookie, "application/json", map[string]any{"start_ms": 638000, "end_ms": 641000})
	if retimed.Code != http.StatusOK {
		t.Fatalf("retime returned %d: %s", retimed.Code, retimed.Body)
	}
	retimedData := decodeJSON(t, retimed)
	if got := mapsOf(retimedData["translation_cues"].([]any))[2]["source_text"]; got != "I think the Neo, it's a weak spot in Apple's lineup." {
		t.Errorf("retiming lost the grouped source: %v", got)
	}
	if got := mapsOf(retimedData["segments"].([]any))[7]["translated_text"]; got != "" {
		t.Errorf("retiming copied translation to a continuation: %q", got)
	}
	retimedTrack := adminRequest(t, fixture.server, http.MethodGet, base+"/captions?format=vtt&language=bilingual", cookie, "", nil)
	retimedText := strings.ReplaceAll(retimedTrack.Body.String(), "\n", " ")
	if retimedTrack.Code != http.StatusOK || !strings.Contains(retimedText, "00:10:38.000 --> 00:10:41.000 I think the Neo, it's a weak spot in Apple's lineup.") {
		t.Errorf("retimed bilingual track returned %d: %s", retimedTrack.Code, retimedTrack.Body)
	}

	if _, err := fixture.server.store.UpdateSubtitles(context.Background(), fixture.videoID, []any{
		map[string]any{"type": "set_text", "id": segments[1]["id"], "source_text": "against"},
	}, nil, &fixture.owner, false); err != nil {
		t.Fatal(err)
	}
	cues, err := fixture.server.store.ListTranslationCues(context.Background(), fixture.videoID, &fixture.owner)
	if err != nil || len(cues) != 2 {
		t.Fatalf("bulk source edit discarded unrelated groups or kept the old one: %v, %v", cues, err)
	}
	edited := adminRequest(t, fixture.server, http.MethodPut, fmt.Sprintf("%s/transcript/%d", base, numberOf(segments[7]["id"])),
		cookie, "application/json", map[string]any{"source_text": "it's a good choice."})
	if edited.Code != http.StatusOK {
		t.Fatalf("inline edit returned %d: %s", edited.Code, edited.Body)
	}
	reloaded := mapsOf(decodeJSON(t, edited)["segments"].([]any))
	if got := reloaded[6]["translated_text"]; got != "" {
		t.Fatalf("inline edit did not clear the anchor in the client response: %q", got)
	}
}

func TestOriginalCaptionTrackDoesNotSplitAtTranslationBoundaries(t *testing.T) {
	rows := []map[string]any{englishSource(1, 0, 4000, "I use this laptop nearly every day.")}
	fixture := newTranslateJobFixture(t, rows)
	cookie := signedIn(t, fixture.server.sessions, fixture.owner)
	target := "/api/videos/" + fixture.videoID + "/captions?format=vtt&language=original"
	before := adminRequest(t, fixture.server, http.MethodGet, target, cookie, "", nil)
	if before.Code != http.StatusOK || !strings.Contains(before.Body.String(), "00:00:00.000 --> 00:00:04.000\nI use this laptop nearly every day.") {
		t.Fatalf("initial source track returned %d: %s", before.Code, before.Body)
	}
	rows[0]["translated_text"] = "我幾乎每天都用這台筆電工作，無論是回覆電子郵件、瀏覽網頁，還是整理手邊還沒做完的專案資料。"
	if _, err := fixture.server.store.ReplaceSegments(context.Background(), fixture.videoID, rows, &fixture.owner, nil); err != nil {
		t.Fatal(err)
	}
	after := adminRequest(t, fixture.server, http.MethodGet, target, cookie, "", nil)
	if after.Code != http.StatusOK || after.Body.String() != before.Body.String() {
		t.Fatalf("translation changed the source track: %d: %s", after.Code, after.Body)
	}
}

// A job that an older version left behind stopped at a row that may now lie
// inside a sentence. That sentence is translated as a whole, and nothing before
// it is paid for again.
func TestInterruptedJobWithOlderUnits(t *testing.T) {
	stub, chat := newTranslationStub(t)
	fixture := newTranslateJobFixture(t, []map[string]any{
		{"start_ms": 0, "end_ms": 1000, "source_text": "First one.", "translated_text": "第一句"},
		{"start_ms": 1000, "end_ms": 2000, "source_text": "How could you", "translated_text": "你怎麼能"},
		englishSource(3, 4000, 5000, "stop it?"),
	})
	fixture.useChat(chat)
	finished, logs := fixture.run("translate", nil, func(ctx context.Context, job *jobs.Context) error {
		segments, err := fixture.server.store.ListSegments(ctx, fixture.videoID, &fixture.owner)
		if err != nil {
			return err
		}
		revision, err := fixture.server.store.SubtitleRevision(ctx, fixture.videoID, &fixture.owner)
		if err != nil {
			return err
		}
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"translated_through_id": segments[1]["id"], "subtitle_revision": revision,
			"segments_digest": segmentsDigest(segments), "translation_language": "",
		}); err != nil {
			return err
		}
		return fixture.server.runVideoJob(ctx, job)
	})
	if textValue(finished["status"]) != "completed" || !containsMessage(logs, "雙語排版") {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	if got := stub.sources(); !reflect.DeepEqual(got, []string{"How could you stop it?"}) {
		t.Fatalf("the sentence was not translated as a whole and alone: %v", got)
	}
	cues, err := fixture.server.store.ListTranslationCues(context.Background(), fixture.videoID, &fixture.owner)
	if err != nil || len(cues) != 2 || cues[1]["text"] != "譯文：How could you stop it?" {
		t.Fatalf("cues = %v, %v", cues, err)
	}
}

func TestGroupedTranslationResumesAfterSourceCursor(t *testing.T) {
	stub, chat := newTranslationStub(t)
	fixture := newTranslateJobFixture(t, []map[string]any{
		{"start_ms": 0, "end_ms": 1000, "source_text": "Already translated.", "translated_text": "既有譯文"},
		englishSource(2, 1000, 1500, "Windows versus"),
		englishSource(3, 1500, 3000, "Mac."),
	})
	fixture.useChat(chat)
	finished, logs := fixture.run("translate", nil, func(ctx context.Context, job *jobs.Context) error {
		segments, err := fixture.server.store.ListSegments(ctx, fixture.videoID, &fixture.owner)
		if err != nil {
			return err
		}
		revision, err := fixture.server.store.SubtitleRevision(ctx, fixture.videoID, &fixture.owner)
		if err != nil {
			return err
		}
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"translated_through_id": segments[0]["id"], "subtitle_revision": revision,
			"segments_digest": segmentsDigest(segments), "translation_language": "",
		}); err != nil {
			return err
		}
		return fixture.server.runVideoJob(ctx, job)
	})
	if textValue(finished["status"]) != "completed" || !containsMessage(logs, "接續翻譯") {
		t.Fatalf("resume failed: %v (%v)", finished["error"], logs)
	}
	if got := stub.sources(); !reflect.DeepEqual(got, []string{"Windows versus Mac."}) {
		t.Fatalf("replayed completed work or split its successor: %v", got)
	}
	if got := fixture.translations()["Already translated."]; got != "既有譯文" {
		t.Fatalf("completed translation changed: %q", got)
	}
}

func TestChineseWholePhraseTranslation(t *testing.T) {
	for _, text := range []string{"如果下雨，", "先做完。接下來我們"} {
		parts := []map[string]any{englishSource(1, 0, 900, text), englishSource(2, 900, 1700, "就改期。")}
		if len(subtitleTranslationUnits(parts, "zh", nil)) != 1 {
			t.Errorf("split unfinished clause %s", text)
		}
	}
	mixed := []map[string]any{englishSource(1, 0, 500, "這個"), englishSource(2, 500, 900, "GPU"), englishSource(3, 900, 1800, "很快。")}
	for _, lang := range []string{"", "auto", "zh-TW", "yue"} {
		if groups := subtitleTranslationUnits(mixed, lang, nil); len(groups) != 1 || groups[0].input["source_text"] != "這個 GPU 很快。" {
			t.Errorf("mixed %q: %+v", lang, groups)
		}
	}
	rows := []map[string]any{
		englishSource(1, 0, 2200, "這個任務需要長"),
		englishSource(2, 2200, 4000, "時間執行。"),
		englishSource(3, 4000, 5000, "下一句"),
		englishSource(4, 5000, 5800, "另外一人"),
	}
	rows[0]["word_timings"] = []any{map[string]any{"text": "這"}}
	rows[3]["speaker"] = "B"
	for _, lang := range []string{"zh", "", "cmn"} {
		units := subtitleTranslationUnits(rows, lang, nil)
		if len(units) != 3 || units[0].input["source_text"] != "這個任務需要長時間執行。" || units[0].input["word_timings"] != nil || units[0].input[ai.TranslationContextKey] == nil {
			t.Fatalf("%q: %+v", lang, units)
		}
		if partial := subtitleTranslationUnits(rows, lang, map[int64]bool{2: true}); len(partial) != 1 || len(partial[0].sources) != 1 {
			t.Fatal("merged an already translated row")
		}
	}
}

func unitTexts(units []translationUnit) []string {
	texts := make([]string, len(units))
	for i, unit := range units {
		texts[i] = textValue(unit.input["source_text"])
	}
	return texts
}

// Half of a sentence invites the model to finish it from the next row. A pause
// for thought, a sentence that starts inside a row and seven seconds of speech
// used to end a unit.
func TestTranslationUnitIsTheSpokenSentence(t *testing.T) {
	for name, tc := range map[string]struct {
		rows []map[string]any
		want []string
	}{
		"a rest inside the sentence": {[]map[string]any{
			englishSource(1, 0, 2000, "How could you destroy"),
			englishSource(2, 4500, 6000, "the thing you made?"),
			englishSource(3, 6100, 7000, "I went home."),
		}, []string{"How could you destroy the thing you made?", "I went home."}},
		"the sentence starts inside a row": {[]map[string]any{
			englishSource(1, 0, 2000, "It ended. Then we"), englishSource(2, 2000, 3000, "went home."),
		}, []string{"It ended. Then we went home."}},
		"longer than seven seconds": {[]map[string]any{
			englishSource(1, 0, 3000, "We saw a change,"),
			englishSource(2, 3000, 5900, "but the project still took five"),
			englishSource(3, 5900, 8200, "years to complete."),
		}, []string{"We saw a change, but the project still took five years to complete."}},
		"too long to read is cut after a clause": {[]map[string]any{
			englishSource(1, 0, 6000, "When we finally saw that change,"),
			englishSource(2, 6000, 12000, "which nobody had expected, the project still took five"),
			englishSource(3, 12000, 17000, "years to complete"),
			englishSource(4, 17000, 22000, "in every country."),
		}, []string{"When we finally saw that change,", "which nobody had expected, the project still took five years to complete in every country."}},
		"a long pause ends it": {[]map[string]any{
			englishSource(1, 0, 2000, "And then the"), englishSource(2, 5500, 7000, "Next slide."),
		}, []string{"And then the", "Next slide."}},
		"without sentence marks only the pause counts": {[]map[string]any{
			englishSource(1, 0, 900, "we went home"), englishSource(2, 1500, 2400, "it was late"), englishSource(3, 2500, 3400, "and cold"),
		}, []string{"we went home", "it was late and cold"}},
	} {
		if got := unitTexts(subtitleTranslationUnits(tc.rows, "en", nil)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	rows := []map[string]any{englishSource(1, 0, 2000, "How could you"), englishSource(2, 2100, 3000, "stop it?")}
	rows[1]["speaker"] = "other"
	if units := subtitleTranslationUnits(rows, "en", nil); len(units) != 2 {
		t.Fatal("two speakers in one unit")
	}
}

func TestTranslationPreviewExtraReviews(t *testing.T) {
	stub, chat := newTranslationStub(t)
	fixture := newTranslateJobFixture(t, []map[string]any{englishSource(1, 0, 2000, "A simple sentence.")})
	fixture.useChat(chat)
	finished, logs := fixture.run("translate_preview", map[string]any{"review_rounds": 2}, fixture.server.runVideoJob)
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if textValue(finished["status"]) != "completed" || strings.Count(strings.Join(stub.prompts, "\n"), `"draft"`) != 2 {
		t.Fatalf("unexpected review count %d, status %v, %v", len(stub.prompts), finished["status"], logs)
	}
	for _, invalid := range []string{"", "-1", "3", "1.2", "true"} {
		if _, ok := parseDigit(invalid, ai.MaxReviewRounds); ok {
			t.Errorf("accepted %q", invalid)
		}
	}
}

func TestShortSourceUsesPlaybackGapWithoutEditing(t *testing.T) {
	rows := []map[string]any{englishSource(1, 0, 400, "好。"), englishSource(2, 1500, 2600, "下一句。")}
	cues := []map[string]any{{"source_segment_ids": []any{1}, "text": "好。", "start_ms": 0, "end_ms": 400}, {"source_segment_ids": []any{2}, "text": "下一句。", "start_ms": 1500, "end_ms": 2600}}
	payload := map[string]any{}
	attachCaptionTimeline(payload, rows, cues, captions.BudgetFromSettings(nil))
	timeline, ok := payload["caption_timeline"].(map[string]any)
	if !ok {
		t.Fatal("missing playback timeline")
	}
	for _, key := range []string{"segments", "translation_cues"} {
		track := timeline[key].([]map[string]any)
		// 1200 ms would leave a gap of 300 ms, too short to look like a pause.
		if numberOf(track[0]["end_ms"]) != 1500 {
			t.Fatal(key, track)
		}
	}
	if rows[0]["end_ms"] != 400 || cues[0]["end_ms"] != 400 {
		t.Fatal("modified editor data")
	}
}
