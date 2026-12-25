package proofread

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Whether two ways to write a word are one word is a question about the whole talk. Asked
// about one sentence at a time, the judge kept what read well there, and one term stood in
// the subtitles in three ways.
func TestAWordIsSettledForTheWholeTalk(t *testing.T) {
	talk := []string{"歡迎來到讀書會。", "讀書會每個月見面。", "也有讀書會的同學。", "還是圖書會的直播呢？", "圖書會的學長來了。", "謝謝大家。"}
	one, fixed := func(_, _ string) string { return "讀書會" }, map[int64]string{4: "還是讀書會的直播呢？", 5: "讀書會的學長來了。"}
	for name, c := range map[string]struct {
		change func(m *model, talk []string)
		unites func(a, b string) string
		want   map[int64]string
	}{
		"one word, whatever the judge says": {func(*model, []string) {}, one, fixed},
		"two words":                         {func(m *model, _ []string) { m.picks = prefers("讀書會") }, func(_, _ string) string { return "" }, map[int64]string{}},
		"the other word is the right one":   {func(*model, []string) {}, func(_, _ string) string { return "圖書會" }, map[int64]string{}},
		"the model names the first of two":  {func(*model, []string) {}, func(a, _ string) string { return a }, map[int64]string{}},
		"the term is rare":                  {func(_ *model, talk []string) { talk[1], talk[2] = "每個月見面。", "也有同學。" }, one, map[int64]string{}},
		"a person's name":                   {func(m *model, _ []string) { m.people = []string{"圖書會"} }, one, map[int64]string{}},
		"somebody has settled a line":       {func(*model, []string) {}, one, map[int64]string{4: fixed[4]}},
	} {
		lines := slices.Clone(talk)
		m := &model{t: t, misheard: map[string][]string{"讀書會": {"圖書會"}}, picks: prefers("圖書會"), unites: c.unites}
		c.change(m, lines)
		options := Options{Rounds: 7}
		if strings.Contains(name, "settled") {
			options.Decided = map[int64]bool{5: true}
		}
		result := mustRun(t, cuesOf(lines...), options, hearing(m, lines, true))
		if !reflect.DeepEqual(result.Texts, c.want) || len(result.Doubts) != 0 {
			t.Errorf("%s: texts %v, doubts %+v", name, result.Texts, result.Doubts)
		}
	}
}

// The overview is another one every time. What the second recogniser writes in several
// places is a clue of its own.
func TestTheSecondHearingRaisesTheQuestionToo(t *testing.T) {
	said := []string{"歡迎來到讀書會。", "讀書會每個月見面。", "還是圖書會的直播呢？", "圖書會的學長來了。", "謝謝大家。"}
	heard := []string{said[0], said[1], "還是讀書會的直播呢？", said[3], said[4]}
	m := &model{t: t, picks: func(_, _, _ string) string { return "?" }, unites: func(a, b string) string {
		if strings.Contains(a, "讀") {
			return a
		}
		return b
	}}
	result := mustRun(t, cuesOf(said...), Options{Rounds: 7}, hearing(m, heard, true))
	if want := map[int64]string{3: "還是讀書會的直播呢？", 4: "讀書會的學長來了。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts) != 0 {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// Of two words written equally often, neither is the usual one.
func TestTwoWaysToWriteAWordAreLeftWhereNeitherIsUsual(t *testing.T) {
	said := []string{"我們來校正一下。", "先校正顏色。", "再來校正時間。", "我們要較正一下。", "先較正顏色。", "再來較正時間。", "謝謝大家。"}
	heard := []string{"我們來較正一下。", said[1], said[2], said[3], said[4], "再來校正時間。", said[6]}
	m := &model{t: t, picks: func(_, _, _ string) string { return "?" }, unites: func(_, _ string) string { return "校正" }}
	if result := mustRun(t, cuesOf(said...), Options{Rounds: 7}, hearing(m, heard, true)); len(result.Texts) != 0 {
		t.Errorf("texts %v", result.Texts)
	}
}

// A model that has not seen every place does not change them all.
func TestAWordInManyPlacesIsJudgedPlaceByPlace(t *testing.T) {
	talk := []string{}
	for range uniteLines + 1 {
		talk = append(talk, "歡迎來到讀書會。", "他去圖書會。")
	}
	m := &model{t: t, misheard: map[string][]string{"讀書會": {"圖書會"}}, picks: prefers("圖書會"), unites: func(_, _ string) string { return "讀書會" }}
	if result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.tools()); len(result.Texts) != 0 {
		t.Errorf("texts %v", result.Texts)
	}
}

// The table only knows that 轉錄 is often heard as 轉入. The whole talk tells which of them it
// has, so a sentence in which both read well does not keep the wrong one. Longer words that
// have it in them stay.
func TestAListedPairIsSettledByTheWholeTalk(t *testing.T) {
	talk := []string{"我們先把錄音轉錄成文字。", "轉錄完再校對。", "轉錄的工具有很多種。", "你可以自己轉入看看。", "點一下就會跳轉入口網站。"}
	for right, want := range map[string]map[int64]string{"轉錄": {4: "你可以自己轉錄看看。"}, "": {}} {
		m := &model{t: t, picks: prefers("轉入"), unites: func(_, _ string) string { return right }}
		if result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.tools()); !maps.Equal(result.Texts, want) {
			t.Errorf("the talk has %q: texts %v, want %v", right, result.Texts, want)
		}
	}
}

// Whoever says 打開 cloud 的桌面版 means Claude. In a Chinese talk the sentence tells, so
// nobody is asked; a talk in English still leaves it open.
func TestAChineseSentenceTellsWhichCloud(t *testing.T) {
	m := &model{t: t, picks: func(a, b, _ string) string {
		right := "cloud"
		if strings.Contains(a, "桌面版") {
			right = "Claude"
		}
		return prefers(right)(a, b, "")
	}}
	result := mustRun(t, cuesOf("先打開 cloud 的桌面版。", "檔案放在 cloud 上面。", "今天就先講到這裡。"), mandarin, m.tools())
	if want := map[int64]string{1: "先打開 Claude 的桌面版。"}; !maps.Equal(result.Texts, want) || len(result.Names)+len(result.Doubts) != 0 {
		t.Errorf("texts %v, names %+v, doubts %+v", result.Texts, result.Names, result.Doubts)
	}
	for _, c := range (&run{}).table() {
		if c.wrong == "cloud" && c.kind != bothFit {
			t.Errorf("outside Chinese talks, cloud is %q", c.kind)
		}
	}
}

// One answer for the term and one that sees two words are not enough. Another look at both
// sides settles it, unless somebody names the other word.
func TestASplitOpinionIsAskedForOnceMore(t *testing.T) {
	talk := []string{"歡迎來到讀書會。", "讀書會每個月見面。", "也有讀書會的同學。", "還是圖書會的直播呢？", "謝謝大家。"}
	for answers, fixed := range map[string]bool{"讀讀": true, "讀-讀讀": true, "-讀讀讀": true, "讀-讀-": false, "-讀--": false, "--": false, "讀圖": false, "讀-圖讀": false} {
		said, asked := []rune(answers), 0
		m := &model{t: t, misheard: map[string][]string{"讀書會": {"圖書會"}}, picks: prefers("圖書會"), unites: func(_, _ string) string {
			asked++
			if asked > len(said) {
				t.Errorf("%s: asked %d times", answers, asked)
				return ""
			}
			return map[rune]string{'讀': "讀書會", '圖': "圖書會"}[said[asked-1]]
		}}
		result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.tools())
		if (len(result.Texts) == 1) != fixed || asked != len(said) {
			t.Errorf("%s: asked %d times, texts %v", answers, asked, result.Texts)
		}
	}
}

// One repaired character says that the word is wrong in the other places as well, if the
// talk has the right one again and again.
func TestARepairSettlesTheWordInOtherPlaces(t *testing.T) {
	talk := []string{"先看過度擬合的例子。", "過度擬合怎麼解決？", "這叫過度擬合。", "這就是過渡擬合，過渡擬合很常見。", "所以過渡擬合要小心。", "這是過渡期。", "謝謝大家。"}
	m := &model{t: t, reads: func(_ int, text, _ string) string {
		if text == talk[3] {
			return strings.Replace(text, "過渡", "過度", 1)
		}
		return ""
	}, picks: func(a, b, _ string) string { // sure about the first place only
		if unmark(b) == "這就是過度擬合，過渡擬合很常見。" {
			return b
		} else if unmark(a) == "這就是過度擬合，過渡擬合很常見。" {
			return a
		}
		return "?"
	}, unites: func(a, b string) string {
		if !strings.Contains(a+b, "擬") {
			return "" // a transition is no excess
		} else if strings.Contains(a, "度") {
			return a
		}
		return b
	}}
	result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, m.tools())
	if want := map[int64]string{4: "這就是過度擬合，過度擬合很常見。", 5: "所以過度擬合要小心。"}; !reflect.DeepEqual(result.Texts, want) {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// 九十浪 is how 久石讓 sounds. There is no number in it, so none is changed.
func TestANumeralInAMisheardNameIsNoNumber(t *testing.T) {
	talk := []string{"九十浪的音樂很美。", "後來九十浪又寫了一首。", "所以久石讓很有名。", "久石讓寫過很多歌。", "大家都聽過久石讓。", "謝謝大家。"}
	m := &model{t: t, misheard: map[string][]string{"久石讓": {"九十浪"}}, picks: prefers("久石讓"), unites: func(_, _ string) string { return "久石讓" }}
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

// The reader may turn one mishearing into another the overview knows.
func TestAKnownMistakeThatTurnsUpLaterIsRepaired(t *testing.T) {
	talk := []string{"讀書會的直播。", "讀書會每個月見面。", "也有讀書會的同學。", "這是毒書會的名單。", "還是吐數會的直播。", "謝謝大家。"}
	m := &model{t: t, misheard: map[string][]string{"讀書會": {"毒書會"}}, reads: replaces("吐數會", "毒書會"), picks: prefers("讀書會", "毒書會"), unites: func(_, _ string) string { return "讀書會" }}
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
