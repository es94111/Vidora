package speech

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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
	levelRate = 16000
	// levelFrame is how much audio one loudness value covers.
	levelFrame        = 320
	levelFrameSeconds = float64(levelFrame) / levelRate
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
	levelMinDB    = -100.0
	// PlanVersion changes with the way recordings are cut, so that a job which
	// was interrupted never continues with clips of another plan.
	PlanVersion = "contiguous-1"
)

// Clip is one request: the span it answers for and the wider span it hears.
type Clip struct {
	Own   Range
	Audio Range
}

// PlanClips covers the whole recording with requests of at most limit seconds.
// The parts they answer for touch each other and leave nothing out.
func PlanClips(levels []float64, duration, limit float64) []Clip {
	if duration <= 0 || limit <= 0 || !audible(levels) {
		return nil
	}
	margin := min(ContextSeconds, limit/8)
	longest := limit - 2*margin
	cuts := []float64{0}
	for {
		last := cuts[len(cuts)-1]
		rest := duration - last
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
	cuts = append(cuts, duration)
	clips := make([]Clip, 0, len(cuts)-1)
	for i, start := range cuts[:len(cuts)-1] {
		end := cuts[i+1]
		clips = append(clips, Clip{Own: Range{start, end},
			Audio: Range{math.Max(0, start-margin), math.Min(duration, end+margin)}})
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
	power := make([]float64, len(levels)+1)
	for i, level := range levels {
		power[i+1] = power[i] + math.Pow(10, level/10)
	}
	around := func(at, width float64) float64 {
		low := min(max(int((at-width/2)/levelFrameSeconds), 0), len(levels))
		high := min(max(int((at+width/2)/levelFrameSeconds), low), len(levels))
		if high == low {
			return levelMinDB
		}
		mean := (power[high] - power[low]) / float64(high-low)
		// Half a decibel is no difference between two pauses.
		return math.Round(2*10*math.Log10(math.Max(mean, 1e-10))) / 2
	}
	best, quiet, calm := to, math.Inf(1), math.Inf(1)
	for at := from; at <= to; at += 5 * levelFrameSeconds {
		q, c := around(at, cutQuietSeconds), around(at, cutCalmSeconds)
		if q < quiet || q == quiet && c <= calm {
			best, quiet, calm = at, q, c
		}
	}
	return best
}

// ReadLevels turns 16 kHz mono 16-bit audio into one decibel value for every
// 20 ms, relative to full scale.
func ReadLevels(audio io.Reader) ([]float64, error) {
	reader := bufio.NewReaderSize(audio, 1<<16)
	frame := make([]byte, 2*levelFrame)
	levels := []float64{}
	for {
		count, err := io.ReadFull(reader, frame)
		if samples := count / 2; samples > 0 {
			sum := 0.0
			for i := range samples {
				value := float64(int16(binary.LittleEndian.Uint16(frame[2*i:]))) / 32768
				sum += value * value
			}
			levels = append(levels, math.Max(levelMinDB, 10*math.Log10(math.Max(sum/float64(samples), 1e-10))))
		}
		switch {
		case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			return levels, nil
		case err != nil:
			return nil, err
		}
	}
}

// SpeechClips plans the requests for a recording. It reads the whole audio
// track once; the length it finds there replaces a stored duration that is
// wrong or missing, so the end of the recording is never left out.
func SpeechClips(ctx context.Context, path string, duration float64, getenv func(string) string) ([]Clip, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, ErrMissingFFmpeg
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(max(120, int(duration*4)))*time.Second)
	defer cancel()
	command := exec.CommandContext(runCtx, ffmpeg, "-hide_banner", "-nostats", "-loglevel", "error", "-i", path,
		"-vn", "-ac", "1", "-ar", fmt.Sprint(levelRate), "-f", "s16le", "-")
	var complaint strings.Builder
	command.Stderr = &complaint
	audio, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("FFmpeg 無法讀取影片音訊。%s", err)
	}
	levels, readErr := ReadLevels(audio)
	runErr := command.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A damaged file still yields the part in front of the damage.
	if len(levels) == 0 && (readErr != nil || runErr != nil) {
		return nil, fmt.Errorf("FFmpeg 無法讀取影片音訊。%s", tailOf(strings.TrimSpace(complaint.String()), 700))
	}
	return PlanClips(levels, float64(len(levels))*levelFrameSeconds, float64(ClipSeconds(getenv))), nil
}
