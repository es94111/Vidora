package captions

import (
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/segmentation"
)

func TestGroupedChinesePhrases(t *testing.T) {
	const target = "大家對這項研究感興趣的原因很明顯，因為現有工具還不夠好"
	rows := []map[string]any{
		{"id": 1, "start_ms": 200, "end_ms": 1800, "source_text": "People are interested in this research", "translated_text": target},
		{"id": 2, "start_ms": 1800, "end_ms": 3600, "source_text": "for an obvious reason,"},
		{"id": 3, "start_ms": 3600, "end_ms": 6200, "source_text": "because current tools are inadequate."},
	}
	cue := map[string]any{"start_ms": 200, "end_ms": 6200, "source_segment_ids": []any{1, 2, 3}, "text": target}
	cues := []map[string]any{cue}
	for _, lang := range []string{"bilingual", "translated"} {
		got := ExportTrack(rows, "srt", lang, cues, nil)
		if strings.Count(got, " --> ") != 2 || !strings.Contains(got, "很明顯\n\n2\n00:00:03,600 --> 00:00:06,200") || !strings.Contains(got, "因為現有工具還不夠好") {
			t.Fatal(got)
		}
	}
	if rows[0]["end_ms"] != 1800 || cue["text"] != target {
		t.Fatal("editor data changed")
	}
	cue["start_ms"], cue["end_ms"] = 500, 5600
	got := ExportTrack(rows, "vtt", "translated", cues, nil)
	if !strings.Contains(got, "00:00:00.500 --> 00:00:03.600") || !strings.Contains(got, "00:00:03.600 --> 00:00:05.600") {
		t.Fatal(got)
	}
	rows[2]["end_ms"], cue["start_ms"], cue["end_ms"] = 8200, 200, 8200
	for _, phrase := range []string{target, "第一句。第二句。"} {
		cue["text"] = phrase
		pages := shown(rows, cues)
		if len(pages) != 2 || pages[0]["end_ms"] != int64(3600) || spokenText(pages) != withoutMarks(phrase) {
			t.Fatalf("long or multi-sentence cue: %v", pages)
		}
	}
}

func TestCaptionEllipsis(t *testing.T) {
	for _, end := range []string{"Press A...", "Press A…", "「先按 A...」"} {
		if !segmentation.EndsSentence(end) || !segmentation.HasSentenceBoundary(end) ||
			!segmentation.InternalSentenceBreaks(end + " Then retry")[len(end)] {
			t.Errorf("inconsistent ellipsis handling for %q", end)
		}
	}
	for _, text := range []string{"A.", "Dr.", "3.14"} {
		if segmentation.HasSentenceBoundary(text) {
			t.Errorf("unexpected boundary in %q", text)
		}
	}
}

// grouped builds one translation over several source rows.
func grouped(text string, ends []int64, sources ...string) (rows, cues []map[string]any) {
	var ids []any
	from := int64(0)
	for i, source := range sources {
		rows = append(rows, map[string]any{"id": i + 1, "start_ms": from, "end_ms": ends[i], "source_text": source})
		ids, from = append(ids, i+1), ends[i]
	}
	rows[0]["translated_text"] = text
	return rows, []map[string]any{{"id": 90, "start_ms": 0, "end_ms": from, "text": text, "source_segment_ids": ids}}
}

func TestGroupedPagesAvoidLongCues(t *testing.T) {
	for _, pair := range [][2]string{
		{"第一句。", "第二句。"},
		{"他說『第一句。』", "接著說第二句。"},
		{"先準備好…", "接著開始。"},
		{"開始了．", "結束了。"},
		{"「先按 A...」", "再試。"},
		{"第一句。\uFE0F", "第二句。"},
		{"他說「第一句。\u0301」", "第二句。"},
		{"先確認內容，\uFE0F", "再核對結果"},
		{"先確認內容\u200D，", "再核對結果"},
		{"先確認內容，\u200D\uFE0F", "再核對結果"},
		{"先確認內容，\u200D ", "再核對結果"},
		{"先確認內容\u0600：\uFE0F", "再核對結果"},
	} {
		rows, cues := grouped(pair[0]+pair[1], []int64{2000, 6000, 10000}, "abcdefgh", "abcd", "efgh")
		pages := shown(rows, cues)
		if len(pages) != 2 || pages[0]["end_ms"] != int64(6000) ||
			pages[0]["text"] != trimFinalMarks(strings.TrimSpace(pair[0])) || pages[1]["text"] != trimFinalMarks(pair[1]) {
			t.Errorf("wanted two complete clauses %q at 6s, got %v", pair, pages)
		}
	}
}

func TestDenseGroupsKeepEveryWord(t *testing.T) {
	// Far more clauses than time, and a last one that no cut can help.
	for _, text := range []string{
		strings.Repeat("還有一點，", 10) + strings.Repeat("長", 60),
		strings.Repeat("還有一點，", 400) + strings.Repeat("長", 60),
	} {
		var ends []int64
		var sources []string
		for i := int64(1); i <= 12; i++ {
			ends, sources = append(ends, i*1000), append(sources, "part")
		}
		rows, cues := grouped(text, ends, sources...)
		if len(TranslationGroups(rows, cues)) != 1 {
			t.Fatal("fixture must exercise grouped subtitles")
		}
		if got := spokenText(shown(rows, cues)); got != withoutMarks(text) {
			t.Errorf("lost text: %d of %d bytes", len(got), len(withoutMarks(text)))
		}
		assertSameEverywhere(t, rows, cues)
	}
}

func TestChineseLineCut(t *testing.T) {
	clauses := "先了解今天的目標，接著討論每個步驟的注意事項，最後一起檢查所有的結果"
	if lines := wrapCaptionText(clauses, 1920, 30, 0, 32, false); lines != "先了解今天的目標，\n接著討論每個步驟的注意事項，\n最後一起檢查所有的結果" {
		t.Fatal(lines)
	}
	got := wrapCaptionText("這個方法很簡單，但是仍需要時間才能完成", 1920, 30, 0, 32, false)
	if got != "這個方法很簡單，\n但是仍需要時間才能完成" {
		t.Fatal(got)
	}
	got = wrapCaptionText("請注意；接下來我們會逐一檢查每個詳細步驟", 1920, 30, 0, 34, false)
	if !strings.HasPrefix(got, "請注意；\n") {
		t.Fatal(got)
	}
	got = wrapCaptionText("將會以某種 AI 代理程式的形式出現，", 1920, 30, 0, 32, false)
	if !strings.Contains(got, "代理程式") || !strings.Contains(got, "\n") {
		t.Fatal(got)
	}
}

func TestCutsKeepChineseWordsWhole(t *testing.T) {
	const said = "跟海邊的環境有關的研究，都是需要花很多時間去整理資料的"
	for limit := 16; limit <= 40; limit += 2 {
		lines, _ := PlaybackSplit([]map[string]any{{"id": 1, "start_ms": 0, "end_ms": 9000, "source_text": said}}, nil, SplitBudget{SourceWidth: limit, TranslationWidth: limit})
		shown := []string{}
		for _, line := range lines {
			shown = append(shown, stringOf(line["source_text"]))
		}
		text := strings.Join(shown, "｜")
		for _, cut := range []string{"海｜邊", "環｜境", "有｜關", "研｜究", "需｜要", "很｜多", "時｜間", "整｜理", "資｜料", "｜的", "很｜", "｜，"} {
			if strings.Contains(text, cut) {
				t.Errorf("width %d cuts %s", limit, text)
			}
		}
	}
}

func TestCutsKeepNumbersWithTheirUnits(t *testing.T) {
	const said = "這個實驗要把培養箱的溫度控制在 37 度左右才不會讓細胞死掉而且每 15 分鐘就要用 AI 做一次記錄"
	for limit := 16; limit <= 40; limit += 2 {
		lines, _ := PlaybackSplit([]map[string]any{{"id": 1, "start_ms": 0, "end_ms": 15000, "source_text": said}}, nil, SplitBudget{SourceWidth: limit, TranslationWidth: limit})
		shown := []string{}
		for _, line := range lines {
			shown = append(shown, stringOf(line["source_text"]))
		}
		text := strings.Join(shown, "｜")
		if strings.Contains(text, "37｜") || strings.Contains(text, "15｜") {
			t.Errorf("width %d cuts %s", limit, text)
		}
	}
}

func TestBreaksKeepChineseWordsWhole(t *testing.T) {
	for _, c := range []struct{ text, word string }{
		{"他為這家公司寫研究備忘錄", "研究"}, {"整理出這門課的三個學習重點", "三個"}, {"很多同學是第一次上我們的課", "第一"},
		{"每個禮拜都有一場現場直播跟你見面", "直播"}, {"也常常有人在問這東西是不是免費", "東西"},
	} {
		start := strings.Index(c.text, c.word)
		inside := start + len(string([]rune(c.word)[0]))
		breaks := textBreaks(c.text)
		for _, at := range breaks {
			if at.offset == inside {
				t.Errorf("%s may be cut inside %s", c.text, c.word)
			}
		}
		if len(breaks) == 0 {
			t.Errorf("%s has no break left", c.text)
		}
	}
}
