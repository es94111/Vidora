package proofread

import (
	"slices"
	"strings"
	"testing"
)

// Both recognisers wrote the word that stands there. None of these may change unasked.
func TestAbbreviationsBothHeardStay(t *testing.T) {
	for name, c := range map[string]struct {
		terms    []string
		from, to string
		talk     []string
	}{
		"PPT is not SOP": {[]string{"SOP"}, "用的 PPT", "用的 SOP", []string{"這套 SOP 很有名。", "SOP 分成三段。", "先看 SOP 的內容。", "他用的 PPT 很清楚。"}},
		"PSF and OTF":    {[]string{"OTF"}, "量 PSF 的", "量 OTF 的", []string{"先量 PSF。", "PSF 是點擴散函數。", "PSF 越小越好。", "再算 OTF。", "OTF 是頻率響應。", "OTF 的截止頻率。", "用珠子量 PSF 的大小。"}},
		"AI and API":     {[]string{"API"}, "用 AI 來處理", "用 API 來處理", []string{"用 AI 寫程式很快。", "AI 幫你查資料。", "很多人用 AI 工作。", "我們呼叫 API。", "API 需要金鑰。", "這個 API 要付費。", "用 AI 來處理訂單。"}},
		"MA and EMA":     {[]string{"EMA"}, "跌破 MA", "跌破 EMA", []string{"均線叫 MA。", "MA 是平均。", "看 MA 有沒有往上。", "EMA 反應比較快。", "我用 EMA 進場。", "EMA 要設參數。", "跌破 MA 就出場。"}},
	} {
		for _, round := range []int{1, 2} { // noticed before anybody listened, or after
			m := &model{t: t, terms: c.terms, picks: prefers(c.to)}
			m.reads = func(now int, text, heard string) string {
				if now < round {
					return ""
				}
				return replaces(c.from, c.to)(now, text, heard)
			}
			result := mustRun(t, cuesOf(c.talk...), Options{Rounds: 7}, hearing(m, c.talk, true))
			// Only the one the talk has nowhere else is worth a question.
			if asked := len(result.Doubts) == 1; len(result.Texts) != 0 || asked != (name == "PPT is not SOP") {
				t.Errorf("%s, round %d: %v, doubts %+v", name, round, result.Texts, result.Doubts)
			}
		}
	}
}

// What was heard elsewhere in the sentence says nothing about this place.
func TestCloserLooksAtItsOwnPlace(t *testing.T) {
	for _, c := range [][4]string{
		{"先看 VAL 再看 VAH。", "先看 V A L 再看 VAH。", "VAL", "VAH"}, {"先看 VAL 再看 VAH。", "先砍微歐在看 VAH。", "VAL", "VAH"}, {"VAL 跟 VAH 都要看。", "跟 VAH 都要看。", "VAL", "VAH"},
		{"我們呼叫 API 來處理。", "我們呼叫欸屁哀來處理。", "API", "AI"}, {"所以 CPU 很慢，GPU 很快。", "所以 C.P.U. 很慢，GPU 很快。", "CPU", "GPU"},
	} {
		if got := compare(c[0], c[0]).closer(hunk{from: c[2], to: c[3]}, c[1]); got > 0 {
			t.Errorf("%s, heard %s: %s is closer (%d)", c[0], c[1], c[3], got)
		}
	}
	for heard, want := range map[string]int{
		"碰到 VAH 才行。": 1, "碰到 V H 才行。": 1, "碰到 V.A.H. 才行。": 1, "碰到 V A L 才行。": -1, "碰到 V 才行。": 0, "碰到那裡才行。": 0, "碰到 vah 才行。": 0, "": 0,
		"捧到了 VAH 財行。": 1, "捧到了 VAL 財行。": -1, // the words around it were heard differently as well
	} {
		if got := compare("碰到 VAL 才行。", "碰到 VAL 才行。").closer(hunk{from: "VAL", to: "VAH"}, heard); got != want {
			t.Errorf("heard %q: %d, want %d", heard, got, want)
		}
	}
}

// One letter is lost by both now and then, and one that rhymes proves nothing. A single letter has
// none to lose, and an English one is a word.
func TestOnlyLostLettersAreRestored(t *testing.T) {
	for _, c := range []struct {
		language, wrong, heard, right string
		written                       bool
	}{
		{"zh", "NA", "NA", "DNA", true}, {"zh", "A", "A", "AI", false}, {"zh", "PPD", "PVD", "PBD", true}, {"en", "I", "I", "AI", false},
		{"zh", "PPT", "PPT", "PBD", true}, {"zh", "PPT", "PTT", "PBD", true}, {"zh", "CPU", "CPU", "GPU", false}, // P rhymes with B, C hardly with G
	} {
		talk := []string{"先介紹 " + c.right + "。", c.right + " 很重要。", "再看 " + c.right + " 一次。", "這裡用 " + c.wrong + " 來做。"}
		if c.language == "en" {
			talk = []string{"This is " + c.right + ".", c.right + " matters.", "Look at " + c.right + " again.", "Here " + c.wrong + " can work."}
		}
		heard := append(slices.Clone(talk[:3]), strings.Replace(talk[3], c.wrong, c.heard, 1))
		next := strings.Replace(talk[3], c.wrong, c.right, 1)
		m := &model{t: t, terms: []string{c.right}, reads: replaces(talk[3], next), picks: prefers(next)}
		result := mustRun(t, cuesOf(talk...), Options{Rounds: 7, Language: c.language}, hearing(m, heard, true))
		if written := result.Texts[4] == next; written != c.written || !written && len(result.Texts) != 0 {
			t.Errorf("%s heard as %s: texts %v, doubts %+v, minor %+v", c.wrong, c.heard, result.Texts, result.Doubts, result.Minor)
		}
	}
}

// Without a second recogniser there is nobody to tell the letters apart.
func TestAbbreviationsTakeASecondRecogniser(t *testing.T) {
	talk := []string{"這套 PBD 策略很有名。", "PBD 分成三種。", "先看 PBD 的形態。", "他用的 PPT 策略。"}
	m := &model{t: t, terms: []string{"PBD"}, reads: replaces("PPT", "PBD"), picks: prefers("用的 PBD")}
	if result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, hearing(m, talk, false)); len(result.Texts) != 0 {
		t.Errorf("one recogniser: %v", result.Texts)
	}
}

// That two recognisers differ twice does not tell which of them is right.
func TestTwoDifferencesProveNothing(t *testing.T) {
	for _, c := range [][2][]string{
		{{"我們先開檔案。", "接著存檔。", "我們再關掉。"}, {"你們先開檔案。", "接著存檔。", "你們再關掉。"}},
		{{"這個按鈕是存檔。", "接著往下看。", "這個選單在左邊。"}, {"那個按鈕是存檔。", "接著往下看。", "那個選單在左邊。"}},
		{{"歡迎各位會員參加。", "我們今天開會。", "會員可以先報名。"}, {"歡迎各位委員參加。", "我們今天開會。", "委員可以先報名。"}},
		{{"She showed us her process.", "It was late.", "Then her process changed."}, {"She showed us our process.", "It was late.", "Then our process changed."}},
	} {
		m := &model{t: t, picks: func(_, _, _ string) string { return "?" }}
		if result := mustRun(t, cuesOf(c[0]...), Options{Rounds: 7}, hearing(m, c[1], true)); len(result.Texts) != 0 {
			t.Errorf("the judge could not tell: %v", result.Texts)
		}
	}
}

// That is right is no trace of anybody who writes.
func TestCommonHomophonesAreNoTrace(t *testing.T) {
	talk := []string{"We ride a test first.", "That is right.", "The right way is slow.", "You are right about it."}
	m := &model{t: t, reads: replaces("ride a test", "write a test"), picks: prefers("write a test")}
	if result := mustRun(t, cuesOf(talk...), english, hearing(m, talk, true)); len(result.Texts) != 0 {
		t.Errorf("both heard ride: %v", result.Texts)
	}
	// A name is another matter.
	for _, c := range []struct {
		pairs [][2]string
		want  map[string]int
	}{
		{[][2]string{{"Bert is a model.", ""}, {"Then bird reads it.", "Then Burt reads it."}, {"Right, that is it.", ""}, {"It is right.", ""}}, map[string]int{"BERT": 2, "write": 0, "Write": 0, "right": 2}},
		{[][2]string{{"Right, that is it.", ""}, {"Now ride it.", "Now rite it."}}, map[string]int{"write": 0, "Write": 1}},
	} {
		r := ears(english, nil, c.pairs...)
		for words, want := range c.want {
			if got := r.traces(words); got != want {
				t.Errorf("%v: %d traces of %s, want %d", c.pairs, got, words, want)
			}
		}
	}
}

// Where both words are said, one repair is no reason to ask about every other place.
func TestHomophoneIsNotTriedEverywhere(t *testing.T) {
	talk := []string{"You write the tests write.", "We write code.", "They write docs.", "That is right.", "The right way is slow."}
	asked := 0
	m := &model{t: t, reads: replaces("tests write", "tests right"), picks: func(a, b, heard string) string {
		asked++
		return prefers("tests right")(a, b, heard)
	}}
	if result := mustRun(t, cuesOf(talk...), english, m.tools()); result.Texts[1] != "You write the tests right." || len(result.Texts) != 1 || asked > 2 {
		t.Errorf("texts %v after %d questions", result.Texts, asked)
	}
}

// The sound says nothing about there and their, so a second hearing is no reason to drop the question.
func TestSentenceTellsHomophonesAfterListeningAsWell(t *testing.T) {
	talk := []string{"The code is over their.", "Thank you."}
	m := &model{t: t, picks: prefers("over there")}
	m.reads = func(round int, text, heard string) string {
		if round < 2 {
			return ""
		}
		return replaces("over their", "over there")(round, text, heard)
	}
	m.doubts = func(text string) string {
		if m.round == 1 && strings.Contains(text, "their") {
			return "code"
		}
		return ""
	}
	if result := mustRun(t, cuesOf(talk...), english, hearing(m, talk, true)); result.Texts[1] != "The code is over there." {
		t.Errorf("texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
}

func TestInflected(t *testing.T) {
	for _, pair := range [][2]string{{"agent", "agents"}, {"make", "making"}, {"story", "stories"}, {"plan", "planned"}, {"test", "tested"}, {"box", "boxes"}, {"study", "studied"}, {"agent's", "agents"}, {"use", "used"}} {
		if !inflected(pair[0], pair[1]) || !inflected(pair[1], pair[0]) {
			t.Errorf("%v are forms of one word", pair)
		}
	}
	for _, pair := range [][2]string{{"plan", "plane"}, {"store", "story"}, {"man", "many"}, {"part", "party"}, {"plans", "planes"}, {"clas", "class"}, {"lit", "lint"}, {"bus", "business"}} {
		if inflected(pair[0], pair[1]) || inflected(pair[1], pair[0]) {
			t.Errorf("%v are two words", pair)
		}
	}
}

func TestAmountsWithTheirUnits(t *testing.T) {
	for a, b := range map[string]string{"6R": "六 R", "5 K": "5K", "3D": "三 D", "10 R 以上": "十 R 以上"} {
		if changesFacts(a, b) && !(hunk{from: a, to: b}).trifling() {
			t.Errorf("%s and %s state the same: %v, %v", a, b, values(a), values(b))
		}
	}
	if changesFacts("賺六 R", "賠 6R") {
		t.Error("the amount is the same, whatever became of it")
	}
	for a, b := range map[string]string{"6R": "五 R", "五個人": "5K 個人", "5M": "5K", "5 K": "5"} {
		if !changesFacts(a, b) || (hunk{from: a, to: b}).trifling() {
			t.Errorf("%s and %s are not the same: %v, %v", a, b, values(a), values(b))
		}
	}
}

// Whoever pays nothing for listening hears all of a long recording in the first round.
func TestEverythingIsHeardWhereNobodyCounts(t *testing.T) {
	talk := make([]string, 1500) // 100 minutes
	for i := range talk {
		talk[i] = "今天要介紹的是這個方法。"
	}
	for budget, all := range map[int64]bool{3 * 1500 * 4000: true, 1500 * 4000 / 2: false} {
		m := &model{t: t}
		tools := m.listening("今天要介紹的是這個方法")
		clips := 0
		tools.ListenMS = budget
		tools.Listen = func(clip Clip) (string, error) {
			clips++
			said := ""
			for range (clip.EndMS - clip.StartMS + 3999) / 4000 {
				said += "今天要介紹的是這個方法。"
			}
			return said, nil
		}
		result := mustRun(t, cuesOf(talk...), Options{Rounds: 1}, tools)
		if got := result.HeardMS >= 1500*4000*95/100; got != all || !all && clips > clipLimit {
			t.Errorf("budget %d: heard %d of %d ms in %d clips", budget, result.HeardMS, 1500*4000, clips)
		}
	}
}

// Two people in one sentence are two people, however alike their names sound.
func TestTwoPeopleStayTwo(t *testing.T) {
	talk := []string{"Aaron and Erin are here.", "Aaron wrote the parser.", "Erin wrote the tests.", "Thank you Aaron and Erin."}
	m := &model{t: t, people: []string{"Aaron", "Erin"}}
	result := mustRun(t, cuesOf(talk...), english, hearing(m, talk, true))
	if slices.ContainsFunc(result.Names, func(n Name) bool { return len(n.Spellings) > 0 }) {
		t.Errorf("one answer would rename somebody: %+v", result.Names)
	}
}

// spacedOut lines begin so many milliseconds apart, and the second recogniser hears those of a clip.
func spacedOut(every int64, first, second []string) ([]Cue, func(Clip) (string, error)) {
	cues := []Cue{}
	for i, text := range first {
		cues = append(cues, Cue{ID: int64(i + 1), StartMS: int64(i) * every, EndMS: int64(i)*every + min(every, 4000) - 200, Text: text})
	}
	return cues, func(clip Clip) (string, error) {
		said := []string{}
		for i, cue := range cues {
			if cue.StartMS < clip.EndMS && cue.EndMS > clip.StartMS {
				said = append(said, second[i])
			}
		}
		return strings.Join(said, " "), nil
	}
}

// The rules about letters are not for one recogniser, which would only repeat itself. Here it hears
// the repaired line again, because the one beside it is in doubt.
func TestOneRecogniserKeepsItsRepairs(t *testing.T) {
	talk := []string{"上緣叫 VAH。", "看 VAH 的位置。", "突破 VAH 就做多。", "價格被 V H 擋住。", "這句很怪。"}
	m := &model{t: t, terms: []string{"VAH"}, picks: prefers("被 VAH"), doubts: func(text string) string {
		if strings.Contains(text, "很怪") {
			return "很怪"
		}
		return ""
	}}
	m.reads = func(round int, text, heard string) string {
		if round > 1 {
			return ""
		}
		return replaces("V H", "VAH")(round, text, heard)
	}
	cues, listen := spacedOut(2000, talk, talk)
	tools := m.listening("")
	tools.Listen, tools.Independent = listen, false
	if result := mustRun(t, cues, Options{Rounds: 7}, tools); result.Texts[4] != "價格被 VAH 擋住。" || result.HeardMS == 0 {
		t.Errorf("texts %v, doubts %+v, minor %+v", result.Texts, result.Doubts, result.Minor)
	}
}

// Four places were misheard, and the judge is sure that the fifth was not.
func TestSettledMishearingAsksWhereTheJudgeDisagrees(t *testing.T) {
	first := []string{"The futures of this model are learned.", "We extract futures from images.", "These futures describe the edges.", "Good futures help the classifier.", "He trades oil futures for a bank."}
	second := []string{}
	for _, line := range first {
		second = append(second, strings.Replace(line, "futures", "features", 1))
	}
	m := &model{t: t, reads: replaces("futures of", "features of", "extract futures", "extract features", "These futures", "These features", "Good futures", "Good features"),
		picks: prefers("features of", "extract features", "These features", "Good features", "oil futures")}
	result := mustRun(t, cuesOf(first...), english, hearing(m, second, true))
	if _, changed := result.Texts[5]; changed || len(result.Texts) != 4 {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	// So there are two such words here, and where the judge cannot tell a person has to, whichever
	// of the two places comes first.
	for _, unsure := range [][]string{{"The futures market is closed.", first[4]}, {first[4], "The futures market is closed."}} {
		talk := append(slices.Clone(first[:4]), unsure...)
		heard := []string{}
		for _, line := range talk {
			heard = append(heard, strings.Replace(line, "futures", "features", 1))
		}
		for name, reads := range map[string]func(int, string, string) string{"the reader has nothing to say": m.reads, "the reader wants all of them": replaces("futures", "features")} {
			result := mustRun(t, cuesOf(talk...), english, hearing(&model{t: t, reads: reads, picks: m.picks}, heard, true))
			if len(result.Texts) != 4 || result.Texts[5]+result.Texts[6] != "" {
				t.Errorf("%v, %s: texts %v, doubts %+v", unsure, name, result.Texts, result.Doubts)
			}
		}
	}
}

// What the second recogniser writes is put to the judge as it is, also where it looks like
// something is missing from an abbreviation the talk has.
func TestJudgeSeesWhatWasHeard(t *testing.T) {
	for _, c := range [][3]string{
		{"叫誒哎幫你改錯字。", "叫 AI 幫你改錯字。", "API"}, {"這款西匹值很高。", "這款 CP 值很高。", "CPU"}, {"When I came to the U.S. I thing I was ready.", "When I came to the U.S. I think I was ready.", "USI"},
	} {
		talk := []string{"先介紹 " + c[2] + "。", c[2] + " 很重要。", "再看 " + c[2] + " 一次。", c[0]}
		heard := append(slices.Clone(talk[:3]), c[1])
		m := &model{t: t, terms: []string{c[2]}, picks: func(a, b, _ string) string {
			for _, text := range []string{a, b} {
				if squash(unmark(text)) == squash(c[1]) {
					return text
				}
			}
			return "?"
		}}
		if result := mustRun(t, cuesOf(talk...), Options{Rounds: 7}, hearing(m, heard, true)); squash(result.Texts[4]) != squash(c[1]) || strings.Contains(result.Texts[4], c[2]) {
			t.Errorf("%s became %q, heard %s; doubts %+v", c[0], result.Texts[4], c[1], result.Doubts)
		}
	}
}

// An abbreviation written again and again is the talk's own, however few places somebody listened to.
func TestAbbreviationHeardInPartStays(t *testing.T) {
	talk := []string{"先看 TPU 的架構。", "TPU 很快。", "TPU 用在訓練。", "DPU 負責網路。", "DPU 在網卡上。", "伺服器裝了 DPU。", "DPU 省下 CPU。", "新的 DPU 很貴。"}
	for heard := range int64(len(talk) + 1) {
		m := &model{t: t, terms: []string{"TPU"}, reads: replaces("新的 DPU", "新的 TPU"), picks: prefers("新的 TPU")}
		cues, listen := spacedOut(30_000, talk, talk)
		tools := m.listening("")
		tools.Listen, tools.ListenMS = listen, heard*6000
		result := mustRun(t, cues, Options{Rounds: 7}, tools)
		if len(result.Texts) != 0 || (heard == 0) != (result.HeardMS == 0) {
			t.Errorf("after %d ms: %v", result.HeardMS, result.Texts)
		}
	}
}

// Both write one of two words that sound the same. The judge cannot tell, so nothing changes.
func TestSpellingOfAHomophoneIsNoEvidence(t *testing.T) {
	talk, second := []string{"They left their keys.", "Thank you."}, []string{"They left there keys.", "Thank you."}
	m := &model{t: t, reads: replaces("their keys", "there keys"), picks: func(_, _, _ string) string { return "?" }}
	if result := mustRun(t, cuesOf(talk...), english, hearing(m, second, true)); len(result.Texts) != 0 {
		t.Errorf("texts %v", result.Texts)
	}
}

// Part of the talk was listened to. A letter the first recogniser always loses is no abbreviation of
// the talk once the second one hears it, and one that rhymes needs more than half against it.
func TestOwnWhereOnlyAPartWasHeard(t *testing.T) {
	for name, c := range map[string]struct {
		from  string
		heard []string
		want  bool
	}{
		"lost, and heard in full":    {"VH", []string{"VAH", "VAH", "", "", ""}, false},
		"lost, and heard as often":   {"VH", []string{"VH", "VAH", "", "", ""}, false},
		"both write it":              {"VH", []string{"VH", "VH", "", "", ""}, true},
		"it rhymes, heard as often":  {"BAH", []string{"BAH", "VAH", "", "", ""}, true},
		"it rhymes, heard otherwise": {"BAH", []string{"VAH", "VAH", "VAH", "", ""}, false},
	} {
		lines := [][2]string{{"先看 VAH。", ""}, {"VAH 很重要。", ""}, {"再看 VAH。", ""}}
		for _, second := range c.heard {
			if second != "" {
				second = "這裡看 " + second + " 的位置"
			}
			lines = append(lines, [2]string{"這裡看 " + c.from + " 的位置", second})
		}
		if got := ears(Options{}, []string{"VAH"}, lines...).own(c.from, "VAH"); got != c.want {
			t.Errorf("%s: own %v", name, got)
		}
	}
}

// The judge finds that neither word fits at one place, so a person has to look there.
func TestSettledMishearingDoesNotAnswerForNeither(t *testing.T) {
	first := []string{"The futures of this model are learned.", "We extract futures from images.", "These futures describe the edges.", "Good futures help the classifier.", "The futures sat on the mat.", "Thank you."}
	second := slices.Clone(first)
	for i := range second {
		second[i] = strings.Replace(second[i], "futures", "features", 1)
	}
	m := &model{t: t, picks: func(a, b, heard string) string {
		if strings.Contains(a, "mat") {
			return "X"
		}
		return prefers("features")(a, b, heard)
	}}
	if result := mustRun(t, cuesOf(first...), english, hearing(m, second, true)); result.Texts[5] != "" || len(result.Texts) != 4 || len(result.Doubts) != 1 {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}
