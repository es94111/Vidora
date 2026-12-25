package proofread

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The overview knows what a term is heard as. Whoever reads a few lines at a time does not
// see it, so every place is put to the judge.
func TestMistakesTheOverviewFoundAreRepairedEverywhere(t *testing.T) {
	talk := []string{"現在是藝人公司的時代。", "所以藝人公司怎麼創業？", "老錢為什麼有錢？", "謝謝大家。"}
	for name, c := range map[string]struct {
		picks func(a, b, heard string) string
		want  map[int64]string
	}{
		"the judge agrees":   {prefers("一人公司"), map[int64]string{1: "現在是一人公司的時代。", 2: "所以一人公司怎麼創業？"}},
		"the judge does not": {prefers("藝人公司"), map[int64]string{}},
		"the judge is torn":  {func(a, _, _ string) string { return a }, map[int64]string{}},
	} {
		// 老錢思維 is no other way to hear 老錢.
		m := &model{t: t, misheard: map[string][]string{"一人公司": {"藝人公司"}, "老錢思維": {"老錢"}}, picks: c.picks}
		result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, hearing(m, talk, true))
		if !reflect.DeepEqual(result.Texts, c.want) || len(result.Doubts) != 0 {
			t.Errorf("%s: texts %v, doubts %+v", name, result.Texts, result.Doubts)
		}
	}
}

func TestTheSameMistakeInTheSameLineIsRepairedToo(t *testing.T) {
	talk := []string{"這就是過渡擬合，過渡擬合很常見。", "過度擬合怎麼解決？", "先看過度擬合的例子。", "謝謝大家。"}
	m := &model{t: t, reads: func(_ int, text, _ string) string {
		if text == talk[0] {
			return strings.Replace(text, "過渡", "過度", 1)
		}
		return ""
	}, picks: func(a, b, _ string) string {
		if strings.Count(unmark(a), "過渡") < strings.Count(unmark(b), "過渡") {
			return a
		}
		return b
	}}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.tools())
	if want := map[int64]string{1: "這就是過度擬合，過度擬合很常見。"}; !reflect.DeepEqual(result.Texts, want) {
		t.Errorf("texts %v", result.Texts)
	}
}

// Nobody spells a name out. Models put in what they have read about, a second recogniser
// what it knows, and neither is a reason to change it. It is one question, with every way
// the name was written, and there is none about a name that everybody wrote alike.
func TestNamesAreAskedAboutOnceAndNeverGuessed(t *testing.T) {
	talk := []string{"這位是家豪跟美玲。", "像我們的嘉豪都很努力。", "有時候佳豪還會煮菜。", "欸 Kevin 你有多少粉絲？", "淑芬也覺得時間很快。", "後來 Kevin 就辭職了。"}
	heard := []string{"這位是加豪跟美玲。", "像我們的加豪都很努力。", "有時候佳豪還會煮菜。", "欸 Devin 你有多少粉絲？", "淑芬也覺得時間很快。", "後來 Kevin 就辭職了。"}
	m := &model{t: t, people: []string{"家豪", "嘉豪", "佳豪", "美玲", "Kevin", "淑芬"},
		reads: replaces("嘉豪", "佳豪", "Kevin", "Devin", "家豪", "加豪"), picks: prefers("佳豪", "Devin", "加豪")}
	cues := cuesOf(talk...)
	result := mustRun(t, cues, Options{Rounds: 7, Theme: "德文老師的創業課"}, hearing(m, heard, true))
	if len(result.Texts) != 0 || len(result.Doubts) != 0 || len(result.Names) != 2 {
		t.Fatalf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
	report := NewReport(cues, Options{Rounds: 7}, true, nil, result)
	texts := textsOf(cues, result.Texts)
	offered := [][]string{}
	for _, item := range report.Items {
		ways := append([]string{item.Quote}, item.Rivals(texts)...)
		slices.Sort(ways)
		offered = append(offered, ways)
	}
	slices.SortFunc(offered, func(a, b []string) int { return len(a) - len(b) })
	if want := [][]string{{"Devin", "Kevin"}, {"佳豪", "加豪", "嘉豪", "家豪"}}; !reflect.DeepEqual(offered, want) {
		t.Errorf("offered %q", offered)
	}
	for _, item := range report.Items {
		after := answered(t, report, item.ID, Decision{Action: ActionEdit, Text: map[bool]string{true: "Gavin", false: "嘉濠"}[item.Quote == "Kevin"]}, texts)
		texts = after
	}
	if got := []string{texts[1], texts[2], texts[3], texts[4], texts[6]}; !slices.Equal(got, []string{"這位是嘉濠跟美玲。", "像我們的嘉濠都很努力。", "有時候嘉濠還會煮菜。", "欸 Gavin 你有多少粉絲？", "後來 Gavin 就辭職了。"}) {
		t.Errorf("after the answers %q", got)
	}
}

// A name is still repaired where the talk itself shows how it is written.
func TestARareMishearingOfANameIsRepaired(t *testing.T) {
	talk := []string{"歡迎志明同學。", "志明拍了很多影片。", "後來志明也辭職了。", "所以致明覺得很輕鬆。", "謝謝大家。"}
	m := &model{t: t, people: []string{"志明", "致明"}, reads: replaces("致明", "志明"), picks: prefers("志明")}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, hearing(m, talk, true))
	if want := map[int64]string{4: "所以志明覺得很輕鬆。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Names) != 0 {
		t.Errorf("texts %v, names %+v", result.Texts, result.Names)
	}
}

// Sandy is not Mandy, and two names the speaker lists one after the other are two people.
// One answer for both would rename somebody. Mikki and Micky sound the same.
func TestPeopleWithSimilarNamesStayApart(t *testing.T) {
	talk := []string{"歡迎 Mandy 加入。", "Sandy 說很放鬆。", "謝謝 Mandy 跟大家。", "Lina、Lisa 都到了。", "Lisa 也想問。", "Lina 先回答。", "Mikki 打了卡。", "Micky 也在。"}
	m := &model{t: t, people: []string{"Mandy", "Sandy", "Lina", "Lisa", "Mikki", "Micky"}}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, hearing(m, talk, true))
	if want := []Name{{Text: "Micky", Spellings: []string{"Mikki"}, Cues: []int64{7, 8}}}; !reflect.DeepEqual(result.Names, want) {
		t.Errorf("names %+v", result.Names)
	}
}
