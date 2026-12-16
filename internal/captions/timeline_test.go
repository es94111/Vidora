package captions

import (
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
	rows[1]["speaker"] = "B"
	if _, separate, _ := ReadableTimeline(rows, cues); len(separate) != 2 {
		t.Fatal("joined different speakers")
	}
}
