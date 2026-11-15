package captions

import (
	"reflect"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/segmentation"
)

func sentenceOf(text any) string { return stringOf(text) }

// TestSentenceSplitCutsMultiSentenceCues pins the core promise: one stored
// paragraph cue becomes one cue per sentence, with word timings deciding the
// new boundaries and the translation travelling with its own sentence.
func TestSentenceSplitCutsMultiSentenceCues(t *testing.T) {
	segments := []map[string]any{{
		"id": int64(12216), "ordinal": 0, "start_ms": 0, "end_ms": 2000,
		"source_text":     "今天天氣很好。我們出去走走。",
		"translated_text": "天氣很好。出去走走。",
		"word_timings": []any{
			map[string]any{"text": "今天天氣很好", "start_ms": 0, "end_ms": 1000},
			map[string]any{"text": "我們出去走走", "start_ms": 1000, "end_ms": 2000},
		},
	}}
	pieces, cues := SentenceSplit(segments, nil)
	if len(pieces) != 2 {
		t.Fatalf("pieces = %d (%+v), want 2", len(pieces), pieces)
	}
	want := []struct {
		start, end         int
		source, translated string
	}{
		{0, 1000, "今天天氣很好。", "天氣很好。"},
		{1000, 2000, "我們出去走走。", "出去走走。"},
	}
	for index, expected := range want {
		piece := pieces[index]
		if int(toInt(piece["start_ms"])) != expected.start || int(toInt(piece["end_ms"])) != expected.end {
			t.Errorf("piece %d times = %v..%v, want %d..%d",
				index, piece["start_ms"], piece["end_ms"], expected.start, expected.end)
		}
		if sentenceOf(piece["source_text"]) != expected.source {
			t.Errorf("piece %d source = %q, want %q", index, piece["source_text"], expected.source)
		}
		if sentenceOf(piece["translated_text"]) != expected.translated {
			t.Errorf("piece %d translated = %q, want %q", index, piece["translated_text"], expected.translated)
		}
	}
	if pieces[0]["id"] != int64(12216) {
		t.Errorf("first piece keeps the cue id, got %v", pieces[0]["id"])
	}
	if pieces[1]["id"] == nil || pieces[1]["id"] == int64(12216) {
		t.Errorf("later pieces need a derived id, got %v", pieces[1]["id"])
	}
	// No translation cues were supplied, so none are manufactured.
	if len(cues) != 0 {
		t.Errorf("cues = %+v, want none", cues)
	}
}

// TestSentenceSplitRebuildsCuesOnePerSentence covers the bilingual data model:
// independent translation cues are rewritten one per translated sentence and
// address their own source piece.
func TestSentenceSplitRebuildsCuesOnePerSentence(t *testing.T) {
	segments := []map[string]any{{
		"id": int64(7), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
		"source_text":     "第一句原文在這裡。第二句原文在這裡。",
		"translated_text": "第一句翻譯在這裡。第二句翻譯在這裡。",
	}}
	cueList := []map[string]any{{
		"id": int64(9), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
		"text":               "第一句翻譯在這裡。第二句翻譯在這裡。",
		"source_segment_ids": []any{int64(7)},
		"source_word_ranges": []any{},
	}}
	pieces, cues := SentenceSplit(segments, cueList)
	if len(pieces) != 2 || len(cues) != 2 {
		t.Fatalf("pieces/cues = %d/%d, want 2/2", len(pieces), len(cues))
	}
	for index := range cues {
		if sentenceOf(cues[index]["text"]) != sentenceOf(pieces[index]["translated_text"]) {
			t.Errorf("cue %d text = %q, want %q",
				index, cues[index]["text"], pieces[index]["translated_text"])
		}
		sources, _ := cues[index]["source_segment_ids"].([]any)
		if len(sources) != 1 || stringOf(sources[0]) != stringOf(pieces[index]["id"]) {
			t.Errorf("cue %d sources = %v, want [%v]", index, sources, pieces[index]["id"])
		}
	}
}

// TestSentenceSplitLiftsIndependentCueText keeps imported translations alive:
// text that only exists on a translation cue lands on the source sentences it
// translates before the cut, so no sentence comes out untranslated.
func TestSentenceSplitLiftsIndependentCueText(t *testing.T) {
	segments := []map[string]any{{
		"id": int64(500), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
		"source_text": "甲部是第一句。乙部是第二句。",
	}}
	cueList := []map[string]any{{
		"id": int64(900), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
		"text":               "前半翻譯一句。後半翻譯一句。",
		"source_segment_ids": []any{"500"},
	}}
	pieces, cues := SentenceSplit(segments, cueList)
	if len(pieces) != 2 {
		t.Fatalf("pieces = %d, want 2", len(pieces))
	}
	for index, piece := range pieces {
		if sentenceOf(piece["translated_text"]) == "" {
			t.Errorf("piece %d lost its lifted translation", index)
		}
	}
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2", len(cues))
	}
	if sentenceOf(cues[0]["text"]) != "前半翻譯一句。" || sentenceOf(cues[1]["text"]) != "後半翻譯一句。" {
		t.Errorf("cue texts = %q / %q", cues[0]["text"], cues[1]["text"])
	}
}

// TestSentenceSplitKeepsCleanDataVerbatim: sentence-sized input must round-trip
// untouched so cue ids and word-range alignment survive an export.
func TestSentenceSplitKeepsCleanDataVerbatim(t *testing.T) {
	segments := []map[string]any{{
		"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 1000,
		"source_text": "短句一。", "translated_text": "Short one.",
	}}
	cueList := []map[string]any{{
		"id": int64(2), "ordinal": 0, "start_ms": 0, "end_ms": 1000,
		"text":               "Short one.",
		"source_segment_ids": []any{int64(1)},
		"source_word_ranges": []any{map[string]any{
			"segment_id": int64(1), "word_start": 0, "word_end": 1,
		}},
	}}
	gotSegments, gotCues := SentenceSplit(segments, cueList)
	if !reflect.DeepEqual(gotSegments, segments) {
		t.Errorf("segments changed:\n got %+v\nwant %+v", gotSegments, segments)
	}
	if !reflect.DeepEqual(gotCues, cueList) {
		t.Errorf("cues changed:\n got %+v\nwant %+v", gotCues, cueList)
	}
}

// TestSentenceSplitCutsOrphanCues: a cue that translates nothing still reaches
// the viewer, so its text must obey the one-sentence rule on its own.
func TestSentenceSplitCutsOrphanCues(t *testing.T) {
	cueList := []map[string]any{{
		"id": int64(3), "ordinal": 0, "start_ms": 0, "end_ms": 2000,
		"text": "一句甲。一句乙。",
	}}
	_, cues := SentenceSplit(nil, cueList)
	if len(cues) != 2 {
		t.Fatalf("cues = %d (%+v), want 2", len(cues), cues)
	}
	if sentenceOf(cues[0]["text"]) != "一句甲。" || sentenceOf(cues[1]["text"]) != "一句乙。" {
		t.Errorf("cue texts = %q / %q", cues[0]["text"], cues[1]["text"])
	}
	if toInt(cues[0]["end_ms"]) > toInt(cues[1]["start_ms"]) {
		t.Errorf("cue times overlap: %v..%v then %v..%v",
			cues[0]["start_ms"], cues[0]["end_ms"], cues[1]["start_ms"], cues[1]["end_ms"])
	}
}

// TestSentenceSplitBoundsCueWidth: a sentence without any sentence mark is
// still cut so no cue is wider than the picture budget. The final piece keeps
// at most the splitter's 1.35x tail grace instead of becoming a lone fragment.
func TestSentenceSplitBoundsCueWidth(t *testing.T) {
	long := strings.Repeat("字", 100)
	segments := []map[string]any{{
		"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 8000,
		"source_text": long,
	}}
	pieces, _ := SentenceSplit(segments, nil)
	if len(pieces) < 2 {
		t.Fatalf("pieces = %d, want the wide sentence cut", len(pieces))
	}
	for index, piece := range pieces {
		if width := segmentation.DisplayWidth(sentenceOf(piece["source_text"])); width > segmentation.DefaultMaxWidth {
			t.Errorf("piece %d width = %d, want <= %d", index, width, segmentation.DefaultMaxWidth)
		}
	}
}

// toInt is a small test helper for the map values segmentation emits.
func toInt(value any) int64 {
	number, _ := toInt64(defaultValue(value, 0))
	return number
}
