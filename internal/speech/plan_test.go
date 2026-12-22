package speech

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// room is a recording at a given speech level with pauses at the given times.
func room(seconds, speech, noise float64, pauses ...Range) []float64 {
	levels := make([]float64, int(seconds/levelFrameSeconds))
	for i := range levels {
		at := float64(i) * levelFrameSeconds
		levels[i] = speech + 4*math.Sin(at*7)
		for _, pause := range pauses {
			if at >= pause.Start && at < pause.End {
				levels[i] = noise
			}
		}
	}
	return levels
}

func assertCovers(t *testing.T, clips []Clip, duration, limit float64) {
	t.Helper()
	at := 0.0
	for i, clip := range clips {
		if math.Abs(clip.Own.Start-at) > 1e-9 {
			t.Fatalf("clip %d answers from %.3f, but the one before ends at %.3f", i, clip.Own.Start, at)
		}
		if clip.Audio.Start > clip.Own.Start || clip.Audio.End < clip.Own.End {
			t.Fatalf("clip %d does not hear all it answers for: %+v", i, clip)
		}
		if length := clip.Audio.End - clip.Audio.Start; length > limit+1e-6 {
			t.Fatalf("clip %d is %.2f s long, more than %.0f", i, length, limit)
		}
		at = clip.Own.End
	}
	if math.Abs(at-duration) > 1e-9 {
		t.Fatalf("the plan ends at %.3f of %.3f s", at, duration)
	}
}

func TestPlanClipsSendsEverySecondWhateverTheLevel(t *testing.T) {
	for _, speech := range []float64{-16, -26, -40, -55} {
		for _, seconds := range []float64{0.3, 5, 239, 241, 300, 477, 1000, 10800} {
			clips := PlanClips(room(seconds, speech, speech-25, Range{100, 103}, Range{230, 231}), seconds, 240)
			assertCovers(t, clips, seconds, 240)
			for i, clip := range clips {
				if own := clip.Own.End - clip.Own.Start; len(clips) > 1 && own < 60 {
					t.Errorf("level %.0f, %.0f s: clip %d answers for only %.1f s", speech, seconds, i, own)
				}
			}
		}
	}
}

func TestPlanClipsCutsInTheMiddleOfTheLongestPause(t *testing.T) {
	clips := PlanClips(room(420, -24, -60, Range{190, 190.4}, Range{205, 209}, Range{231, 232}), 420, 240)
	if len(clips) != 2 || math.Abs(clips[0].Own.End-207) > 0.6 {
		t.Fatalf("cut at %+v, want the middle of 205–209", clips)
	}
	if clips[1].Audio.Start != clips[1].Own.Start-ContextSeconds || clips[0].Audio.End != clips[0].Own.End+ContextSeconds {
		t.Fatalf("both sides must hear the join: %+v", clips)
	}
}

func TestPlanClipsFindsTheSamePauseInAQuietOrNoisyRecording(t *testing.T) {
	for name, levels := range map[string][]float64{
		"quiet": room(420, -45, -70, Range{205, 209}),
		"noisy": room(420, -20, -33, Range{205, 209}),
	} {
		if clips := PlanClips(levels, 420, 240); len(clips) != 2 || math.Abs(clips[0].Own.End-207) > 0.6 {
			t.Errorf("%s: cut at %+v", name, clips)
		}
	}
}

func TestPlanClipsWithoutAPauseStillCutsAndOverlaps(t *testing.T) {
	assertCovers(t, PlanClips(room(1000, -20, -20), 1000, 240), 1000, 240)
	assertCovers(t, PlanClips(room(65, -20, -20), 65, 10), 65, 10)
}

func TestPlanClipsHasNothingToSendForSilence(t *testing.T) {
	if clips := PlanClips(room(600, -90, -90), 600, 240); clips != nil {
		t.Errorf("silence planned %+v", clips)
	}
	if clips := PlanClips(nil, 0, 240); clips != nil {
		t.Errorf("no audio planned %+v", clips)
	}
}

func TestReadLevelsMeasuresEveryFrame(t *testing.T) {
	var audio bytes.Buffer
	for i := range 3*levelFrame + 10 {
		value := int16(0)
		if i < levelFrame {
			value = 16384
		}
		_ = binary.Write(&audio, binary.LittleEndian, value)
	}
	levels, err := ReadLevels(&audio)
	if err != nil || len(levels) != 4 || math.Abs(levels[0]+6.02) > 0.01 || levels[1] != levelMinDB {
		t.Fatalf("levels = %v, %v", levels, err)
	}
}

// OpenAI names the field "word"; the shaped replies of other services say "text".
func TestNormalizeClipReadsOpenAIWordTimings(t *testing.T) {
	segments, _, err := NormalizeClip(10, 20, map[string]any{
		"segments": []any{map[string]any{"start": 0.0, "end": 1.0, "text": "Hello there"}},
		"words": []any{
			map[string]any{"word": "Hello", "start": 0.1, "end": 0.4},
			map[string]any{"word": " there", "start": 0.5, "end": 0.9},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	words, _ := segments[0].(map[string]any)["word_timings"].([]any)
	if len(words) != 2 {
		t.Fatalf("word timings = %v", words)
	}
	last := words[1].(map[string]any)
	if last["text"] != "there" || last["start_ms"] != 10500 || last["end_ms"] != 10900 {
		t.Errorf("last word = %v", last)
	}
}
