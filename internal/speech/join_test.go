package speech

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"
)

// say builds one phrase with evenly spaced word times.
func say(start, end float64, speaker, text string) map[string]any {
	units := spans(text, func(r rune) rune { return r })
	words := []any{}
	step := (end - start) / float64(max(len(units), 1))
	for i, u := range units {
		words = append(words, map[string]any{"text": text[u.from:u.to],
			"start_ms": int((start + step*float64(i)) * 1000), "end_ms": int((start + step*(float64(i)+0.9)) * 1000)})
	}
	segment := map[string]any{"start_ms": int(start * 1000), "end_ms": int(end * 1000), "source_text": text, "translated_text": "", "word_timings": words}
	if speaker != "" {
		segment["speaker"] = speaker
	}
	return segment
}

func plain(start, end float64, text string) map[string]any {
	segment := say(start, end, "", text)
	delete(segment, "word_timings")
	return segment
}

func texts(segments []any) string {
	lines := []string{}
	for _, item := range segments {
		lines = append(lines, item.(map[string]any)["source_text"].(string))
	}
	return strings.Join(lines, " | ")
}

// twoClips answer for 0–100 and 100–200 s and share 95–105 s.
var twoClips = []Clip{{Range{0, 100}, Range{0, 105}}, {Range{100, 200}, Range{95, 200}}}

func joinTwo(a, b []any) (string, JoinResult, []any) {
	result := JoinApart
	joined := JoinClips(twoClips, [][]any{a, b}, nil, func(_ float64, r JoinResult) { result = r })
	return texts(joined), result, joined
}

func TestJoinClips(t *testing.T) {
	for name, c := range map[string]struct {
		a, b   []any
		want   string
		result JoinResult
	}{
		"the word at the end of the first request is damaged": {
			a:    []any{say(90, 105, "", "He said no, I rest between the no")},
			b:    []any{say(96, 110, "", "I rest between the notes. And for me that was new.")},
			want: "He said no, I rest between the notes. And for me that was new.", result: JoinMatched,
		},
		"the word at the start of the second request is damaged": {
			a:    []any{say(92.5, 98.1, "", "We have a data migration problem here")},
			b:    []any{say(95, 105.4, "", "ta migration problem here, and it will not go away.")},
			want: "We have a data migration problem here, and it will not go away.", result: JoinMatched,
		},
		"one side misses a word": {
			a:    []any{say(97, 100.2, "", "the software is getting more features and options")},
			b:    []any{say(97, 101.4, "", "the software is getting more and options at the same time")},
			want: "the software is getting more features and options at the same time", result: JoinMatched,
		},
		"Chinese": {
			a:    []any{say(94, 105, "", "我們先把資料切成訓練集和測")},
			b:    []any{say(95, 109, "", "先把資料切成訓練集和測試集，比例是八比二。")},
			want: "我們先把資料切成訓練集和測試集，比例是八比二。", result: JoinMatched,
		},
		"nothing was said around the cut": {
			a:    []any{say(80, 90, "", "That was the first part.")},
			b:    []any{say(110, 120, "", "This is the second part.")},
			want: "That was the first part. | This is the second part.", result: JoinApart,
		},
		"only the second request heard the quiet words": {
			a:    []any{say(80, 90, "", "That was the first part.")},
			b:    []any{say(96, 99, "", "or was it"), say(110, 120, "", "This is the second part.")},
			want: "That was the first part. | or was it | This is the second part.", result: JoinApart,
		},
		"the two sides heard different things": {
			a:    []any{say(94, 104, "", "alpha beta gamma delta epsilon zeta")},
			b:    []any{say(96, 106, "", "one two three four five six")},
			want: "alpha beta gamma delta | three four five six", result: JoinByTime,
		},
		"no times and nothing in common keeps both": {
			a:    []any{plain(0, 105, strings.Repeat("alpha beta gamma delta ", 40))},
			b:    []any{plain(95, 200, strings.Repeat("one two three four ", 40))},
			want: strings.TrimSpace(strings.Repeat("alpha beta gamma delta ", 40)) + " | " + strings.TrimSpace(strings.Repeat("one two three four ", 40)), result: JoinUncertain,
		},
		"a sentence said twice stays twice": {
			a:    []any{say(88, 95, "", "Location is what matters."), say(96, 104.5, "", "I will say it again, location is what matters.")},
			b:    []any{say(95.5, 104.5, "", "I will say it again, location is what matters."), say(106, 112, "", "Location is what matters most.")},
			want: "Location is what matters. | I will say it again, location is what matters. | Location is what matters most.", result: JoinMatched,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, result, joined := joinTwo(c.a, c.b)
			if got != c.want || result != c.result {
				t.Errorf("got  %q (%s)\nwant %q (%s)", got, result, c.want, c.result)
			}
			assertOrdered(t, joined)
		})
	}
}

func assertOrdered(t *testing.T, segments []any) {
	t.Helper()
	at := 0
	for i, item := range segments {
		segment := item.(map[string]any)
		start, end := segment["start_ms"].(int), segment["end_ms"].(int)
		if start < at || end <= start {
			t.Errorf("segment %d runs %d–%d after %d: %v", i, start, end, at, segment["source_text"])
		}
		at = end
		last := start
		words, _ := segment["word_timings"].([]any)
		for _, value := range words {
			word := value.(map[string]any)
			if word["start_ms"].(int) < last || word["end_ms"].(int) > end {
				t.Errorf("word %v is outside its phrase %d–%d or out of order", word, start, end)
			}
			last = word["start_ms"].(int)
		}
	}
}

// Whisper services without word times still say when each phrase was spoken.
func TestJoinClipsWithPhraseTimesOnly(t *testing.T) {
	got, result, _ := joinTwo(
		[]any{plain(85, 94, "The map had forty boxes."), plain(94, 105, "Half of those arrows pointed at things we did not")},
		[]any{plain(95, 106, "of those arrows pointed at things we did not own."), plain(107, 112, "That is when I stopped.")})
	if want := "The map had forty boxes. | Half of those arrows pointed at things we did not own. | That is when I stopped."; got != want || result != JoinMatched {
		t.Errorf("got %q (%s)", got, result)
	}
}

func TestJoinClipsFoldsScripts(t *testing.T) {
	fold := func(r rune) rune {
		if r == '图' {
			return '圖'
		}
		return r
	}
	joined := JoinClips(twoClips, [][]any{{say(95, 104, "", "地圖上有四十個方塊")}, {say(95, 107, "", "地图上有四十個方塊，還有線。")}}, fold, nil)
	if got := texts(joined); got != "地圖上有四十個方塊，還有線。" {
		t.Errorf("got %q", got)
	}
}

func TestJoinClipsKeepsSpeakersApart(t *testing.T) {
	joined := JoinClips(twoClips, [][]any{
		{say(80, 90, "2", "Good morning everybody."), say(94, 104, "1", "I would like to start with the budget")},
		{say(95, 108, "1", "would like to start with the budget for next year."), say(110, 115, "2", "How much is left?"), say(116, 118, "3", "Not a lot.")},
	}, nil, nil)
	got := []string{}
	for _, item := range joined {
		got = append(got, fmt.Sprint(item.(map[string]any)["speaker"]))
	}
	if strings.Join(got, ",") != "2,1,2,3" {
		t.Errorf("speakers = %v", got)
	}
	// Here the next request calls the same person 2, so its 1 is somebody else.
	joined = JoinClips(twoClips, [][]any{
		{say(94, 104, "1", "I would like to start with the budget")},
		{say(95, 108, "2", "would like to start with the budget for next year."), say(110, 115, "1", "How much is left?")},
	}, nil, nil)
	if a, b := joined[0].(map[string]any)["speaker"], joined[1].(map[string]any)["speaker"]; a != "1" || b != "2" {
		t.Errorf("speakers = %v, %v", a, b)
	}
}

// Checkpoints come back from JSON with float64 numbers.
func TestJoinClipsAcceptsStoredNumbers(t *testing.T) {
	stored := map[string]any{"start_ms": 1000.0, "end_ms": 2000.0, "source_text": "Hello", "translated_text": "",
		"word_timings": []any{map[string]any{"text": "Hello", "start_ms": 1000.0, "end_ms": 1900.0}}}
	joined := JoinClips([]Clip{{Range{0, 10}, Range{0, 10}}}, [][]any{{stored}}, nil, nil)
	if segment := joined[0].(map[string]any); segment["end_ms"] != 2000 || len(segment["word_timings"].([]any)) != 1 {
		t.Errorf("segment = %v", segment)
	}
}

// heard is what one request makes of the truth: words are misheard, dropped or
// invented, more often near its edges, and its clock is slightly off.
func heard(random *rand.Rand, truth []string, rate, from, to, errors float64, chinese bool) []any {
	bias := random.NormFloat64() * 0.2
	segments, words := []any{}, []any{}
	text := ""
	flush := func() {
		if len(words) == 0 {
			return
		}
		first, last := words[0].(map[string]any), words[len(words)-1].(map[string]any)
		segments = append(segments, map[string]any{"start_ms": first["start_ms"], "end_ms": last["end_ms"], "source_text": strings.TrimSpace(text) + ".", "word_timings": words})
		words, text = []any{}, ""
	}
	last := 0
	for k, word := range truth {
		at := (float64(k) + 0.5) / rate
		if at < from || at > to {
			continue
		}
		p := errors
		if math.Min(at-from, to-at) < 1 {
			p = 0.3
		}
		if at-0.4/rate < from || at+0.4/rate > to {
			p = 1
		}
		switch x := random.Float64(); {
		case x < 0.6*p:
			word = "x" + fmt.Sprint(random.Intn(9999))
		case x < 0.85*p:
			continue
		}
		start := max(last, int((at-0.4/rate+bias+random.NormFloat64()*0.1)*1000))
		last = max(start+20, int((at+0.4/rate+bias)*1000))
		words = append(words, map[string]any{"text": word, "start_ms": start, "end_ms": last})
		if !chinese {
			text += " "
		}
		text += word
		if len(words) >= 9 && random.Intn(4) == 0 {
			flush()
		}
	}
	flush()
	return segments
}

// Every word both requests recognised has to appear in the result exactly once.
func TestJoinClipsNeitherLosesNorRepeatsWords(t *testing.T) {
	english := strings.Fields("so the first thing we did was write down what every request actually touched and it took us three weeks to draw that map of the whole system because nobody had ever asked who would miss the old service when we turned it off")
	hanzi := strings.Split("我們決定每個月拿掉一個相依的服務結果全公司都發現了系統停下來那天你會學到很多東西關掉之前先問還有誰在聽最後把答案寫在接手的人找得到的地方", "")
	for _, c := range []struct {
		name       string
		vocabulary []string
		rate       float64
		chinese    bool
	}{{"English", english, 2.6, false}, {"Chinese", hanzi, 4.5, true}} {
		random := rand.New(rand.NewSource(11))
		const joins = 600
		broken, byTime := 0, 0
		for range joins {
			truth := make([]string, int(60*c.rate))
			for i := range truth {
				truth[i] = c.vocabulary[random.Intn(len(c.vocabulary))]
			}
			cut := 28 + 4*random.Float64()
			clips := []Clip{{Range{0, cut}, Range{0, cut + 5}}, {Range{cut, 60}, Range{cut - 5, 60}}}
			a, b := heard(random, truth, c.rate, 0, cut+5, 0.05, c.chinese), heard(random, truth, c.rate, cut-5, 60, 0.05, c.chinese)
			result := JoinApart
			joined := JoinClips(clips, [][]any{a, b}, nil, func(_ float64, r JoinResult) { result = r })
			assertOrdered(t, joined)
			if result != JoinMatched {
				byTime++
			}
			count := 0
			for _, item := range joined {
				count += len(spans(item.(map[string]any)["source_text"].(string), func(r rune) rune { return r }))
			}
			if expected := len(truth); math.Abs(float64(count-expected)) > 0.075*float64(expected) {
				broken++
			}
		}
		if broken > joins/200 || byTime > joins/50 {
			t.Errorf("%s: %d of %d joins lost or repeated words, %d found no common word", c.name, broken, joins, byTime)
		}
	}
}

// A backup service may answer one request without saying when. That must neither
// spoil the joins after it nor hide when the other words were said.
func TestJoinClipsWithOneAnswerWithoutTimes(t *testing.T) {
	clips := []Clip{{Range{0, 100}, Range{0, 105}}, {Range{100, 200}, Range{95, 205}}, {Range{200, 300}, Range{195, 305}}, {Range{300, 400}, Range{295, 400}}}
	results := []JoinResult{}
	joined := JoinClips(clips, [][]any{
		{say(80, 94, "", "This is how we began."), say(96, 105, "", "Every morning we drew the map of")},
		{plain(95, 205, "Every morning we drew the map of the whole system and then we asked who could explain it to")},
		{say(196, 205, "", "asked who could explain it to"), say(250, 256, "", "Nobody could."), say(296, 305, "", "So we started again with an")},
		{say(295.5, 310, "", "So we started again with an empty page.")},
	}, nil, func(_ float64, result JoinResult) { results = append(results, result) })
	want := "This is how we began. | Every morning we drew the map of | the whole system and then we | asked who could explain it to | Nobody could. | So we started again with an empty page."
	if got := strings.Join(strings.Fields(strings.ReplaceAll(texts(joined), "|", "")), " "); got != strings.Join(strings.Fields(strings.ReplaceAll(want, "|", "")), " ") {
		t.Errorf("got %q, %v", texts(joined), results)
	}
	if results[len(results)-1] != JoinMatched {
		t.Errorf("joins = %v", results)
	}
	first, _ := pieceOf(joined[1])
	if len(first.words) == 0 || first.end > 106_000 {
		t.Errorf("the phrase with times became %d–%d ms with %d timed words", first.start, first.end, len(first.words))
	}
}

func TestJoinClipsMatchesTextInATalkWithLongPauses(t *testing.T) {
	// Forty words in a hundred seconds, but the shared ten seconds hold twenty.
	shared := "we asked all of them to write down what they knew and none of the answers were the same as before"
	got, result, _ := joinTwo(
		[]any{plain(0, 105, "It took a year. Then "+shared)},
		[]any{plain(95, 200, shared+" so we threw the whole list away.")})
	if want := "It took a year. Then " + shared + " so we threw the whole list away."; result != JoinMatched || strings.ReplaceAll(got, " | ", " ") != want {
		t.Errorf("%s: %q", result, got)
	}
}

func TestJoinClipsLetsPeopleTalkAtTheSameTime(t *testing.T) {
	joined := JoinClips(twoClips[:1], [][]any{{
		say(2, 20, "1", "So the plan is to move the whole team before the end of the month."),
		say(6, 7.5, "2", "Which building do you mean?"),
		say(20.5, 24, "1", "That is still open."),
	}}, nil, nil)
	if p, _ := pieceOf(joined[1]); p.start != 6000 || p.end != 7500 {
		t.Errorf("the question in between was moved to %d–%d ms", p.start, p.end)
	}
}

func TestJoinClipsKeepsLetteredSpeakersApart(t *testing.T) {
	joined := JoinClips(twoClips, [][]any{
		{say(94, 104, "A", "I would like to start with the budget")},
		{say(95, 108, "B", "would like to start with the budget for next year."), say(110, 115, "A", "How much is left?")},
	}, nil, nil)
	if a, b := joined[0].(map[string]any)["speaker"], joined[1].(map[string]any)["speaker"]; a != "A" || b == "A" {
		t.Errorf("speakers = %v, %v", a, b)
	}
}

// A long phrase is opened by its own word times. Some words are written another
// way than they are timed, and there may be nothing to say after the last stop.
func TestOpenedKeepsEveryWordAtItsTime(t *testing.T) {
	text, words := "", []spokenWord{}
	for i := range 120 {
		shown, timed := fmt.Sprintf("w%d", i), fmt.Sprintf("w%d", i)
		if i%8 == 3 {
			shown, timed = fmt.Sprint(i), "number"
		}
		if i%6 == 5 {
			shown += "."
		}
		text += shown + " "
		at := i * 1000
		if i >= 60 {
			at += 20_000 // a long pause in the middle
		}
		words = append(words, spokenWord{timed, at, at + 800})
	}
	parts := opened(piece{start: 0, end: 139_800, text: strings.TrimSpace(text) + " …”", words: words})
	if len(parts) != 20 {
		t.Fatalf("%d parts", len(parts))
	}
	said := 0
	for i, p := range parts {
		first := i * 6000
		if i >= 10 {
			first += 20_000
		}
		if p.start != first || p.end != first+5800 || len(p.words) != 6 {
			t.Errorf("sentence %d %q runs %d–%d with %d words, want %d–%d with 6", i, p.text, p.start, p.end, len(p.words), first, first+5800)
		}
		said += len(p.words)
	}
	if said != len(words) {
		t.Errorf("%d of %d words left", said, len(words))
	}

	// Without a full stop, or with nothing but one at the very end.
	for _, tail := range []string{"", ".", ". )", "。」 ♪"} {
		plain := strings.TrimSpace(strings.ReplaceAll(text, ".", "")) + tail
		parts := opened(piece{start: 0, end: 139_800, text: plain, words: words})
		said = 0
		for _, p := range parts {
			said += len(p.words)
			if p.end-p.start > untimedSeconds*1000 {
				t.Errorf("%q: a part of %d ms", tail, p.end-p.start)
			}
		}
		if got := strings.Join(strings.Fields(texts(segmentsOf(parts))), " "); said != len(words) || strings.Join(strings.Fields(strings.ReplaceAll(got, " | ", " ")), " ") != strings.Join(strings.Fields(plain), " ") {
			t.Errorf("%q: %d of %d words left, or the text changed", tail, said, len(words))
		}
	}
}
