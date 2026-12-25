package proofread

import (
	"reflect"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// The owner knows how his recordings go wrong. 人文 is usually the name 仁文 there, so it
// takes a sentence about the other word to keep it, and nobody is asked.
func TestTheOwnersAdviceStandsUnlessTheSentenceSpeaksAgainstIt(t *testing.T) {
	talk := []string{"人文是三分。", "謝謝人文。", "人文素養很重要。", "今天先到這裡。"}
	m := &model{t: t, people: []string{"人文"}, picks: func(a, b, _ string) string {
		switch {
		case strings.Contains(a, "素養"):
			return prefers("人文")(a, b, "")
		case strings.Contains(a, "三分"):
			return prefers("仁文")(a, b, "")
		}
		return "?"
	}}
	options := Options{Rounds: 7, Advice: []Pair{{From: "人文", To: "仁文"}}}
	result := mustRun(t, cuesOf(talk...), options, hearing(m, talk, true))
	if want := map[int64]string{1: "仁文是三分。", 2: "謝謝仁文。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts)+len(result.Names) != 0 {
		t.Errorf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
}

// It holds in every language, also where the table has nothing to say.
func TestAdviceHoldsInEveryLanguage(t *testing.T) {
	talk := []string{"We ask cloud to write the tests.", "Then cloud opens a pull request.", "The files stay in the cloud storage."}
	m := &model{t: t, picks: func(a, b, _ string) string {
		if strings.Contains(a, "storage") {
			return prefers("cloud")(a, b, "")
		}
		return prefers("Claude")(a, b, "")
	}}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7, Language: "en", Advice: []Pair{{From: "cloud", To: "Claude"}}}, m.tools())
	if want := map[int64]string{1: "We ask Claude to write the tests.", 2: "Then Claude opens a pull request."}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts)+len(result.Names) != 0 {
		t.Errorf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
}

// A word the owner calls right stays, whatever a model makes of it, and also inside a word
// the table would put right.
func TestWordsTheOwnerCallsRightStay(t *testing.T) {
	talk := []string{"常做才會進步。", "毛金屬很好聽。", "過渡擬合怎麼辦？"}
	m := &model{t: t, reads: replaces("常做", "創作", "過渡", "過度"), picks: func(a, b, _ string) string {
		if strings.Contains(a+b, "常") {
			t.Errorf("asked about %s and %s", a, b)
		}
		return prefers("創作", "毛巾", "過度")(a, b, "")
	}}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7, Advice: []Pair{{From: "常做", To: "常做"}, {From: "毛金屬", To: "毛金屬"}}}, m.tools())
	if want := map[int64]string{3: "過度擬合怎麼辦？"}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts)+len(result.Minor) != 0 {
		t.Errorf("texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
}

// The rules for the transcription are applied to the letter here as well, so that an old
// transcript gets the ones that were added since.
func TestRulesAreAppliedToOldTranscripts(t *testing.T) {
	talk := []string{"歡迎王小名老師。", "小名是他的綽號。", "這是 cat，不是 Cat。"}
	m := &model{t: t}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7, Dictionary: []ai.GlossaryTerm{{Source: "王小名老師", Target: "王曉明老師"}, {Source: "Cat", Target: "CAT"}}}, m.tools())
	if want := map[int64]string{1: "歡迎王曉明老師。", 3: "這是 cat，不是 CAT。"}; !reflect.DeepEqual(result.Texts, want) {
		t.Errorf("texts %v", result.Texts)
	}
}

// A dictionary grows over the years. A request carries only what this recording has.
func TestOnlyWordsOfThisRecordingAreSent(t *testing.T) {
	m := &model{t: t}
	mustRun(t, cuesOf("歡迎人文同學。", "謝謝大家。"), Options{Rounds: 1,
		Advice:     []Pair{{From: "人文", To: "仁文"}, {From: "貝兒", To: "貝爾"}, {From: "林語辰", To: "林語辰"}},
		Dictionary: []ai.GlossaryTerm{{Source: "艾玲老師", Target: "艾凌老師"}}}, m.tools())
	all := strings.Join(m.prompts, "\n")
	for words, sent := range map[string]bool{"人文 → 仁文": true, "林語辰": true, "貝兒": false, "艾玲": false} {
		if strings.Contains(all, words) != sent {
			t.Errorf("%s: sent %v, want %v", words, !sent, sent)
		}
	}
}
