package speech

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// room is a recording at a given speech level with pauses at the given times.
func room(seconds, speech, noise float64, pauses ...Range) []float64 {
	levels := make([]float64, int(seconds/levelFrameSeconds))
	for i := range levels {
		at := float64(i) * levelFrameSeconds
		levels[i] = speech + 4*math.Sin(at*7)
		if i%7 == 0 {
			levels[i] = noise + 2 // the room is heard between the syllables
		}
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
			clips := PlanClips(NewLoudness(room(seconds, speech, speech-25, Range{100, 103}, Range{230, 231})), 240, true)
			assertCovers(t, clips, math.Floor(seconds/levelFrameSeconds)*levelFrameSeconds, 240)
			for i, clip := range clips {
				if own := clip.Own.End - clip.Own.Start; len(clips) > 1 && own < 60 {
					t.Errorf("level %.0f, %.0f s: clip %d answers for only %.1f s", speech, seconds, i, own)
				}
			}
		}
	}
}

func TestPlanClipsCutsInTheMiddleOfTheLongestPause(t *testing.T) {
	clips := PlanClips(NewLoudness(room(420, -24, -60, Range{190, 190.4}, Range{205, 209}, Range{231, 232})), 240, true)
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
		if clips := PlanClips(NewLoudness(levels), 240, true); len(clips) != 2 || math.Abs(clips[0].Own.End-207) > 0.6 {
			t.Errorf("%s: cut at %+v", name, clips)
		}
	}
}

func TestPlanClipsWithoutAPauseStillCutsAndOverlaps(t *testing.T) {
	assertCovers(t, PlanClips(NewLoudness(room(1000, -20, -20)), 240, true), 1000, 240)
	assertCovers(t, PlanClips(NewLoudness(room(65, -20, -20)), 10, true), 65, 10)
}

func TestPlanClipsHasNothingToSendForSilence(t *testing.T) {
	if clips := PlanClips(NewLoudness(room(600, -90, -90)), 240, true); clips != nil {
		t.Errorf("silence planned %+v", clips)
	}
	if clips := PlanClips(NewLoudness(nil), 240, true); clips != nil {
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

// A service without times gets one request per utterance, cut inside the pauses
// so that no soft ending is lost.
func TestPlanClipsWithoutTimesFollowsThePauses(t *testing.T) {
	levels := room(100, -24, -60, Range{20, 23}, Range{40, 40.8}, Range{70, 80})
	for i := range 40 {
		levels[1000+i] = -45 // the voice trails off into the first pause
	}
	clips := PlanClips(NewLoudness(levels), 240, false)
	assertCovers(t, clips, 100, 240)
	if len(clips) != 3 {
		t.Fatalf("clips = %+v", clips)
	}
	if end := clips[0].Own.End; end < 21.5 || end > 22.3 || clips[0].Audio.End != end || clips[1].Audio.Start != end {
		t.Errorf("first cut at %.2f with audio %+v, %+v", end, clips[0].Audio, clips[1].Audio)
	}
	assertCovers(t, PlanClips(NewLoudness(room(700, -24, -60, Range{300, 303})), 240, false), 700, 240)
}

func TestLoudnessFollowsTheRoom(t *testing.T) {
	levels := append(room(60, -45, -70, Range{20, 30}), room(60, -20, -38, Range{20, 30})...)
	sound := NewLoudness(levels)
	runs := sound.above(0, 120, 10, 0.2, 0.15)
	silent := func(at float64) bool {
		for _, run := range runs {
			if at >= run.Start && at < run.End {
				return false
			}
		}
		return true
	}
	if silent(10) || !silent(25) || silent(100) || !silent(85) || !sound.distinct {
		t.Errorf("runs = %v", runs)
	}
	if NewLoudness(room(60, -20, -20)).distinct {
		t.Error("steady sound has no pauses to tell apart")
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

func TestPlanClipsNeverExceedsTheLimit(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	for range 150 {
		seconds, limit := 5+random.Float64()*400, []float64{10, 60, 120, 240}[random.Intn(4)]
		pauses := []Range{}
		for at := random.Float64() * 20; at < seconds; at += 5 + random.Float64()*60 {
			pauses = append(pauses, Range{at, at + random.Float64()*8})
		}
		sound := NewLoudness(room(seconds, -24, -60, pauses...))
		for _, timed := range []bool{true, false} {
			for i, clip := range PlanClips(sound, limit, timed) {
				if length := clip.Audio.End - clip.Audio.Start; length > limit+1e-6 {
					t.Fatalf("limit %.0f s, timed %v: clip %d is %.2f s long", limit, timed, i, length)
				}
			}
		}
	}
}

// A break without anybody talking costs nothing and cannot fail the job.
func TestPlanClipsLeavesOutABreak(t *testing.T) {
	sound := NewLoudness(room(1500, -24, -60, Range{300, 1200}))
	for _, timed := range []bool{true, false} {
		sent := 0.0
		for _, clip := range PlanClips(sound, 240, timed) {
			sent += clip.Audio.End - clip.Audio.Start
			if clip.Own.Start > 301 && clip.Own.End < 1199 {
				t.Errorf("timed %v: %+v holds only silence", timed, clip.Own)
			}
		}
		if sent > 1050 {
			t.Errorf("timed %v: sent %.0f s for 600 s of speech", timed, sent)
		}
	}
}

// A level that never changes may be a machine or a recording pressed flat.
func TestPlanClipsSendsASteadySound(t *testing.T) {
	levels := make([]float64, 30000)
	for i := range levels {
		levels[i] = -20
	}
	assertCovers(t, PlanClips(NewLoudness(levels), 240, true), 600, 240)
	assertCovers(t, PlanClips(NewLoudness(levels), 240, false), 600, 240)
}

func TestPlanClipsMakesNoRequestForAClick(t *testing.T) {
	levels := room(60, -24, -60, Range{20, 40})
	for i := range 5 {
		levels[int(30/levelFrameSeconds)+i] = -30
	}
	if clips := PlanClips(NewLoudness(levels), 240, false); len(clips) != 2 {
		t.Errorf("clips = %+v", clips)
	}
	// Somebody who answers softly from the back of the room is heard.
	for i := range 60 {
		levels[int(30/levelFrameSeconds)+i] = -50
	}
	if clips := PlanClips(NewLoudness(levels), 240, false); len(clips) != 3 {
		t.Errorf("clips = %+v", clips)
	}
}

// A stream that lost a fragment has a hole in its audio track, and an audio
// track may start later than the picture. The players keep the clock of the
// file, so the plan and the clips have to keep it too.
func TestAudioStaysOnTheClockOfTheFile(t *testing.T) {
	if !HasFFmpeg() {
		t.Skip("needs ffmpeg")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if output, err := exec.Command("ffmpeg", append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, output)
		}
	}
	// One second of tone at 2, 12 and 18 s of a 20 s recording.
	tone := "aevalsrc='0.001*(random(0)-0.5)+0.3*sin(880*PI*t)*(between(t,2,3)+between(t,12,13)+between(t,18,19))':s=16000:d=20"
	for name, filter := range map[string]string{
		"whole":      "anull",
		"hole":       "aselect='not(between(t,5,9))'",
		"late start": "aselect='gte(t,1.5)'",
		"many gaps":  "aselect='not(lt(mod(t,1),0.08)*lt(t,11))'",
	} {
		file := filepath.Join(dir, strings.ReplaceAll(name, " ", "")+".mkv")
		run("-f", "lavfi", "-i", "color=black:s=16x16:r=5:d=20", "-f", "lavfi", "-i", tone, "-af", filter, "-c:v", "ffv1", "-c:a", "pcm_s16le", file)
		plan, err := PlanRecording(t.Context(), file, 20, true, func(string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		for _, at := range []float64{2, 12, 18} {
			found := plan.Loudness.above(at-1, at+1.9, 30, 0.1, 0.5)
			if len(found) != 1 || math.Abs(found[0].Start-at) > 0.2 {
				t.Errorf("%s: the tone at %.0f s is planned at %v", name, at, found)
			}
			clip := filepath.Join(dir, "clip.wav")
			if err := ExtractClip(t.Context(), file, clip, at-1, at+1.9); err != nil {
				t.Fatal(err)
			}
			audio, err := os.ReadFile(clip)
			if err != nil {
				t.Fatal(err)
			}
			levels, _ := ReadLevels(bytes.NewReader(audio[44:]))
			if heard := NewLoudness(levels).above(0, 2.9, 30, 0.1, 0.5); len(heard) != 1 || math.Abs(heard[0].Start-1) > 0.2 {
				t.Errorf("%s: the clip around %.0f s has its tone at %v instead of 1 s", name, at, heard)
			}
		}
	}
}

// Some services time "alignment。AI" as one word, because no space separates it.
// Each sentence keeps the moment its own half was said.
func TestWordsJoinedByAFullWidthMarkAreTimedApart(t *testing.T) {
	word := func(text string, start, end float64) map[string]any {
		return map[string]any{"text": text, "start": start, "end": end}
	}
	segments, _, err := NormalizeClip(10, 50, map[string]any{"segments": []any{map[string]any{
		"start": 0.0, "end": 40.0, "text": "我談 alignment。AI 有 0.3，會學。",
		"words": []any{word("我", 0, 0.5), word("談", 0.5, 1), word("alignment。AI", 1, 2.2), word("有", 3, 3.2),
			word("0.3", 3.2, 3.8), word("，會", 3.8, 4.2), word("學", 4.2, 4.4), word("。", 4.4, 4.5)},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	rows := JoinClips([]Clip{{Audio: Range{10, 50}, Own: Range{10, 50}}}, [][]any{segments}, nil, nil)
	if len(rows) != 2 {
		t.Fatalf("rows = %v", rows)
	}
	first, second := rows[0].(map[string]any), rows[1].(map[string]any)
	if first["end_ms"] != 12000 || second["start_ms"] != 12000 || len(second["word_timings"].([]any)) != 5 {
		t.Errorf("first ends at %v, second = %v", first["end_ms"], second)
	}
}
