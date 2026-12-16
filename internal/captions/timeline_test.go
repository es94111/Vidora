package captions

import (
	"fmt"
	"strings"
	"testing"
)

func TestReadableTimeline(t *testing.T) {
	var rows, cues []map[string]any
	for i := 0; i < 6; i++ {
		end := i + 1
		if i == 5 {
			end = 30000
		}
		rows = append(rows, map[string]any{"id": i + 1, "source_text": "請保留原稿。", "start_ms": i, "end_ms": end})
		cues = append(cues, map[string]any{"source_segment_ids": []any{i + 1}, "text": "請保留原稿。", "start_ms": i, "end_ms": end})
	}
	fixed, translations, changed := ReadableTimeline(rows, cues)
	if !changed || rows[0]["end_ms"] != 1 || cues[0]["end_ms"] != 1 {
		t.Fatal("must repair only the presentation copy")
	}
	for i, row := range fixed {
		a, b := boundsOf(row)
		c, d := boundsOf(translations[i])
		if a != int64(i*5000) || b != a+5000 || a != c || b != d {
			t.Fatalf("row %d: %v / %v", i, row, translations[i])
		}
	}
	if _, _, again := ReadableTimeline(fixed, translations); again {
		t.Fatal("repeated repair")
	}
	rows[3]["speaker"] = "other"
	if _, _, changed := ReadableTimeline(rows, cues); changed {
		t.Fatal("crossed speaker break")
	}
}

func TestReadableWordFragments(t *testing.T) {
	rows := []map[string]any{{"id": 7, "source_text": "這是馬鞍", "start_ms": 0, "end_ms": 1200}}
	var cues []map[string]any
	for i, char := range []rune("這是馬鞍") {
		cues = append(cues, map[string]any{"source_segment_ids": []any{"7"}, "source_word_ranges": []any{map[string]any{"segment_id": 7, "word_start": i, "word_end": i}}, "text": string(char), "start_ms": i * 300, "end_ms": (i + 1) * 300})
	}
	got := ExportTrack(rows, "vtt", "translated", cues, nil)
	if !strings.Contains(got, "這是馬鞍") || strings.Count(got, "-->") != 1 {
		t.Fatal(got)
	}
	if cues[0]["text"] != "這" {
		t.Fatal("changed editable cue")
	}
	cues[1]["source_word_ranges"] = []any{}
	if _, _, changed := ReadableTimeline(rows, cues); changed {
		t.Fatal("changed manually split cues")
	}
}

func TestReadingRowsChineseContinuations(t *testing.T) {
	rows := []map[string]any{
		{"id": 1, "source_text": "這是長", "translated_text": "這是長", "start_ms": 0, "end_ms": 2000},
		{"id": 2, "source_text": "時間的工作。", "translated_text": "時間的工作", "start_ms": 2100, "end_ms": 4000},
		{"id": 3, "source_text": "另外", "translated_text": "另外", "start_ms": 4000, "end_ms": 5000},
		{"id": 4, "source_text": "不合併", "translated_text": "不合併", "start_ms": 5600, "end_ms": 7000},
	}
	for _, original := range []bool{true, false} {
		got := ReadingRows(rows, original)
		if len(got) != 3 || got[0]["source_text"] != "這是長時間的工作。" || (!original && got[0]["translated_text"] != "這是長時間的工作") {
			t.Fatalf("reading rows %+v", got)
		}
	}
	rows[1]["translated_text"] = ""
	if len(ReadingRows(rows, false)) != 4 {
		t.Fatal("lost missing translation")
	}
}

func TestLegacyChineseGroupKeepsBothSourceIDs(t *testing.T) {
	rows := []map[string]any{
		{"id": 1, "start_ms": 0, "end_ms": 1000, "source_text": "或是", "translated_text": "或是"},
		{"id": 2, "start_ms": 1000, "end_ms": 3100, "source_text": "用來控制馬的韁繩。", "translated_text": "用來控制馬的韁繩"},
	}
	cues := []map[string]any{
		{"source_segment_ids": []any{"1"}, "text": "或", "start_ms": 0, "end_ms": 500},
		{"source_segment_ids": []any{"1"}, "text": "是", "start_ms": 500, "end_ms": 1000},
		{"source_segment_ids": []any{"2"}, "text": "用來控制馬的韁繩", "start_ms": 1000, "end_ms": 3100},
	}
	projected, joined, changed := ReadableTimeline(rows, cues)
	if !changed || len(joined) != 1 || joined[0]["text"] != "或是用來控制馬的韁繩" || len(TranslationGroups(projected, joined)) != 1 {
		t.Fatalf("lost source grouping: %+v", joined)
	}
	if rows[1]["translated_text"] == "" {
		t.Fatal("mutated original row")
	}
	rows[0]["source_text"], rows[0]["translated_text"], cues[1]["text"] = "或是，", "或是，", "是，"
	if _, merged, _ := ReadableTimeline(rows, cues); len(merged) != 1 || merged[0]["text"] != "或是，用來控制馬的韁繩" {
		t.Fatalf("comma broke phrase: %+v", merged)
	}
	rows[1]["speaker"] = "B"
	if _, separate, _ := ReadableTimeline(rows, cues); len(separate) != 2 {
		t.Fatal("joined different speakers")
	}
}

func TestReadableTimelineLeavesOtherScriptsAlone(t *testing.T) {
	for _, text := range []string{"Hello", "日本語です", "한국어 漢字"} {
		var rows []map[string]any
		for i, end := range []int{1, 2, 3, 21004} {
			rows = append(rows, map[string]any{"start_ms": i, "end_ms": end, "source_text": text})
		}
		if _, _, changed := ReadableTimeline(rows, nil); changed || len(ReadingRows(rows, true)) != 4 {
			t.Errorf("changed %q", text)
		}
	}
}

func TestShortChineseTail(t *testing.T) {
	var rows []map[string]any
	for i, end := range []int{1, 2, 3, 10000} {
		rows = append(rows, map[string]any{"start_ms": i, "end_ms": end, "source_text": "中文"})
	}
	fixed, _, changed := ReadableTimeline(rows, nil)
	if !changed || fixed[0]["end_ms"] != int64(2500) {
		t.Fatalf("short tail: %+v", fixed)
	}
}

func TestMixedCollapsedTimes(t *testing.T) {
	for _, durations := range [][]int{{1, 1, 1, 2, 2, 2, 9991}, {2, 1, 2, 1, 9994}, {10, 10, 10, 9970}} {
		var rows []map[string]any
		start := 0
		for _, duration := range durations {
			rows = append(rows, map[string]any{"start_ms": start, "end_ms": start + duration, "source_text": "測試"})
			start += duration
		}
		fixed, _, changed := ReadableTimeline(rows, nil)
		if !changed {
			t.Fatalf("missed mixed millisecond fragments %v", durations)
		}
		for _, row := range fixed {
			a, b := boundsOf(row)
			if b-a < 200 {
				t.Fatal(row)
			}
		}
	}
}

func TestReimportedASSClock(t *testing.T) {
	var ass strings.Builder
	ass.WriteString("[Events]\n")
	var start int64
	for _, duration := range []int64{2, 1, 2, 1, 9994} {
		fmt.Fprintf(&ass, "Dialogue: 0,%s,%s,Default,,0,0,0,,測試\n", assTime(start), assTime(start+duration))
		start += duration
	}
	rows, err := ParseTranscript(ass.String(), "old.ass", 10000)
	if err != nil || len(rows) != 5 {
		t.Fatalf("ASS parse: %v %v", err, rows)
	}
	var cues []map[string]any
	for i, row := range rows {
		row["id"] = i + 1
		cues = append(cues, map[string]any{"source_segment_ids": []any{i + 1}, "start_ms": row["start_ms"], "end_ms": row["end_ms"], "text": "譯文。"})
	}
	for _, track := range [][]map[string]any{nil, cues} {
		fixed, translations, changed := ReadableTimeline(rows, track)
		if !changed || len(translations) != len(track) {
			t.Fatalf("re-imported ASS unchanged: %v", rows)
		}
		for _, items := range [][]map[string]any{fixed, translations} {
			for i, item := range items {
				a, b := boundsOf(item)
				if a != int64(i*2000) || b != a+2000 {
					t.Fatalf("bad projected interval %d-%d", a, b)
				}
			}
		}
	}
	if a, b := boundsOf(rows[1]); a != 0 || b != 1 {
		t.Fatal("mutated the editor track")
	}
	// Each of the first two pairs has a different translated cue even if
	// their stored start times coincide.
	grouped := []map[string]any{
		{"source_segment_ids": []any{1, 2}, "start_ms": rows[0]["start_ms"], "end_ms": rows[1]["end_ms"], "text": "第一組"},
		{"source_segment_ids": []any{3, 4}, "start_ms": rows[2]["start_ms"], "end_ms": rows[3]["end_ms"], "text": "第二組"},
		cues[4],
	}
	_, translated, _ := ReadableTimeline(rows, grouped)
	if len(translated) != 3 {
		t.Fatal(translated)
	}
	for i, want := range [][2]int64{{0, 4000}, {4000, 8000}, {8000, 10000}} {
		a, b := boundsOf(translated[i])
		if a != want[0] || b != want[1] {
			t.Fatalf("group %d got %d-%d want %v", i, a, b, want)
		}
	}
	// Same speaker, but the overlap cannot result from a 1 ms import clamp.
	rows[2]["end_ms"] = int64(15)
	if _, _, changed := ReadableTimeline(rows, nil); changed {
		t.Fatal("changed non-quantized overlap")
	}
	rows[2]["end_ms"] = int64(10)
	rows[4]["start_ms"] = int64(20)
	if _, _, changed := ReadableTimeline(rows, nil); changed {
		t.Fatal("crossed a gap")
	}
	rows[4]["start_ms"] = int64(10)
	rows[2]["speaker"] = "B"
	if _, _, changed := ReadableTimeline(rows, nil); changed {
		t.Fatal("changed overlapping rows across speakers")
	}
}
