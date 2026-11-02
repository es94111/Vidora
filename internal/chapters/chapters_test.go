package chapters_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/chapters"
	"github.com/es94111/vidora/internal/testsupport"
)

// fixture reads the recorded chapters baseline.
func fixture(t *testing.T) map[string]any {
	t.Helper()
	return testsupport.MustMap(t, testsupport.Load(t, "testdata/chapters.json")["chapters"])
}

// chaptersToAny renders validated chapters in the fixture's shape.
func chaptersToAny(values []chapters.Chapter) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, map[string]any{
			"id": value.ID, "title": value.Title, "points": textsToAny(value.Points),
			"start_ms": value.StartMs, "end_ms": value.EndMs,
		})
	}
	return result
}

// draftsToAny renders timed chapters the way _normalize_generated records them.
func draftsToAny(values []chapters.Chapter) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, map[string]any{
			"title": value.Title, "points": textsToAny(value.Points),
			"start_ms": value.StartMs, "end_ms": value.EndMs,
		})
	}
	return result
}

// draftsOf reads the drafts a normalize case starts from.
func draftsOf(t *testing.T, value any) []chapters.Chapter {
	t.Helper()
	result := []chapters.Chapter{}
	for _, fields := range testsupport.MapsOf(t, value) {
		result = append(result, chapters.Chapter{
			Title:   testsupport.Field(t, fields, "title"),
			Points:  testsupport.TextsOf(t, fields["points"]),
			StartMs: int(testsupport.Number(t, fields["start_ms"])),
			EndMs:   int(testsupport.Number(t, fields["end_ms"])),
		})
	}
	return result
}

// textsToAny renders a string slice for comparison.
func textsToAny(values []string) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	return result
}

// parseReply decodes a model reply the way ai._parse_json_reply does.
func parseReply(raw string) (any, error) { return ai.ParseJSONReply(raw) }

// scripted replays the recorded replies and records the requests they answer.
type scripted struct {
	replies []string
	calls   []any
	used    int
}

func (script *scripted) complete(messages []ai.Message, jsonMode bool) (string, error) {
	encoded := make([]any, 0, len(messages))
	for _, message := range messages {
		encoded = append(encoded, map[string]any{"role": message.Role, "content": message.Content})
	}
	script.calls = append(script.calls, map[string]any{"messages": encoded, "json_mode": jsonMode})
	if script.used >= len(script.replies) {
		return "", errors.New("complete() was called more times than the script allows")
	}
	reply := script.replies[script.used]
	script.used++
	return reply, nil
}

// newScript reads a recorded reply list.
func newScript(t *testing.T, fields map[string]any) *scripted {
	t.Helper()
	replies := []string{}
	if value, present := fields["replies"]; present && value != nil {
		replies = testsupport.TextsOf(t, value)
	}
	return &scripted{replies: replies}
}

// TestChaptersGolden replays the chapter baseline.
func TestChaptersGolden(t *testing.T) {
	recorded := fixture(t)
	t.Run("constants", func(t *testing.T) {
		fields := testsupport.MustMap(t, recorded["constants"])
		want := map[string]int{
			"max_chapters":      chapters.MaxChapters,
			"max_title":         chapters.MaxTitle,
			"max_points":        chapters.MaxPoints,
			"max_point":         chapters.MaxPoint,
			"min_ai_chapter_ms": chapters.MinAIChapterMs,
			"chunk_budget":      chapters.ChunkBudget,
		}
		for name, got := range want {
			testsupport.CompareJSON(t, fields[name], got)
		}
		if system := testsupport.Field(t, fields, "system"); system != chapters.ChapterSystem {
			t.Fatalf("system prompt differs\nwant: %q\n got: %q", system, chapters.ChapterSystem)
		}
		if system := testsupport.Field(t, fields, "merge_system"); system != chapters.ChapterMergeSystem {
			t.Fatalf("merge prompt differs\nwant: %q\n got: %q", system, chapters.ChapterMergeSystem)
		}
	})
	t.Run("validate", func(t *testing.T) {
		for index, item := range testsupport.MustSlice(t, recorded["validate"]) {
			fields := testsupport.MustMap(t, item)
			values := fields["values"]
			duration := fields["duration_ms"]
			var result []chapters.Chapter
			var err error
			got := func() any { return chaptersToAny(result) }
			failure := func() error { return err }
			t.Run(fmt.Sprintf("case_%d", index), func(t *testing.T) {
				result, err = chapters.Validate(values, duration)
				testsupport.ExpectOutcome(t, fields["outcome"], got, failure)
			})
		}
	})
	t.Run("timed", func(t *testing.T) {
		for index, item := range testsupport.MustSlice(t, recorded["timed"]) {
			fields := testsupport.MustMap(t, item)
			segments := fields["segments"]
			duration := fields["duration_ms"]
			t.Run(fmt.Sprintf("case_%d", index), func(t *testing.T) {
				cues, err := chapters.TimedSegments(segments, duration)
				testsupport.ExpectOutcome(t, fields["outcome"], func() any { return cuesToAny(cues) },
					func() error { return err })
			})
		}
	})
	t.Run("chunks", func(t *testing.T) {
		for _, item := range testsupport.MustSlice(t, recorded["chunks"]) {
			fields := testsupport.MustMap(t, item)
			cues := cuesOf(t, fields["segments"])
			budget := fields["budget"]
			chunks := chapters.TranscriptChunks(cues, budget)
			testsupport.ExpectOutcome(t, fields["outcome"], func() any {
				result := make([]any, 0, len(chunks))
				for _, chunk := range chunks {
					result = append(result, cuesToAny(chunk))
				}
				return result
			}, func() error { return nil })
		}
	})
	t.Run("parse", func(t *testing.T) {
		segments := []chapters.Cue{}
		for index := range 6 {
			segments = append(segments, chapters.Cue{
				SegmentID: index, StartMs: index * 100, EndMs: index*100 + 100,
				Text: fmt.Sprintf("句子 %d", index),
			})
		}
		for _, item := range testsupport.MustSlice(t, recorded["parse"]) {
			fields := testsupport.MustMap(t, item)
			payload := fields["payload"]
			drafts, err := chapters.ParseGeneration(payload, segments)
			testsupport.ExpectOutcome(t, fields["outcome"], func() any { return generatedToAny(drafts) },
				func() error { return err })
		}
	})
	t.Run("merged_points", func(t *testing.T) {
		for _, item := range testsupport.MustSlice(t, recorded["merged_points"]) {
			fields := testsupport.MustMap(t, item)
			left := testsupport.TextsOf(t, fields["left"])
			right := testsupport.TextsOf(t, fields["right"])
			merged := chapters.MergedPoints(left, right)
			testsupport.ExpectOutcome(t, fields["outcome"], func() any { return textsToAny(merged) },
				func() error { return nil })
		}
	})
	t.Run("normalize", func(t *testing.T) {
		for _, item := range testsupport.MustSlice(t, recorded["normalize"]) {
			fields := testsupport.MustMap(t, item)
			values := draftsOf(t, fields["drafts"])
			normalized := chapters.NormalizeGenerated(values)
			testsupport.ExpectOutcome(t, fields["outcome"], func() any { return draftsToAny(normalized) },
				func() error { return nil })
		}
	})
	t.Run("generate", func(t *testing.T) {
		for _, item := range testsupport.MustSlice(t, recorded["generate"]) {
			fields := testsupport.MustMap(t, item)
			t.Run(testsupport.Field(t, fields, "label"), func(t *testing.T) {
				script := newScript(t, fields)
				checks := 0
				progress := []any{}
				counter := 0
				newID := func() string {
					counter++
					return fmt.Sprintf("00000000-0000-4000-8000-%012d", counter)
				}
				var result []chapters.Chapter
				var err error
				result, err = chapters.Generate(fields["segments"], fields["duration_ms"], script.complete,
					parseReply, newID,
					func() error { checks++; return nil },
					func(done, total int) { progress = append(progress, []any{done, total}) })
				testsupport.ExpectOutcome(t, fields["outcome"], func() any { return chaptersToAny(result) },
					func() error { return err })
				testsupport.CompareJSON(t, fields["calls"], callsToAny(script.calls))
				testsupport.CompareJSON(t, fields["checks"], checks)
				testsupport.CompareJSON(t, fields["progress"], progress)
			})
		}
	})
}

// cuesOf reads recorded cues.
func cuesOf(t *testing.T, value any) []chapters.Cue {
	t.Helper()
	result := []chapters.Cue{}
	for _, fields := range testsupport.MapsOf(t, value) {
		result = append(result, chapters.Cue{
			SegmentID: int(testsupport.Number(t, fields["segment_id"])),
			StartMs:   int(testsupport.Number(t, fields["start_ms"])),
			EndMs:     int(testsupport.Number(t, fields["end_ms"])),
			Text:      testsupport.Field(t, fields, "text"),
		})
	}
	return result
}

// cuesToAny renders cues in the fixture's shape.
func cuesToAny(values []chapters.Cue) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, map[string]any{
			"segment_id": value.SegmentID, "start_ms": value.StartMs,
			"end_ms": value.EndMs, "text": value.Text,
		})
	}
	return result
}

// generatedToAny renders parsed drafts in the fixture's shape.
func generatedToAny(values []chapters.Draft) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, map[string]any{
			"start_segment_id": value.StartSegmentID, "end_segment_id": value.EndSegmentID,
			"title": value.Title, "points": textsToAny(value.Points),
		})
	}
	return result
}

// callsToAny keeps an unused script comparable with a recorded empty list.
func callsToAny(calls []any) any {
	if calls == nil {
		return []any{}
	}
	return calls
}

// unused keeps the json import honest when a case has no numbers to read.
var _ = json.Number("")

// TestTimedSegmentValidationErrorsAreTyped pins the ValueError class the HTTP
// layer answers with 400: a broken cue must not surface as an internal error.
func TestTimedSegmentValidationErrorsAreTyped(t *testing.T) {
	_, err := chapters.TimedSegments([]any{map[string]any{
		"id": 1, "start_ms": 500, "end_ms": 500, "source_text": "零長度",
	}}, 2000)
	var invalid *chapters.Invalid
	if !errors.As(err, &invalid) {
		t.Fatalf("error = %v (%T), want *chapters.Invalid", err, err)
	}
	if invalid.Message != "字幕時間不正確，請先修正字幕。" {
		t.Fatalf("message = %q", invalid.Message)
	}
}
