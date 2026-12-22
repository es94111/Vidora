package captions

import (
	"strings"
	"testing"
)

func TestBridgeEnglishNounPhrase(t *testing.T) {
	rows := []map[string]any{
		{"id": 1, "start_ms": 0, "end_ms": 2600, "source_text": "We can try another approach,", "translated_text": "先試試另一種做法，然後改用各種"},
		{"id": 2, "start_ms": 2600, "end_ms": 5400, "source_text": "and we can work with different"},
		{"id": 3, "start_ms": 5400, "end_ms": 7400, "source_text": "kinds of files.", "translated_text": "不同的檔案"},
	}
	cues := []map[string]any{
		{"start_ms": 0, "end_ms": 5400, "source_segment_ids": []any{1, 2}, "text": rows[0]["translated_text"]},
		{"start_ms": 5400, "end_ms": 7400, "source_segment_ids": []any{3}, "text": rows[2]["translated_text"]},
	}
	budget := BudgetFromSettings(nil)
	got, _ := PlaybackTranslations(rows, cues, budget)
	if len(got) != 2 || !strings.Contains(stringOf(got[1]["source_text"]), "different kinds of files.") || got[1]["text"] != "然後改用各種不同的檔案" {
		t.Fatal(got)
	}
	if rows[0]["end_ms"] != 2600 || cues[0]["end_ms"] != 5400 {
		t.Fatal("mutated originals")
	}
	rows[2]["speaker"] = "second"
	separate := func() bool {
		pages, _ := PlaybackTranslations(rows, cues, budget)
		return pages[len(pages)-1]["text"] == "不同的檔案"
	}
	if !separate() {
		t.Fatal("merged speakers")
	}
	delete(rows[2], "speaker")
	cues[1]["start_ms"] = 5600
	if !separate() {
		t.Fatal("merged manual timing")
	}
}

func TestShortLineUsesOnlyFreeTime(t *testing.T) {
	rows := []map[string]any{{"id": 1, "source_text": "Okay?", "start_ms": 100, "end_ms": 500}, {"id": 2, "source_text": "Here.", "start_ms": 1180, "end_ms": 1500}}
	cues := []map[string]any{{"source_segment_ids": []any{1}, "text": "好嗎？", "start_ms": 100, "end_ms": 500}, {"source_segment_ids": []any{2}, "text": "這裡。", "start_ms": 1250, "end_ms": 1500}}
	budget := BudgetFromSettings(nil)
	got, ok := PlaybackTranslations(rows, cues, budget)
	if !ok || got[0]["end_ms"] != int64(1180) || got[1]["end_ms"] != 1500 || cues[0]["end_ms"] != 500 {
		t.Fatal(got)
	}
	rows[0]["source_text"] = "好。"
	for _, original := range []bool{true, false} {
		got, ok := PlaybackSources(rows)
		if !original {
			got, ok = PlaybackTranslations(rows, cues, budget)
		}
		if !ok || got[0]["end_ms"] != int64(1180) || rows[0]["end_ms"] != 500 {
			t.Fatal(got)
		}
	}
	cues[0]["end_ms"] = 450
	if got, _ := PlaybackTranslations(rows, cues, budget); got[0]["end_ms"] != 450 {
		t.Fatal("extended manual subcue")
	}
}

func TestBridgeBeforeExtendingShortLine(t *testing.T) {
	rows := []map[string]any{
		{"id": 1, "start_ms": 0, "end_ms": 700, "source_text": "Open the", "translated_text": "開啟"},
		{"id": 2, "start_ms": 1000, "end_ms": 2200, "source_text": "terminal.", "translated_text": "終端機"},
	}
	cues := []map[string]any{
		{"source_segment_ids": []any{1}, "text": "開啟", "start_ms": 0, "end_ms": 700},
		{"source_segment_ids": []any{2}, "text": "終端機", "start_ms": 1000, "end_ms": 2200},
	}
	playback, _ := PlaybackTranslations(rows, cues, BudgetFromSettings(nil))
	if len(playback) != 1 || playback[0]["source_text"] != "Open the terminal." || playback[0]["text"] != "開啟終端機" {
		t.Fatal(playback)
	}
	srt := ExportTrack(rows, "srt", "bilingual", cues, nil)
	if strings.Count(srt, " --> ") != 1 || !strings.Contains(srt, "Open the terminal.") || !strings.Contains(srt, "開啟終端機") {
		t.Fatal(srt)
	}
}
