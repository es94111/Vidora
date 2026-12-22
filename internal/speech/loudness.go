package speech

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
)

const (
	levelRate = 16000
	// levelFrame is how much audio one loudness value covers.
	levelFrame        = 320
	levelFrameSeconds = float64(levelFrame) / levelRate
	levelMinDB        = -100.0
	// digitalSilenceDB is a gap in the signal rather than a quiet room.
	digitalSilenceDB = -90.0
	// The room is measured over half a minute, so a fan that is switched on or
	// a second microphone moves the floor with it.
	floorReachSeconds = 15.0
	floorShare        = 0.1
)

// Loudness is how loud a recording is, every 20 ms, and how loud its room is.
// A sound counts by how far it rises above the room: a fixed threshold takes a
// quiet speaker for silence and a noisy hall for speech.
type Loudness struct {
	levels []float64
	floors []float64 // one for every second
}

// NewLoudness measures the room behind a recording.
func NewLoudness(levels []float64) *Loudness {
	perSecond := int(math.Round(1 / levelFrameSeconds))
	reach := int(floorReachSeconds / levelFrameSeconds)
	l := &Loudness{levels: levels}
	for second := 0; second*perSecond < len(levels); second++ {
		middle := second*perSecond + perSecond/2
		around := slices.DeleteFunc(slices.Clone(levels[max(0, middle-reach):min(len(levels), middle+reach)]),
			func(level float64) bool { return level <= digitalSilenceDB })
		floor := digitalSilenceDB
		if len(around) > 0 {
			slices.Sort(around)
			floor = around[int(floorShare*float64(len(around)))]
		}
		l.floors = append(l.floors, floor)
	}
	return l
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

// Duration is the length of the recording in seconds.
func (l *Loudness) Duration() float64 { return float64(len(l.levels)) * levelFrameSeconds }

// above lists the stretches between two times that rise above the room by at
// least margin decibels. Interruptions shorter than bridge are closed, and what
// is then shorter than shortest is a click rather than a sound.
func (l *Loudness) above(from, to, margin, bridge, shortest float64) []Range {
	first, last := max(0, int(from/levelFrameSeconds)), min(len(l.levels), int(math.Ceil(to/levelFrameSeconds)))
	runs := []Range{}
	for i := first; i < last; i++ {
		if l.levels[i] < l.floors[int(float64(i)*levelFrameSeconds)]+margin {
			continue
		}
		start, end := float64(i)*levelFrameSeconds, float64(i+1)*levelFrameSeconds
		if n := len(runs); n > 0 && start-runs[n-1].End <= bridge+1e-9 {
			runs[n-1].End = end
		} else {
			runs = append(runs, Range{start, end})
		}
	}
	return slices.DeleteFunc(runs, func(run Range) bool { return run.End-run.Start < shortest-1e-9 })
}

// distinct reports whether speech stands out from the room at all. In a hall as
// loud as its speaker nothing can be said about where somebody is talking.
func (l *Loudness) distinct() bool {
	const enough = 20.0
	if len(l.levels) == 0 {
		return false
	}
	levels, floors := slices.Clone(l.levels), slices.Clone(l.floors)
	slices.Sort(levels)
	slices.Sort(floors)
	return levels[len(levels)*9/10]-floors[len(floors)/2] >= enough
}

func total(runs []Range) float64 {
	sum := 0.0
	for _, run := range runs {
		sum += run.End - run.Start
	}
	return sum
}
