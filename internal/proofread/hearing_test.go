package proofread

import (
	"strings"
	"testing"
)

// What a second recogniser wrote is one opinion more, not the truth: against a strong
// transcript most of what it heard otherwise was its own mistake.
func TestWhatTheSecondHearingCanTell(t *testing.T) {
	const first, next = "first", "next"
	for name, c := range map[string]struct {
		said, proposed, heard, judge string
		text                         string
		asked, minor                 int
	}{
		"the same sound, and the judge is torn": {
			said: "輸出斷這個符號。", proposed: "輸出段這個符號。", heard: "輸出段這個符號", judge: first, asked: 1},
		"the same sound, and the judge is sure": {
			said: "請你在說一次。", proposed: "請你再說一次。", heard: "請你在說一次", judge: next, text: "請你再說一次。"},
		"another word was heard, and the judge is torn": {
			said: "接著看天氣辨識。", proposed: "接著看機器辨識。", heard: "接著看機器辨識", judge: first, asked: 1},
		"another word was heard, and the judge is sure": {
			said: "接著看天氣辨識。", proposed: "接著看機器辨識。", heard: "接著看機器辨識", judge: next, text: "接著看機器辨識。"},
		"a guess nobody heard": {
			said: "我們先假設商號就是方法。", proposed: "我們先假設模型就是方法。", heard: "我們先假設上號就是方法", judge: next, minor: 1},
		"a guess against what both heard": {
			said: "接著看天氣辨識。", proposed: "接著看機器辨識。", heard: "接著看天氣辨識", judge: next, minor: 1},
		"words both heard are not dropped": {
			said: "接著我們漢看辨識。", proposed: "接著我們看辨識。", heard: "接著我們漢看辨識", judge: next, minor: 1},
		"English was misheard more often": {
			said: "接著看 tension 辨識。", proposed: "接著看 mechanism 辨識。", heard: "接著看 tangent 辨識", judge: next, asked: 1},
	} {
		m := &model{t: t, reads: func(_ int, text, _ string) string {
			if text == c.said {
				return c.proposed
			}
			return ""
		}, picks: func(a, b, _ string) string {
			if c.judge == next && strings.Contains(unmark(b), strings.TrimSuffix(c.proposed, "。")) {
				return b
			}
			return a
		}}
		result := mustRun(t, cuesOf(c.said, "謝謝大家。"), Options{Rounds: 7}, m.listening(c.heard+",謝謝大家"))
		if result.Texts[1] != c.text || len(result.Doubts) != c.asked || len(result.Minor) != c.minor {
			t.Errorf("%s: text %q, asked %+v, minor %+v", name, result.Texts[1], result.Doubts, result.Minor)
		}
	}
}

// The budget for listening runs out. What nobody has listened to is not worth a person's
// time when the model only had an idea.
func TestIdeasNobodyListenedToAreNotAsked(t *testing.T) {
	for said, c := range map[string]struct {
		proposed string
		asked    int
	}{
		"你還去拍數字人什麼的。":      {"你還去拍短影音什麼的。", 0}, // other words altogether
		"這次的重點其實已經很清楚。":    {"這次的重點其實很清楚。", 0},
		"接著看 tension 的例子。": {"接著看 mechanism 的例子。", 1},
	} {
		m := &model{t: t, reads: replaces(said, c.proposed), picks: func(a, b, _ string) string {
			if unmark(b) == c.proposed {
				return b
			}
			return a
		}}
		tools := m.listening("")
		tools.ListenMS = 0
		if result := mustRun(t, cuesOf(said, "謝謝大家。"), Options{Rounds: 7}, tools); len(result.Texts) != 0 || len(result.Doubts) != c.asked {
			t.Errorf("%s: texts %v, doubts %+v", said, result.Texts, result.Doubts)
		}
	}
}
