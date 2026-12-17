package captions

import (
	"strings"
	"testing"
)

func TestReadingPairUnbreakable(t *testing.T) {
	for _, pair := range [][3]string{
		{"scheduleNextAnimationFrame,", "requestIdleCallback,", "呼叫 scheduleNextAnimationFrame 和 requestIdleCallback，這兩種方法都可以暫時解決問題"},
		{"We processed 12,345", "items in the previous quarter.", "我們在上一季完成了多達 12,345 件工作"},
	} {
		rows := []map[string]any{{"id": 1, "start_ms": 0, "end_ms": 1250, "source_text": pair[0], "translated_text": pair[2]}, {"id": 2, "start_ms": 1250, "end_ms": 3000, "source_text": pair[1]}}
		cues := []map[string]any{{"id": 42, "start_ms": 0, "end_ms": 3000, "source_segment_ids": []any{1, 2}, "text": pair[2]}}
		got := ExportTrack(rows, "srt", "bilingual", cues, nil)
		played, _ := PlaybackTranslations(rows, cues, BudgetFromSettings(nil))
		if strings.Count(got, " --> ") != len(played) || !strings.Contains(got, pair[0]) || !strings.Contains(got, pair[1]) {
			t.Error(got)
		}
		for _, p := range played {
			a, b := boundsOf(p)
			if b-a < 1000 {
				t.Error(p)
			}
		}
	}
}

func TestGeneratedWidthsKeepBothLanguages(t *testing.T) {
	rows := []map[string]any{{"id": 1, "start_ms": 0, "end_ms": 2800, "source_text": "The browser also offers a test runner.", "translated_text": "這個瀏覽器也提供方便使用的測試工具"}}
	cues := []map[string]any{{"start_ms": 0, "end_ms": 900, "source_segment_ids": []any{1}, "text": "這個瀏覽器"}, {"start_ms": 900, "end_ms": 2800, "source_segment_ids": []any{1}, "text": "也提供方便使用的測試工具"}}
	got := ExportTrack(rows, "srt", "bilingual", cues, nil)
	if strings.Count(got, " --> ") != 1 || !strings.Contains(got, "這個瀏覽器也提供") {
		t.Error(got)
	}
	for i := range cues {
		cues[i]["id"] = i + 7
	}
	playback, _ := PlaybackTranslations(rows, cues, BudgetFromSettings(nil))
	if len(playback) != 2 {
		t.Error("manual subcues merged", playback)
	}
}

func TestWordTimingsKeepUntimedDigits(t *testing.T) {
	row := map[string]any{"source_text": "測試 1975 年", "word_timings": []any{map[string]any{"text": "測"}, map[string]any{"text": "試"}, map[string]any{"text": "年"}}}
	left := sourceTextForWordRanges(row, []any{map[string]any{"word_start": 0, "word_end": 1}})
	right := sourceTextForWordRanges(row, []any{map[string]any{"word_start": 2, "word_end": 2}})
	if left == nil || right == nil || *left != "測試 1975" || *right != "年" {
		t.Fatal(left, right)
	}
}

func TestDenseCaptionPagesRespectTimeBudget(t *testing.T) {
	for _, tc := range []struct {
		ms    int64
		count int
	}{{1500, 1}, {2500, 2}, {4500, 4}} {
		pages := assPages("a\nb\nc\nd", 0, tc.ms, 1, false, true)
		if len(pages) != tc.count {
			t.Errorf("%d: %v", tc.ms, pages)
		}
		var lines []string
		for _, p := range pages {
			if p.end-p.start < 1000 {
				t.Fatal(p)
			}
			lines = append(lines, p.text)
		}
		if strings.Join(lines, "\n") != "a\nb\nc\nd" {
			t.Fatal(pages)
		}
	}
}
