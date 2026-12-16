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
		if strings.Count(got, " --> ") != 2 || !strings.Contains(got, "很明顯，\n\n2\n00:00:03,600 --> 00:00:06,200") || !strings.Contains(got, "因為現有工具還不夠好") {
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
	rows[2]["end_ms"], cue["end_ms"] = 8200, 8200
	for _, phrase := range []string{target, "第一句。第二句。"} {
		cue["text"] = phrase
		pages, _ := phrasePages(rows, cue, BudgetFromSettings(nil))
		if len(pages) != 2 || pages[0]["end_ms"] != int64(3600) ||
			stringOf(pages[0]["translated_text"])+stringOf(pages[1]["translated_text"]) != phrase {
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

func TestPhrasePagesRetryAtLaterTimestamp(t *testing.T) {
	rows := []map[string]any{
		{"start_ms": 0, "end_ms": 2000, "source_text": "abcdefgh"},
		{"start_ms": 2000, "end_ms": 6000, "source_text": "abcd"},
		{"start_ms": 6000, "end_ms": 10000, "source_text": "efgh"},
	}
	for _, pair := range [][2]string{{"第一句。", "第二句。"}, {"他說『第一句。』", "接著說第二句。"}, {"先準備好…", "接著開始。"}, {"開始了．", "結束了。"}, {"「先按 A...」", "再試。"}} {
		cue := map[string]any{"start_ms": 0, "end_ms": 10000, "text": pair[0] + pair[1]}
		pages, _ := phrasePages(rows, cue, BudgetFromSettings(nil))
		if len(pages) != 2 || pages[0]["end_ms"] != int64(6000) ||
			pages[0]["translated_text"] != pair[0] || pages[1]["translated_text"] != pair[1] {
			t.Errorf("wanted two complete sentences %v at 6s, got %v", pair, pages)
		}
	}
}

func TestPhrasePagesAbandonUnusableCuts(t *testing.T) {
	// Many clause and time combinations but no way to fit the last word.
	// A bounded search must discard all partial results before fallback.
	var rows []map[string]any
	var ids []any
	for i := 0; i < 12; i++ {
		ids = append(ids, i+1)
		rows = append(rows, map[string]any{"id": i + 1, "start_ms": i * 1000, "end_ms": (i + 1) * 1000, "source_text": "part"})
	}
	cue := map[string]any{"start_ms": 0, "end_ms": 12000, "text": strings.Repeat("還有一點，", 10) + strings.Repeat("長", 60)}
	target := stringOf(cue["text"])
	rows[0]["translated_text"], cue["source_segment_ids"] = target, ids
	cues := []map[string]any{cue}
	if len(TranslationGroups(rows, cues)) != 1 {
		t.Fatal("fixture must exercise grouped subtitles")
	}
	if parts, translations := phrasePages(rows, cue, BudgetFromSettings(nil)); len(parts) != 0 || len(translations) != 0 {
		t.Fatal("partial pages escaped fallback", parts, translations)
	}
	playback, paged := PlaybackTranslations(rows, cues, BudgetFromSettings(nil))
	if paged || len(playback) != 1 || playback[0]["text"] != target {
		t.Fatal("playback lost the original cue", playback)
	}
	srt := ExportTrack(rows, "srt", "translated", cues, nil)
	var text strings.Builder
	for _, block := range strings.Split(strings.TrimSpace(srt), "\n\n") {
		lines := strings.Split(block, "\n")
		if len(lines) < 3 {
			t.Fatal("invalid SRT", block)
		}
		text.WriteString(strings.Join(lines[2:], ""))
	}
	if text.String() != target {
		t.Fatal("export lost text", srt)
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
