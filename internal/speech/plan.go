package speech

import (
	"context"
	"fmt"
	"math"
	"os/exec"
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
	// PlanVersion changes with the way recordings are cut, so that a job which
	// was interrupted never continues with clips of another plan.
	PlanVersion = "contiguous-1"
)

// Clip is one request: the span it answers for and the wider span it hears.
type Clip struct {
	Own   Range
	Audio Range
}

// Plan is how a recording is sent to the recogniser.
type Plan struct {
	Clips    []Clip
	Loudness *Loudness
}

// PlanClips covers the whole recording with requests of at most limit seconds.
// The parts they answer for touch each other and leave nothing out. A service
// that does not say when its words were spoken gets one request per utterance.
func PlanClips(sound *Loudness, limit float64, timed bool) []Clip {
	duration := sound.Duration()
	if limit <= 0 || !audible(sound.levels) {
		return nil
	}
	if timed {
		return planSpan(sound.levels, Range{0, duration}, duration, limit)
	}
	clips := []Clip{}
	start, spoken := 0.0, false
	last := 0.0
	flush := func(end float64) {
		if spoken {
			clips = append(clips, planSpan(sound.levels, Range{start, end}, end, limit)...)
			// Nothing was said between the utterances, so they share no audio.
			clips[len(clips)-1].Audio.End = end
		}
		start = end
	}
	for _, run := range sound.above(0, duration, pauseMarginDB, 0.1, 0.05) {
		if spoken && run.Start-last >= pauseSeconds {
			flush((last + run.Start) / 2)
		}
		spoken, last = true, run.End
	}
	flush(duration)
	return clips
}

// planSpan cuts one span at the best places.
func planSpan(levels []float64, span Range, duration, limit float64) []Clip {
	margin := min(ContextSeconds, limit/8)
	longest := limit - 2*margin
	cuts := []float64{span.Start}
	for {
		last := cuts[len(cuts)-1]
		rest := span.End - last
		if rest <= limit-margin && len(cuts) > 1 || rest <= limit {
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
			Audio: Range{math.Max(span.Start, start-margin), math.Min(duration, end+margin)}})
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
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(max(120, int(duration*4)))*time.Second)
	defer cancel()
	command := exec.CommandContext(runCtx, ffmpeg, "-hide_banner", "-nostats", "-loglevel", "error", "-i", path,
		"-vn", "-ac", "1", "-ar", fmt.Sprint(levelRate), "-f", "s16le", "-")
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
	// A damaged file still yields the part in front of the damage.
	if len(levels) == 0 && (readErr != nil || runErr != nil) {
		return Plan{}, fmt.Errorf("FFmpeg 無法讀取影片音訊。%s", tailOf(strings.TrimSpace(complaint.String()), 700))
	}
	sound := NewLoudness(levels)
	return Plan{Clips: PlanClips(sound, float64(ClipSeconds(getenv)), timed), Loudness: sound}, nil
}
