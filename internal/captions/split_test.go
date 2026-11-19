package captions

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/segmentation"
)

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
	pieces, cues := SentenceSplit(segments, nil, SplitBudget{})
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
		if stringOf(piece["source_text"]) != expected.source {
			t.Errorf("piece %d source = %q, want %q", index, piece["source_text"], expected.source)
		}
		if stringOf(piece["translated_text"]) != expected.translated {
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
	pieces, cues := SentenceSplit(segments, cueList, SplitBudget{})
	if len(pieces) != 2 || len(cues) != 2 {
		t.Fatalf("pieces/cues = %d/%d, want 2/2", len(pieces), len(cues))
	}
	for index := range cues {
		if stringOf(cues[index]["text"]) != stringOf(pieces[index]["translated_text"]) {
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
	pieces, cues := SentenceSplit(segments, cueList, SplitBudget{})
	if len(pieces) != 2 {
		t.Fatalf("pieces = %d, want 2", len(pieces))
	}
	for index, piece := range pieces {
		if stringOf(piece["translated_text"]) == "" {
			t.Errorf("piece %d lost its lifted translation", index)
		}
	}
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2", len(cues))
	}
	if stringOf(cues[0]["text"]) != "前半翻譯一句。" || stringOf(cues[1]["text"]) != "後半翻譯一句。" {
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
	gotSegments, gotCues := SentenceSplit(segments, cueList, SplitBudget{})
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
	_, cues := SentenceSplit(nil, cueList, SplitBudget{})
	if len(cues) != 2 {
		t.Fatalf("cues = %d (%+v), want 2", len(cues), cues)
	}
	if stringOf(cues[0]["text"]) != "一句甲。" || stringOf(cues[1]["text"]) != "一句乙。" {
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
	pieces, _ := SentenceSplit(segments, nil, SplitBudget{})
	if len(pieces) < 2 {
		t.Fatalf("pieces = %d, want the wide sentence cut", len(pieces))
	}
	for index, piece := range pieces {
		if width := segmentation.DisplayWidth(stringOf(piece["source_text"])); width > segmentation.DefaultMaxWidth {
			t.Errorf("piece %d width = %d, want <= %d", index, width, segmentation.DefaultMaxWidth)
		}
	}
}

// toInt is a small test helper for the map values segmentation emits.
func toInt(value any) int64 {
	number, _ := toInt64(defaultValue(value, 0))
	return number
}

// TestSentenceSplitCutsMultiSentenceTranslation: one source sentence that
// translates into several sentences still yields one sentence per output cue
// (一句一段), both with and without a stored cue table.
func TestSentenceSplitCutsMultiSentenceTranslation(t *testing.T) {
	segment := func() map[string]any {
		return map[string]any{
			"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 2000,
			"source_text":     "好。",
			"translated_text": "當然可以。完全沒問題。",
		}
	}
	pieces, cues := SentenceSplit([]map[string]any{segment()}, nil, SplitBudget{})
	if len(pieces) != 1 {
		t.Fatalf("pieces = %d, want the one source sentence kept whole", len(pieces))
	}
	if len(cues) != 2 {
		t.Fatalf("field-derived cues = %d (%+v), want 2", len(cues), cues)
	}
	if stringOf(cues[0]["text"]) != "當然可以。" || stringOf(cues[1]["text"]) != "完全沒問題。" {
		t.Errorf("cue texts = %q / %q", cues[0]["text"], cues[1]["text"])
	}

	withCue := []map[string]any{{
		"id": int64(2), "ordinal": 0, "start_ms": 0, "end_ms": 2000,
		"text":               "當然可以。完全沒問題。",
		"source_segment_ids": []any{int64(1)},
	}}
	_, cues = SentenceSplit([]map[string]any{segment()}, withCue, SplitBudget{})
	if len(cues) != 2 {
		t.Fatalf("table cues = %d (%+v), want 2", len(cues), cues)
	}
	if stringOf(cues[0]["text"]) != "當然可以。" || stringOf(cues[1]["text"]) != "完全沒問題。" {
		t.Errorf("cue texts = %q / %q", cues[0]["text"], cues[1]["text"])
	}
}

// TestSentenceSplitBoundsTranslationWidth: a run-on translation is cut inside
// the picture width just like a run-on source sentence.
func TestSentenceSplitBoundsTranslationWidth(t *testing.T) {
	long := strings.Repeat("譯", 100)
	segments := []map[string]any{{
		"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 8000,
		"source_text":     "短句。",
		"translated_text": long,
	}}
	pieces, cues := SentenceSplit(segments, nil, SplitBudget{})
	if len(pieces) != 1 {
		t.Fatalf("pieces = %d, want the source sentence kept whole", len(pieces))
	}
	if len(cues) < 2 {
		t.Fatalf("cues = %d, want the wide translation cut", len(cues))
	}
	for index, cue := range cues {
		if width := segmentation.DisplayWidth(stringOf(cue["text"])); width > segmentation.DefaultMaxWidth {
			t.Errorf("cue %d width = %d, want <= %d", index, width, segmentation.DefaultMaxWidth)
		}
	}
}

// TestSentenceSplitKeepsCleanCuesBesideCutOnes: one legacy paragraph cue must
// not cost its clean neighbours their ids and word-range alignment.
func TestSentenceSplitKeepsCleanCuesBesideCutOnes(t *testing.T) {
	cleanSegment := map[string]any{
		"id": int64(10), "ordinal": 0, "start_ms": 0, "end_ms": 1000,
		"source_text": "短句一。", "translated_text": "Short one.",
	}
	paragraph := map[string]any{
		"id": int64(20), "ordinal": 1, "start_ms": 1000, "end_ms": 5000,
		"source_text":     "第一句原文。第二句原文。",
		"translated_text": "First sentence. Second sentence.",
	}
	cleanCue := map[string]any{
		"id": int64(30), "ordinal": 0, "start_ms": 0, "end_ms": 1000,
		"text":               "Short one.",
		"source_segment_ids": []any{int64(10)},
		"source_word_ranges": []any{map[string]any{
			"segment_id": int64(10), "word_start": 0, "word_end": 1,
		}},
	}
	paragraphCue := map[string]any{
		"id": int64(31), "ordinal": 1, "start_ms": 1000, "end_ms": 5000,
		"text":               "First sentence. Second sentence.",
		"source_segment_ids": []any{int64(20)},
	}
	_, cues := SentenceSplit(
		[]map[string]any{cleanSegment, paragraph},
		[]map[string]any{cleanCue, paragraphCue}, SplitBudget{})
	if len(cues) != 3 {
		t.Fatalf("cues = %d (%+v), want 1 verbatim + 2 rebuilt", len(cues), cues)
	}
	var kept map[string]any
	for _, cue := range cues {
		if stringOf(cue["text"]) == "Short one." {
			kept = cue
		}
	}
	if kept == nil {
		t.Fatalf("clean cue missing from %+v", cues)
	}
	if !reflect.DeepEqual(kept, cleanCue) {
		t.Errorf("clean cue changed:\n got %+v\nwant %+v", kept, cleanCue)
	}
}

// TestSentenceSplitDoesNotDuplicateMultiSegmentCueText pins the exporter's
// "independent cues win" rule: the store mirrors a multi-segment cue's full
// text onto every covered segment, and rebuilding from those fields would
// show the translation twice, each copy mispaired with the wrong source.
func TestSentenceSplitDoesNotDuplicateMultiSegmentCueText(t *testing.T) {
	full := "第一句翻譯。第二句翻譯。"
	segments := []map[string]any{
		{"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 2000,
			"source_text": "第一句原文。", "translated_text": full},
		{"id": int64(2), "ordinal": 1, "start_ms": 2000, "end_ms": 4000,
			"source_text": "第二句原文。", "translated_text": full},
	}
	cueList := []map[string]any{{
		"id": int64(9), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
		"text":               full,
		"source_segment_ids": []any{int64(1), int64(2)},
	}}
	_, cues := SentenceSplit(segments, cueList, SplitBudget{})
	if len(cues) != 2 {
		t.Fatalf("cues = %d (%+v), want 2", len(cues), cues)
	}
	if stringOf(cues[0]["text"]) != "第一句翻譯。" || stringOf(cues[1]["text"]) != "第二句翻譯。" {
		t.Errorf("cue texts = %q / %q", cues[0]["text"], cues[1]["text"])
	}
	seen := map[string]int{}
	for _, cue := range cues {
		seen[stringOf(cue["text"])]++
	}
	for text, count := range seen {
		if count != 1 {
			t.Errorf("text %q shown %d times", text, count)
		}
	}
}

// TestSentenceSplitGroupsPiecesUnderOneSentence: a translation with fewer
// sentences than its source pieces keeps the sentence whole and addresses all
// the pieces it covers, instead of being split mid-sentence or dropped.
func TestSentenceSplitGroupsPiecesUnderOneSentence(t *testing.T) {
	segments := []map[string]any{{
		"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
		"source_text": "第一句原文。第二句原文。",
	}}
	cueList := []map[string]any{{
		"id": int64(9), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
		"text":               "一句譯文就把兩句都說完了。",
		"source_segment_ids": []any{int64(1)},
	}}
	pieces, cues := SentenceSplit(segments, cueList, SplitBudget{})
	if len(pieces) != 2 {
		t.Fatalf("pieces = %d, want 2", len(pieces))
	}
	if len(cues) != 1 {
		t.Fatalf("cues = %d (%+v), want 1 grouped cue", len(cues), cues)
	}
	if stringOf(cues[0]["text"]) != "一句譯文就把兩句都說完了。" {
		t.Errorf("cue text = %q", cues[0]["text"])
	}
	sources, _ := cues[0]["source_segment_ids"].([]any)
	if len(sources) != 2 {
		t.Errorf("cue sources = %v, want both pieces", sources)
	}
}

// TestSentenceSplitReadsJSONNumbers: request bodies decode numbers as
// json.Number (readJSONBody uses UseNumber), so the cue bounds readers must
// accept that spelling or a posted import silently degrades to uncut cues.
func TestSentenceSplitReadsJSONNumbers(t *testing.T) {
	segment := map[string]any{
		"id": "500", "ordinal": 0,
		"start_ms": json.Number("0"), "end_ms": json.Number("20000"),
		"source_text": "甲部是第一句。乙部是第二句。",
	}
	cue := map[string]any{
		"id": "900", "ordinal": 0,
		"start_ms": json.Number("0"), "end_ms": json.Number("20000"),
		"text":               "前半翻譯一句。後半翻譯一句。",
		"source_segment_ids": []any{"500"},
	}
	_, cues := SentenceSplit([]map[string]any{segment}, []map[string]any{cue}, SplitBudget{})
	if len(cues) != 2 {
		t.Fatalf("cues = %d (%+v), want 2", len(cues), cues)
	}
	if stringOf(cues[0]["text"]) != "前半翻譯一句。" || stringOf(cues[1]["text"]) != "後半翻譯一句。" {
		t.Errorf("cue texts = %q / %q", cues[0]["text"], cues[1]["text"])
	}
}

// TestSentenceSplitKeepsCueTimesPositive: a span too short to hold one event
// per sentence shares one cue instead of emitting zero-length events — every
// event must start before it end (plan §7.5) and never overrun its piece.
// TestSentenceSplitKeepsCueTimesPositive pins plan §7.5: every event starts
// before it ends. A span too short to hold one millisecond per sentence has
// its end extended by the shortfall — the store's own "end = start + 1"
// repair applied per sentence — so the one-sentence rule survives corrupt
// times without zero-length events.
func TestSentenceSplitKeepsCueTimesPositive(t *testing.T) {
	multiSentence := "一。二。三。四。"
	run := func(endMS int) []map[string]any {
		segment := map[string]any{
			"id": int64(2), "ordinal": 0, "start_ms": 0, "end_ms": endMS,
			"source_text": "乙。",
		}
		cue := map[string]any{
			"id": int64(8), "ordinal": 0, "start_ms": 0, "end_ms": 5000,
			"text":               multiSentence,
			"source_segment_ids": []any{int64(2)},
		}
		_, cues := SentenceSplit([]map[string]any{segment}, []map[string]any{cue}, SplitBudget{})
		return cues
	}
	tiny := run(2)
	if len(tiny) != 4 {
		t.Fatalf("2 ms span cues = %d (%+v), want one per sentence", len(tiny), tiny)
	}
	wide := run(10)
	if len(wide) != 4 {
		t.Fatalf("10 ms span cues = %d (%+v), want one per sentence", len(wide), wide)
	}
	previous := int64(-1)
	for index, cue := range tiny {
		start, end := boundsOf(cue)
		if start >= end {
			t.Errorf("tiny cue %d runs %d..%d, want start < end", index, start, end)
		}
		if start != previous+1 {
			t.Errorf("tiny cue %d starts at %d, want %d", index, start, previous+1)
		}
		if end > 4 {
			t.Errorf("tiny cue %d ends at %d, past the repaired 0..4 span", index, end)
		}
		previous = start
	}
	previous = -1
	for index, cue := range wide {
		start, end := boundsOf(cue)
		if start >= end {
			t.Errorf("wide cue %d runs %d..%d, want start < end", index, start, end)
		}
		if start < previous {
			t.Errorf("wide cue %d starts at %d, before its predecessor", index, start)
		}
		if start < 0 || end > 10 {
			t.Errorf("wide cue %d runs %d..%d, outside the 0..10 piece", index, start, end)
		}
		previous = end
	}
}

// TestSentenceSplitRepairsCorruptCueTimes: a cue whose times start after they
// end (or are zero-length) must never surface as a broken event, and its text
// still obeys the one-sentence rule.
func TestSentenceSplitRepairsCorruptCueTimes(t *testing.T) {
	segments := []map[string]any{{
		"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
		"source_text": "第一句原文。第二句原文。",
	}}
	for _, bounds := range [][2]int{{3000, 1000}, {-500, -100}} {
		cueList := []map[string]any{{
			"id": int64(9), "ordinal": 0, "start_ms": bounds[0], "end_ms": bounds[1],
			"text":               "一。二。三。四。",
			"source_segment_ids": []any{int64(1)},
		}}
		pieces, cues := SentenceSplit(segments, cueList, SplitBudget{})
		if len(pieces) != 2 {
			t.Fatalf("pieces = %d, want 2", len(pieces))
		}
		previous := int64(-1)
		for index, cue := range cues {
			start, end := boundsOf(cue)
			if start >= end {
				t.Errorf("cue %d runs %d..%d, want start < end", index, start, end)
			}
			if multiSentencePattern.MatchString(stringOf(cue["text"])) {
				t.Errorf("cue %d is multi-sentence: %q", index, cue["text"])
			}
			if start < 0 {
				t.Errorf("cue %d starts at %d, before the video", index, start)
			}
			if start < previous {
				t.Errorf("cue %d starts at %d, before its predecessor", index, start)
			}
			previous = end
		}
	}
}

// TestSentenceSplitKeepsSequentialCueTimes: several sequential one-sentence
// cues over one paragraph segment must land on their own sentence pieces
// instead of each re-covering the whole segment.
func TestSentenceSplitKeepsSequentialCueTimes(t *testing.T) {
	segments := []map[string]any{{
		"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 2000,
		"source_text": "第一句原文。第二句原文。",
	}}
	cueList := []map[string]any{
		{"id": int64(9), "ordinal": 0, "start_ms": 0, "end_ms": 1000,
			"text": "譯一。", "source_segment_ids": []any{int64(1)}},
		{"id": int64(10), "ordinal": 1, "start_ms": 1000, "end_ms": 2000,
			"text": "譯二。", "source_segment_ids": []any{int64(1)}},
	}
	pieces, cues := SentenceSplit(segments, cueList, SplitBudget{})
	if len(pieces) != 2 {
		t.Fatalf("pieces = %d, want 2", len(pieces))
	}
	if len(cues) != 2 {
		t.Fatalf("cues = %d (%+v), want 2", len(cues), cues)
	}
	for index := 1; index < len(cues); index++ {
		_, previousEnd := boundsOf(cues[index-1])
		start, _ := boundsOf(cues[index])
		if start < previousEnd {
			t.Errorf("cue %d starts at %d, overlapping its predecessor (ends %d)",
				index, start, previousEnd)
		}
	}
	if stringOf(cues[0]["text"]) != "譯一。" || stringOf(cues[1]["text"]) != "譯二。" {
		t.Errorf("cue texts = %q / %q", cues[0]["text"], cues[1]["text"])
	}
}

// TestSentenceSplitBoundsTailGrace: the splitter keeps a short tail with its
// sentence instead of orphaning one or two characters (1.35x width grace),
// and the grace is the documented bound — nothing wider gets through.
func TestSentenceSplitBoundsTailGrace(t *testing.T) {
	// One sentence of 40 CJK characters: 80 display units, inside the 68x1.35
	// grace, so it stays one cue rather than leaving a lone tail fragment.
	runOn := strings.Repeat("字", 39) + "。"
	segments := []map[string]any{{
		"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 8000,
		"source_text": runOn,
	}}
	pieces, _ := SentenceSplit(segments, nil, SplitBudget{})
	if len(pieces) != 1 {
		t.Fatalf("pieces = %d, want the graced sentence kept whole", len(pieces))
	}
	width := segmentation.DisplayWidth(stringOf(pieces[0]["source_text"]))
	maxGrace := float64(segmentation.DefaultMaxWidth) * 1.35
	if float64(width) > maxGrace {
		t.Errorf("width = %d, want <= %.0f", width, maxGrace)
	}
}

// TestSentenceSplitNoReEmissionFromLiftedFields pins plan §4.1「不重複」 for
// partial-overlap shapes: when a cue's sentences land on only some of its
// pieces, the mirrored translated_text fields must not re-emit the rest.
func TestSentenceSplitNoReEmissionFromLiftedFields(t *testing.T) {
	segment := func() map[string]any {
		return map[string]any{
			"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
			"source_text": "第一句原文。第二句原文。",
		}
	}
	for _, testCase := range []struct {
		name string
		cue  map[string]any
		want int
	}{
		{"zero-length four sentences", map[string]any{
			"id": int64(9), "ordinal": 0, "start_ms": 1000, "end_ms": 1000,
			"text": "一。二。三。四。", "source_segment_ids": []any{int64(1)},
		}, 4},
		{"partial overlap two sentences", map[string]any{
			"id": int64(10), "ordinal": 0, "start_ms": 0, "end_ms": 1000,
			"text": "譯一。譯一之二。", "source_segment_ids": []any{int64(1)},
		}, 2},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, cues := SentenceSplit(
				[]map[string]any{segment()}, []map[string]any{testCase.cue}, SplitBudget{})
			if len(cues) != testCase.want {
				t.Fatalf("cues = %d (%+v), want %d", len(cues), cues, testCase.want)
			}
			seen := map[string]int{}
			for _, cue := range cues {
				text := stringOf(cue["text"])
				if multiSentencePattern.MatchString(text) {
					t.Errorf("cue text is multi-sentence: %q", text)
				}
				seen[text]++
			}
			for text, count := range seen {
				if count != 1 {
					t.Errorf("text shown %d times: %q", count, text)
				}
			}
		})
	}
}

// multiSentencePattern finds a sentence mark followed by more content.
var multiSentencePattern = regexp.MustCompile(`[。！？!?…；;][\s]*\S`)

// TestSentenceSplitExportHasNoReEmission checks the real composition: the
// exporter's un-represented-piece fallback must not re-emit mirrored fields
// after SentenceSplit assigned a cue's sentences to sibling pieces.
func TestSentenceSplitExportHasNoReEmission(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		start int
		end   int
		text  string
		want  int
	}{
		{"zero-length four sentences", 1000, 1000, "一。二。三。四。", 4},
		{"partial overlap two sentences", 0, 1000, "譯一。譯一之二。", 2},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			segments := []map[string]any{{
				"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 4000,
				"source_text": "第一句原文。第二句原文。",
			}}
			cueList := []map[string]any{{
				"id": int64(9), "ordinal": 0,
				"start_ms": testCase.start, "end_ms": testCase.end,
				"text": testCase.text, "source_segment_ids": []any{int64(1)},
			}}
			pieces, cues := SentenceSplit(segments, cueList, SplitBudget{})
			body := Export(pieces, "vtt", "translated", cues, nil)
			seen := map[string]int{}
			for _, block := range strings.Split(strings.TrimSuffix(body, "\n"), "\n\n")[1:] {
				lines := strings.SplitN(block, "\n", 2)
				if len(lines) != 2 {
					continue
				}
				text := strings.TrimSpace(lines[1])
				if text == "" || text == MissingTranslation {
					continue
				}
				if multiSentencePattern.MatchString(text) {
					t.Errorf("exported cue is multi-sentence: %q", text)
				}
				seen[text]++
			}
			total := 0
			for text, count := range seen {
				total += count
				if count != 1 {
					t.Errorf("exported text shown %d times: %q", count, text)
				}
			}
			if total != testCase.want {
				t.Errorf("exported %d texts (%v), want %d", total, seen, testCase.want)
			}
		})
	}
}

// TestSentenceSplitKeepsAsymmetricSentencesWhole: three source sentences
// against two translated ones must pair whole sentences with piece runs and
// never shred a sentence mid-word (plan §5.1「不能按相同字數百分比分割」).
func TestSentenceSplitKeepsAsymmetricSentencesWhole(t *testing.T) {
	segments := []map[string]any{{
		"id": int64(1), "ordinal": 0, "start_ms": 0, "end_ms": 3000,
		"source_text":     "甲句。乙句。丙句。",
		"translated_text": "First complete sentence here. Second complete sentence here.",
	}}
	pieces, cues := SentenceSplit(segments, nil, SplitBudget{})
	if len(pieces) != 3 {
		t.Fatalf("pieces = %d, want 3", len(pieces))
	}
	if len(cues) != 2 {
		t.Fatalf("cues = %d (%+v), want one per translated sentence", len(cues), cues)
	}
	for index, cue := range cues {
		text := stringOf(cue["text"])
		if text != "First complete sentence here." && text != "Second complete sentence here." {
			t.Errorf("cue %d shredded: %q", index, text)
		}
	}
}

// TestSentenceSplitRepairsCorruptSegmentTimes: a segment whose times start
// after they end (or are zero-length) is cut into one-sentence pieces with
// repaired positive times, never returned verbatim.
func TestSentenceSplitRepairsCorruptSegmentTimes(t *testing.T) {
	for _, testCase := range []struct{ start, end int }{
		{3000, 1000},
		{500, 500},
		{-500, -100},
	} {
		segments := []map[string]any{{
			"id": int64(1), "ordinal": 0,
			"start_ms": testCase.start, "end_ms": testCase.end,
			"source_text": "第一句在這裡。第二句在這裡。",
		}}
		pieces, _ := SentenceSplit(segments, nil, SplitBudget{})
		if len(pieces) != 2 {
			t.Fatalf("pieces = %d (%+v), want one per sentence", len(pieces), pieces)
		}
		previous := int64(-1)
		for index, piece := range pieces {
			start, end := boundsOf(piece)
			if start >= end {
				t.Errorf("piece %d runs %d..%d, want start < end", index, start, end)
			}
			if start < previous {
				t.Errorf("piece %d starts at %d, before its predecessor", index, start)
			}
			previous = end
			if multiSentencePattern.MatchString(stringOf(piece["source_text"])) {
				t.Errorf("piece %d is multi-sentence: %q", index, piece["source_text"])
			}
		}
	}
}
