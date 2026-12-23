package chapters_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/chapters"
)

// generateWith runs one unattended generation over a single-chunk transcript.
func generateWith(t *testing.T, segments []map[string]any, duration int, reply string) ([]chapters.Chapter, *scripted) {
	t.Helper()
	return generateWithReplies(t, segments, duration, reply)
}

// generateWithReplies runs one unattended generation with scripted replies,
// one per model call.
func generateWithReplies(t *testing.T, segments []map[string]any, duration int, replies ...string) ([]chapters.Chapter, *scripted) {
	t.Helper()
	script := &scripted{replies: replies}
	counter := 0
	values, err := chapters.Generate(segments, duration, script.complete, parseReply,
		func() string {
			counter++
			return fmt.Sprintf("00000000-0000-4000-8000-%012d", counter)
		}, nil, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return values, script
}

// cue builds one transcript row the store hands over.
func cue(id, start, end int, text string) map[string]any {
	return map[string]any{"id": id, "start_ms": start, "end_ms": end, "source_text": text}
}

// The words of Taiwan depend on what is said in the chapter, and a Chinese speaker
// keeps his own.
func TestGenerateWritesTheWordsOfTaiwan(t *testing.T) {
	reply := `{"chapters":[{"title":"編程的質量","start_segment_id":1,"end_segment_id":1,"points":[{"text":"軟件的質量","segment_ids":[1]}]},
		{"title":"恆星的質量","start_segment_id":2,"end_segment_id":2,"points":[]}]}`
	values, _ := generateWith(t, []map[string]any{cue(1, 0, 10000, "Programming is about quality."), cue(2, 10000, 20000, "Now the mass of a star.")}, 20000, reply)
	if values[0].Title != "程式設計的品質" || values[0].Points[0] != "軟體的品質" || values[1].Title != "恆星的質量" {
		t.Errorf("chapters = %+v", values)
	}
	values, _ = generateWith(t, []map[string]any{cue(1, 0, 10000, "今天談編程。"), cue(2, 10000, 20000, "再談軟件的質量。")}, 20000, reply)
	if values[0].Title != "編程的質量" || values[0].Points[0] != "軟件的質量" {
		t.Errorf("a Chinese talk: %+v", values)
	}
}

// TestGenerateRepairsModelPartitions pins the unattended salvage: a reply that
// misses only the mechanical rules is snapped into a complete partition
// instead of failing the job, and still passes the strict parser afterwards.
func TestGenerateRepairsModelPartitions(t *testing.T) {
	t.Run("quoted ids and an open tail", func(t *testing.T) {
		values, script := generateWith(t, []map[string]any{
			cue(10, 0, 10000, "a"), cue(20, 10000, 20000, "b"),
			cue(30, 20000, 30000, "c"), cue(40, 30000, 40000, "d"),
		}, 40000, `{"chapters":[
			{"title":"一","start_segment_id":"10","end_segment_id":"20","points":[{"text":"p1","segment_ids":[10]}]},
			{"title":"二","start_segment_id":30,"end_segment_id":"30","points":[{"text":"p2","segment_ids":["30"]}]}]}`)
		if len(script.calls) != 1 {
			t.Fatalf("calls = %d, want 1 (repairs are offline)", len(script.calls))
		}
		if len(values) != 2 {
			t.Fatalf("chapters = %d, want 2", len(values))
		}
		if values[0].Title != "一" || values[0].StartMs != 0 || values[0].EndMs != 20000 {
			t.Fatalf("first = %+v", values[0])
		}
		if values[1].Title != "二" || values[1].StartMs != 20000 || values[1].EndMs != 40000 {
			t.Fatalf("second = %+v (the open tail belongs to the last chapter)", values[1])
		}
		if strings.Join(values[1].Points, ",") != "p2" {
			t.Fatalf("second points = %v", values[1].Points)
		}
	})

	t.Run("ordinal ids instead of cue ids", func(t *testing.T) {
		values, _ := generateWith(t, []map[string]any{
			cue(101, 0, 10000, "a"), cue(205, 10000, 20000, "b"), cue(307, 20000, 30000, "c"),
		}, 30000, `{"chapters":[
			{"title":"一","start_segment_id":1,"end_segment_id":2,"points":[]},
			{"title":"二","start_segment_id":3,"end_segment_id":3,"points":[]}]}`)
		if len(values) != 2 {
			t.Fatalf("chapters = %d, want 2", len(values))
		}
		if values[0].StartMs != 0 || values[0].EndMs != 20000 || values[1].StartMs != 20000 || values[1].EndMs != 30000 {
			t.Fatalf("bounds = %+v", values)
		}
	})

	t.Run("overlap and evidence outside the chapter", func(t *testing.T) {
		values, _ := generateWith(t, []map[string]any{
			cue(7, 0, 10000, "a"), cue(9, 10000, 20000, "b"),
			cue(11, 20000, 30000, "c"), cue(13, 30000, 40000, "d"),
		}, 40000, `{"chapters":[
			{"title":"一","start_segment_id":7,"end_segment_id":11,"points":[{"text":"p","segment_ids":[13]}]},
			{"title":"二","start_segment_id":9,"end_segment_id":13,"points":[]}]}`)
		if len(values) != 2 {
			t.Fatalf("chapters = %d, want 2", len(values))
		}
		if values[0].EndMs != 30000 || values[1].StartMs != 30000 {
			t.Fatalf("overlap snapped wrong: %+v", values)
		}
		if strings.Join(values[0].Points, ",") != "p" {
			t.Fatalf("first points = %v (evidence clamping keeps the text)", values[0].Points)
		}
	})

	t.Run("evidence outside the chapter", func(t *testing.T) {
		values, script := generateWith(t, []map[string]any{
			cue(1, 0, 10000, "a"), cue(2, 10000, 20000, "b"),
		}, 20000, `{"chapters":[
			{"title":"一","start_segment_id":1,"end_segment_id":2,"points":[{"text":"p","segment_ids":[99]}]}]}`)
		if len(values) != 1 || strings.Join(values[0].Points, ",") != "p" {
			t.Fatalf("values = %+v (evidence clamping keeps the text)", values)
		}
		if len(script.calls) != 1 {
			t.Fatalf("calls = %d, want 1 (clamped offline, no retry)", len(script.calls))
		}
	})

	t.Run("overlong title and too many points", func(t *testing.T) {
		title := strings.Repeat("標", 200)
		points := make([]string, 0, 6)
		for range 6 {
			points = append(points, `{"text":"x","segment_ids":[1]}`)
		}
		values, _ := generateWith(t, []map[string]any{
			cue(1, 0, 10000, "a"), cue(2, 10000, 20000, "b"),
		}, 20000, fmt.Sprintf(`{"chapters":[
			{"title":%q,"start_segment_id":1,"end_segment_id":2,"points":[%s]}]}`,
			title, strings.Join(points, ",")))
		if len(values) != 1 {
			t.Fatalf("chapters = %d, want 1", len(values))
		}
		if runes := []rune(values[0].Title); len(runes) != chapters.MaxTitle {
			t.Fatalf("title length = %d, want %d", len(runes), chapters.MaxTitle)
		}
		if len(values[0].Points) != chapters.MaxPoints {
			t.Fatalf("points = %d, want %d", len(values[0].Points), chapters.MaxPoints)
		}
	})
}

// TestGenerateRetriesUnusableReplies pins the corrective retry: a reply with
// nothing usable is re-asked with the broken rule named, and hopeless replies
// fail only after the bounded attempts.
func TestGenerateRetriesUnusableReplies(t *testing.T) {
	cues := []map[string]any{cue(1, 0, 10000, "a"), cue(2, 10000, 20000, "b")}
	good := `{"chapters":[{"title":"一","start_segment_id":1,"end_segment_id":2,"points":[]}]}`

	t.Run("non-JSON reply", func(t *testing.T) {
		values, script := generateWithReplies(t, cues, 20000, "這不是 JSON", good)
		if len(values) != 1 || len(script.calls) != 2 {
			t.Fatalf("chapters = %d, calls = %d", len(values), len(script.calls))
		}
		messages := script.calls[1].(map[string]any)["messages"].([]any)
		correction := messages[len(messages)-1].(map[string]any)["content"].(string)
		if !strings.Contains(correction, "未通過檢查") {
			t.Fatalf("correction = %q", correction)
		}
	})

	t.Run("empty chapter list", func(t *testing.T) {
		values, script := generateWithReplies(t, cues, 20000, `{"chapters":[]}`, good)
		if len(values) != 1 || len(script.calls) != 2 {
			t.Fatalf("chapters = %d, calls = %d", len(values), len(script.calls))
		}
	})

	t.Run("hopeless replies fail after the attempts", func(t *testing.T) {
		script := &scripted{replies: []string{"nope", "nope", "nope"}}
		counter := 0
		_, err := chapters.Generate(cues, 20000, script.complete, parseReply, func() string {
			counter++
			return fmt.Sprintf("00000000-0000-4000-8000-%012d", counter)
		}, nil, nil)
		if !errors.Is(err, ai.ErrNoJSON) {
			t.Fatalf("err = %v", err)
		}
		if len(script.calls) != 3 {
			t.Fatalf("calls = %d, want the bounded attempts", len(script.calls))
		}
	})
}

// TestMergeBoundaryToleratesModelFormatting pins the chunk-boundary merge: a
// readable decision applies, and anything unreadable keeps the chapters apart
// instead of failing the job, because a merge needs certainty.
func TestMergeBoundaryToleratesModelFormatting(t *testing.T) {
	long := strings.Repeat("長", 10000)
	cues := []map[string]any{cue(1, 0, 30000, long), cue(2, 30000, 60000, long)}
	chunk := func(title string, id int) string {
		return fmt.Sprintf(`{"chapters":[{"title":"%s","start_segment_id":%d,"end_segment_id":%d,"points":[]}]}`,
			title, id, id)
	}
	t.Run("coerced decision merges", func(t *testing.T) {
		values, script := generateWithReplies(t, cues, 60000, chunk("一", 1), chunk("二", 2), `{"merge":"true"}`)
		if len(values) != 1 || values[0].Title != "一" || len(script.calls) != 3 {
			t.Fatalf("values = %+v, calls = %d", values, len(script.calls))
		}
	})
	t.Run("unreadable decision keeps chapters apart", func(t *testing.T) {
		values, _ := generateWithReplies(t, cues, 60000, chunk("一", 1), chunk("二", 2), `{"merge":"yes"}`)
		if len(values) != 2 {
			t.Fatalf("chapters = %d, want 2", len(values))
		}
	})
}
