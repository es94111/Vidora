package proofread

import (
	"reflect"
	"testing"
)

// A term the talk uses again and again is known from the whole of it. One sentence often
// does not show it, so the judge has to be against it, and the second recogniser too.
func TestAnEstablishedTermIsPutRightInEveryPlace(t *testing.T) {
	talk := []string{"歡迎來到讀書會的直播。", "讀書會每個月見面。", "也有讀書會的同學。", "還是毒書會的直播呢？", "謝謝大家。"}
	fixed, kept := map[int64]string{4: "還是讀書會的直播呢？"}, map[int64]string{}
	torn := func(a, _, _ string) string { return a }
	for name, c := range map[string]struct {
		wrong, right, heard string
		picks               func(a, b, heard string) string
		want                map[int64]string
	}{
		"the judge is torn":                             {"毒書會", "讀書會", "毒書會", torn, fixed},
		"the judge is against it, and it sounds alike":  {"毒書會", "讀書會", "讀書會", prefers("毒書會"), kept},
		"another mishearing of the same term":           {"圖書會", "讀書會", "毒書會", prefers("圖書會"), fixed},
		"both recognisers and the judge are against it": {"圖書會", "讀書會", "圖書會", prefers("圖書會"), kept},
		"both recognisers are, and the judge is torn":   {"圖書會", "讀書會", "圖書會", torn, kept},
	} {
		lines := append([]string{}, talk...)
		lines[3] = "還是" + c.wrong + "的直播呢？"
		m := &model{t: t, misheard: map[string][]string{c.right: {"毒書會", "圖書會"}}, picks: c.picks}
		result := mustRun(t, cuesOf(lines...), Options{Rounds: 7}, hearing(m, lines, true, c.wrong, c.heard))
		if !reflect.DeepEqual(result.Texts, c.want) {
			t.Errorf("%s: texts %v, doubts %+v", name, result.Texts, result.Doubts)
		}
	}
}

// 九十浪 is how 久石讓 sounds. There is no number in it, so none is changed.
func TestANumeralInAMisheardNameIsNoNumber(t *testing.T) {
	talk := []string{"九十浪的音樂很美。", "後來九十浪又寫了一首。", "所以久石讓很有名。", "久石讓寫過很多歌。", "大家都聽過久石讓。", "謝謝大家。"}
	m := &model{t: t, misheard: map[string][]string{"久石讓": {"九十浪"}}, picks: prefers("久石讓")}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, hearing(m, talk, true))
	if want := map[int64]string{1: "久石讓的音樂很美。", 2: "後來久石讓又寫了一首。"}; !reflect.DeepEqual(result.Texts, want) {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	for _, c := range []struct {
		from, to string
		facts    bool
	}{{"九十浪", "久石讓", false}, {"四十個", "十四個", true}, {"三十", "四十", true}, {"十", "是", true}, {"一起", "七起", true}} {
		if got := changesFacts(c.from, c.to); got != c.facts {
			t.Errorf("%s for %s: %v", c.to, c.from, got)
		}
	}
}

// The reader may turn one mishearing into another the overview knows. It is looked at in
// the next reading, although the pair was judged before.
func TestAKnownMistakeThatTurnsUpLaterIsRepaired(t *testing.T) {
	talk := []string{"讀書會的直播。", "讀書會每個月見面。", "也有讀書會的同學。", "這是毒書會的名單。", "還是吐數會的直播。", "謝謝大家。"}
	m := &model{t: t, misheard: map[string][]string{"讀書會": {"毒書會"}}, reads: replaces("吐數會", "毒書會"), picks: prefers("讀書會", "毒書會")}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.tools())
	if want := map[int64]string{4: "這是讀書會的名單。", 5: "還是讀書會的直播。"}; !reflect.DeepEqual(result.Texts, want) {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// Which small word was said hardly changes a sentence, and the second recogniser is wrong
// about it as often as the first.
func TestSmallWordsAreNotTraded(t *testing.T) {
	for said, heard := range map[string]string{
		"下雨天我待在家裡。": "下雨天然後待在家裡。", "他們當然同意這個價錢。": "他們跟他同意這個價錢。", "所以那個你先不要管。": "所以這個你先不要管。",
	} {
		m := &model{t: t, reads: replaces(said, heard), picks: func(a, b, _ string) string {
			if unmark(b) == heard {
				return b
			}
			return a
		}}
		result := mustRun(t, cuesOf(said, "謝謝大家。"), Options{Rounds: 7}, m.listening(heard+"謝謝大家"))
		if len(result.Texts) != 0 || len(result.Doubts) != 0 {
			t.Errorf("%q against %q: texts %v, doubts %+v", said, heard, result.Texts, result.Doubts)
		}
	}
	// The same sound is a matter of grammar, and a denial is no small word.
	for said, right := range map[string]string{"請你在說一次。": "請你再說一次。", "我們要一起去。": "我們不要一起去。"} {
		m := &model{t: t, reads: replaces(said, right), picks: func(a, b, _ string) string {
			if unmark(b) == right {
				return b
			}
			return a
		}}
		if result := mustRun(t, cuesOf(said, "謝謝大家。"), Options{Rounds: 7}, m.listening(right+"謝謝大家")); len(result.Texts)+len(result.Doubts) == 0 {
			t.Errorf("%q was left alone", said)
		}
	}
}
