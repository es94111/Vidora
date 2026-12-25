package proofread

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var mandarin = Options{Rounds: 7, Language: "zh"}

// fits is a judge that takes the side with the first of the words that only one has.
func fits(sentences map[string]string) func(a, b, heard string) string {
	return func(a, b, _ string) string {
		for around, words := range sentences {
			if strings.Contains(unmark(a), around) || strings.Contains(unmark(b), around) {
				return prefers(words)(a, b, "")
			}
		}
		return "?"
	}
}

// Comparison sees single Chinese characters, 入 for 錄, but the table is about words.
// Another recogniser that makes the same mistake does not count against them.
func TestChineseWordsOftenTakenForOthers(t *testing.T) {
	lines := []string{"我們把錄音轉入成文字。", "薪水已經轉入你的帳戶。", "文件請用馬當寫。", "他一馬當先衝了出去。", "今天就先講到這裡。"}
	judge := fits(map[string]string{"成文字": "轉錄", "帳戶": "轉入", "文件": "Markdown", "衝了": "馬當"})
	want := map[int64]string{1: "我們把錄音轉錄成文字。", 3: "文件請用 Markdown 寫。"}
	for name, listen := range map[string]func(m *model) Tools{
		"nobody listens": (*model).tools,
		"heard the same": func(m *model) Tools { return hearing(m, lines, true) },
		"heard what is right": func(m *model) Tools {
			return hearing(m, lines, true, "轉入成", "轉錄成", "用馬當", "用 Markdown ")
		},
	} {
		m := &model{t: t, picks: judge}
		result := mustRun(t, cuesOf(lines...), mandarin, listen(m))
		if !reflect.DeepEqual(result.Texts, want) || len(result.Doubts)+len(result.Names) != 0 {
			t.Errorf("%s: texts %v, doubts %+v, names %+v", name, result.Texts, result.Doubts, result.Names)
		}
		if asked := strings.Count(strings.Join(m.prompts, "\n"), "已經【轉入】你的帳戶"); asked != 2 {
			t.Errorf("%s: asked %d times about a word that is right", name, asked)
		}
	}
	// A reader that finds one by itself is no different, although both hear it wrong.
	m := &model{t: t, reads: replaces("轉入成", "轉錄成"), picks: judge}
	if result := mustRun(t, cuesOf(lines...), mandarin, hearing(m, lines, true)); !reflect.DeepEqual(result.Texts, want) || len(result.Doubts) != 0 {
		t.Errorf("found by the reader: texts %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// The judge sees whole words. A character in brackets by itself is hard to read, and what
// one word shares with the next is no word at all.
func TestTheJudgeSeesWholeWords(t *testing.T) {
	lines := []string{"我們把錄音轉入成文字。", "他一馬當先衝了出去。", "因為保哥出國，所以改期。", "CPU 靠中斷機制運作。", "用 Quad Code 改程式。", "Cloud 3.7 寫得很好。", "今天就先講到這裡。"}
	m := &model{t: t, reads: replaces("轉入成", "轉錄成"), picks: prefers("轉錄", "Markdown", "Will", "終端機", "Claude")}
	result := mustRun(t, cuesOf(lines...), mandarin, m.tools())
	if want := map[int64]string{1: "我們把錄音轉錄成文字。", 5: "用 Claude Code 改程式。", 6: "Claude 3.7 寫得很好。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts)+len(result.Names) != 0 {
		t.Errorf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
	shown := strings.Join(m.prompts, "\n")
	for _, words := range []string{"【轉入】", "【轉錄】", "【Quad Code】", "【Claude Code】", "【Cloud 3.7】", "【Claude 3.7】"} {
		if !strings.Contains(shown, words) {
			t.Errorf("%s was never shown", words)
		}
	}
	for _, words := range []string{"【馬當】", "【為", "【中斷"} {
		if strings.Contains(shown, words) {
			t.Errorf("%s was put to the judge", words)
		}
	}
}

// Listed words change as a whole or not at all, and what was wrong with them says nothing
// about other words with the same characters.
func TestListedWordsAreNotTakenApart(t *testing.T) {
	m := &model{t: t, picks: prefers("GPT-4")}
	result := mustRun(t, cuesOf("用 GPD4 寫的。", "今天就先講到這裡。"), mandarin, m.tools())
	if asked := strings.Count(strings.Join(m.prompts, "\n"), "用 【GPD4】 寫的"); asked != 2 || len(result.Changes) != 1 || result.Texts[1] != "用 GPT-4 寫的。" {
		t.Errorf("one word, asked about %d times: %v, %+v", asked, result.Texts, result.Changes)
	}
	m = &model{t: t, picks: prefers("語言")}
	result = mustRun(t, cuesOf("大圓模型很紅。", "這是幣圓模型。", "今天就先講到這裡。"), mandarin, m.tools())
	if want := map[int64]string{1: "大語言模型很紅。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Changes) != 1 || result.Changes[0].From != "大圓模型" || result.Changes[0].To != "大語言模型" {
		t.Errorf("another word: %v, %+v", result.Texts, result.Changes)
	}
}

// Whoever undoes a listed change undoes all of it: neither the report nor the next round may
// find a part of the words.
func TestListedWordsAreTakenBackWhole(t *testing.T) {
	m := &model{t: t, reads: func(round int, text, _ string) string {
		if round > 1 {
			return ""
		}
		return replaces("進宮", "進攻", "轉入", "轉錄")(round, text, "")
	}}
	m.picks = func(a, b, _ string) string {
		if m.checking {
			return prefers("轉入", "進攻")(a, b, "")
		}
		return prefers("轉錄", "進攻")(a, b, "")
	}
	result := mustRun(t, cuesOf("部隊轉入山區以後進宮。", "他們開始進宮了。"), mandarin, m.tools())
	if want := map[int64]string{1: "部隊轉入山區以後進攻。", 2: "他們開始進攻了。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Changes) != 2 || result.Rounds[0].Fixed != 2 {
		t.Errorf("texts %v, changes %+v, rounds %+v", result.Texts, result.Changes, result.Rounds)
	}
	// Nor does a second recogniser with the same mistake bring it back.
	lines := []string{"我們把錄音轉入成文字。", "今天就先講到這裡。"}
	m = &model{t: t}
	m.picks = func(a, b, heard string) string {
		if m.round > 1 {
			return prefers("轉入")(a, b, "")
		}
		return prefers("轉錄")(a, b, "")
	}
	result = mustRun(t, cuesOf(lines...), mandarin, hearing(m, lines, true))
	if len(result.Changes) != 1 || result.Texts[1] != "我們把錄音轉錄成文字。" {
		t.Errorf("heard the same: texts %v, changes %+v", result.Texts, result.Changes)
	}
}

func TestADroppedWordDoesNotHideBehindAListedOne(t *testing.T) {
	m := &model{t: t, reads: replaces("都轉入成", "轉錄成"), picks: prefers("轉錄")}
	result := mustRun(t, cuesOf("錄音都轉入成文字。", "今天就先講到這裡。"), mandarin, m.tools())
	if result.Texts[1] != "錄音都轉錄成文字。" {
		t.Errorf("%v", result.Texts)
	}
}

// In a lecture on optics a tolerance is as likely as a tube lens, so the recording decides,
// or a person does once.
func TestChineseWordsThatBothFit(t *testing.T) {
	lines := []string{"這個模擬模型有八個專家。", "後面要接一個 tolerance。", "模擬模型要先訓練。", "tolerance 的焦距是兩百。", "今天就先講到這裡。"}
	guess := func(from, to string, cues ...int64) Name {
		return Name{Text: from, Spellings: []string{to}, Cues: cues, Guess: true}
	}
	for name, c := range map[string]struct {
		tools func(m *model) Tools
		want  map[int64]string
		asked []Name
	}{
		"nobody listens": {(*model).tools, map[int64]string{}, []Name{guess("模擬模型", "MoE 模型", 1, 3), guess("tolerance", "tube lens", 2, 4)}},
		"heard otherwise": {func(m *model) Tools {
			return hearing(m, lines, true, "模擬模型", "MoE模型", "tolerance", "tube lens")
		}, map[int64]string{1: "這個MoE模型有八個專家。", 2: "後面要接一個 tube lens。", 3: "MoE模型要先訓練。", 4: "tube lens 的焦距是兩百。"}, []Name{}},
	} {
		m := &model{t: t, picks: prefers("MoE", "tube lens")}
		result := mustRun(t, cuesOf(lines...), mandarin, c.tools(m))
		slices.SortFunc(result.Names, func(a, b Name) int { return int(a.Cues[0] - b.Cues[0]) })
		if !reflect.DeepEqual(result.Texts, c.want) || !reflect.DeepEqual(result.Names, c.asked) || len(result.Doubts) != 0 {
			t.Errorf("%s: texts %v, names %+v, doubts %+v", name, result.Texts, result.Names, result.Doubts)
		}
		if shown := strings.Join(m.prompts, "\n"); !strings.Contains(shown, "【模擬模型】") {
			t.Errorf("%s: the judge never saw the whole word", name)
		}
	}
}

// 在 wants something behind it, so only one that ends a clause can be a 債.
func TestWordsWrongOnlyAtTheEndOfAClause(t *testing.T) {
	lines := []string{"我們欠了很多技術在。", "這項技術在去年才成熟。", "因為技術在", "進步，所以不用擔心。"}
	m := &model{t: t, picks: prefers("技術債")}
	if result := mustRun(t, cuesOf(lines...), mandarin, m.tools()); !reflect.DeepEqual(result.Texts, map[int64]string{1: "我們欠了很多技術債。"}) {
		t.Errorf("%v", result.Texts)
	}
}

func TestChineseWordsThatMeanNothing(t *testing.T) {
	lines := []string{"這個韓式庫的韓式庫文件在這。", "輸入RM兼RA負就會刪掉。", "他用大內八寫的。"}
	want := map[int64]string{1: "這個函式庫的函式庫文件在這。", 2: "輸入rm -rf 就會刪掉。", 3: "他用 .NET 8 寫的。"}
	m := &model{t: t, picks: prefers(".NET")}
	result := mustRun(t, cuesOf(lines...), mandarin, m.tools())
	if !reflect.DeepEqual(result.Texts, want) || len(result.Doubts)+len(result.Names) != 0 {
		t.Errorf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
}

func TestTermsHeardWrongInLectures(t *testing.T) {
	for said, want := range map[string]string{
		"九十浪的曲子占了百分之九十浪費不得。":                       "久石讓的曲子占了百分之九十浪費不得。",
		"九子離火運的書在成品書店買得到。":                         "九紫離火運的書在誠品書店買得到。",
		"先算 Log Male spectrogram，再丟進 Web2Vec 2.0。": "先算 log-mel spectrogram，再丟進 wav2vec 2.0。",
		"賽許和SAGE理論在講什麼？":                           "賽局和賽局理論在講什麼？",
		"馮友曼提過 Chaplay value。":                     "馮紐曼提過 Shapley value。",
		"首領女性愛逛星光三月，也看東京卓一。":                       "熟齡女性愛逛新光三越，也看東京著衣。",
		"這叫自錄性行銷，墜字要剪掉。":                           "這叫置入性行銷，贅字要剪掉。",
		"公寓流量很大，IG Real 也要發。":                      "公域流量很大，IG Reels 也要發。",
	} {
		if got, _ := known((&run{chinese: true}).table(), said); got != want {
			t.Errorf("%s became %s, want %s", said, got, want)
		}
	}
	// A sentence with one of these does not go to the judge.
	for _, said := range []string{"他小時候玩雅達利。", "攝影空間很大。", "公司董會明天開會。", "毛金額還沒算。", "他住在公寓裡，是幫派的首領。", "我們拍的是不同影片。", "這條曲線動得很快。", "畫布的水平寬是三公尺。", "這是雙戰略。"} {
		for _, c := range (&run{chinese: true}).table() {
			if len(c.find(tokenize(said))) > 0 {
				t.Errorf("%s: %s is taken for %s", said, c.wrong, c.right)
			}
		}
	}
}

// What a Taiwanese speaker's English turns into is everyday English in other speech.
func TestChineseConfusionsStayInChinese(t *testing.T) {
	lines := []string{"My son set the tolerance.", "You should do it with a firm grip.", "And the modem works."}
	m := &model{t: t, picks: prefers("SLM", "tube lens", "sudo", "grep", "Markdown")}
	if result := mustRun(t, cuesOf(lines...), english, m.tools()); len(result.Texts)+len(result.Doubts)+len(result.Names)+len(result.Minor) != 0 {
		t.Errorf("%+v", result)
	}
}

// A person's name is not corrected against the transcript, and a word somebody keeps
// saying is no question when the sentence tells what it is.
func TestChineseNamesAndHabits(t *testing.T) {
	m := &model{t: t, people: []string{"寶哥"}, picks: prefers("保哥")}
	result := mustRun(t, cuesOf("寶哥今天示範怎麼除錯。", "謝謝寶哥。", "今天就先講到這裡。"), mandarin, m.tools())
	if len(result.Texts) != 0 || len(result.Names) != 1 || result.Names[0].Text != "寶哥" {
		t.Errorf("texts %v, names %+v", result.Texts, result.Names)
	}
	lines := []string{"用 grip 找出那一行。", "這個 grip 很好用。", "再 grip 一次。", "你先 grip 看看。", "今天就先講到這裡。"}
	m = &model{t: t, reads: replaces("grip", "grep"), picks: prefers("grep")}
	if result = mustRun(t, cuesOf(lines...), mandarin, hearing(m, lines, true)); len(result.Texts) != 4 || len(result.Doubts)+len(result.Names) != 0 {
		t.Errorf("texts %v, doubts %+v, names %+v", result.Texts, result.Doubts, result.Names)
	}
}

// More places than anybody is asked about follow the ones that were wrong, although the
// second recogniser makes the same mistake everywhere.
func TestAListedMistakeIsCorrectedEverywhere(t *testing.T) {
	for _, c := range []struct {
		line, wrong, right string
		options            Options
	}{{"Clear the cash first.", "cash", "cache", english}, {"再把錄音轉入成文字。", "轉入", "轉錄", mandarin}, {"文件用馬當寫。", "馬當", " Markdown ", mandarin}} {
		lines := slices.Repeat([]string{c.line}, 20)
		m := &model{t: t, picks: prefers(strings.TrimSpace(c.right))}
		result := mustRun(t, cuesOf(lines...), c.options, hearing(m, lines, true))
		for id := range int64(20) {
			if text := result.Texts[id+1]; text != strings.Replace(c.line, c.wrong, c.right, 1) {
				t.Errorf("line %d: %q", id+1, text)
			}
		}
	}
}

// However changes of listed words mix with others, taking all of them gives the new version
// and taking none the old one.
func TestListedWordsAmongOtherChanges(t *testing.T) {
	r := &run{chinese: true, options: mandarin}
	r.confusions = r.table()
	random := rand.New(rand.NewPCG(7, 7))
	around := []string{"我們", "都", "把錄音", "，", "成文字", "嗯", " API ", " 3 ", "的", "用 GPT ", "。", "轉", "錄", "因為"}
	for range 4000 {
		before, after := "", ""
		for range 2 + random.IntN(4) {
			c := r.confusions[random.IntN(len(r.confusions))]
			for _, side := range []*string{&before, &after} { // most of what stands around is the same
				*side += around[random.IntN(3)]
			}
			shared := around[random.IntN(len(around))]
			before, after = before+shared+c.wrong, after+shared+c.right
		}
		c := r.words(before, after)
		for i, h := range c.hunks {
			if i > 0 && (h.a0 < c.hunks[i-1].a1 || h.b0 < c.hunks[i-1].b1) {
				t.Fatalf("%q, %q: changes overlap: %+v", before, after, c.hunks)
			}
		}
		all, none := c.apply(func(int) bool { return true }), c.apply(func(int) bool { return false })
		if squash(all) != squash(after) || squash(none) != squash(before) {
			t.Fatalf("%q, %q: all %q, none %q, %+v", before, after, all, none, c.hunks)
		}
	}
}

// A reader that finds a listed mistake but does not know what was meant is no reason to
// ask: the table does.
func TestTheTableKnowsBetterThanAGuess(t *testing.T) {
	lines := []string{"打開檔案中文，找到下栽的資料夾。", "這個檔案中文字會變成亂碼。", "今天就先講到這裡。"}
	m := &model{t: t, reads: replaces("檔案中文，", "終端機，", "下栽", "下載"), picks: prefers("檔案總管", "下載")}
	result := mustRun(t, cuesOf(lines...), mandarin, m.tools())
	if want := map[int64]string{1: "打開檔案總管，找到下載的資料夾。"}; !reflect.DeepEqual(result.Texts, want) || len(result.Doubts)+len(result.Names) != 0 {
		t.Errorf("texts %v, doubts %+v", result.Texts, result.Doubts)
	}
	// What the reader proposes instead still counts where the table is wrong.
	m = &model{t: t, reads: replaces("英檔", "應當"), picks: prefers("應當")}
	if result = mustRun(t, cuesOf("他英檔知道這件事。", "今天就先講到這裡。"), mandarin, m.tools()); result.Texts[1] != "他應當知道這件事。" || len(result.Doubts) != 0 {
		t.Errorf("the reader was right: %v, doubts %+v", result.Texts, result.Doubts)
	}
}

// The title is spelled by a person.
func TestTheTitleVouchesForAListedName(t *testing.T) {
	lines := []string{"大家好，我是魏保哥。", "魏保哥今天示範怎麼除錯。", "今天就先講到這裡。"}
	for theme, want := range map[string]map[int64]string{
		"Will 保哥的技術分享": {1: "大家好，我是 Will 保哥。", 2: "Will 保哥今天示範怎麼除錯。"},
		"技術分享":         {},
	} {
		m := &model{t: t, people: []string{"魏保哥"}, picks: prefers("Will")}
		options := mandarin
		options.Theme = theme
		if result := mustRun(t, cuesOf(lines...), options, m.tools()); !reflect.DeepEqual(result.Texts, want) {
			t.Errorf("%s: texts %v, names %+v", theme, result.Texts, result.Names)
		}
	}
}
