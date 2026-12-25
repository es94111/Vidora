package proofread

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// reading is what one request asked the reader to go through.
type reading struct {
	round int
	cues  []int64
}

// readings lists the cues every reading request covered, per round.
func (m *model) readings(tools *Tools) *[]reading {
	list, complete := &[]reading{}, tools.Complete
	tools.Complete = func(messages []ai.Message, jsonMode bool) (string, error) {
		if messages[0].Content == readSystem {
			next := reading{round: m.round}
			for line := range strings.Lines(messages[1].Content.(string)) {
				row := promptLine{}
				if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &row) == nil && row.ID != 0 {
					next.cues = append(next.cues, row.ID)
				}
			}
			*list = append(*list, next)
		}
		return complete(messages, jsonMode)
	}
	return list
}

func numbered(count int, special map[int]string) []Cue {
	texts := []string{}
	for i := range count {
		text, ok := special[i+1]
		if !ok {
			text = fmt.Sprintf("這是第%d段沒有問題的話。", i+1)
		}
		texts = append(texts, text)
	}
	return cuesOf(texts...)
}

func TestLaterRoundsReadOnlyWhereSomethingChanged(t *testing.T) {
	// One mistake is noticed in the second reading, its neighbour only then.
	m := &model{t: t, picks: prefers("過度", "雜訊"), reads: func(round int, text, _ string) string {
		switch {
		case round == 2:
			return replaces("過渡", "過度")(round, text, "")
		case round > 2:
			return replaces("雜訓", "雜訊")(round, text, "")
		}
		return ""
	}}
	tools := m.tools()
	seen := m.readings(&tools)
	result := mustRun(t, numbered(150, map[int]string{50: "這就是過渡擬合。", 51: "模型把雜訓記住了。"}), Options{Rounds: 7}, tools)
	if result.Texts[50] == "" || result.Texts[51] == "" || result.Stopped != StoppedClean {
		t.Fatalf("texts %v, stopped %q", result.Texts, result.Stopped)
	}
	covered := map[int][]int64{}
	for _, item := range *seen {
		covered[item.round] = append(covered[item.round], item.cues...)
	}
	if len(covered[1]) != 150 || len(covered[2]) != 150 {
		t.Fatalf("the first rounds read %d and %d of 150 cues", len(covered[1]), len(covered[2]))
	}
	if !reflect.DeepEqual(covered[3], []int64{49, 50, 51}) || !reflect.DeepEqual(covered[4], []int64{50, 51, 52}) || len(covered) != 4 {
		t.Fatalf("later rounds read %v and %v in %d rounds", covered[3], covered[4], len(covered))
	}
}

func TestWholeTranscriptIsReadAgainWhileThatPays(t *testing.T) {
	// Every reading notices one more mistake, somewhere else, until none is left.
	wrong := map[int]string{5: "過渡擬合很常見。", 10: "模型把雜訓記住了。", 15: "它背下了歸律。"}
	m := &model{t: t, picks: prefers("過度", "雜訊", "規律"), reads: func(round int, text, _ string) string {
		for i, pair := range [][2]string{{"過渡擬合", "過度擬合"}, {"雜訓", "雜訊"}, {"歸律", "規律"}} {
			if round > i && strings.Contains(text, pair[0]) {
				return strings.Replace(text, pair[0], pair[1], 1)
			}
		}
		return ""
	}}
	for cues, rounds := range map[int]int{20: 4, 60: 3} {
		// One repair in 20 cues is worth another reading, one in 60 is not.
		result := mustRun(t, numbered(cues, wrong), Options{Rounds: 7}, m.tools())
		if len(result.Rounds) != rounds || len(result.Changes) != rounds-1 || result.Stopped != StoppedClean {
			t.Errorf("%d cues: %d rounds, changes %+v", cues, len(result.Rounds), result.Changes)
		}
	}
}

func TestOneLeanReadingDoesNotEndAPoorTranscript(t *testing.T) {
	// Three mistakes show at once, one in the second reading, one in the third.
	slips := []struct {
		wrong, right, line string
		round              int
	}{
		{"過渡擬合", "過度擬合", "過渡擬合很常見。", 1}, {"雜訓", "雜訊", "模型把雜訓記住了。", 1}, {"歸律", "規律", "它背下了歸律。", 1},
		{"參術", "參數", "參術太多。", 2}, {"準確綠", "準確率", "準確綠下降了。", 3},
	}
	wrong := map[int]string{}
	for i, slip := range slips {
		wrong[5+10*i] = slip.line
	}
	m := &model{t: t, picks: prefers("過度", "雜訊", "規律", "參數", "準確率"), reads: func(round int, text, _ string) string {
		for _, slip := range slips {
			if round >= slip.round && strings.Contains(text, slip.wrong) {
				return strings.Replace(text, slip.wrong, slip.right, 1)
			}
		}
		return ""
	}}
	result := mustRun(t, numbered(60, wrong), Options{Rounds: 7}, m.tools())
	if len(result.Changes) != len(slips) || len(result.Rounds) != 4 || result.Stopped != StoppedClean {
		t.Errorf("%d rounds, changes %+v", len(result.Rounds), result.Changes)
	}
}

func TestARepairIsNotRepeatedInsideOtherWords(t *testing.T) {
	m := &model{t: t, picks: prefers("their"), reads: func(_ int, text, _ string) string {
		if strings.HasPrefix(text, "It ") {
			return strings.Replace(text, "there", "their", 1)
		}
		return ""
	}}
	result := mustRun(t, cuesOf("It is there model.", "And therefore there model wins."), Options{Rounds: 7}, m.tools())
	if got := result.Texts[2]; got != "And therefore their model wins." {
		t.Fatalf("the second cue reads %q", got)
	}
}

func TestOneReaderRepeatingItselfIsNotEvidence(t *testing.T) {
	// The reader stumbles over the same words every time, and the judge cannot
	// decide. Another cue keeps the run going.
	m := &model{t: t, reads: func(round int, text, _ string) string {
		if strings.Contains(text, "天氣") {
			return []string{"今天天汽很好。", "今天天棄很好。"}[min(round, 2)-1]
		}
		return strings.Replace(text, "論壇", "輪壇", 1)
	}, picks: func(a, b, _ string) string {
		if strings.Contains(a, "壇") {
			return "?"
		}
		return prefers("天棄", "天汽")(a, b, "")
	}}
	result := mustRun(t, cuesOf("今天天氣很好。", "可以在課程論壇發問。"), Options{Rounds: 7}, m.tools())
	if len(result.Doubts) != 0 || len(result.Minor) != 1 {
		t.Fatalf("doubts %+v, %+v settled", result.Doubts, result.Minor)
	}
}

func TestDoubtsAreKeptPerPhrase(t *testing.T) {
	m := &model{t: t, reads: replaces("論壇", "討論區", "作業", "功課"), picks: prefers("討論區", "功課")}
	result := mustRun(t, cuesOf("作業請在課程論壇繳交。", "謝謝大家。"), Options{Rounds: 7}, m.tools())
	quotes := []string{}
	for _, doubt := range result.Doubts {
		quotes = append(quotes, doubt.Quote+"→"+doubt.Suggestion)
	}
	if want := []string{"作業→功課請在課程論壇繳交。", "論壇→作業請在課程討論區繳交。"}; !reflect.DeepEqual(quotes, want) {
		t.Fatalf("doubts = %q", quotes)
	}
}

func TestTheSameQuestionIsAskedOnce(t *testing.T) {
	m := &model{t: t, reads: replaces("論壇", "討論區"), picks: prefers("討論區")}
	result := mustRun(t, cuesOf("可以在論壇發問。", "謝謝大家。", "論壇的網址在這裡。"), Options{Rounds: 7}, m.tools())
	if len(result.Doubts) != 1 || result.Doubts[0].Cue != 1 || !reflect.DeepEqual(result.Doubts[0].Also, []int64{3}) || result.Rounds[0].Doubts != 1 {
		t.Fatalf("doubts %+v, first round %+v", result.Doubts, result.Rounds[0])
	}
}

func TestMostUsefulQuestionsComeFirst(t *testing.T) {
	m := &model{t: t, reads: replaces("論壇", "討論區", "十四個", "四十個"), picks: prefers("討論區", "四十")}
	result := mustRun(t, cuesOf("可以在課程論壇發問。", "謝謝大家。", "一共有十四個人。"), Options{Rounds: 7}, m.tools())
	if len(result.Doubts) != 2 || result.Doubts[0].Cue != 3 {
		t.Fatalf("a number matters more than a word: %+v", result.Doubts)
	}
}

func TestRepairIsNotUndoneByContext(t *testing.T) {
	// The reader changes its mind in every round, and so does the judge.
	m := &model{t: t}
	m.reads = func(round int, text, _ string) string {
		if round%2 == 1 {
			return replaces("過渡", "過度")(round, text, "")
		}
		return replaces("過度", "過渡")(round, text, "")
	}
	m.picks = func(a, b, _ string) string {
		if m.round%2 == 1 {
			return prefers("過度")(a, b, "")
		}
		return prefers("過渡")(a, b, "")
	}
	result := mustRun(t, cuesOf(lecture...), Options{Rounds: 7}, m.tools())
	if result.Texts[2] != "這就是過度擬合的典型症狀。" || len(result.Changes) != 1 || len(result.Rounds) != 2 {
		t.Fatalf("texts %v, changes %+v, %d rounds", result.Texts, result.Changes, len(result.Rounds))
	}
	// The same recogniser repeating its first answer is no reason either; another
	// one is.
	for independent, want := range map[bool]map[int64]string{false: {1: "加上正則化就能避免。"}, true: {}} {
		listened := false
		swap := func(text string) string {
			if listened {
				return replaces("正則化", "政策化")(0, text, "")
			}
			return replaces("政策化", "正則化")(0, text, "")
		}
		m = &model{t: t, reads: func(_ int, text, _ string) string { return swap(text) },
			picks: func(a, b, _ string) string {
				if listened {
					return prefers("政策化")(a, b, "")
				}
				return prefers("正則化")(a, b, "")
			},
			doubts: func(text string) string {
				if strings.Contains(text, "避免") {
					return "避免"
				}
				return ""
			}}
		tools := m.listening("")
		tools.Independent = independent
		tools.Listen = func(Clip) (string, error) { listened = true; return "加上政策化就能避免,謝謝大家", nil }
		result = mustRun(t, cuesOf("加上政策化就能避免。", "謝謝大家。"), Options{Rounds: 7}, tools)
		if !listened || !reflect.DeepEqual(result.Texts, want) || len(result.Rounds) >= 7 {
			t.Errorf("independent %v: texts %v, changes %+v, %d rounds", independent, result.Texts, result.Changes, len(result.Rounds))
		}
	}
}

func TestRoundThatDidNotHelpIsTakenBack(t *testing.T) {
	// Two neighbours are repaired at once. Only the finished passage shows that
	// the first one had been right.
	m := &model{t: t, reads: func(round int, text, _ string) string {
		if round > 1 {
			return ""
		}
		return replaces("公式", "攻勢", "進宮", "進攻")(round, text, "")
	}}
	m.picks = func(a, b, _ string) string {
		if m.checking {
			return prefers("公式", "進攻")(a, b, "")
		}
		return prefers("攻勢", "進攻")(a, b, "")
	}
	result := mustRun(t, cuesOf("這個公式很有名。", "他們開始進宮了。"), Options{Rounds: 7}, m.tools())
	if !reflect.DeepEqual(result.Texts, map[int64]string{2: "他們開始進攻了。"}) || len(result.Changes) != 1 || result.Rounds[0].Fixed != 1 {
		t.Fatalf("texts %v, changes %+v, rounds %+v", result.Texts, result.Changes, result.Rounds)
	}
}

func TestDroppedWordDoesNotHideInARepair(t *testing.T) {
	m := &model{t: t, reads: replaces("GateHop並且", "GitHub並"), picks: prefers("GitHub")}
	result := mustRun(t, cuesOf("請上傳到GateHop並且附上說明。", "謝謝大家。"), Options{Rounds: 7}, m.tools())
	if got := result.Texts[1]; got != "請上傳到GitHub並且附上說明。" {
		t.Fatalf("cue 1 = %q", got)
	}
}

func TestQuestionIsNotAnsweredByAFragment(t *testing.T) {
	// The whole phrase made no sense. Trading two of its characters for others that
	// sound the same must not make the question disappear.
	m := &model{t: t}
	m.reads = func(round int, text, _ string) string {
		if round == 1 {
			return replaces("不在死", "現在會")(round, text, "")
		}
		return replaces("死被打案", "屎被打按")(round, text, "")
	}
	m.picks = prefers("現在會", "屎", "打按")
	result := mustRun(t, cuesOf("因為模型不在死被打案。", "謝謝大家。"), Options{Rounds: 7}, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 1 || result.Doubts[0].Quote != "不在死" {
		t.Fatalf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

func TestFragmentIsMeasuredInWords(t *testing.T) {
	r := &run{state: &State{Doubts: []Doubt{{Cue: 1, Quote: "blue notes on paper"}}}}
	c := compare("we rest between the blue notes on paper and then we play the last bar", "we rest between a blue nodes on paper and then we play the lost bar")
	got := []bool{}
	for _, h := range c.hunks {
		got = append(got, r.fragment(1, c, h))
	}
	if !reflect.DeepEqual(got, []bool{true, true, false}) {
		t.Fatalf("fragments = %v of %+v", got, c.hunks)
	}
	// A longer change that only reaches into the stretch answers nothing either.
	r.state.Doubts[0].Quote = "不在死"
	for after, want := range map[string]bool{"模型不在此被答案": true, "模型才不會背答案": false} {
		c := compare("模型不在死被打案", after)
		if got := r.fragment(1, c, c.hunks[0]); got != want {
			t.Errorf("%s: fragment %v, hunks %+v", after, got, c.hunks)
		}
	}
}

func TestEnglishIsNotReadForChineseHomophones(t *testing.T) {
	texts := []string{}
	for i := range 6 {
		texts = append(texts, fmt.Sprintf("This is sentence number %d of the talk.", i))
	}
	m := &model{t: t, reads: replaces("sentence", "sentience"), picks: prefers("sentience")}
	mustRun(t, cuesOf(texts...), Options{Rounds: 7, Language: "en"}, m.tools())
	for _, prompt := range m.prompts {
		prompt, _, _ = strings.Cut(prompt, "\n{") // what follows is the talk, with the reasons the script gives
		for _, chinese := range []string{"同音", "的得地", "在再", "量詞", "聲調", "捲舌"} {
			if strings.Contains(prompt, chinese) {
				t.Fatalf("an English talk is read for %q", chinese)
			}
		}
	}
}

var genies = []string{"You ask the genie for a wish.", "Let us start with a story.", "GenAI tools write code quickly.", "That is what teams do.",
	"The genie does what you say.", "It is not what you mean.", "Many teams adopt GenAI today.", "Thank you very much."}

func TestWordsThatBothBelongAreDecidedByEar(t *testing.T) {
	everywhere := func() *model {
		return &model{t: t, reads: replaces("genie", "GenAI"), picks: prefers("GenAI", "ask the", "The genie")}
	}
	// Without the recording a person is asked about each place.
	result := mustRun(t, cuesOf(genies...), Options{Rounds: 7, Language: "en"}, everywhere().tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 2 || !result.Doubts[0].Apart {
		t.Fatalf("by context alone: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	// With it, each place becomes what was heard there.
	for _, independent := range []bool{true, false} {
		m := everywhere()
		tools := m.listening("")
		tools.Independent = independent
		tools.Listen = func(clip Clip) (string, error) {
			heard := []string{}
			for i, cue := range cuesOf(genies...) {
				if cue.StartMS < clip.EndMS && cue.EndMS > clip.StartMS {
					heard = append(heard, []string{"You asked GenAI for a wish.", genies[1], genies[2], genies[3], "A genie does what you say.", genies[5], genies[6], genies[7]}[i])
				}
			}
			return strings.Join(heard, " "), nil
		}
		result = mustRun(t, cuesOf(genies...), Options{Rounds: 7, Language: "en"}, tools)
		if got := result.Texts[1]; got != "You ask the GenAI for a wish." || result.Texts[5] != "" || !result.Changes[0].Heard {
			t.Fatalf("independent %v: texts %v, doubts %+v", independent, result.Texts, result.Doubts)
		}
		// Hearing the genie twice settles it, unless it was the same recogniser.
		if asked := len(result.Doubts); independent && asked != 0 || !independent && (asked != 1 || result.Doubts[0].Cue != 5) {
			t.Fatalf("independent %v: doubts %+v", independent, result.Doubts)
		}
	}
}

// The recogniser writes a term rightly here and wrongly there. That makes the wrong
// form no second word: it is repaired, not asked about place by place.
func TestMisheardTermIsNoSecondWord(t *testing.T) {
	texts := []string{"先看 Encoder 的架構。", "你看 incoder 這邊。", "Encoder 有很多層。", "所以 incoder 跟 Decoder 不同。", "這就是 Encoder。", "謝謝大家。"}
	asked := 0
	m := &model{t: t, terms: []string{"Encoder"}, reads: replaces("incoder", "Encoder"), picks: prefers("Encoder"), sorts: func(a, b string) string {
		if asked++; !strings.EqualFold(a+b, "incoderencoder") && !strings.EqualFold(b+a, "incoderencoder") {
			t.Errorf("asked about %s and %s", a, b)
		}
		return pickOne
	}}
	result := mustRun(t, cuesOf(texts...), Options{Rounds: 7}, m.tools())
	if want := map[int64]string{2: "你看 Encoder 這邊。", 4: "所以 Encoder 跟 Decoder 不同。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts) != 0 || asked != 2 {
		t.Fatalf("texts %v, doubts %+v, asked %d times", result.Texts, result.Doubts, asked)
	}
	// One answer each way is no answer: the words stay as they are, and a person decides.
	m.sorts = func(a, _ string) string { return map[bool]string{true: pickOne, false: pickTwo}[a == "incoder"] }
	if result = mustRun(t, cuesOf(texts...), Options{Rounds: 7}, m.tools()); len(result.Texts) != 0 || len(result.Doubts) != 2 || !result.Doubts[0].Apart {
		t.Fatalf("undecided: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	m.sorts, m.broken = nil, func(prompt string) bool { return strings.Contains(prompt, "in_A") }
	if result = mustRun(t, cuesOf(texts...), Options{Rounds: 7}, m.tools()); len(result.Texts) != 0 || len(result.Doubts) != 2 {
		t.Fatalf("no readable answer: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// Two words the recogniser knows and that sound clearly different are not swapped
// because the other one makes more sense, unless they are the same word misheard.
func TestKnownWordsAreNotSwappedByContext(t *testing.T) {
	texts := []string{"The input goes first.", "Here is the output.", "It takes the input again.", "Then the output is ready.", "Thank you."}
	reads := func(_ int, text, _ string) string {
		return replaces("takes the input", "takes the output")(0, text, "")
	}
	m := &model{t: t, reads: reads, picks: prefers("takes the output")}
	cues := cuesOf(texts...)
	result := mustRun(t, cues, english, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 0 || len(result.Minor) != 1 || result.Minor[0].Cue != 3 {
		t.Errorf("by context alone: texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
	// The recording may still have it.
	if result = mustRun(t, cues, english, m.listening("It takes the output again.")); result.Texts[3] != "It takes the output again." {
		t.Errorf("heard: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	m = &model{t: t, reads: replaces("possess", "process"), picks: prefers("process"), sorts: func(_, _ string) string { return pickOne }}
	result = mustRun(t, cuesOf("The possess can run for months.", "A process has memory.", "How do we stop the possess?", "Each process ends."), english, m.tools())
	if result.Texts[1] != "The process can run for months." || result.Texts[3] != "How do we stop the process?" {
		t.Errorf("one word misheard: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// Both are words the speaker may have said, so grammar alone does not decide: the
// method may well be called Retrieve Generate Filter. It is no question worth
// interrupting anybody for, either.
func TestFormsOfOneWordAreNotSwappedByContext(t *testing.T) {
	m := &model{t: t, terms: []string{"Retrieval"}, reads: replaces("called retrieve", "called retrieval"), picks: prefers("called retrieval"), sorts: func(a, _ string) string {
		return map[bool]string{true: pickForm, false: pickTwo}[a == "retrieve"]
	}}
	result := mustRun(t, cuesOf("It is called retrieve generate filter.", "We retrieve a passage.", "After retrieval we read.", "The retrieval is fast."), english, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 0 || len(result.Minor) != 1 {
		t.Fatalf("texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
}

// That FAST and FIST are the same word does not tell how the name is written.
func TestOneNameInTwoFormsIsOneQuestion(t *testing.T) {
	talk := []string{"We call it FIST.", "FAST has three phases.", "The model is fast.", "Then FAST links entities.", "FIST wins, and it is fast.", "How fast is it?"}
	m := &model{t: t, reads: replaces("FAST", "FIST"), picks: prefers("FIST"), sorts: func(_, _ string) string { return pickOne }}
	result := mustRun(t, cuesOf(talk...), english, m.tools())
	if want := []Name{{Text: "FAST", Spellings: []string{"FIST"}, Cues: []int64{1, 2, 4, 5}}}; len(result.Texts) != 0 || len(result.Doubts) != 0 || !reflect.DeepEqual(result.Names, want) {
		t.Fatalf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
}

// Letters are spoken one by one. An abbreviation written the same way again and again
// was heard, however much better known another one is.
func TestSteadyAbbreviationStands(t *testing.T) {
	m := &model{t: t, reads: replaces("成 AT", "成 AR", "個 AT", "個 AR", "比 AT", "比 AR", "RJF", "RGF"), picks: prefers(" AR", "RGF")}
	cues := cuesOf("也縮寫成 AT。", "這個 AT 的 decoder。", "NAT 比 AT 快。", "RJF 只出現一次。", "謝謝大家。")
	result := mustRun(t, cues, Options{Rounds: 7}, m.tools())
	if want := map[int64]string{4: "RGF 只出現一次。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts) != 0 || len(result.Minor) != 1 {
		t.Fatalf("texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
	// Whoever looks at the doubt settles every place with one answer.
	report, texts := NewReport(cues, Options{Rounds: 7}, false, nil, result), textsOf(cues, result.Texts)
	at := slices.IndexFunc(report.Items, func(item Item) bool { return item.Minor })
	texts = answered(t, report, report.Items[at].ID, Decision{Action: ActionAccept, Everywhere: true}, texts)
	if texts[1] != "也縮寫成 AR。" || texts[2] != "這個 AR 的 decoder。" || texts[3] != "NAT 比 AR 快。" {
		t.Errorf("after one answer: %v", texts)
	}
}

func TestOrdinaryWordsCanBothBelongToo(t *testing.T) {
	m := &model{t: t, reads: replaces("comment", "commit"), picks: prefers("commit")}
	result := mustRun(t, cuesOf("Leave a comment there.", "Then commit the file.", "The comment explains why.", "Every commit is small."), Options{Rounds: 7, Language: "en"}, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 2 || !result.Doubts[0].Apart {
		t.Fatalf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

func TestWordTheJudgeWouldDropIsAskedAbout(t *testing.T) {
	m := &model{t: t, reads: replaces("決策樹漢隨機", "決策樹隨機", "我們介紹", "我們現在介紹"), picks: prefers("樹隨機", "現在")}
	result := mustRun(t, cuesOf("下次介紹決策樹漢隨機森林。", "謝謝我們介紹。"), Options{Rounds: 7}, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 1 || result.Doubts[0].Quote != "漢" || len(result.Minor) != 1 {
		t.Fatalf("texts %v, doubts %+v, %+v settled", result.Texts, result.Doubts, result.Minor)
	}
}

func TestSplitJudgeIsAskedAboutWhereTheHearingsDiffer(t *testing.T) {
	for heard, asked := range map[string]int{"行銷活動請配山根設計團隊,謝謝大家": 1, "行銷活動請配衫跟設計團隊,謝謝大家": 0} {
		m := &model{t: t, reads: replaces("配衫", "配上"), picks: func(a, _, _ string) string { return a }}
		result := mustRun(t, cuesOf("行銷活動請配衫跟設計團隊。", "謝謝大家。"), Options{Rounds: 7}, m.listening(heard))
		if len(result.Texts) != 0 || len(result.Doubts) != asked || len(result.Minor) != 1-asked {
			t.Errorf("heard %s: texts %v, doubts %+v, %+v settled", heard, result.Texts, result.Doubts, result.Minor)
		}
	}
}

func TestOtherWordForATermIsNotASpelling(t *testing.T) {
	m := &model{t: t, terms: []string{"超參數"}, reads: replaces("Alpha", "超參數"), picks: prefers("超參數")}
	result := mustRun(t, cuesOf("用交叉驗證來挑選 Alpha。", "謝謝大家。"), Options{Rounds: 7}, m.listening("用交叉驗證來挑選alpha,謝謝大家"))
	if len(result.Texts) != 0 || len(result.Doubts) != 0 || len(result.Minor) != 1 {
		t.Fatalf("texts %v, doubts %+v, %+v settled", result.Texts, result.Doubts, result.Minor)
	}
}

var modelTalk = []string{"We call it MTDNN here.", "It keeps four heads.", "The MTDN is trained first.", "That takes a day.", "Then MTDNN is tuned."}

func TestSpellingsOfOneNameAreNotUnified(t *testing.T) {
	m := &model{t: t, reads: replaces("MTDNN", "MTDN"), picks: prefers("MTDN ")}
	result := mustRun(t, cuesOf(modelTalk...), Options{Rounds: 7, Language: "en"}, m.tools())
	want := []Name{{Text: "MTDNN", Spellings: []string{"MTDN"}, Cues: []int64{1, 3, 5}}}
	if len(result.Texts) != 0 || len(result.Doubts) != 0 || !reflect.DeepEqual(result.Names, want) {
		t.Fatalf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
	// A spelling put together from the others is no better.
	m = &model{t: t, reads: replaces("MTDNN", "MTDNX"), picks: prefers("MTDNX")}
	if result = mustRun(t, cuesOf(modelTalk...), Options{Rounds: 7, Language: "en"}, m.tools()); len(result.Texts) != 0 {
		t.Fatalf("an invented spelling was written: %v", result.Texts)
	}
	// The title spells it out, so there is nothing to ask.
	m = &model{t: t, reads: replaces("MTDN ", "MTDNN "), picks: prefers("MTDNN")}
	result = mustRun(t, cuesOf(modelTalk...), Options{Rounds: 7, Language: "en", Theme: "Training MTDNN models"}, m.tools())
	if !reflect.DeepEqual(result.Texts, map[int64]string{3: "The MTDNN is trained first."}) || len(result.Names) != 0 {
		t.Fatalf("texts %v, names %+v", result.Texts, result.Names)
	}
	// One spelling that is plainly wrong is still repaired.
	m = &model{t: t, reads: replaces("Poster SQL", "PostgreSQL"), picks: prefers("PostgreSQL")}
	if result = mustRun(t, cuesOf("We use Poster SQL here.", "Thank you."), Options{Rounds: 7, Language: "en"}, m.tools()); result.Texts[1] != "We use PostgreSQL here." {
		t.Fatalf("texts = %v", result.Texts)
	}
}

func TestNameIsNotRespelledAsPunctuation(t *testing.T) {
	// The words are the same without the hyphen, so nobody judges it.
	m := &model{t: t, reads: replaces("MTDNN", "MT-DNN", "pretrained", "pre-trained")}
	result := mustRun(t, cuesOf("The MTDNN is pretrained.", "Thank you."), Options{Rounds: 7, Language: "en"}, m.tools())
	if got := result.Texts[1]; got != "The MTDNN is pre-trained." {
		t.Fatalf("cue 1 = %q", got)
	}
}

func TestPhraseHeardTwiceIsPutBack(t *testing.T) {
	// The reader and the judge like their own words better, whatever was heard.
	for _, c := range []struct {
		said, guess string
		independent bool
		want        map[int64]string
	}{
		{"retrieve then read", "retriever and reader", true, map[int64]string{}},
		{"retrieve then read", "retriever and reader", false, map[int64]string{1: "We use a retriever and reader model."}},
		{"index blows", "index bloat", true, map[int64]string{}},
		{"index blows", "index bloat", false, map[int64]string{1: "We use a index bloat model."}}, // one recogniser mishears a word every time
	} {
		m := &model{t: t, reads: replaces(c.said, c.guess), picks: prefers(c.guess), doubts: func(text string) string {
			if strings.Contains(text, "model") {
				return "model"
			}
			return ""
		}}
		tools := m.listening("We use a " + c.said + " model, thank you")
		tools.Independent = c.independent
		result := mustRun(t, cuesOf("We use a "+c.said+" model.", "Thank you."), Options{Rounds: 7, Language: "en"}, tools)
		if !reflect.DeepEqual(result.Texts, c.want) || len(result.Changes) != len(c.want) || result.Rounds[0].Fixed != len(c.want) {
			t.Errorf("%s, independent %v: texts %v, changes %+v, rounds %+v", c.said, c.independent, result.Texts, result.Changes, result.Rounds)
		}
	}
}

func TestTouches(t *testing.T) {
	for _, c := range []struct {
		quote, words string
		want         bool
	}{
		{"不在死", "在死被打案", true}, {"克服", "克", true}, {"射程", "參數", false}, {"plan", "an", false}, {"the plan", "plan", true},
		{"the plan of", "plan of it", true}, {"the plan", "the talk", false}, {"漢", "", false}, {"", "", true},
	} {
		if got := touches(Doubt{Cue: 1, Quote: c.quote, Suggestion: "x"}, 1, c.words); got != c.want {
			t.Errorf("touches(%q, %q) = %v", c.quote, c.words, got)
		}
	}
}

func TestEnglishNumbersNeedToBeHeard(t *testing.T) {
	m := &model{t: t, reads: replaces("fifteen", "fifty"), picks: prefers("fifty")}
	result := mustRun(t, cuesOf("It became fifteen percent slower.", "Thank you."), Options{Rounds: 7, Language: "en"}, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 1 {
		t.Fatalf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// Some recognisers write down every uh and say gonna where others tidy up. Neither is
// a mistake, and nobody wants to be asked.
func TestTriflesAreNeitherChangedNorAsked(t *testing.T) {
	for _, c := range []struct{ said, heard, other string }{
		{"Uh, so we shipped it on Friday.", "So we shipped it on Friday.", "uh"},
		{"And, um, the tests were green.", "And the tests were green.", "um"},
		{"We shipped it anyway.", "Ah, we shipped it anyway.", ""},
		{"I'm gonna tell you a story.", "I'm going to tell you a story.", "gonna"},
		{"They want to leave early.", "They wanna leave early.", "want to"},
		{"There were 3 teams that year.", "There were three teams that year.", "3"},
		{"It has um three parts.", "It has 3 parts.", "um three"},
		{"So q2 only looks at k1.", "So q two only looks at k one.", "q2"},
		{"把輸出當作下一個輸入。", "把輸出當做下一個輸入。", "作"},
		{"誒，你有沒有發現？", "欸，你有沒有發現？", "誒"},
		{"冬季啰，大家要注意。", "冬季囉，大家要注意。", "啰"},
		{"嗯，我們上週就上線了。", "我們上週就上線了。", "嗯"},
		{"接下來產生輸出，接下來講解碼器。", "接下來產生輸出啊，接下來講解碼器。", ""},
		{"那我們呢，先來看第一張圖。", "那我們啊，先來看第一張圖。", "呢"},
		{"數字加起來總和會是一。", "數字加起來哦，總和呢會是一。", ""},
	} {
		for _, pick := range []string{"first", "heard", "?", "X"} {
			for _, independent := range []bool{true, false} {
				m := &model{t: t, reads: func(_ int, text, _ string) string {
					if text == c.said {
						return c.heard
					}
					return ""
				}, doubts: func(text string) string {
					if text == c.said {
						return c.other
					}
					return ""
				}, picks: func(a, b, _ string) string {
					switch {
					case pick == "first":
						return a
					case pick == "heard" && unmark(b) == c.heard:
						return b
					case pick == "heard":
						return a
					}
					return pick
				}}
				tools := m.listening(c.heard + " Thank you.")
				tools.Independent = independent
				result := mustRun(t, cuesOf(c.said, "Thank you."), Options{Rounds: 7}, tools)
				if len(result.Texts) != 0 || len(result.Changes) != 0 || len(result.Doubts) != 0 {
					t.Errorf("%q, judge %s, independent %v: texts %v, doubts %+v", c.said, pick, independent, result.Texts, result.Doubts)
				}
			}
		}
	}
	// What is said besides still counts.
	for said, heard := range map[string]string{
		"Uh, it took us fifty weeks.": "It took us fifteen weeks.",
		"Um, we can ship it today.":   "We can't ship it today.",
		"這個方法呢你可以用嗎？":                 "這個方法你可以用吧？",
	} {
		m := &model{t: t, picks: func(_, _, _ string) string { return "?" }}
		result := mustRun(t, cuesOf(said, "Thank you."), Options{Rounds: 7}, m.listening(heard+" Thank you."))
		if len(result.Texts) != 0 || len(result.Doubts) != 1 {
			t.Errorf("%q against %q: texts %v, doubts %+v", said, heard, result.Texts, result.Doubts)
		}
	}
}
