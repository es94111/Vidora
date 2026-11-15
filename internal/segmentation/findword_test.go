package segmentation

import "testing"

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
