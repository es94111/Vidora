package speech

import (
	"math"
	"strings"
	"testing"
)

// spoken is a recording with speech in the given spans and a quiet room.
func spoken(seconds float64, voice ...Range) *Loudness {
	levels := make([]float64, int(seconds/levelFrameSeconds))
	for i := range levels {
		levels[i] = -62 + 1.5*math.Sin(float64(i))
	}
	for _, span := range voice {
		for i := int(span.Start / levelFrameSeconds); i < int(span.End/levelFrameSeconds); i++ {
			if i%7 != 0 {
				levels[i] = -24
			}
		}
	}
	return NewLoudness(levels)
}

// answers replies to the requests in turn, and has nothing more to say then.
func answers(asked *[]Range, replies ...[]any) func([]Range) [][]any {
	return func(spans []Range) [][]any {
		*asked = append(*asked, spans...)
		found := make([][]any, len(spans))
		replies = replies[copy(found, replies):]
		return found
	}
}

func TestRepairRestoresAPassageTheRecogniserSkipped(t *testing.T) {
	sound := spoken(60, Range{2, 10}, Range{12, 15}, Range{16, 24}, Range{30, 38})
	transcript := []any{say(2, 10, "", "That second question saved us more than any tool."), say(30, 38, "", "Thank you for staying until the end.")}
	var asked []Range
	first := []any{say(8, 10, "", "than any tool."), say(12, 15, "", "Before you add a service, ask who."), say(16, 24, "", "Before you turn it off, ask who is still listening.")}
	second := []any{say(12, 15, "", "Before you add a service, ask who."), say(16, 24, "", "Before you turn it off ask who's still listening."), say(30, 31, "", "Thank you")}
	got, report := Repair(sound, transcript, nil, answers(&asked, first, second))
	if want := "That second question saved us more than any tool. | Before you add a service, ask who. | Before you turn it off, ask who is still listening. | Thank you for staying until the end."; texts(got) != want {
		t.Errorf("got %q", texts(got))
	}
	if len(report.Restored) != 1 || len(report.Open) != 0 || len(asked) != 2 || asked[0] == asked[1] {
		t.Errorf("report = %+v, asked %v", report, asked)
	}
	assertOrdered(t, got)
}

func TestRepairOpensAPhraseThatRunsAcrossThePassage(t *testing.T) {
	sound := spoken(40, Range{2, 6}, Range{8, 14}, Range{16, 20})
	whole := say(2, 20, "", "We drew the map and nobody could explain it.")
	words := whole["word_timings"].([]any)
	for i, word := range words {
		// Five words before the passage, four after it; the fifth is stretched.
		start := 2000 + i*800
		if i >= 5 {
			start = 16000 + (i-5)*900
		}
		word.(map[string]any)["start_ms"], word.(map[string]any)["end_ms"] = start, start+700
	}
	words[4].(map[string]any)["end_ms"] = 15900
	middle := []any{say(8, 14, "", "It had forty boxes and two hundred arrows.")}
	var asked []Range
	got, _ := Repair(sound, []any{whole}, nil, answers(&asked, middle, middle))
	if want := "We drew the map and | It had forty boxes and two hundred arrows. | nobody could explain it."; texts(got) != want {
		t.Errorf("got %q", texts(got))
	}
	assertOrdered(t, got)
}

func TestRepairLeavesTheTranscriptAloneWithoutProof(t *testing.T) {
	sound := spoken(60, Range{2, 10}, Range{14, 22})
	transcript := []any{say(2, 10, "", "This part was written down.")}
	for name, replies := range map[string][][]any{
		"no answer":             {nil, nil},
		"only one hearing":      {{say(14, 22, "", "Here is what he said next")}, nil},
		"two different answers": {{say(14, 22, "", "Here is what he said next")}, {say(14, 22, "", "Nobody can tell from this noise")}},
		"music":                 {{say(14, 22, "", "字幕由志工提供請訂閱")}, {say(14, 22, "", "字幕由志工提供請訂閱")}},
		"a single word":         {{say(14, 22, "", "Oh")}, {say(14, 22, "", "Oh")}},
	} {
		var asked []Range
		got, report := Repair(sound, transcript, nil, answers(&asked, replies...))
		if texts(got) != "This part was written down." || len(report.Open) != 1 || len(report.Restored) != 0 {
			t.Errorf("%s: %q, %+v", name, texts(got), report)
		}
	}
}

func TestRepairDoesNotRepeatWordsAtTheEdges(t *testing.T) {
	sound := spoken(60, Range{2, 22})
	transcript := []any{say(2, 9, "", "We removed the old cache in January"), say(17, 22, "", "and the whole company noticed.")}
	// Both hearings begin and end with words that are there already.
	reply := []any{say(8, 18, "", "January and then we removed the queue that nobody was reading and")}
	var asked []Range
	got, _ := Repair(sound, transcript, nil, answers(&asked, reply, reply))
	if joined := texts(got); strings.Count(joined, "January") != 1 || !strings.Contains(joined, "then we removed the queue that nobody was reading") || strings.Contains(joined, "reading and") {
		t.Errorf("got %q", joined)
	}
	assertOrdered(t, got)
}

func TestRepairRemovesWordsNobodySaid(t *testing.T) {
	sound := spoken(60, Range{2, 10}, Range{30, 38})
	transcript := []any{say(2, 10, "", "謝謝大家留到最後。"), say(20, 21, "", "謝謝觀看"), say(30, 38, "", "再見。")}
	got, report := Repair(sound, transcript, nil, nil)
	if texts(got) != "謝謝大家留到最後。 | 再見。" || report.Invented != 1 {
		t.Errorf("got %q, %+v", texts(got), report)
	}
	// In a hall as loud as its speaker silence cannot be told, so nothing goes.
	loud := NewLoudness(room(60, -20, -24))
	if got, report := Repair(loud, transcript, nil, nil); len(got) != 3 || report.Invented != 0 {
		t.Errorf("got %q, %+v", texts(got), report)
	}
}

// Each of these was written by Whisper in the evaluation recordings.
func TestRepairRemovesKnownInventions(t *testing.T) {
	loud := NewLoudness(room(60, -20, -24))
	transcript := []any{
		say(2, 6, "", "你只需要一個下午"), say(7, 9, "", "那一年我們省下百分之十八的成本"),
		say(9, 9.34, "", "你只需要一個下午"), say(12, 14, "", "我們也睡得安穩多了"),
		say(15, 18, "", "字幕要照顧看不清楚的人"), say(20, 21, "", "字幕by索兰娅"),
	}
	got, report := Repair(loud, transcript, nil, nil)
	if texts(got) != "你只需要一個下午 | 那一年我們省下百分之十八的成本 | 我們也睡得安穩多了 | 字幕要照顧看不清楚的人" || report.Invented != 2 {
		t.Errorf("got %q, %+v", texts(got), report)
	}
}

func TestRepairAsksAThirdTimeWhenTwoHearingsDiffer(t *testing.T) {
	sound := spoken(60, Range{2, 10}, Range{14, 22})
	transcript := []any{say(2, 10, "", "This part was written down.")}
	cut := []any{say(14, 16, "", "Here is what")}
	whole := []any{say(14, 22, "", "Here is what he said next to the whole room")}
	calls := 0
	got, report := Repair(sound, transcript, nil, func(spans []Range) [][]any {
		calls++
		if calls == 1 {
			return [][]any{whole, cut}
		}
		return [][]any{whole}
	})
	if calls != 2 || len(report.Restored) != 1 || texts(got) != "This part was written down. | Here is what he said next to the whole room" {
		t.Errorf("after %d calls got %q, %+v", calls, texts(got), report)
	}
}

func TestRepairListensToLongGapsInANoisyHall(t *testing.T) {
	loud := NewLoudness(room(60, -20, -24))
	transcript := []any{say(0, 20, "", "Everything up to here was written down."), say(24, 40, "", "This too, after a short breath.")}
	reply := []any{say(42, 58, "", "And the last part of the talk was lost.")}
	var asked []Range
	got, report := Repair(loud, transcript, nil, answers(&asked, reply, reply))
	if len(got) != 3 || len(report.Restored) != 1 || report.Restored[0].Start < 38 {
		t.Errorf("got %q, %+v", texts(got), report)
	}
}

func TestTightenPlacesATextWithoutTimes(t *testing.T) {
	sound := spoken(30, Range{4, 9}, Range{11, 14})
	segments := []any{plain(0, 20, "Everything in one piece.")}
	tighten(sound, Range{0, 20}, segments)
	if p, _ := pieceOf(segments[0]); p.start < 3900 || p.start > 4100 || p.end < 13900 || p.end > 14100 {
		t.Errorf("placed at %d–%d", p.start, p.end)
	}
}

func TestRepairBoundsTheExtraAudio(t *testing.T) {
	voice := []Range{}
	for at := 0.0; at < 600; at += 10 {
		voice = append(voice, Range{at, at + 6})
	}
	sound := spoken(600, voice...)
	var asked []Range
	_, report := Repair(sound, []any{say(0, 5, "", "Only this was written.")}, nil, answers(&asked))
	if sent := total(asked); sent > 0.2*600+1 {
		t.Errorf("sent %.0f s again for a 600 s recording", sent)
	}
	if len(report.Open) == 0 {
		t.Error("passages that were not heard again have to be reported")
	}
}
