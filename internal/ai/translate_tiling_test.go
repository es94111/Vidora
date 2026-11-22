package ai_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

func TestTranslateCueBatchKeepsWholeSentence(t *testing.T) {
	const translation = "如果用得順手，你就會多買幾樣"
	segments := []map[string]any{{
		"id": 7, "start_ms": 20520, "end_ms": 23400,
		"source_text": "and if you have a good experience, well, you buy more.",
		"word_timings": []any{
			map[string]any{"text": "and if you", "start_ms": 20520, "end_ms": 20960},
			map[string]any{"text": "have a good experience, well, you buy more.", "start_ms": 20960, "end_ms": 23400},
		},
		"translation_context": map[string]string{"before": "Apple has a lot to sell you.", "after": "You buy their phone."},
	}}
	var prompt string
	result, err := ai.TranslateCueBatch(func(messages []ai.Message, _ bool) (string, error) {
		prompt, _ = messages[len(messages)-1].Content.(string)
		return fmt.Sprintf(`{"translations":[{"id":7,"text":%q,"fragments":[{"text":"如果你","word_start":0,"word_end":0},{"text":"有好的體驗","word_start":1,"word_end":1}]}]}`, translation), nil
	}, segments, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := result[0]["text"]; got != translation {
		t.Fatalf("text = %q, want %q", got, translation)
	}
	if got := cueTimes(t, result); len(got) != 1 || got[0] != [2]int{20520, 23400} {
		t.Fatalf("cue times = %v, want one cue spanning the whole sentence", got)
	}
	if !strings.Contains(prompt, "Apple has a lot to sell you.") || !strings.Contains(prompt, "You buy their phone.") ||
		strings.Contains(prompt, `"word_start"`) || strings.Contains(prompt, `"words"`) {
		t.Fatalf("whole-sentence prompt must include both neighbours and omit word alignment: %s", prompt)
	}
}

// fragmentReply answers one cue with the given fragments over its words.
func fragmentReply(id int, fragments ...string) ai.CompleteFunc {
	return func([]ai.Message, bool) (string, error) {
		parts := ""
		for index, text := range fragments {
			if index > 0 {
				parts += ","
			}
			parts += fmt.Sprintf(`{"text":%q,"word_start":%d,"word_end":%d}`, text, index, index)
		}
		return fmt.Sprintf(`{"translations":[{"id":%d,"text":"整段","fragments":[%s]}]}`, id, parts), nil
	}
}

func cueTimes(t *testing.T, result []map[string]any) [][2]int {
	t.Helper()
	if len(result) != 1 {
		t.Fatalf("results = %d, want 1", len(result))
	}
	cues, _ := result[0]["cues"].([]any)
	times := make([][2]int, 0, len(cues))
	for _, raw := range cues {
		cue := raw.(map[string]any)
		times = append(times, [2]int{cue["start_ms"].(int), cue["end_ms"].(int)})
	}
	return times
}

// Word-aligned fragments cover the whole segment: the lead-in before the first
// word and every pause between words keep a translation on screen.
func TestTranslateCueBatchTilesFragmentsOverTheSegment(t *testing.T) {
	segments := []map[string]any{{
		"id": 7, "source_text": "one two three", "start_ms": 1000, "end_ms": 5000,
		"word_timings": []any{
			map[string]any{"text": "one", "start_ms": 1300, "end_ms": 1800},
			map[string]any{"text": "two", "start_ms": 2500, "end_ms": 3000},
			map[string]any{"text": "three", "start_ms": 3200, "end_ms": 4200},
		},
	}}
	result, err := ai.TranslateCueBatch(fragmentReply(7, "一", "二", "三"), segments, nil, "")
	if err != nil {
		t.Fatalf("TranslateCueBatch() error = %v", err)
	}
	got := cueTimes(t, result)
	want := [][2]int{{1000, 2500}, {2500, 3200}, {3200, 5000}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("cue times = %v, want %v", got, want)
	}
	if result[0]["text"] != "一二三" {
		t.Errorf("text = %v, want the joined fragments", result[0]["text"])
	}
}

// Word times that do not move forward cannot tile the segment, so the
// translation falls back to one cue over the whole segment.
func TestTranslateCueBatchFallsBackWhenFragmentTimesDoNotIncrease(t *testing.T) {
	segments := []map[string]any{{
		"id": 8, "source_text": "one two", "start_ms": 1000, "end_ms": 4000,
		"word_timings": []any{
			map[string]any{"text": "one", "start_ms": 1200, "end_ms": 1500},
			map[string]any{"text": "two", "start_ms": 900, "end_ms": 1100},
		},
	}}
	result, err := ai.TranslateCueBatch(fragmentReply(8, "一", "二"), segments, nil, "")
	if err != nil {
		t.Fatalf("TranslateCueBatch() error = %v", err)
	}
	got := cueTimes(t, result)
	want := [][2]int{{1000, 4000}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("cue times = %v, want %v", got, want)
	}
	if result[0]["text"] != "整段" {
		t.Errorf("text = %v, want the whole translation", result[0]["text"])
	}
}
