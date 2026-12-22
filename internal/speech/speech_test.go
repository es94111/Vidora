package speech_test

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/speech"
	"github.com/es94111/vidora/internal/testsupport"
)

// fixture reads the recorded speech baseline.
func fixture(t *testing.T) map[string]any {
	t.Helper()
	return testsupport.MustMap(t, testsupport.Load(t, "testdata/speech.json")["speech"])
}

// rangesOf reads recorded second ranges.
func rangesOf(t *testing.T, value any) []speech.Range {
	t.Helper()
	result := []speech.Range{}
	for _, pair := range testsupport.MustSlice(t, value) {
		values := testsupport.MustSlice(t, pair)
		if len(values) != 2 {
			t.Fatalf("range needs two bounds: %v", values)
		}
		result = append(result, speech.Range{
			Start: testsupport.Number(t, values[0]),
			End:   testsupport.Number(t, values[1]),
		})
	}
	return result
}

// rangesToAny renders second ranges in the fixture's shape.
func rangesToAny(values []speech.Range) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, []any{value.Start, value.End})
	}
	return result
}

// segmentsOf reads the placed segments a normalize case records.
func segmentsOf(value any) []any {
	segments, _ := value.([]any)
	if segments == nil {
		return []any{}
	}
	return segments
}

// TestSpeechGolden replays the speech baseline.
func TestSpeechGolden(t *testing.T) {
	recorded := fixture(t)
	t.Run("constants", func(t *testing.T) {
		fields := testsupport.MustMap(t, recorded["constants"])
		want := map[string]float64{
			"bridge_seconds":       speech.BridgeSeconds,
			"min_speech_seconds":   speech.MinSpeechSeconds,
			"default_clip_seconds": float64(speech.DefaultClipSeconds),
			"max_clip_seconds":     float64(speech.MaxClipSeconds),
			"min_clip_seconds":     float64(speech.MinClipSeconds),
			"default_clip_workers": float64(speech.DefaultClipWorkers),
		}
		for name, got := range want {
			testsupport.CompareJSON(t, fields[name], got)
		}
	})
	t.Run("silence", func(t *testing.T) {
		for index, item := range testsupport.MustSlice(t, recorded["silence"]) {
			fields := testsupport.MustMap(t, item)
			log := testsupport.Field(t, fields, "log")
			duration := testsupport.Number(t, fields["duration"])
			t.Run(fmt.Sprintf("case_%d", index), func(t *testing.T) {
				ranges, err := speech.SilenceRanges(log, duration)
				testsupport.ExpectOutcome(t, fields["outcome"], func() any { return rangesToAny(ranges) },
					func() error { return err })
			})
		}
	})
	t.Run("spans", func(t *testing.T) {
		for index, item := range testsupport.MustSlice(t, recorded["spans"]) {
			fields := testsupport.MustMap(t, item)
			ranges := rangesOf(t, fields["ranges"])
			duration := testsupport.Number(t, fields["duration"])
			spans := speech.SpeechSpans(ranges, duration)
			testsupport.ExpectOutcome(t, fields["outcome"], func() any { return rangesToAny(spans) },
				func() error { return nil })
			_ = index
		}
	})
	t.Run("clips", func(t *testing.T) {
		for _, item := range testsupport.MustSlice(t, recorded["clips"]) {
			fields := testsupport.MustMap(t, item)
			speechRuns := rangesOf(t, fields["speech"])
			limit := testsupport.Number(t, fields["limit"])
			clips := speech.ClipRanges(speechRuns, limit)
			testsupport.ExpectOutcome(t, fields["outcome"], func() any { return rangesToAny(clips) },
				func() error { return nil })
		}
	})
	t.Run("settings", func(t *testing.T) {
		for _, item := range testsupport.MustSlice(t, recorded["settings"]) {
			fields := testsupport.MustMap(t, item)
			clip := testsupport.Field(t, fields, "clip")
			concurrency := testsupport.Field(t, fields, "concurrency")
			count := int(testsupport.Number(t, fields["count"]))
			getenv := func(name string) string {
				switch name {
				case speech.ClipSecondsEnv:
					return clip
				case speech.ClipWorkersEnv:
					return concurrency
				}
				return ""
			}
			testsupport.ExpectOutcome(t, fields["clip_seconds"], func() any {
				return speech.ClipSeconds(getenv)
			}, func() error { return nil })
			testsupport.ExpectOutcome(t, fields["workers"], func() any {
				return speech.ClipWorkers(getenv, count)
			}, func() error { return nil })
		}
	})
	t.Run("normalize", func(t *testing.T) {
		for index, item := range testsupport.MustSlice(t, recorded["normalize"]) {
			fields := testsupport.MustMap(t, item)
			start := testsupport.Number(t, fields["start"])
			end := testsupport.Number(t, fields["end"])
			transcription := fields["transcription"]
			t.Run(fmt.Sprintf("case_%d", index), func(t *testing.T) {
				segments, detected, err := speech.NormalizeClip(start, end, transcription)
				testsupport.ExpectOutcome(t, fields["outcome"], func() any {
					return []any{segmentsOf(toAnySlice(segments)), detected}
				}, func() error { return err })
			})
		}
	})
}

// toAnySlice keeps a nil segment list comparable with a recorded empty list.
func toAnySlice(values []any) []any {
	if values == nil {
		return []any{}
	}
	return values
}

// TestNormalizeClipShapedSegments keeps the shaped replies of the Gemini, Meta
// and streaming paths readable: their segment lists are hand-built
// []map[string]any, not the []any a JSON-decoded reply carries, and must keep
// their timings instead of collapsing into one whole-clip segment.
func TestNormalizeClipShapedSegments(t *testing.T) {
	transcription := map[string]any{
		"text":     "第一段。\n第二段。",
		"language": "zh",
		"segments": []map[string]any{
			{"start": 0.0, "end": 1.5, "text": "第一段。"},
			{"start": 2.0, "end": 3.5, "text": "第二段。"},
		},
	}
	segments, detected, err := speech.NormalizeClip(10.0, 15.0, transcription)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if detected != "zh" {
		t.Fatalf("detected = %q", detected)
	}
	if len(segments) != 2 {
		t.Fatalf("segments = %d, want 2", len(segments))
	}
	first, _ := segments[0].(map[string]any)
	second, _ := segments[1].(map[string]any)
	if first["start_ms"] != 10000 || first["end_ms"] != 11500 {
		t.Fatalf("first = %#v", first)
	}
	if second["start_ms"] != 12000 || second["end_ms"] != 13500 {
		t.Fatalf("second = %#v", second)
	}
	if first["source_text"] != "第一段。" || second["source_text"] != "第二段。" {
		t.Fatalf("texts = %#v %#v", first["source_text"], second["source_text"])
	}
}

// TestNormalizeClipShapedWords keeps the real word-level timestamps of a
// shaped reply on the transcript: the hand-built []map[string]any word list
// must survive into word_timings instead of being dropped by a type
// assertion.
func TestNormalizeClipShapedWords(t *testing.T) {
	transcription := map[string]any{
		"text": "你好 世界",
		"segments": []map[string]any{{
			"start": 1.0, "end": 3.0, "text": "你好 世界",
			"words": []map[string]any{
				{"text": "你好", "start": 1.0, "end": 1.8},
				{"text": "世界", "start": 2.0, "end": 2.9},
			},
		}},
	}
	segments, _, err := speech.NormalizeClip(10.0, 15.0, transcription)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(segments) != 1 {
		t.Fatalf("segments = %d, want 1", len(segments))
	}
	first, _ := segments[0].(map[string]any)
	timings, ok := first["word_timings"].([]any)
	if !ok || len(timings) != 2 {
		t.Fatalf("word_timings = %#v", first["word_timings"])
	}
	head, _ := timings[0].(map[string]any)
	tail, _ := timings[1].(map[string]any)
	if head["text"] != "你好" || head["start_ms"] != 11000 || head["end_ms"] != 11800 {
		t.Fatalf("head = %#v", head)
	}
	if tail["text"] != "世界" || tail["start_ms"] != 12000 || tail["end_ms"] != 12900 {
		t.Fatalf("tail = %#v", tail)
	}
}

// TestTranscribeVideo covers the orchestration seams the baseline has no
// fixture for: it needs ffmpeg, so the behaviour is asserted here instead.
func TestTranscribeVideo(t *testing.T) {
	clips := []speech.Clip{}
	for start := 0.0; start < 30; start += 10 {
		whole := speech.Range{Start: start, End: start + 10}
		clips = append(clips, speech.Clip{Own: whole, Audio: whole})
	}
	deps := func(transcribe func(path, language string) (any, error)) speech.TranscribeDeps {
		return speech.TranscribeDeps{
			Duration:   func() (float64, error) { return 60, nil },
			Clips:      func(duration float64) ([]speech.Clip, error) { return clips, nil },
			Extract:    func(index int, start, end float64) (string, error) { return fmt.Sprintf("clip-%d", index), nil },
			Transcribe: transcribe,
			Getenv:     func(string) string { return "" },
			Sleep:      func(time.Duration) {},
		}
	}
	reply := func(startMs int) any {
		return map[string]any{
			"language": "EN",
			"segments": []any{map[string]any{"start": 0.0, "end": 1.0, "text": fmt.Sprint(startMs)}},
		}
	}

	t.Run("orders clips and reports progress", func(t *testing.T) {
		progress := [][2]int{}
		options := speech.TranscribeOptions{
			MaxRetries: 0,
			OnProgress: func(done, total int) { progress = append(progress, [2]int{done, total}) },
		}
		segments, detected, err := speech.TranscribeVideo(
			deps(func(path, _ string) (any, error) { return reply(len(path)), nil }), options)
		if err != nil {
			t.Fatalf("transcribe: %v", err)
		}
		if detected != "en" {
			t.Fatalf("detected = %q", detected)
		}
		if len(segments) != 3 {
			t.Fatalf("segments = %d", len(segments))
		}
		first := segments[0].(map[string]any)
		if first["start_ms"] != 0 {
			t.Fatalf("first segment = %v", first)
		}
		if last := segments[2].(map[string]any); last["start_ms"] != 20000 {
			t.Fatalf("last segment = %v", last)
		}
		if progress[0] != [2]int{0, 3} || progress[len(progress)-1] != [2]int{3, 3} {
			t.Fatalf("progress = %v", progress)
		}
	})

	t.Run("resumes completed clips", func(t *testing.T) {
		var calls atomic.Int32
		completed := map[int]speech.ClipResult{
			1: {Segments: []any{map[string]any{"start_ms": 10000, "end_ms": 11000, "source_text": "kept"}}, Detected: "zh-tw"},
		}
		segments, detected, err := speech.TranscribeVideo(
			deps(func(path, _ string) (any, error) {
				calls.Add(1)
				return reply(0), nil
			}),
			speech.TranscribeOptions{CompletedClips: completed})
		if err != nil {
			t.Fatalf("transcribe: %v", err)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("calls = %v", got)
		}
		if len(segments) != 3 {
			t.Fatalf("segments = %d", len(segments))
		}
		// The baseline reports the first clip's detection in clip order.
		if detected != "en" {
			t.Fatalf("detected = %q", detected)
		}
	})

	t.Run("empty transcription completes the clip without retrying", func(t *testing.T) {
		attempts := 0
		completed := 0
		single := deps(func(path, _ string) (any, error) {
			attempts++
			return map[string]any{"text": "", "language": "", "segments": []map[string]any{}}, nil
		})
		single.Clips = func(float64) ([]speech.Clip, error) { return clips[:1], nil }
		segments, detected, err := speech.TranscribeVideo(single, speech.TranscribeOptions{
			MaxRetries:     2,
			OnClipComplete: func(_ int, _, _ float64, _ speech.ClipResult) { completed++ },
		})
		if err != nil {
			t.Fatalf("transcribe: %v", err)
		}
		if attempts != 1 || completed != 1 || len(segments) != 0 || detected != "" {
			t.Fatalf("attempts = %d, completed = %d, segments = %v, detected = %q",
				attempts, completed, segments, detected)
		}
	})

	t.Run("retries then reports the clip error", func(t *testing.T) {
		attempts := 0
		retries := 0
		single := deps(func(path, _ string) (any, error) {
			attempts++
			return nil, errors.New("boom")
		})
		// One clip keeps the retry count deterministic: a second failing clip
		// would be abandoned as soon as the first one gives up.
		single.Clips = func(float64) ([]speech.Clip, error) { return clips[:1], nil }
		_, _, err := speech.TranscribeVideo(single,
			speech.TranscribeOptions{MaxRetries: 2,
				OnClipRetry: func(_ int, _, _ float64, _ int, failure error, _ time.Duration) { retries++ }})
		var clipError *speech.TranscriptionClipError
		if !errors.As(err, &clipError) {
			t.Fatalf("err = %v", err)
		}
		if clipError.Attempts != 3 || retries != 2 {
			t.Fatalf("attempts = %d, retries = %d", clipError.Attempts, retries)
		}
		want := "第 1 段音訊（0.0–10.0 秒）在 3 次嘗試後仍失敗：errorString: boom"
		if clipError.Error() != want {
			t.Fatalf("message = %q", clipError.Error())
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d", attempts)
		}
	})

	t.Run("stops when cancelled", func(t *testing.T) {
		cancelled := errors.New("cancelled")
		_, _, err := speech.TranscribeVideo(
			deps(func(path, _ string) (any, error) { return reply(0), nil }),
			speech.TranscribeOptions{CheckCancelled: func() error { return cancelled }})
		if !errors.Is(err, cancelled) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("no clips means no transcription", func(t *testing.T) {
		empty := deps(func(path, _ string) (any, error) { return reply(0), nil })
		empty.Clips = func(float64) ([]speech.Clip, error) { return nil, nil }
		segments, detected, err := speech.TranscribeVideo(empty, speech.TranscribeOptions{})
		if err != nil || len(segments) != 0 || detected != "" {
			t.Fatalf("segments = %v, detected = %q, err = %v", segments, detected, err)
		}
	})
}
