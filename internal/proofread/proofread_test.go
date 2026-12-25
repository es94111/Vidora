package proofread

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// model is a scripted reader and judge. It works on the same prompts a real
// model receives, so the tests exercise the whole exchange.
type model struct {
	t  *testing.T
	mu sync.Mutex
	// reads returns the new wording for a cue, or "" to leave it alone.
	reads func(round int, text, heard string) string
	// doubts returns a phrase the reader cannot make sense of, or "".
	doubts func(text string) string
	// picks chooses between two versions of a sentence: the better one, "?" or
	// "X".
	picks func(a, b, heard string) string
	// sorts tells what two words that sound alike are: pickOne, pickForm or pickTwo.
	sorts func(a, b string) string
	// unites names the right one of two words that are one, or "" for two words.
	unites func(a, b string) string
	// broken makes a reply unreadable.
	broken func(prompt string) bool
	people []string
	terms  []string
	// misheard lists what the overview takes a term to have been written as.
	misheard map[string][]string

	calls    int
	round    int
	checking bool // the round's repairs are being compared again
	prompts  []string
}

type promptLine struct {
	ID    int64  `json:"id"`
	N     int    `json:"n"`
	Text  string `json:"text"`
	Heard string `json:"heard"`
	A     string `json:"A"`
	B     string `json:"B"`
}

func (m *model) complete(messages []ai.Message, _ bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	system, prompt := messages[0].Content.(string), messages[1].Content.(string)
	m.prompts = append(m.prompts, prompt)
	if m.broken != nil && m.broken(prompt) {
		return "抱歉，我無法回答", nil
	}
	rows := []promptLine{}
	for line := range strings.Lines(prompt) {
		row := promptLine{}
		if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &row) == nil {
			rows = append(rows, row)
		}
	}
	switch system {
	case briefSystem:
		terms := []map[string]any{}
		for _, name := range m.terms {
			terms = append(terms, map[string]any{"term": name})
		}
		for name, wrong := range m.misheard {
			terms = append(terms, map[string]any{"term": name, "heard": wrong})
		}
		reply, err := json.Marshal(map[string]any{"topic": "測試影片", "terms": terms, "people": m.people})
		return string(reply), err
	case readSystem:
		type item map[string]any
		fixes, doubts := []item{}, []item{}
		for _, row := range rows {
			if row.ID == 0 {
				continue
			}
			if m.reads != nil {
				if next := m.reads(m.round, row.Text, row.Heard); next != "" {
					fixes = append(fixes, item{"id": row.ID, "text": next, "why": "同音字"})
				}
			}
			if m.doubts != nil {
				if quote := m.doubts(row.Text); quote != "" {
					doubts = append(doubts, item{"id": fmt.Sprint(row.ID), "quote": quote, "why": "讀不通"})
				}
			}
		}
		reply, err := json.Marshal(item{"fixes": fixes, "doubts": doubts})
		return string(reply), err
	case uniteSystem:
		answers := []map[string]any{}
		for _, row := range rows {
			pick := "two"
			if m.unites != nil {
				switch m.unites(row.A, row.B) {
				case row.A:
					pick = "A"
				case row.B:
					pick = "B"
				}
			}
			answers = append(answers, map[string]any{"n": row.N, "why": "全片都在講同一件事", "pick": pick})
		}
		reply, err := json.Marshal(map[string]any{"answers": answers})
		return string(reply), err
	case pairSystem:
		answers := []map[string]any{}
		for _, row := range rows {
			pick := pickTwo
			if m.sorts != nil {
				pick = m.sorts(row.A, row.B)
			}
			answers = append(answers, map[string]any{"n": row.N, "pick": pick})
		}
		reply, err := json.Marshal(map[string]any{"answers": answers})
		return string(reply), err
	case judgeSystem:
		answers := []map[string]any{}
		for _, row := range rows {
			pick := "?"
			if m.picks != nil {
				switch choice := m.picks(row.A, row.B, row.Heard); choice {
				case row.A:
					pick = "A"
				case row.B:
					pick = "B"
				default:
					pick = choice
				}
			}
			answers = append(answers, map[string]any{"n": row.N, "pick": pick})
		}
		reply, err := json.Marshal(map[string]any{"answers": answers})
		return string(reply), err
	}
	m.t.Fatalf("unexpected system prompt %q", system)
	return "", nil
}

// prefers builds a judge that picks the version containing one of the phrases.
func prefers(phrases ...string) func(a, b, heard string) string {
	return func(a, b, _ string) string {
		for _, phrase := range phrases {
			switch plainA, plainB := unmark(a), unmark(b); {
			case strings.Contains(plainA, phrase) && !strings.Contains(plainB, phrase):
				return a
			case strings.Contains(plainB, phrase) && !strings.Contains(plainA, phrase):
				return b
			}
		}
		return "?"
	}
}

func unmark(text string) string { return strings.NewReplacer("【", "", "】", "").Replace(text) }

func replaces(pairs ...string) func(int, string, string) string {
	return func(_ int, text, _ string) string {
		if next := strings.NewReplacer(pairs...).Replace(text); next != text {
			return next
		}
		return ""
	}
}

func cuesOf(texts ...string) []Cue {
	cues := []Cue{}
	for i, text := range texts {
		cues = append(cues, Cue{ID: int64(i + 1), StartMS: int64(i) * 4000, EndMS: int64(i)*4000 + 3800, Text: text})
	}
	return cues
}

func (m *model) tools() Tools {
	return Tools{Complete: m.complete, Progress: func(p Progress) { m.round, m.checking = p.Round, p.Step == "check" }}
}

func mustRun(t *testing.T, cues []Cue, options Options, tools Tools) *Result {
	t.Helper()
	result, err := Run(cues, options, tools, nil)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

var lecture = []string{"大家好，歡迎來到機器學習入門。", "這就是過渡擬合的典型症狀。", "模型把雜訊也當成規律背了下來。", "今天就先講到這裡。"}

func TestRepairIsWrittenAndTheRunStopsEarly(t *testing.T) {
	m := &model{t: t, reads: replaces("過渡擬合", "過度擬合"), picks: prefers("過度")}
	result := mustRun(t, cuesOf(lecture...), Options{Rounds: 7}, m.tools())
	if got := result.Texts; !reflect.DeepEqual(got, map[int64]string{2: "這就是過度擬合的典型症狀。"}) {
		t.Fatalf("texts = %v", got)
	}
	if result.Stopped != StoppedClean || len(result.Rounds) >= 7 {
		t.Fatalf("stopped %q after %d rounds", result.Stopped, len(result.Rounds))
	}
	if len(result.Changes) != 1 || result.Changes[0].From != "渡" || result.Changes[0].To != "度" {
		t.Fatalf("changes = %+v", result.Changes)
	}
	first, last := result.Rounds[0], result.Rounds[len(result.Rounds)-1]
	if result.StartedAt >= first.Sound || first.Sound > last.Sound || last.Sound != 100 {
		t.Fatalf("quality must not fall: %.0f, then %+v", result.StartedAt, result.Rounds)
	}
}

func TestCleanTranscriptIsReadTwice(t *testing.T) {
	m := &model{t: t}
	result := mustRun(t, cuesOf(lecture...), Options{Rounds: 7}, m.tools())
	if len(result.Rounds) != 2 || result.Stopped != StoppedClean || len(result.Texts) != 0 {
		t.Fatalf("%d rounds, stopped %q, texts %v", len(result.Rounds), result.Stopped, result.Texts)
	}
	m = &model{t: t}
	if result = mustRun(t, cuesOf(lecture...), Options{Rounds: 1}, m.tools()); len(result.Rounds) != 1 {
		t.Fatalf("one round asked for, %d made", len(result.Rounds))
	}
}

func TestSevenRoundsAreTheLimit(t *testing.T) {
	// A model that finds another homophone every time it looks.
	chain := []string{"是", "事", "市", "式", "試", "視", "世", "勢", "釋", "室"}
	next := func(_ int, text, _ string) string {
		for i, word := range chain[:len(chain)-1] {
			if strings.Contains(text, "這"+word) {
				return strings.Replace(text, "這"+word, "這"+chain[i+1], 1)
			}
		}
		return ""
	}
	later := func(a, b, _ string) string {
		for i := len(chain) - 1; i >= 0; i-- {
			if strings.Contains(unmark(a), "這"+chain[i]) {
				return a
			} else if strings.Contains(unmark(b), "這"+chain[i]) {
				return b
			}
		}
		return "?"
	}
	m := &model{t: t, reads: next, picks: later}
	result := mustRun(t, cuesOf("這是一句話。", "第二句沒有問題。"), Options{Rounds: 50}, m.tools())
	if len(result.Rounds) != MaxRounds || result.Stopped != StoppedLimit {
		t.Fatalf("%d rounds, stopped %q", len(result.Rounds), result.Stopped)
	}
}

func TestEveryRoundButTheLastImproves(t *testing.T) {
	// One mistake is only noticed in round two, one only in round three.
	m := &model{t: t, picks: prefers("過度", "雜訊", "規律"), reads: func(round int, text, _ string) string {
		for i, pair := range [][2]string{{"過渡擬合", "過度擬合"}, {"雜訓", "雜訊"}, {"歸律", "規律"}} {
			if round > i && strings.Contains(text, pair[0]) {
				return strings.Replace(text, pair[0], pair[1], 1)
			}
		}
		return ""
	}}
	result := mustRun(t, cuesOf("這就是過渡擬合。", "模型把雜訓記住了。", "它背下了歸律。"), Options{Rounds: 7}, m.tools())
	fixed := []int{}
	for _, round := range result.Rounds {
		fixed = append(fixed, round.Fixed)
	}
	if !reflect.DeepEqual(fixed, []int{1, 1, 1, 0}) || result.Stopped != StoppedClean {
		t.Fatalf("repairs per round = %v, stopped %q", fixed, result.Stopped)
	}
}

func TestBlindJudgeCanTurnAProposalDown(t *testing.T) {
	m := &model{t: t, reads: replaces("論壇", "講壇"), picks: prefers("論壇")}
	result := mustRun(t, cuesOf("可以在課程論壇發問。", "謝謝大家。"), Options{Rounds: 7}, m.tools())
	if len(result.Texts) != 0 || result.Rounds[0].Refused != 1 {
		t.Fatalf("texts %v, first round %+v", result.Texts, result.Rounds[0])
	}
}

func TestNonsenseIsNotReplacedByNonsense(t *testing.T) {
	m := &model{t: t, reads: replaces("死被打案", "此被打按"), picks: func(string, string, string) string { return "X" }}
	result := mustRun(t, cuesOf("因為模型不在死被打案。", "謝謝大家。"), Options{Rounds: 7}, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 1 || result.Doubts[0].Quote != "死被打案" || result.Doubts[0].Suggestion != "" {
		t.Fatalf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

func TestTally(t *testing.T) {
	for _, c := range [][3]string{
		{pickNew, pickNew, pickNew}, {pickOld, pickOld, pickOld}, {pickNeither, pickNeither, pickNeither},
		{pickNew, pickUnsure, pickLean}, {pickNew, pickNeither, pickAmiss}, {pickOld, pickUnsure, pickOld},
		{pickNew, pickOld, pickUnsure}, {pickNeither, pickOld, pickUnsure}, {pickNeither, pickUnsure, pickUnsure},
	} {
		if got := tally(c[0], c[1]); got != c[2] {
			t.Errorf("tally(%s, %s) = %s, want %s", c[0], c[1], got, c[2])
		}
		if got := tally(c[1], c[0]); got != c[2] {
			t.Errorf("tally(%s, %s) = %s, want %s", c[1], c[0], got, c[2])
		}
	}
}

func TestJudgeWhoAlwaysPicksTheFirstSideDecidesNothing(t *testing.T) {
	m := &model{t: t, reads: replaces("過渡擬合", "過度擬合"), picks: func(a, _, _ string) string { return a }}
	result := mustRun(t, cuesOf(lecture...), Options{Rounds: 7}, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 0 || len(result.Minor) != 1 {
		t.Fatalf("texts %v, doubts %+v, %+v settled", result.Texts, result.Doubts, result.Minor)
	}
}

// listening gives the run a second recogniser that hears the whole recording.
func (m *model) listening(heard string) Tools {
	tools := m.tools()
	tools.Independent, tools.ListenMS = true, 600000
	tools.Listen = func(Clip) (string, error) { return heard, nil }
	return tools
}

func TestSecondHearingIsWeighedWhenTheReaderSawNothing(t *testing.T) {
	m := &model{t: t, picks: func(a, b, heard string) string {
		if heard != "" {
			t.Errorf("the judge was told which side was heard: %s | %s | %s", a, b, heard)
		}
		return prefers("論壇")(a, b, heard)
	}}
	result := mustRun(t, cuesOf("可以在課程路燈發問。", "謝謝大家。"), Options{Rounds: 7}, m.listening("可以在課程論壇發問,謝謝大家"))
	if result.Texts[1] != "可以在課程論壇發問。" || !result.Changes[0].Heard {
		t.Fatalf("texts %v, changes %+v", result.Texts, result.Changes)
	}
}

func TestSpellingOfANameCannotBeHeard(t *testing.T) {
	m := &model{t: t, people: []string{"雅婷"}, picks: prefers("雅庭")}
	result := mustRun(t, cuesOf("先請雅婷報告。", "謝謝大家。"), Options{Rounds: 7}, m.listening("先請雅庭報告,謝謝大家"))
	if len(result.Texts) != 0 || len(result.Doubts) != 0 || len(result.Names) != 1 {
		t.Fatalf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
	// Two spellings of one person become the one used more often.
	m = &model{t: t, people: []string{"雅婷", "雅庭"}, picks: prefers("雅婷"), reads: replaces("雅庭", "雅婷")}
	result = mustRun(t, cuesOf("先請雅婷報告。", "謝謝雅婷。", "雅婷的圖很清楚。", "雅庭還有補充。"), Options{Rounds: 7}, m.tools())
	if !reflect.DeepEqual(result.Texts, map[int64]string{4: "雅婷還有補充。"}) || len(result.Names) != 1 {
		t.Fatalf("texts %v, names %+v", result.Texts, result.Names)
	}
	// Two against one may just as well be two people.
	result = mustRun(t, cuesOf("先請雅婷報告。", "謝謝雅婷。", "雅庭還有補充。"), Options{Rounds: 7}, m.tools())
	if len(result.Texts) != 0 || len(result.Names) != 1 || !reflect.DeepEqual(result.Names[0].Spellings, []string{"雅庭"}) {
		t.Fatalf("texts %v, names %+v", result.Texts, result.Names)
	}
}

func TestRepairIsNotTradedForAHomophone(t *testing.T) {
	m := &model{t: t, reads: replaces("政策化", "正則化"), picks: prefers("正則畫", "正則化")}
	result := mustRun(t, cuesOf("加上政策化就能避免。", "謝謝大家。"), Options{Rounds: 7}, m.listening("加上正則畫就能避免,謝謝大家"))
	if result.Texts[1] != "加上正則化就能避免。" || len(result.Changes) != 1 {
		t.Fatalf("texts %v, changes %+v", result.Texts, result.Changes)
	}
}

func TestRepairDoesNotSpreadWhereTheRecordingDisagrees(t *testing.T) {
	m := &model{t: t, reads: replaces("現在有流程", "現在有六成"), picks: prefers("六成")}
	cues := cuesOf("現在有流程的客人離開。", "請看官網的結帳流程。")
	result := mustRun(t, cues, Options{Rounds: 7}, m.listening("现在有六成的客人离开,请看官网的结账流程"))
	if !reflect.DeepEqual(result.Texts, map[int64]string{1: "現在有六成的客人離開。"}) || len(result.Doubts) != 0 {
		t.Fatalf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

func TestNamesAreLeftForAPersonToConfirm(t *testing.T) {
	cues := cuesOf("請國漢說明進度。", "雅婷補充。", "謝謝國漢。")
	m := &model{t: t, people: []string{"國漢", "雅婷", "沒有出現的人"}}
	result := mustRun(t, cues, Options{Rounds: 7}, m.tools())
	want := []Name{{Text: "國漢", Cues: []int64{1, 3}}, {Text: "雅婷", Cues: []int64{2}}}
	if !reflect.DeepEqual(result.Names, want) {
		t.Fatalf("names = %+v", result.Names)
	}
	known := []ai.GlossaryTerm{{Source: "國漢", Target: "國漢"}}
	m = &model{t: t, people: []string{"國漢", "雅婷"}}
	if result = mustRun(t, cues, Options{Rounds: 7, Terms: known}, m.tools()); !reflect.DeepEqual(result.Names, want[1:]) {
		t.Fatalf("a known name was asked about again: %+v", result.Names)
	}
}

// Models like to mark what they changed. The marks are not part of the speech.
func TestMarksOfAModelAreNotWritten(t *testing.T) {
	m := &model{t: t, reads: replaces("過渡擬合", "**過度擬合**", "In most cases", "**In most cases**,", "`x` 是", "**`x`** 是"), picks: prefers("過度")}
	result := mustRun(t, cuesOf("這就是過渡擬合的症狀。", "In most cases it works.", "`x` 是變數。", "2 ** 3 是八。", "謝謝大家。"), Options{Rounds: 7}, m.tools())
	if result.Texts[1] != "這就是過度擬合的症狀。" {
		t.Errorf("the repair reads %q", result.Texts[1])
	}
	for id, text := range result.Texts {
		if strings.Contains(text, "**") {
			t.Errorf("cue %d reads %q", id, text)
		}
	}
	if text, changed := result.Texts[3]; changed && text != "`x` 是變數。" {
		t.Errorf("marks that were there are gone: %q", text)
	}
}

func TestRewordingIsNeverWritten(t *testing.T) {
	// The judge likes it, but the words do not sound alike.
	m := &model{t: t, reads: replaces("論壇", "討論區"), picks: prefers("討論區")}
	result := mustRun(t, cuesOf("可以在課程論壇發問。", "謝謝大家。"), Options{Rounds: 7}, m.tools())
	if len(result.Texts) != 0 {
		t.Fatalf("rewording was written: %v", result.Texts)
	}
	if len(result.Doubts) != 1 || result.Doubts[0].Quote != "論壇" || result.Doubts[0].Suggestion != "可以在課程討論區發問。" {
		t.Fatalf("doubts = %+v", result.Doubts)
	}
}

func TestNumbersNeedToBeHeard(t *testing.T) {
	cues := cuesOf("我們一共有十四個人。", "謝謝大家。")
	m := &model{t: t, reads: replaces("十四", "四十"), picks: prefers("四十")}
	result := mustRun(t, cues, Options{Rounds: 7}, m.tools())
	if len(result.Texts) != 0 || len(result.Doubts) != 1 {
		t.Fatalf("without a recording: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	m = &model{t: t, reads: replaces("十四", "四十"), picks: prefers("四十")}
	tools := m.tools()
	tools.Independent, tools.ListenMS = true, 60000
	tools.Listen = func(Clip) (string, error) { return "我们一共有四十个人,谢谢大家", nil }
	result = mustRun(t, cues, Options{Rounds: 7}, tools)
	if result.Texts[1] != "我們一共有四十個人。" || !result.Changes[0].Heard || len(result.Doubts) != 0 {
		t.Fatalf("after listening: texts %v, changes %+v, doubts %+v", result.Texts, result.Changes, result.Doubts)
	}
}

func TestOneRecogniserCannotSettleANumber(t *testing.T) {
	// It hears another number the second time, so it knows neither.
	m := &model{t: t, picks: prefers("2191"),
		doubts: func(text string) string {
			if strings.Contains(text, "2990") {
				return "2990"
			}
			return ""
		},
		reads: func(_ int, text, heard string) string {
			if strings.Contains(heard, "2191") {
				return strings.Replace(text, "2990", "2191", 1)
			}
			return ""
		}}
	tools := m.listening("年费是2191元,谢谢大家")
	tools.Independent = false
	result := mustRun(t, cuesOf("年費是2990元。", "謝謝大家。"), Options{Rounds: 7}, tools)
	if len(result.Texts) != 0 || len(result.Doubts) != 1 || result.Doubts[0].Suggestion != "年費是2191元。" {
		t.Fatalf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

func TestNumberHeardTwiceOutweighsAGuess(t *testing.T) {
	for _, independent := range []bool{true, false} {
		for _, rounds := range []int{1, 7} {
			// The reader has the idea in the first round only, or in every round.
			// Insisting adds nothing to it.
			m := &model{t: t, picks: prefers("40"), reads: func(round int, text, _ string) string {
				if round > rounds {
					return ""
				}
				return strings.Replace(text, "4毫秒", "40毫秒", 1)
			}}
			tools := m.listening("同一个查询只花了4毫秒,谢谢大家")
			tools.Independent = independent
			result := mustRun(t, cuesOf("同一個查詢只花了4毫秒。", "謝謝大家。"), Options{Rounds: 7}, tools)
			if len(result.Texts) != 0 || len(result.Doubts) != 0 {
				t.Errorf("independent %v, idea in %d rounds: texts %v, doubts %+v", independent, rounds, result.Texts, result.Doubts)
			}
		}
	}
}

func TestDroppedWordsMustBeMissingFromTheRecording(t *testing.T) {
	for name, c := range map[string]struct {
		heard       string
		independent bool
		prefer      string
		text        string
		asked       int
	}{
		"other words are heard in their place": {"客服有沒有收到特殊,謝謝大家", false, "", "", 1},
		"nothing is heard, the judge agrees":   {"客服有沒有收到,謝謝大家", false, "收到？", "客服有沒有收到？", 0},
		"nothing is heard, the judge wavers":   {"客服有沒有收到,謝謝大家", false, "", "", 1},
		"another model hears nothing":          {"客服有沒有收到,謝謝大家", true, "", "", 1},
	} {
		m := &model{t: t, reads: replaces("特速", "")}
		if c.prefer != "" {
			m.picks = prefers(c.prefer)
		}
		tools := m.listening(c.heard)
		tools.Independent = c.independent
		result := mustRun(t, cuesOf("客服有沒有收到特速？", "謝謝大家。"), Options{Rounds: 7}, tools)
		if result.Texts[1] != c.text || len(result.Doubts) != c.asked || result.Clips == 0 {
			t.Errorf("%s: texts %v, doubts %+v, %d clips", name, result.Texts, result.Doubts, result.Clips)
		}
	}
}

func TestWordsHeardTwiceAreNotQuestioned(t *testing.T) {
	for _, rounds := range []int{1, 7} {
		m := &model{t: t}
		m.doubts = func(text string) string {
			if m.round <= rounds && strings.Contains(text, "尾牙") {
				return "尾牙"
			}
			return ""
		}
		tools := m.listening("下週五是公司尾牙,謝謝大家")
		tools.Independent = false
		result := mustRun(t, cuesOf("下週五是公司尾牙。", "謝謝大家。"), Options{Rounds: 7}, tools)
		if result.Clips == 0 || len(result.Doubts) != 0 || len(result.Minor) != 1 {
			t.Errorf("flagged in %d rounds: %d clips, doubts %+v", rounds, result.Clips, result.Doubts)
		}
	}
}

func TestOneRecogniserGetsASecondSayOnlyWhereInDoubt(t *testing.T) {
	// The judge would take 路燈 as well, had anybody asked.
	m := &model{t: t, picks: prefers("繳交", "路燈"), doubts: func(text string) string {
		if strings.Contains(text, "角焦") {
			return "角焦"
		}
		return ""
	}}
	tools := m.listening("作業繳交期限是明天,可以在課程路燈發問")
	tools.Independent = false
	result := mustRun(t, cuesOf("作業角焦期限是明天。", "可以在課程論壇發問。"), Options{Rounds: 7}, tools)
	if !reflect.DeepEqual(result.Texts, map[int64]string{1: "作業繳交期限是明天。"}) || !result.Changes[0].Heard || len(result.Doubts) != 0 {
		t.Fatalf("texts %v, changes %+v, doubts %+v", result.Texts, result.Changes, result.Doubts)
	}
}

func TestSecondHearingGivesTheReaderNewEvidence(t *testing.T) {
	// The reader only recognises the product name once it was heard properly.
	m := &model{t: t,
		doubts: func(text string) string {
			if strings.Contains(text, "Drukeator") {
				return "Drukeator"
			}
			return ""
		},
		reads: func(_ int, text, heard string) string {
			if strings.Contains(text, "Drukeator") && strings.Contains(heard, "Jupiter") {
				return strings.Replace(text, "Drukeator", "Jupyter", 1)
			}
			return ""
		},
		picks: prefers("Jupyter"),
	}
	tools := m.tools()
	tools.Independent, tools.ListenMS = true, 60000
	tools.Listen = func(Clip) (string, error) { return "请大家打开 Jupiter Notebook,跟我一起做一次", nil }
	result := mustRun(t, cuesOf("請大家打開 Drukeator Notebook", "跟我一起做一次"), Options{Rounds: 7}, tools)
	if result.Texts[1] != "請大家打開 Jupyter Notebook" || len(result.Doubts) != 0 || result.Clips == 0 {
		t.Fatalf("texts %v, doubts %+v, clips %d", result.Texts, result.Doubts, result.Clips)
	}
}

func TestInventedClipIsNotEvidence(t *testing.T) {
	m := &model{t: t}
	tools := m.tools()
	tools.Independent, tools.ListenMS = true, 600000
	tools.Listen = func(clip Clip) (string, error) {
		if clip.StartMS < 12000 {
			return "大家好,歡迎來到機器學習入門,這就是過度擬合的典型症狀,模型把雜訊也當成規律背了下來", nil
		}
		return "請不吝點贊訂閱轉發打賞支持明鏡與點點欄目", nil
	}
	cues := cuesOf(lecture...)
	cues[3].StartMS, cues[3].EndMS = 60000, 63000
	result := mustRun(t, cues, Options{Rounds: 7}, tools)
	if len(result.Texts) != 0 {
		t.Fatalf("texts = %v", result.Texts)
	}
	if len(result.Doubts) != 1 || result.Doubts[0].Cue != 4 || result.Doubts[0].Heard != "" {
		t.Fatalf("a line nobody else heard should be questioned: %+v", result.Doubts)
	}
}

// Earlier releases left whole passages at a single moment. The recording has
// something else there, so another hearing says nothing about them.
func TestCuesOutOfPlaceAreNotHeardAgain(t *testing.T) {
	texts := []string{}
	for i := range 40 {
		texts = append(texts, fmt.Sprintf("第%d段提到 Kubernetes 的設定。", i))
	}
	cues := cuesOf(texts...)
	for i := 10; i < 30; i++ {
		cues[i].StartMS, cues[i].EndMS = int64(40000+i-10), int64(40000+i-9)
	}
	cues[30].StartMS = 40020 // stays on screen until the times are right again
	m := &model{t: t}
	tools := m.tools()
	tools.Independent, tools.ListenMS = true, 3600000
	tools.Listen = func(clip Clip) (string, error) {
		said := ""
		for i, text := range texts {
			if at := int64(i) * 4000; at+3800 > clip.StartMS && at < clip.EndMS {
				said += text
			}
		}
		return said, nil
	}
	if off := Misplaced(cues); len(off) != 20 || !off[11] || !off[30] {
		t.Errorf("out of place: %v", off)
	}
	result := mustRun(t, cues, Options{Rounds: 7}, tools)
	if len(result.Texts) != 0 || len(result.Doubts) != 0 || len(result.Minor) != 0 {
		t.Errorf("texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
	if result.Clips == 0 || result.HeardMS > 100_000 {
		t.Errorf("%d clips, %d ms", result.Clips, result.HeardMS)
	}
}

// Fast talkers, short answers, a late start and people talking at once are in place.
func TestQuickSpeechIsInPlace(t *testing.T) {
	cues := []Cue{{ID: 1, StartMS: 90_000, EndMS: 90_080, Text: "對。"}, {ID: 2, StartMS: 90_080, EndMS: 91_100, Text: "這個其實就是我們剛剛講的"}}
	for i := range 40 {
		at := int64(91_100 + i*900)
		cues = append(cues, Cue{ID: int64(i + 3), StartMS: at, EndMS: at + 60, Text: "and that is what we do"})
	}
	if off := Misplaced(cues); len(off) != 0 {
		t.Errorf("out of place: %v", off)
	}
}

func TestListeningStaysWithinItsBudget(t *testing.T) {
	texts := []string{}
	for i := range 60 {
		texts = append(texts, fmt.Sprintf("第%d段提到 Kubernetes 的設定。", i))
	}
	m := &model{t: t}
	tools := m.tools()
	tools.Independent, tools.ListenMS = true, 50000
	spent := int64(0)
	tools.Listen = func(clip Clip) (string, error) {
		if length := clip.EndMS - clip.StartMS; length > clipMaxMS {
			t.Errorf("clip of %d ms", length)
		}
		spent += clip.EndMS - clip.StartMS
		return "", nil
	}
	result := mustRun(t, cuesOf(texts...), Options{Rounds: 7}, tools)
	if spent == 0 || spent > tools.ListenMS || result.HeardMS != spent {
		t.Fatalf("listened to %d of %d ms, reported %d", spent, tools.ListenMS, result.HeardMS)
	}
}

func TestSilentSpeechServiceIsLeftAlone(t *testing.T) {
	texts := []string{}
	for i := range 100 {
		texts = append(texts, fmt.Sprintf("第%d段提到 Kubernetes 的設定。", i))
	}
	m := &model{t: t}
	tools := m.tools()
	attempts, notes := 0, 0
	tools.Independent, tools.ListenMS = true, 3600000
	tools.Listen = func(Clip) (string, error) { attempts++; return "", errors.New("503") }
	tools.Note = func(string) { notes++ }
	result := mustRun(t, cuesOf(texts...), Options{Rounds: 7}, tools)
	if attempts != clipMisses || notes == 0 || result.Stopped != StoppedClean {
		t.Fatalf("%d attempts, %d notes, stopped %q", attempts, notes, result.Stopped)
	}
}

func TestSimplifiedTextIsConvertedWithoutAModel(t *testing.T) {
	m := &model{t: t}
	result := mustRun(t, cuesOf("谢谢大家，我们下周见。", "皇后走了三公里。", "他的头发很长，里面有面条。"), Options{Rounds: 1}, m.tools())
	want := map[int64]string{1: "謝謝大家，我們下週見。", 3: "他的頭髮很長，裡面有麵條。"}
	if !reflect.DeepEqual(result.Texts, want) || len(result.Changes) != 0 {
		t.Fatalf("texts %v, changes %+v", result.Texts, result.Changes)
	}
}

func TestMarksOfAChineseTranscriptAreFullWidth(t *testing.T) {
	// The reader repairs a word and writes the comma the way it always does.
	m := &model{t: t, reads: replaces("過渡擬合，", "過度擬合,"), picks: prefers("過度")}
	result := mustRun(t, cuesOf("這是過渡擬合,很常見", "好,我們繼續", "OK, let's go."), Options{Rounds: 7}, m.tools())
	want := map[int64]string{1: "這是過度擬合，很常見", 2: "好，我們繼續"}
	if !reflect.DeepEqual(result.Texts, want) || len(result.Changes) != 1 || result.Rounds[0].Tidied != 0 {
		t.Fatalf("texts %v, changes %+v, rounds %+v", result.Texts, result.Changes, result.Rounds)
	}

	// A model that answers in Simplified Chinese does not turn the cue back.
	m = &model{t: t, picks: prefers("過度", "过度"), reads: func(_ int, text, _ string) string {
		if strings.Contains(text, "過渡") {
			return "这是过度拟合,很常见"
		}
		return ""
	}}
	result = mustRun(t, cuesOf("這是過渡擬合，很常見"), Options{Rounds: 7}, m.tools())
	if got := result.Texts[1]; got != "這是過度擬合，很常見" {
		t.Fatalf("a Simplified reply was written as %q", got)
	}

	m = &model{t: t}
	result = mustRun(t, cuesOf("So, what is regularization?", "It keeps the weights small."), Options{Rounds: 1}, m.tools())
	if len(result.Texts) != 0 {
		t.Fatalf("an English transcript was rewritten: %v", result.Texts)
	}
}

func TestDecidedCuesAreLeftAlone(t *testing.T) {
	m := &model{t: t, reads: replaces("過渡", "過度"), picks: prefers("過度")}
	result := mustRun(t, cuesOf("過渡擬合很常見。", "怎麼避免過渡擬合？", "谢谢大家。"),
		Options{Rounds: 7, Decided: map[int64]bool{1: true, 3: true}, Language: "zh"}, m.tools())
	if !reflect.DeepEqual(result.Texts, map[int64]string{2: "怎麼避免過度擬合？"}) {
		t.Fatalf("texts = %v", result.Texts)
	}
}

func TestDictionaryRuleNeedsNoVote(t *testing.T) {
	m := &model{t: t, reads: replaces("扣八", "Kubernetes"), picks: func(string, string, string) string { return "?" }}
	result := mustRun(t, cuesOf("我們把服務放到扣八上面。", "謝謝大家。"),
		Options{Rounds: 7, Dictionary: []ai.GlossaryTerm{{Source: "扣八", Target: "Kubernetes"}}}, m.tools())
	if result.Texts[1] != "我們把服務放到Kubernetes上面。" {
		t.Fatalf("texts = %v", result.Texts)
	}
}

func TestRepairSpreadsToTheSameMistakeElsewhere(t *testing.T) {
	m := &model{t: t, reads: func(_ int, text, _ string) string {
		if strings.HasPrefix(text, "第一步") {
			return strings.Replace(text, "角焦", "繳交", 1)
		}
		return ""
	}, picks: prefers("繳交")}
	result := mustRun(t, cuesOf("第一步先角焦作業。", "中間還有別的事。", "記得準時角焦報告。"), Options{Rounds: 7}, m.tools())
	want := map[int64]string{1: "第一步先繳交作業。", 3: "記得準時繳交報告。"}
	if !reflect.DeepEqual(result.Texts, want) {
		t.Fatalf("texts = %v", result.Texts)
	}
}

func TestRepairSpreadsOnlyToWordsThatSoundAlike(t *testing.T) {
	// The judge takes the new words wherever they are offered, because both read well.
	for _, c := range []struct {
		wrong, right string
		cues         []string
		want         map[int64]string
	}{
		{"一個", "一種", []string{"這是一個流程。", "謝謝大家。", "先休息一下。", "我們再看下去。", "還有別的事。", "這裡有一個問題。", "再舉一個例子。"},
			map[int64]string{1: "這是一種流程。"}},
		{"達利", "DALL-E", []string{"這是達利畫的。", "謝謝大家。", "先休息一下。", "我們再看下去。", "還有別的事。", "再來看達利的架構。"},
			map[int64]string{1: "這是 DALL-E 畫的。", 6: "再來看 DALL-E 的架構。"}},
		// Numbers sound alike too, but every one of them has to be heard.
		{"十四", "四十", []string{"這是十四個人。", "謝謝大家。", "先休息一下。", "我們再看下去。", "還有別的事。", "一共有十四個問題。"},
			map[int64]string{1: "這是四十個人。"}},
	} {
		m := &model{t: t, picks: prefers(c.right), reads: func(_ int, text, _ string) string {
			if strings.HasPrefix(text, "這是") {
				return strings.Replace(text, c.wrong, c.right, 1)
			}
			return ""
		}}
		result := mustRun(t, cuesOf(c.cues...), Options{Rounds: 7}, m.listening(strings.Replace(c.cues[0], c.wrong, c.right, 1)))
		for id, text := range result.Texts {
			result.Texts[id] = squash(text)
		}
		for id, text := range c.want {
			c.want[id] = squash(text)
		}
		if !reflect.DeepEqual(result.Texts, c.want) {
			t.Errorf("%s for %s: %v, want %v", c.right, c.wrong, result.Texts, c.want)
		}
	}
}

func TestRepairSpreadsInItsFinalWording(t *testing.T) {
	// Both cues first become 評證. Only one is noticed again and becomes 憑證.
	m := &model{t: t, picks: prefers("憑證", "評證"), reads: func(round int, text, _ string) string {
		if round > 1 && strings.HasPrefix(text, "我們") {
			return strings.Replace(text, "評證", "憑證", 1)
		}
		return strings.Replace(text, "平正", "評證", 1)
	}}
	result := mustRun(t, cuesOf("上週的平正過期。", "中間還有別的事。", "我們會自動更新平正。"), Options{Rounds: 7}, m.tools())
	want := map[int64]string{1: "上週的憑證過期。", 3: "我們會自動更新憑證。"}
	if !reflect.DeepEqual(result.Texts, want) {
		t.Fatalf("texts = %v", result.Texts)
	}
}

func TestSingleCharacterRepairSpreadsWithItsNeighbour(t *testing.T) {
	m := &model{t: t, picks: prefers("訓練集", "年級", "做得好", "我做的"), reads: func(_ int, text, _ string) string {
		if strings.HasPrefix(text, "先看") {
			return strings.NewReplacer("訓練級", "訓練集", "做的好", "做得好").Replace(text)
		}
		return ""
	}}
	asked := 0
	picks := m.picks
	m.picks = func(a, b, heard string) string {
		if strings.Contains(a, "我做") {
			asked++ // 的 and 得 depend on the sentence they stand in
		}
		return picks(a, b, heard)
	}
	result := mustRun(t, cuesOf("先看訓練級的誤差，做的好不好。", "他們是同年級的學生。", "訓練級的資料要夠多。", "這是我做的投影片。"), Options{Rounds: 7}, m.tools())
	want := map[int64]string{1: "先看訓練集的誤差，做得好不好。", 3: "訓練集的資料要夠多。"}
	if !reflect.DeepEqual(result.Texts, want) || asked != 0 {
		t.Fatalf("texts = %v, %d questions about 我做的", result.Texts, asked)
	}
}

func TestLaterRoundsLeaveThePunctuationAlone(t *testing.T) {
	// Somebody moves a comma in every round, and drops the full stop.
	m := &model{t: t, picks: prefers("過度"), reads: func(round int, text, _ string) string {
		if strings.HasPrefix(text, "這") {
			return []string{"這，就是過度擬合", "這就是，過度擬合", "這就是過度，擬合"}[min(round, 3)-1]
		}
		if round == 2 {
			return strings.Replace(text, "雜訓", "雜訊", 1)
		}
		return ""
	}}
	m.picks = prefers("過度", "雜訊")
	result := mustRun(t, cuesOf("這就是過渡擬合。", "模型把雜訓記住了。"), Options{Rounds: 7}, m.tools())
	if got := result.Texts[1]; got != "這就是，過度擬合。" || len(result.Rounds) != 3 || result.Rounds[2].Tidied != 0 {
		t.Fatalf("cue 1 = %q, rounds %+v", got, result.Rounds)
	}
}

func TestClosed(t *testing.T) {
	for _, c := range [][3]string{
		{"謝謝大家。", "謝謝大家", "謝謝大家。"}, {"謝謝大家。", "謝謝大家，", "謝謝大家，"}, {"謝謝大家", "謝謝各位", "謝謝各位"},
		{"成長 12%。", "成長了 12%", "成長了 12%。"}, {"So we...", "So we", "So we"}, {"Why?", "Why", "Why?"}, {"嗯。", "", ""},
	} {
		if got := closed(c[0], c[1]); got != c[2] {
			t.Errorf("closed(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestUnreadableRepliesOnlyCostTheirOwnCues(t *testing.T) {
	m := &model{t: t, reads: replaces("過渡", "過度"), picks: prefers("過度"),
		broken: func(prompt string) bool { return strings.Contains(prompt, `"id":1,`) }}
	notes := []string{}
	tools := m.tools()
	tools.Note = func(text string) { notes = append(notes, text) }
	result := mustRun(t, cuesOf(lecture...), Options{Rounds: 7}, tools)
	if result.Texts[2] != "這就是過度擬合的典型症狀。" || len(notes) == 0 {
		t.Fatalf("texts %v, notes %q", result.Texts, notes)
	}
}

func TestInterruptedRunContinuesWithoutRepeatingCalls(t *testing.T) {
	build := func() *model {
		return &model{t: t, reads: replaces("過渡", "過度", "雜訓", "雜訊"), picks: prefers("過度", "雜訊")}
	}
	cues := cuesOf("這就是過渡擬合。", "模型把雜訓背了下來。", "謝謝大家。")
	whole := build()
	want := mustRun(t, cues, Options{Rounds: 7}, whole.tools())

	calls, stop := 0, errors.New("server restarts")
	var saved []byte
	for {
		m := build()
		tools := m.tools()
		tools.Save = func(state *State) (err error) {
			if saved, err = json.Marshal(state); err != nil {
				return err
			}
			if state.Phase != phaseDone {
				return stop
			}
			return nil
		}
		var state *State
		if saved != nil {
			state = &State{}
			if err := json.Unmarshal(saved, state); err != nil {
				t.Fatal(err)
			}
		}
		result, err := Run(cues, Options{Rounds: 7}, tools, state)
		calls += m.calls
		if err == nil {
			if !reflect.DeepEqual(result, want) {
				t.Fatalf("resumed result %+v\nwant %+v", result, want)
			}
			break
		}
		if !errors.Is(err, stop) || calls > 100 {
			t.Fatalf("after %d calls: %v", calls, err)
		}
	}
	if calls != whole.calls {
		t.Fatalf("%d calls with restarts, %d without", calls, whole.calls)
	}
}

func TestStateOfAnotherTranscriptIsIgnored(t *testing.T) {
	m := &model{t: t}
	stale := &State{Digest: "something else", Phase: phaseDone, Texts: map[int64]string{1: "舊的文字"}}
	result, err := Run(cuesOf(lecture...), Options{Rounds: 7}, m.tools(), stale)
	if err != nil || len(result.Texts) != 0 || m.calls == 0 {
		t.Fatalf("texts %v, %d calls, %v", result.Texts, m.calls, err)
	}
}

func TestWorkersDoNotChangeTheResult(t *testing.T) {
	texts := []string{}
	for i := range 200 {
		texts = append(texts, fmt.Sprintf("第%d次談到過渡擬合。", i))
	}
	results := []*Result{}
	for _, workers := range []int{1, 6} {
		m := &model{t: t, reads: replaces("過渡", "過度"), picks: prefers("過度")}
		tools := m.tools()
		tools.Workers = workers
		results = append(results, mustRun(t, cuesOf(texts...), Options{Rounds: 7}, tools))
	}
	if !reflect.DeepEqual(results[0], results[1]) || len(results[0].Texts) != len(texts) {
		t.Fatalf("results differ, or %d of %d repaired", len(results[0].Texts), len(texts))
	}
}

func TestCheckStopsTheRun(t *testing.T) {
	m := &model{t: t}
	tools := m.tools()
	cancelled := errors.New("cancelled")
	tools.Check = func() error { return cancelled }
	if _, err := Run(cuesOf(lecture...), Options{Rounds: 7}, tools, nil); !errors.Is(err, cancelled) || m.calls != 0 {
		t.Fatalf("err %v after %d calls", err, m.calls)
	}
}

func TestEmptyTranscript(t *testing.T) {
	m := &model{t: t}
	result := mustRun(t, cuesOf("", "  "), Options{Rounds: 7}, m.tools())
	if m.calls != 0 || result.Stopped != StoppedClean || len(result.Rounds) != 0 {
		t.Fatalf("%d calls, %+v", m.calls, result)
	}
}

func TestClipIsDividedBySound(t *testing.T) {
	cues := cuesOf("但是不會變成0", "在secure learning裡面", "L2政策化的線性回歸叫做", "Ridge", "L1的版本叫做Lesson")
	r := &run{cues: cues, at: map[int64]int{}, chinese: true, state: &State{}}
	for i, cue := range cues {
		r.at[cue.ID] = i
	}
	r.prepare()
	r.assign(Clip{StartMS: 3900, EndMS: 20500}, "零。在 scikit-learn 里面呢,L2正则化的线性回归叫做Ridge,L1的版本叫做Lasso,这里有")
	want := map[int64]string{2: "在 scikit-learn 裡面呢", 3: "L2正則化的線性迴歸叫做", 4: "Ridge", 5: "L1的版本叫做Lasso"}
	if !reflect.DeepEqual(r.state.Heard, want) {
		t.Fatalf("heard = %v", r.state.Heard)
	}
}

func TestCompleteEntriesOfABrokenReply(t *testing.T) {
	for name, tc := range map[string]struct{ raw, want string }{
		"cut off in an entry": {`{"fixes":[{"id":1,"text":"甲"},{"id":2,"te`, `{"fixes":[{"id":1,"text":"甲"}]}`},
		"cut off in the second list": {`{"fixes":[{"id":1}],"doubts":[{"id":2,"quote":"]}"},{"id":3`,
			`{"fixes":[{"id":1}],"doubts":[{"id":2,"quote":"]}"}]}`},
		// A small model escaped the closing quotation mark and then only sent spaces.
		"never closed a string": {`{"fixes":[{"id":26,"why":"術語"},{"id":30,"why":"修正「拆數」為「參數\"}]}   `,
			`{"fixes":[{"id":26,"why":"術語"}]}`},
		"nested lists":        {`{"terms":[{"term":"a","heard":["b"]},{"term":"c","heard":["d"`, `{"terms":[{"term":"a","heard":["b"]}]}`},
		"brackets mixed up":   {`{"answers":[{"n":1}},{"n":2}]}`, `{"answers":[{"n":1}]}`},
		"nothing was whole":   {`{"fixes":[{"id":1,"text":"甲`, ""},
		"no JSON":             {"抱歉，我無法回答", ""},
		"empty lists and cut": {`{"fixes":[],"doubts":[`, ""},
	} {
		if got := completeEntries(tc.raw); got != tc.want {
			t.Errorf("%s: %s\nwant %s", name, got, tc.want)
		}
	}
}

// A reply that breaks off twice still contributes what it finished.
func TestBrokenOffReplyKeepsItsCompleteFixes(t *testing.T) {
	m := &model{t: t, reads: replaces("過渡擬合", "過度擬合"), picks: prefers("過度")}
	tools := m.tools()
	tools.Complete = func(messages []ai.Message, jsonMode bool) (string, error) {
		reply, err := m.complete(messages, jsonMode)
		if messages[0].Content == readSystem && strings.Contains(reply, `"fixes":[{`) {
			reply = strings.Replace(reply, `}]`, `},{"id":3,"text":"模型把`, 1)
		}
		return reply, err
	}
	notes := []string{}
	tools.Note = func(text string) { notes = append(notes, text) }
	result := mustRun(t, cuesOf(lecture...), Options{Rounds: 7}, tools)
	if got := result.Texts[2]; got != "這就是過度擬合的典型症狀。" {
		t.Fatalf("cue 2 = %q", got)
	}
	if len(notes) != len(result.Rounds) {
		t.Fatalf("a usable reply needs no notice: %v", notes)
	}
}
