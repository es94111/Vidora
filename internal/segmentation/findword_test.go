package segmentation

import (
	"fmt"
	"strings"
	"testing"
)

// TestFindWordUsesRuneOffsets pins the mixed-script fix: callers place words
// against rune-indexed spans, so findWord must report rune offsets. The old
// implementation mixed string.Index byte offsets into the rune slice, which
// panicked on CJK text containing an ASCII word such as "PPT".
func TestFindWordUsesRuneOffsets(t *testing.T) {
	text := "你們看得到我的 PPT 然後聲音也正常確認完成"
	if got := findWord(text, "PPT", 0); got != 8 {
		t.Errorf("findWord(PPT) = %d, want 8", got)
	}
	if got := findWord(text, "ppt", 0); got != 8 {
		t.Errorf("findWord(ppt) = %d, want 8 (case-insensitive)", got)
	}
	if got := findWord(text, "PPT", 9); got != -1 {
		t.Errorf("findWord with cursor past the word = %d, want -1", got)
	}
	// An ASCII needle inside a longer word must not match.
	if got := findWord("a PPT b", "PT", 0); got != -1 {
		t.Errorf("findWord(PT inside PPT) = %d, want -1", got)
	}
	// Chinese is written without spaces, so a word ends where its script does.
	if got := findWord("去駕馭AI。這時候 AI 就會", "AI", 0); got != 3 {
		t.Errorf("findWord(AI between Chinese characters) = %d, want 3", got)
	}
	// Non-ASCII needles skip the boundary check, like the reference.
	if got := findWord("然後聲音也正常", "聲音", 0); got != 2 {
		t.Errorf("findWord(聲音) = %d, want 2", got)
	}
}

// TestPartitionWordsKeepsMixedScriptTiming walks the whole split path with
// word timings over CJK text with an ASCII word: the panic regression and the
// placement of each word into its own sentence piece in one go.
func TestPartitionWordsKeepsMixedScriptTiming(t *testing.T) {
	pieces, err := SplitCue(map[string]any{
		"start_ms": 0, "end_ms": 4000,
		"source_text": "你們看得到我的 PPT。然後聲音也正常。",
		"word_timings": []any{
			map[string]any{"text": "你們看得到我的", "start_ms": 0, "end_ms": 1500},
			map[string]any{"text": "PPT", "start_ms": 1500, "end_ms": 2000},
			map[string]any{"text": "然後聲音也正常", "start_ms": 2500, "end_ms": 4000},
		},
	}, DefaultMaxSeconds, DefaultMaxWidth)
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if len(pieces) != 2 {
		t.Fatalf("pieces = %d (%+v), want 2", len(pieces), pieces)
	}
	if pieces[0]["source_text"] != "你們看得到我的 PPT。" {
		t.Errorf("piece 0 = %q", pieces[0]["source_text"])
	}
	firstWords, _ := pieces[0]["word_timings"].([]any)
	if len(firstWords) != 2 {
		t.Fatalf("piece 0 words = %d (%+v), want 2", len(firstWords), firstWords)
	}
	// The cut lands at the second word group's first start (2500ms).
	if got := pieces[0]["end_ms"]; got != 2500 {
		t.Errorf("piece 0 end = %v, want 2500", got)
	}
}

func TestSparseChineseWordTimes(t *testing.T) {
	rows, err := SplitCue(map[string]any{
		"start_ms": 0, "end_ms": 15000, "source_text": "這是第一句。這是第二句。這是第三句。這是第四句。這是第五句。",
		"word_timings": []any{map[string]any{"text": "第一句", "start_ms": 800, "end_ms": 3000}, map[string]any{"text": "第二句", "start_ms": 3600, "end_ms": 6000}},
	}, 7, 68)
	if err != nil || len(rows) != 5 {
		t.Fatalf("split: %v %v", rows, err)
	}
	if rows[0]["end_ms"] != 3600 {
		t.Fatalf("lost actual boundary: %v", rows)
	}
	for _, row := range rows {
		if row["end_ms"].(int)-row["start_ms"].(int) < 1000 {
			t.Fatalf("collapsed timeline: %v", rows)
		}
	}
}

// One English word that was not found where it stood used to be taken for a much
// later one, and everything in between lost its time.
func TestEnglishWordsInsideChineseKeepTheirPlace(t *testing.T) {
	text, words := "", []any{}
	for i := range 30 {
		line := strings.Fields("我 們 駕 馭 AI 。")
		text += strings.Join(line, "")
		for k, word := range line {
			words = append(words, map[string]any{"text": word, "start_ms": i*4000 + k*600, "end_ms": i*4000 + k*600 + 500})
		}
	}
	text += " AI 就是這樣。"
	rows, err := SplitCue(map[string]any{"start_ms": 0, "end_ms": 124_000, "source_text": text, "word_timings": words}, DefaultMaxSeconds, DefaultMaxWidth)
	if err != nil || len(rows) != 31 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for i, row := range rows[:30] {
		if row["start_ms"] != i*4000 || len(row["word_timings"].([]any)) != 6 {
			t.Errorf("row %d starts at %v with %d words, want %d with 6", i, row["start_ms"], len(row["word_timings"].([]any)), i*4000)
		}
	}
}

// The text may spell a word another way than the service timed it. The same word
// said again half a minute later is not the one.
func TestAWordIsNotTakenForAMuchLaterOne(t *testing.T) {
	text, words := "", []any{}
	add := func(shown, timed string, at int) {
		text += shown
		words = append(words, map[string]any{"text": timed, "start_ms": at, "end_ms": at + 400})
	}
	for i := range 20 {
		shown := "attention"
		if i == 3 {
			shown = "Attn"
		}
		add("第", "第", i*3000)
		add(fmt.Sprint(i), fmt.Sprint(i), i*3000+500)
		add("種", "種", i*3000+1000)
		if i == 3 || i == 15 {
			add(shown, "attention", i*3000+1500)
		}
		add("。", "。", i*3000+2000)
	}
	rows, err := SplitCue(map[string]any{"start_ms": 0, "end_ms": 60_000, "source_text": text, "word_timings": words}, DefaultMaxSeconds, DefaultMaxWidth)
	if err != nil || len(rows) != 20 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for i, row := range rows {
		if row["start_ms"] != i*3000 {
			t.Errorf("row %d %q starts at %v, want %d", i, row["source_text"], row["start_ms"], i*3000)
		}
	}
	// A pause leaves room for words that carry no time of their own.
	sparse, err := SplitCue(map[string]any{"start_ms": 0, "end_ms": 9000, "source_text": "先看這裡。" + strings.Repeat("中間這段沒有時間", 4) + "。最後再看一次。",
		"word_timings": []any{map[string]any{"text": "這裡", "start_ms": 500, "end_ms": 1000}, map[string]any{"text": "最後", "start_ms": 8000, "end_ms": 8400}},
	}, DefaultMaxSeconds, DefaultMaxWidth)
	if err != nil || sparse[len(sparse)-1]["start_ms"] != 8000 {
		t.Errorf("sparse times: %v %v", sparse, err)
	}
}

func TestALineThatIsItsOwnTranslationIsCutOnce(t *testing.T) {
	line := strings.Repeat("這堂課談怎麼駕馭AI，讓它長時間執行任務，而且不會中途出錯。", 400)
	rows, err := SplitCue(map[string]any{"start_ms": 0, "end_ms": 2_000_000, "source_text": line, "translated_text": line}, DefaultMaxSeconds, DefaultMaxWidth)
	if err != nil || len(rows) < 400 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for i, row := range rows {
		if row["source_text"] != row["translated_text"] {
			t.Fatalf("row %d: %q is shown as %q", i, row["source_text"], row["translated_text"])
		}
	}
}

func TestChineseClauseCut(t *testing.T) {
	rows, err := SplitCue(map[string]any{"source_text": "這個任務需要長時間執行才能順利完成。", "start_ms": 0, "end_ms": 6000}, 7, 16)
	if err != nil || len(rows) < 2 || rows[0]["source_text"] != "這個任務需要" {
		t.Fatalf("cut a phrase: %v %v", rows, err)
	}
}

func TestShortAlignedBoundary(t *testing.T) {
	rows, err := SplitCue(map[string]any{"start_ms": 0, "end_ms": 1000, "source_text": "好。來。", "word_timings": []any{
		map[string]any{"text": "好", "start_ms": 0, "end_ms": 100},
		map[string]any{"text": "來", "start_ms": 100, "end_ms": 1000},
	}}, 7, 68)
	if err != nil || len(rows) != 2 || rows[0]["end_ms"] != 100 || len(rows[1]["word_timings"].([]any)) != 1 {
		t.Fatalf("lost short aligned word: %v %v", err, rows)
	}
}

// A cue of forty minutes is cut to its end. The rest used to stay in one piece
// after the two hundredth, which left a single line on screen for minutes.
func TestALongCueIsCutToItsEnd(t *testing.T) {
	for name, stop := range map[string]int{"sentences": 8, "no punctuation": 0} {
		text, words := []string{}, []any{}
		for i := range 4000 {
			word := fmt.Sprintf("word%d", i)
			if stop > 0 && i%stop == stop-1 {
				word += "."
			}
			text = append(text, word)
			words = append(words, map[string]any{"text": word, "start_ms": i * 600, "end_ms": i*600 + 500})
		}
		pieces, err := SplitCue(map[string]any{"start_ms": 0, "end_ms": 2_400_000, "source_text": strings.Join(text, " "), "word_timings": words},
			DefaultMaxSeconds, DefaultMaxWidth)
		if err != nil {
			t.Fatal(err)
		}
		timed, said := 0, []string{}
		for _, piece := range pieces {
			start, end := piece["start_ms"].(int), piece["end_ms"].(int)
			if line := piece["source_text"].(string); end-start > 8000 || DisplayWidth(line) > DefaultMaxWidth {
				t.Errorf("%s: %d–%d ms, %d wide", name, start, end, DisplayWidth(line))
			} else {
				said = append(said, line)
			}
			timed += len(piece["word_timings"].([]any))
		}
		if timed != 4000 || strings.Join(said, " ") != strings.Join(text, " ") {
			t.Errorf("%s: %d words kept their time in %d pieces, or the text changed", name, timed, len(pieces))
		}
	}
}
