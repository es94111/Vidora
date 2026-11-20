package ai_test

import (
	"fmt"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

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
