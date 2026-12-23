package speech

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// service is a recogniser that hears one numbered word for every second of a
// recording. answer sees the seconds of a request and may change the reply.
type service struct {
	mu     sync.Mutex
	asked  []Range
	answer func(request int, span Range, words []any) (any, error)
}

func (s *service) transcribe(t *testing.T, sound *Loudness, timed bool, options TranscribeOptions) ([]any, error) {
	t.Helper()
	spans := sync.Map{}
	segments, _, err := TranscribeVideo(TranscribeDeps{
		Duration: func() (float64, error) { return sound.Duration(), nil },
		Plan: func(float64) (Plan, error) {
			return Plan{Clips: PlanClips(sound, MaxClipSeconds, timed), Loudness: sound, Timed: timed}, nil
		},
		Extract: func(index int, start, end float64) (string, error) {
			path := fmt.Sprintf("%d-%.3f", index, start)
			spans.Store(path, Range{start, end})
			return path, nil
		},
		Transcribe: func(path, _ string) (any, error) {
			value, _ := spans.Load(path)
			span := value.(Range)
			s.mu.Lock()
			defer s.mu.Unlock()
			words := []any{}
			for at := int(span.Start + 0.99); float64(at)+0.8 <= span.End; at++ {
				if len(sound.above(float64(at)+0.1, float64(at)+0.7, spokenMarginDB, 0.2, 0.3)) > 0 {
					words = append(words, map[string]any{"text": fmt.Sprintf("w%d", at), "start": float64(at) - span.Start, "end": float64(at) + 0.8 - span.Start})
				}
			}
			s.asked = append(s.asked, span)
			return s.answer(len(s.asked), span, words)
		},
		Getenv: func(name string) string { return map[string]string{ClipWorkersEnv: "1"}[name] },
		Sleep:  func(time.Duration) {},
	}, options)
	return segments, err
}

func timedReply(words []any) any { return map[string]any{"segments": words} }

func textReply(words []any) any {
	parts := []string{}
	for _, word := range words {
		parts = append(parts, word.(map[string]any)["text"].(string))
	}
	return map[string]any{"text": strings.Join(parts, " ")}
}

// assertWords checks that every spoken second was written once, near its time.
func assertWords(t *testing.T, segments []any, sound *Loudness, near float64) {
	t.Helper()
	written := map[string]float64{}
	for _, item := range segments {
		p, _ := pieceOf(item)
		for _, u := range unitsOf([]piece{p}, func(r rune) rune { return r }) {
			if _, twice := written[u.key]; twice {
				t.Errorf("%s was written twice", u.key)
			}
			written[u.key] = u.at
		}
	}
	for at := 0; float64(at)+0.8 < sound.Duration(); at++ {
		if len(sound.above(float64(at)+0.1, float64(at)+0.7, spokenMarginDB, 0.2, 0.3)) == 0 {
			continue
		}
		if when, ok := written[fmt.Sprintf("w%d", at)]; !ok {
			t.Errorf("w%d is missing", at)
		} else if when < float64(at)-near || when > float64(at)+0.8+near {
			t.Errorf("w%d is at %.1f s", at, when)
		}
	}
}

// Nobody has to speak in a clip, but where somebody does an empty answer is
// asked for once more before it is believed.
func TestAnEmptyAnswerIsAskedForOnceMore(t *testing.T) {
	sound := spoken(400, Range{2, 180}, Range{183, 398})
	s := &service{answer: func(request int, _ Range, words []any) (any, error) {
		if request == 1 {
			words = nil
		}
		return timedReply(words), nil
	}}
	retries := []string{}
	segments, err := s.transcribe(t, sound, true, TranscribeOptions{MaxRetries: 2,
		OnClipRetry: func(_ int, _, _ float64, _ int, failure error, _ time.Duration) {
			retries = append(retries, failure.Error())
		}})
	if err != nil || len(retries) != 1 || !strings.Contains(retries[0], "沒有回傳文字") {
		t.Fatalf("err = %v, retries = %q", err, retries)
	}
	assertWords(t, segments, sound, 0.5)

	// A service that never has an answer does not fail the job either.
	s = &service{answer: func(int, Range, []any) (any, error) { return timedReply(nil), nil }}
	segments, err = s.transcribe(t, sound, true, TranscribeOptions{MaxRetries: 2})
	if err != nil || len(segments) != 0 {
		t.Errorf("segments = %v, err = %v", segments, err)
	}
}

// A service nobody knew to be without times is asked again in smaller parts,
// and from then on in smaller parts only.
func TestAnswersWithoutTimesAreCutAtPauses(t *testing.T) {
	voice := []Range{}
	for at := 2.0; at < 870; at += 22 {
		voice = append(voice, Range{at, at + 20})
	}
	sound := spoken(900, voice...)
	s := &service{answer: func(_ int, _ Range, words []any) (any, error) { return textReply(words), nil }}
	segments, err := s.transcribe(t, sound, true, TranscribeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertWords(t, segments, sound, 1.5)
	long := 0
	for _, span := range s.asked {
		if span.End-span.Start > 60 {
			long++
		}
	}
	if long != 1 {
		t.Errorf("%d long requests although the first showed that the service has no times", long)
	}

	// A backup without times that answers once leaves the main service alone.
	s = &service{answer: func(request int, _ Range, words []any) (any, error) {
		if request == 1 {
			return textReply(words), nil
		}
		return timedReply(words), nil
	}}
	if segments, err = s.transcribe(t, sound, true, TranscribeOptions{}); err != nil {
		t.Fatal(err)
	}
	assertWords(t, segments, sound, 1)
	if last := s.asked[len(s.asked)-1]; last.End-last.Start < 60 {
		t.Errorf("the last request was cut to %.0f s", last.End-last.Start)
	}

	// Its words are right even if the smaller requests fail.
	s = &service{answer: func(request int, _ Range, words []any) (any, error) {
		if request > 1 {
			return nil, errors.New("overloaded")
		}
		return textReply(words), nil
	}}
	short := spoken(200, Range{2, 90}, Range{93, 190})
	if segments, err = s.transcribe(t, short, true, TranscribeOptions{}); err != nil || len(segments) != 1 {
		t.Errorf("segments = %v, err = %v", segments, err)
	}
}

// The transcript is complete when the second listen begins, so a service that
// refuses then is not asked for every passage.
func TestTheSecondListenStopsWhenTheServiceRefuses(t *testing.T) {
	sound := spoken(200, Range{2, 198})
	s := &service{}
	s.answer = func(request int, _ Range, words []any) (any, error) {
		if request > 1 {
			return nil, errors.New("too many requests")
		}
		kept := []any{}
		for i, word := range words {
			if i%20 < 10 {
				kept = append(kept, word)
			}
		}
		return timedReply(kept), nil
	}
	report := RepairReport{}
	segments, err := s.transcribe(t, sound, true, TranscribeOptions{OnRepair: func(found RepairReport) { report = found }})
	if err != nil || len(segments) == 0 {
		t.Fatalf("segments = %d, err = %v", len(segments), err)
	}
	if len(s.asked) != 3 || len(report.Open) < 9 {
		t.Errorf("%d requests, %d open passages", len(s.asked), len(report.Open))
	}
}

// Without times nobody can tell which words of a second answer are the missing
// ones, so the passage is only reported.
func TestNoSecondListenWithoutTimes(t *testing.T) {
	sound := spoken(60, Range{2, 12}, Range{20, 30}, Range{40, 50})
	s := &service{answer: func(_ int, span Range, words []any) (any, error) {
		if span.Start < 25 && span.End > 25 {
			words = nil
		}
		return textReply(words), nil
	}}
	report := RepairReport{}
	_, err := s.transcribe(t, sound, false, TranscribeOptions{MaxRetries: 2, OnRepair: func(found RepairReport) { report = found }})
	if err != nil || len(s.asked) != 4 || len(report.Open) != 1 {
		t.Errorf("err = %v, %d requests, report %+v", err, len(s.asked), report)
	}
}

// Some services answer a whole request with a single phrase, however long it is,
// and time only its words. Joined at every cut, such phrases ran through the
// entire recording.
func TestOnePhraseForAWholeRequestIsOpened(t *testing.T) {
	sound := spoken(3000, Range{0, 1800}, Range{1812, 3000})
	for _, c := range []struct {
		name    string
		stop    int // a full stop after every so many words
		longest float64
	}{{"sentences", 9, 9}, {"no punctuation", 0, 2 * untimedSeconds}} {
		s := &service{answer: func(_ int, _ Range, words []any) (any, error) {
			text := []string{}
			for _, item := range words {
				word := item.(map[string]any)
				if at := 0; c.stop > 0 {
					if _, err := fmt.Sscanf(word["text"].(string), "w%d", &at); err == nil && at%c.stop == 0 {
						word["text"] = word["text"].(string) + "."
					}
				}
				text = append(text, word["text"].(string))
			}
			first, last := words[0].(map[string]any), words[len(words)-1].(map[string]any)
			return map[string]any{"segments": []any{map[string]any{"start": first["start"], "end": last["end"], "text": strings.Join(text, " "), "words": words}}}, nil
		}}
		segments, err := s.transcribe(t, sound, true, TranscribeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		assertWords(t, segments, sound, 0.5)
		assertOrdered(t, segments)
		for _, item := range segments {
			p, _ := pieceOf(item)
			if seconds := float64(p.end-p.start) / 1000; seconds > c.longest {
				t.Errorf("%s: one phrase lasts %.0f s with %d words", c.name, seconds, len(p.words))
			}
			if p.start < 1_800_000 && p.end > 1_812_000 {
				t.Errorf("%s: a phrase runs across the pause: %d–%d ms", c.name, p.start, p.end)
			}
			if last := p.words[len(p.words)-1]; p.end != last.end {
				t.Errorf("%s: the phrase at %d ms ends %d ms after its last word", c.name, p.start, p.end-last.end)
			}
			if c.stop > 0 && strings.Contains(strings.TrimSuffix(p.text, "."), ".") {
				t.Errorf("two sentences in one phrase: %q", p.text)
			}
		}
	}
}
