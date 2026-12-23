package speech

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// A recording is cut only because one request cannot carry all of it. Loudness
// decides where a cut does the least harm, never what is sent: a fixed silence
// threshold used to drop every soft word ending before a pause, and no later
// stage could bring back audio the recogniser had not been given.
const (
	// ContextSeconds is the audio a request carries on each side of the part it
	// answers for, so that a word next to a cut is heard whole on both sides.
	ContextSeconds = 5.0
	// cutQuietSeconds is the pause a cut looks for. cutCalmSeconds around it
	// tells the middle of a long pause from its edge.
	cutQuietSeconds = 1.0
	cutCalmSeconds  = 3.0
	// silentFloorDB is digital silence: a recording that never rises above it
	// holds nothing to transcribe.
	silentFloorDB = -70.0
	// pauseSeconds is a pause that ends the request of a service that reports
	// no times: the edges of its requests are then the only clock there is.
	pauseSeconds  = 1.5
	pauseMarginDB = 6.0
	// quietSpeechSeconds is how long a sound below the level of speech has to
	// last before it may be somebody speaking softly.
	quietSpeechSeconds = 0.5
	// PlanVersion changes with the way recordings are cut, so that a job which
	// was interrupted never continues with clips of another plan.
	PlanVersion = "contiguous-2"
)

// Clip is one request: the span it answers for and the wider span it hears.
type Clip struct {
	Own   Range
	Audio Range
}

// Plan is how a recording is sent to the recogniser. Timed says that the
// service reports when words were spoken.
type Plan struct {
	Clips    []Clip
	Loudness *Loudness
	Timed    bool
}

// PlanClips covers the recording with requests of at most limit seconds. The
// parts they answer for touch each other and leave out nothing that can be
// heard. A service that does not say when its words were spoken gets one request
// per utterance.
func PlanClips(sound *Loudness, limit float64, timed bool) []Clip {
	if limit <= 0 || !audible(sound.levels) {
		return nil
	}
	spans := []Range{{0, sound.Duration()}}
	if !timed {
		spans = sound.utterances(spans[0])
	}
	clips := []Clip{}
	for _, span := range spans {
		clips = append(clips, planSpan(sound.levels, span, limit)...)
	}
	// Minutes in which nothing rises above the room need no request, if speech
	// elsewhere shows what the room is. A sound that never changes shows nothing.
	return slices.DeleteFunc(clips, func(clip Clip) bool {
		return sound.distinct && len(sound.above(clip.Own.Start, clip.Own.End, pauseMarginDB, 0.1, 0.05)) == 0
	})
}

// utterances lists where somebody speaks between two pauses, each with some of
// the silence around it. A click is no utterance: that is as loud as speech, or
// it lasts.
func (l *Loudness) utterances(span Range) []Range {
	said := []Range{}
	for _, run := range l.above(span.Start, span.End, pauseMarginDB, 0.1, 0.05) {
		if n := len(said); n > 0 && run.Start-said[n-1].End < pauseSeconds {
			said[n-1].End = run.End
		} else {
			said = append(said, run)
		}
	}
	said = slices.DeleteFunc(said, func(run Range) bool {
		return len(l.above(run.Start, run.End, spokenMarginDB, 0.2, 0.15)) == 0 &&
			total(l.above(run.Start, run.End, pauseMarginDB, 0.1, 0.05)) < quietSpeechSeconds
	})
	if len(said) == 0 && !l.distinct {
		return []Range{span} // nothing tells speech from the room here
	}
	spans := make([]Range, len(said))
	for i, run := range said {
		before, after := run.Start-span.Start, span.End-run.End
		if i > 0 {
			before = (run.Start - said[i-1].End) / 2
		}
		if i+1 < len(said) {
			after = (said[i+1].Start - run.End) / 2
		}
		spans[i] = Range{run.Start - min(before, ContextSeconds), run.End + min(after, ContextSeconds)}
	}
	return spans
}

// planSpan cuts one span at the best places.
func planSpan(levels []float64, span Range, limit float64) []Clip {
	margin := min(ContextSeconds, limit/8)
	longest := limit - 2*margin
	cuts := []float64{span.Start}
	for {
		last := cuts[len(cuts)-1]
		rest := span.End - last
		if rest <= limit-margin || len(cuts) == 1 && rest <= limit {
			break
		}
		from, to := last+0.75*longest, last+longest
		if rest < 1.25*longest {
			// Two even parts are better than a full one and a scrap.
			from, to = last+0.4*rest, last+min(0.6*rest, longest)
		}
		cuts = append(cuts, quietestMoment(levels, from, to))
	}
	cuts = append(cuts, span.End)
	clips := make([]Clip, 0, len(cuts)-1)
	for i, start := range cuts[:len(cuts)-1] {
		end := cuts[i+1]
		clips = append(clips, Clip{Own: Range{start, end},
			Audio: Range{math.Max(span.Start, start-margin), math.Min(span.End, end+margin)}})
	}
	return clips
}

func audible(levels []float64) bool {
	for _, level := range levels {
		if level > silentFloorDB {
			return true
		}
	}
	return false
}

// quietestMoment is the middle of the quietest pause between two times. Among
// equally quiet places the one with the calmest surroundings wins, then the
// later one, which leaves less for the requests that follow.
func quietestMoment(levels []float64, from, to float64) float64 {
	first := max(0, int((from-cutCalmSeconds)/levelFrameSeconds))
	around := levels[first:min(len(levels), int((to+cutCalmSeconds)/levelFrameSeconds)+1)]
	power := make([]float64, len(around)+1)
	for i, level := range around {
		power[i+1] = power[i] + math.Pow(10, level/10)
	}
	mean := func(at, width float64) float64 {
		low := min(max(int((at-width/2)/levelFrameSeconds)-first, 0), len(around))
		high := min(max(int((at+width/2)/levelFrameSeconds)-first, low), len(around))
		if high == low {
			return levelMinDB
		}
		// Half a decibel is no difference between two pauses.
		return math.Round(2*10*math.Log10(math.Max((power[high]-power[low])/float64(high-low), 1e-10))) / 2
	}
	best, quiet, calm := to, math.Inf(1), math.Inf(1)
	for at := from; at <= to; at += 5 * levelFrameSeconds {
		q, c := mean(at, cutQuietSeconds), mean(at, cutCalmSeconds)
		if q < quiet || q == quiet && c <= calm {
			best, quiet, calm = at, q, c
		}
	}
	return best
}

// PlanRecording reads the whole audio track once and plans its requests. The
// length it finds there replaces a stored duration that is wrong or missing, so
// the end of the recording is never left out.
func PlanRecording(ctx context.Context, path string, duration float64, timed bool, getenv func(string) string) (Plan, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return Plan{}, ErrMissingFFmpeg
	}
	allowed := time.Hour // nobody knows how long the recording is
	if duration > 0 {
		allowed = time.Duration(max(120, int(duration*4))) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, allowed)
	defer cancel()
	command := exec.CommandContext(runCtx, ffmpeg, "-hide_banner", "-nostats", "-loglevel", "error", "-i", path,
		"-vn", "-af", fileClock, "-ac", "1", "-ar", fmt.Sprint(levelRate), "-f", "s16le", "-")
	var complaint strings.Builder
	command.Stderr = &complaint
	audio, err := command.StdoutPipe()
	if err != nil {
		return Plan{}, err
	}
	if err := command.Start(); err != nil {
		return Plan{}, fmt.Errorf("FFmpeg 無法讀取影片音訊。%s", err)
	}
	levels, readErr := ReadLevels(audio)
	runErr := command.Wait()
	if err := ctx.Err(); err != nil {
		return Plan{}, err
	}
	if runCtx.Err() != nil {
		return Plan{}, errors.New("FFmpeg 讀取影片音訊逾時。")
	}
	// A damaged file still yields the part in front of the damage.
	if len(levels) == 0 && (readErr != nil || runErr != nil) {
		return Plan{}, fmt.Errorf("FFmpeg 無法讀取影片音訊。%s", tailOf(strings.TrimSpace(complaint.String()), 700))
	}
	sound := NewLoudness(levels)
	return Plan{Clips: PlanClips(sound, float64(ClipSeconds(getenv)), timed), Loudness: sound, Timed: timed}, nil
}
