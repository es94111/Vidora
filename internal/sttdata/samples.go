// Package sttdata builds review candidates from the spoken track, never a translation.
package sttdata

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/segmentation"
)

const (
	MinMS      = 4000
	MaxMS      = 30000
	MinLetters = 16
	MaxGapMS   = 900
)

type Sample struct {
	ID      string `json:"id"`
	Start   int64  `json:"start_ms"`
	End     int64  `json:"end_ms"`
	Speaker string `json:"speaker"`
	Hint    string `json:"hint"`
}

func milliseconds(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return 0
}

func enough(text string) bool {
	count := 0
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			count++
		}
	}
	return count >= MinLetters
}

func finished(text string) bool {
	r, _ := utf8.DecodeLastRuneInString(strings.TrimRight(text, " ”’」』）\""))
	return strings.ContainsRune("。！？!?.", r)
}

func join(a, b string) string {
	x, _ := utf8.DecodeLastRuneInString(a)
	y, _ := utf8.DecodeRuneInString(b)
	if (unicode.IsLetter(x) || unicode.IsDigit(x)) && (unicode.IsLetter(y) || unicode.IsDigit(y)) &&
		!unicode.In(x, unicode.Han, unicode.Hiragana, unicode.Katakana) && !unicode.In(y, unicode.Han, unicode.Hiragana, unicode.Katakana) {
		return a + " " + b
	}
	return a + b
}

// Candidates preserves a sentence across short caption cuts. Never bridge a
// speaker change, overlap, long pause, or a sentence-final punctuation mark.
func Candidates(video string, source int64, segments []map[string]any, duration int64) []Sample {
	samples := []Sample{}
	var line Sample
	flush := func() {
		if line.End-line.Start >= MinMS && line.End-line.Start <= MaxMS && enough(line.Hint) {
			digest := sha256.Sum256(fmt.Appendf(nil, "%s/%d/%d/%d/%s", video, source, line.Start, line.End, line.Hint))
			line.ID = fmt.Sprintf("%x", digest[:16])
			samples = append(samples, line)
		}
		line = Sample{}
	}
	for _, row := range segments {
		text, _ := row["source_text"].(string)
		speaker, _ := row["speaker"].(string)
		start, end := milliseconds(row["start_ms"]), milliseconds(row["end_ms"])
		if start < 0 || end <= start || strings.TrimSpace(text) == "" || duration > 0 && end > duration+100 {
			flush()
			continue
		}
		pieces, err := segmentation.SplitCue(map[string]any{"source_text": text, "word_timings": row["word_timings"], "start_ms": start, "end_ms": end}, 30, 200)
		if err != nil {
			flush()
			continue
		}
		for _, piece := range pieces {
			part, _ := piece["source_text"].(string)
			part = strings.TrimSpace(part)
			from, to := milliseconds(piece["start_ms"]), milliseconds(piece["end_ms"])
			if duration > 0 {
				to = min(duration, to)
			}
			if from < 0 || to <= from || part == "" || to-from > MaxMS {
				flush()
				continue
			}
			if line.Hint != "" && (speaker != line.Speaker || from < line.End || from-line.End > MaxGapMS || to-line.Start > MaxMS) {
				flush()
			}
			if line.Hint == "" {
				line = Sample{Start: from, End: to, Speaker: speaker, Hint: part}
			} else {
				line.Hint = join(line.Hint, part)
				line.End = to
			}
			if finished(part) {
				flush()
			}
		}
	}
	flush()
	return samples
}
