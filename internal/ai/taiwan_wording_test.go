package ai

import (
	"strings"
	"testing"
)

func TestTaiwaneseWritesTheWordsOfTaiwan(t *testing.T) {
	for _, test := range []struct{ name, source, text, want string }{
		{"no evidence needed", "It is more robust.", "它更具魯棒性。", "它更具穩健性。"},
		{"longer words first", "Join the video call or play a video game.", "加入視頻通話，或玩視頻遊戲，再看視頻。", "加入視訊通話，或玩電玩遊戲，再看影片。"},
		{"quality", "The quality matters.", "質量很重要。", "品質很重要。"},
		{"mass", "The mass of the star.", "恆星的質量。", "恆星的質量。"},
		{"a message", "She sent me a message.", "她發了一條信息給我。", "她發了一條訊息給我。"},
		{"information", "Genetic information.", "基因信息。", "基因資訊。"},
		{"default", "The default value.", "默認的值。", "預設的值。"},
		{"accepted in silence", "They tacitly agreed.", "他們默認了。", "他們默認了。"},
		{"a calculator", "A mechanical calculator, then a computer.", "先有機械計算機，才有電腦。", "先有機械計算機，才有電腦。"},
		// Two ordinary words that only look like one where they meet.
		{"熟悉|尼采", "Are you familiar with Nietzsche?", "你熟悉尼采嗎？", "你熟悉尼采嗎？"},
		{"計算|機率", "Let the computer compute the probability.", "讓計算機計算機率。", "讓電腦計算機率。"},
		{"整數|組成", "An array of integers.", "由整數組成的數組。", "由整數組成的陣列。"},
		{"重視|頻率", "They care about frequency, not video.", "他們重視頻率，不是視頻。", "他們重視頻率，不是影片。"},
		{"一項|目前", "The largest project so far.", "這是一項目前最大的項目。", "這是一項目前最大的專案。"},
		{"相|信息息相關", "I believe they are closely related.", "我相信息息相關。", "我相信息息相關。"},
		{"品質|量測", "Air quality measurement and quality control.", "空氣品質量測與質量控制。", "空氣品質量測與品質控制。"},
		{"比|特朗普", "He is a bit older than Trump.", "他比特朗普大一點。", "他比川普大一點。"},
		{"丘比特", "A bit of love from Cupid.", "丘比特的愛。", "丘比特的愛。"},
		{"data augmentation", "A data augmentation baseline.", "強大的數據擴充基準。", "強大的資料擴充基準。"},
		{"a fixed name", "Extreme programming is programming in pairs.", "極限編程就是兩個人一起編程。", "極限編程就是兩個人一起程式設計。"},
		{"what the viewer hears", "這個概率很高。", "這個概率很高。", "這個概率很高。"},
		{"already right", "The network is fast.", "網路很快。", "網路很快。"},
	} {
		if got := Taiwanese(test.source, test.text, nil); got != test.want {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestTheGlossaryOfTheOwnerKeepsItsWords(t *testing.T) {
	owned := []GlossaryTerm{{Source: "video", Target: "視頻"}}
	if got := Taiwanese("A video about software.", "關於軟件的視頻會議。", owned); got != "關於軟體的視頻會議。" {
		t.Errorf("got %q", got)
	}
	decided := []GlossaryTerm{{Source: "video", Target: "視頻", Kind: "術語"}}
	if got := Taiwanese("A video.", "一段視頻。", decided); got != "一段影片。" {
		t.Errorf("a pair the model decided is no exception: got %q", got)
	}
}

func TestTaiwanWordingIsConsistent(t *testing.T) {
	seen, table := map[string]bool{}, []string{}
	for _, rule := range taiwanWording {
		key := rule.word
		if rule.source != nil {
			key += rule.source.String()
		}
		if seen[key] || rule.word == "" || rule.taiwan == "" {
			t.Errorf("%q is listed twice or incomplete", rule.word)
		}
		seen[key] = true
		table = append(table, rule.word, rule.taiwan)
	}
	// What one rule writes must not be a word another one replaces.
	all := strings.NewReplacer(table...)
	for _, rule := range taiwanWording {
		if got := all.Replace(rule.taiwan); got != rule.taiwan {
			t.Errorf("%s becomes %s and then %s", rule.word, rule.taiwan, got)
		}
	}
	// The sections of a summary are found by the words of their headings, whatever
	// the talk is about.
	for _, names := range summaryHeadingAliases {
		for _, name := range names {
			if got := all.Replace(name); got != name {
				t.Errorf("the heading %s becomes %s", name, got)
			}
		}
	}
}

// A summary whose headings are not recognised is not shown at all.
func TestASummaryAboutAProjectKeepsItsHeadings(t *testing.T) {
	talk := []map[string]any{{"source_text": "The project was a success."}}
	body := taiwaneseReading(map[string]string{
		"summary_full_original": "## Core conclusion\nThe project was a success.",
		"summary_full_zh":       "## 核心結論\n這個項目成功了。\n\n## 章節重點\n- 開始。\n\n## 關鍵引述\n未提供可核對的直接引述。\n\n## 行動項目\n- 完成項目。",
	}, talk)["summary_full_zh"]
	shown, ok := NormalizeReadingAsset("summary_full_zh", body, true)
	if want := "## 核心結論\n這個專案成功了。\n\n## 章節重點\n- 開始。\n\n## 關鍵引述\n未提供可核對的直接引述。\n\n## 行動項目\n- 完成專案。"; !ok || shown != want {
		t.Errorf("usable %v, got %q", ok, shown)
	}
}

// Every way a translation reaches the viewer writes the words of Taiwan.
func TestEveryTranslationIsTaiwanese(t *testing.T) {
	answer := func(reply string) CompleteFunc {
		return func([]Message, bool) (string, error) { return reply, nil }
	}
	word := func(text string, start int) map[string]any {
		return map[string]any{"text": text, "start_ms": start, "end_ms": start + 400}
	}
	timed := []map[string]any{{"id": 1, "source_text": "Good software.", "start_ms": 0, "end_ms": 1000,
		"word_timings": []any{word("Good", 0), word("software.", 500)}}}
	cues, err := TranslateCueBatch(answer(`{"translations":[{"id":1,"text":"好的軟件","fragments":[{"word_start":0,"word_end":0,"text":"好的"},{"word_start":1,"word_end":1,"text":"軟件"}]}]}`), timed, nil, "")
	if err != nil || textOf(cues[0]["text"]) != "好的軟體" || textOf(cues[0]["cues"].([]any)[1].(map[string]any)["text"]) != "軟體" {
		t.Errorf("cues = %v, %v", cues, err)
	}
	texts, err := TranslateBatch(answer(`{"translations":[{"id":0,"text":"好的軟件"}]}`), timed, nil, "")
	if err != nil || texts[0] != "好的軟體" {
		t.Errorf("batch = %v, %v", texts, err)
	}
	title, err := TranslateTitle(answer("好的軟件"), "Good software", nil)
	if err != nil || title != "好的軟體" {
		t.Errorf("title = %q, %v", title, err)
	}
	fixes, err := fixUnifyChunk(answer(`{"fixes":[{"id":1,"text":"優質的軟件"}]}`), []UnifyItem{{ID: 1, Source: "Good software.", Text: "好的軟體"}}, nil, nil)
	if err != nil || fixes[1] != "優質的軟體" {
		t.Errorf("fixes = %v, %v", fixes, err)
	}
	if terms := groundedWording([]map[string]any{{"source": "robustness", "target": "魯棒性", "kind": "術語"}}, []briefWord{{source: "robustness"}}); len(terms) != 1 || terms[0].Target != "穩健性" {
		t.Errorf("terms = %v", terms)
	}
	assets := taiwaneseReading(map[string]string{"intro_original": "The quality of a network.", "intro_zh": "網絡的質量。", "summary_zh": "談網絡。"}, timed)
	if assets["intro_zh"] != "網路的品質。" || assets["summary_zh"] != "談網路。" {
		t.Errorf("assets = %v", assets)
	}
	// The other half may be missing, and a quote has to match what was said.
	if assets := taiwaneseReading(map[string]string{"summary_zh": "談網絡。"}, []map[string]any{{"source_text": "今天談網絡。"}}); assets["summary_zh"] != "談網絡。" {
		t.Errorf("a Chinese talk: %v", assets)
	}
}
