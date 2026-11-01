package ai_test

import (
	"encoding/json"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// TestShapingGolden replays the transcript-shaping baseline captured from the
// Python service, cue by cue.
func TestShapingGolden(t *testing.T) {
	shaping := mustMap(t, mustMap(t, loadJSONFixture(t, "provider.json")["provider"])["shaping"])
	t.Run("gemini_segments", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["gemini_segments"]) {
			fields := mustMap(t, item)
			words := mapsOf(t, fields["words"])
			expectOutcome(t, fields["outcome"],
				func() any { return ai.GeminiSegments(words) }, func() error { return nil })
		}
	})
	t.Run("gemini_transcript", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["gemini_transcript"]) {
			fields := mustMap(t, item)
			response := mustMap(t, fields["response"])
			value, err := ai.GeminiTranscript(response)
			expectOutcome(t, fields["outcome"], func() any { return value }, func() error { return err })
		}
	})
	t.Run("meta_transcript", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["meta_transcript"]) {
			fields := mustMap(t, item)
			response := mustMap(t, fields["response"])
			value, err := ai.MetaTranscript(response)
			expectOutcome(t, fields["outcome"], func() any { return value }, func() error { return err })
		}
	})
	t.Run("live_tokens", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["live_tokens"]) {
			fields := mustMap(t, item)
			text := stringField(t, fields, "text")
			expectOutcome(t, fields["outcome"],
				func() any { return ai.LiveTokens(text) }, func() error { return nil })
		}
	})
	t.Run("live_words", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["live_words"]) {
			fields := mustMap(t, item)
			utterance := mustMap(t, fields["utterance"])
			expectOutcome(t, fields["outcome"],
				func() any { return ai.LiveWords(utterance) }, func() error { return nil })
		}
	})
	t.Run("live_transcript", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["live_transcript"]) {
			fields := mustMap(t, item)
			utterances := mapsOf(t, fields["utterances"])
			duration := numberOf(t, fields["duration"])
			expectOutcome(t, fields["outcome"],
				func() any { return ai.LiveTranscript(utterances, duration) },
				func() error { return nil })
		}
	})
	t.Run("join_words", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["join_words"]) {
			fields := mustMap(t, item)
			parts := textsOf(t, fields["parts"])
			expectOutcome(t, fields["outcome"],
				func() any { return ai.JoinWords(parts) }, func() error { return nil })
		}
	})
	t.Run("duration_seconds", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["duration_seconds"]) {
			fields := mustMap(t, item)
			value := fields["value"]
			expectOutcome(t, fields["outcome"],
				func() any { return optionalJSON(ai.DurationSeconds(value)) },
				func() error { return nil })
		}
	})
	t.Run("offset_seconds", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["offset_seconds"]) {
			fields := mustMap(t, item)
			value := fields["value"]
			expectOutcome(t, fields["outcome"],
				func() any { return optionalJSON(ai.OffsetSeconds(value)) },
				func() error { return nil })
		}
	})
	t.Run("live_field", func(t *testing.T) {
		names := []struct{ key, field string }{
			{"setup", "setupComplete"},
			{"content", "serverContent"},
			{"usage", "usageMetadata"},
		}
		for _, item := range mustSlice(t, shaping["live_field"]) {
			fields := mustMap(t, item)
			message := fields["message"]
			for _, name := range names {
				if _, recorded := fields[name.key]; !recorded {
					continue
				}
				want := fields[name.key]
				expectOutcome(t, want,
					func() any { return ai.LiveField(message, name.field) },
					func() error { return nil })
			}
		}
	})
	t.Run("live_message", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["live_message"]) {
			fields := mustMap(t, item)
			raw := mustMap(t, fields["raw"])
			var frame any
			if text, present := raw["bytes"]; present {
				frame = []byte(textOfJSON(t, text))
			} else {
				frame = textOfJSON(t, raw["text"])
			}
			expectOutcome(t, fields["outcome"],
				func() any { return ai.LiveMessage(frame) }, func() error { return nil })
		}
	})
	t.Run("live_detail", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["live_detail"]) {
			fields := mustMap(t, item)
			text := textOfJSON(t, fields["text"])
			key := textOfJSON(t, fields["key"])
			expectOutcome(t, fields["outcome"],
				func() any { return ai.LiveDetail(text, key) }, func() error { return nil })
		}
	})
	t.Run("live_error_message", func(t *testing.T) {
		for _, item := range mustSlice(t, shaping["live_error_message"]) {
			fields := mustMap(t, item)
			value := fields["value"]
			expectOutcome(t, fields["outcome"],
				func() any { return ai.LiveErrorMessage(value) }, func() error { return nil })
		}
	})
}

// mapsOf reads a recorded array of objects.
func mapsOf(t *testing.T, value any) []map[string]any {
	t.Helper()
	items := mustSlice(t, value)
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		result = append(result, mustMap(t, item))
	}
	return result
}

// textsOf reads a recorded array of strings.
func textsOf(t *testing.T, value any) []string {
	t.Helper()
	items := mustSlice(t, value)
	result := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("want text, got %T", item)
		}
		result = append(result, text)
	}
	return result
}

// numberOf reads a recorded number.
func numberOf(t *testing.T, value any) float64 {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		t.Fatalf("want a number, got %T", value)
	}
	parsed, err := number.Float64()
	if err != nil {
		t.Fatalf("number %v: %v", number, err)
	}
	return parsed
}

// textOfJSON reads a recorded string, treating a missing one as empty.
func textOfJSON(t *testing.T, value any) string {
	t.Helper()
	if value == nil {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		t.Fatalf("want text, got %T", value)
	}
	return text
}

// optionalJSON unwraps an optional number so a missing one compares as null.
func optionalJSON(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}
