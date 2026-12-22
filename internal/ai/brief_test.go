package ai

import (
	"slices"
	"strings"
	"testing"
)

// A talk of three minutes in which the assistant is called "the genie".
func genieTalk() []map[string]any {
	lines := []string{
		"I call this thing the genie because it grants wishes.",
		"The compiler complains about every castle we build.",
		"You ask the genie for a program and it gives you one.",
		"Ada Lovelace knew that people want something for nothing.",
		"Genies do not read between the lines.",
		"GenAI is what the newspapers write about.",
		"The compiler does not grant wishes, the genie does.",
		"As Ada Lovelace said, GenAI is not magic.",
	}
	rows := make([]map[string]any, len(lines))
	for i, line := range lines {
		rows[i] = map[string]any{"id": i + 1, "source_text": line, "start_ms": i * 25_000, "end_ms": i*25_000 + 5000}
	}
	return rows
}

func decideWith(t *testing.T, reply string, rows []map[string]any, glossary []GlossaryTerm) ([]GlossaryTerm, []string) {
	t.Helper()
	var prompts []string
	terms, err := DecideWording(func(messages []Message, _ bool) (string, error) {
		prompts = append(prompts, messages[len(messages)-1].Content.(string))
		return reply, nil
	}, rows, glossary)
	if err != nil {
		t.Fatal(err)
	}
	return terms, prompts
}

func TestWordingKeepsTheImageOfTheSpeaker(t *testing.T) {
	rows := genieTalk()
	glossary := VideoTerms(rows, []GlossaryTerm{{Source: "compiler", Target: "編譯器"}})
	terms, prompts := decideWith(t, `{"terms":[
		{"source":"Genie","means":"AI 助理","kind":"比喻","target":"精靈"},
		{"source":"Ada Lovelace","means":"人名","kind":"名稱","target":"ada lovelace"},
		{"source":"compiler","means":"程式","kind":"術語","target":"編譯程式"},
		{"source":"dragon","means":"沒說過","kind":"比喻","target":"龍"},
		{"source":"genie","means":"第二次","kind":"比喻","target":"神燈"}]}`, rows, glossary)
	want := []GlossaryTerm{{"genie", "精靈", "比喻"}, {"Ada Lovelace", "Ada Lovelace", "名稱"}}
	if !slices.Equal(terms, want) {
		t.Fatalf("terms = %v, want %v", terms, want)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "genie（4）") || !strings.Contains(prompts[0], "grants wishes") ||
		strings.Contains(prompts[0], "compiler（") || strings.Contains(prompts[0], "GenAI（") || strings.Contains(prompts[0], "people（") {
		t.Fatalf("evidence: %q", prompts)
	}
	for name, entry := range map[string]string{
		"the thing it stands for": `"means":"AI 助理","kind":"比喻","target":"AI 助理"`,
		"another Latin word":      `"means":"AI 助理","kind":"比喻","target":"GenAI"`,
		"left as it is":           `"means":"AI 助理","kind":"比喻","target":"Genie"`,
		"two answers":             `"means":"AI 助理","kind":"比喻","target":"精靈／神燈"`,
		"an unknown kind":         `"means":"AI 助理","kind":"idea","target":"精靈"`,
	} {
		if terms, _ := decideWith(t, `{"terms":[{"source":"genie",`+entry+`}]}`, rows, glossary); len(terms) != 0 {
			t.Errorf("%s was accepted: %v", name, terms)
		}
	}
}

func TestWordingNeedsNoRequestWithoutEvidence(t *testing.T) {
	short := genieTalk()[:2]
	chinese := []map[string]any{}
	for i := range 6 {
		chinese = append(chinese, map[string]any{"id": i, "start_ms": i * 30_000, "source_text": "我們使用 Kubernetes 部署服務"})
	}
	for _, rows := range [][]map[string]any{nil, short, chinese} {
		if terms, prompts := decideWith(t, "not json", rows, nil); terms != nil || len(prompts) != 0 {
			t.Errorf("%d rows: %v, %d requests", len(rows), terms, len(prompts))
		}
	}
}

func TestWordingReachesOnlyTheRowsThatSayTheWord(t *testing.T) {
	terms := WithWording([]GlossaryTerm{{Source: "Agile", Target: "敏捷"}},
		[]GlossaryTerm{{"genie", "精靈", "比喻"}, {"agile", "靈活", "術語"}})
	if len(terms) != 2 {
		t.Fatalf("the glossary of the video must win: %v", terms)
	}
	for source, want := range map[string]bool{"Two genies.": true, "The genie's wish.": true, "GenAI is here.": false, "Ingenie.": false} {
		var prompt string
		_, err := TranslateCueBatchOnce(func(messages []Message, _ bool) (string, error) {
			prompt = messages[len(messages)-1].Content.(string)
			return `{"translations":[{"id":1,"text":"好"}]}`, nil
		}, []map[string]any{{"id": 1, "source_text": source, TranslationContextKey: map[string]string{"after": "the genie"}}}, terms, "", false)
		if err != nil || !strings.Contains(prompt, "- Agile → 敏捷\n") || strings.Contains(prompt, "- genie → 精靈（講者的比喻") != want {
			t.Errorf("%q: %v\n%s", source, err, prompt)
		}
	}
}

// The consistency pass once decided that 精靈 and GenAI are the same thing.
func TestUnifyFollowsTheWording(t *testing.T) {
	terms := []GlossaryTerm{{"genie", "精靈", "比喻"}}
	replies := []string{
		`{"renderings":[{"source":"genies","rendering":"精靈"},{"source":"the genie","rendering":"GenAI"},{"source":"wish","rendering":"願望"}]}`,
		`{"terms":[{"source":"genies","unified":"GenAI"},{"source":"the genie","unified":"生成式 AI"},{"source":"wish","unified":"Wunsch"},{"source":"wand","unified":"魔杖"}]}`,
	}
	mined, err := MineUnifyTerms(func([]Message, bool) (string, error) {
		reply := replies[0]
		replies = replies[1:]
		return reply, nil
	}, []UnifyItem{{ID: 1, Source: "The genies grant a wish.", Text: "精靈會實現願望"}}, terms, nil)
	if err != nil || len(mined) != 1 || mined[0].Source != "wand" {
		t.Fatalf("mined = %v, %v", mined, err)
	}
	item := UnifyItem{ID: 1, Source: "The genie grants a wish.", Text: "精靈會實現願望"}
	if got := UnifyFixIssue(item, "GenAI 會實現願望", terms); got != issueWording {
		t.Errorf("a lost image passed: %q", got)
	}
	for _, marked := range []string{"精靈會實現[心願]", "精靈會實現 心願"} {
		if got := UnifyFixIssue(item, marked, terms); got == "" {
			t.Errorf("a marked replacement passed: %s", marked)
		}
	}
	if got := UnifyFixIssue(UnifyItem{Source: "We use Go.", Text: "我們用 Golang 寫"}, "我們用 Go 寫", nil); got != "" {
		t.Errorf("the space beside a Latin word was refused: %q", got)
	}
	table := []GlossaryTerm{{"table", "資料表", "術語"}}
	if missesWording("The table of contents.", "目錄", table) || !missesWording("A genie.", "神燈", terms) {
		t.Error("only an image or a name has to appear as decided")
	}
	if got := UnifyFixIssue(item, "精靈會實現心願", terms); got != "" {
		t.Errorf("a good fix was refused: %q", got)
	}
	var prompt string
	_, err = UnifyTranslations(func(messages []Message, _ bool) (string, error) {
		prompt = messages[len(messages)-1].Content.(string)
		return `{"fixes":[]}`, nil
	}, []UnifyItem{item}, []UnifyTerm{{"wish", "願望"}, {"wand", "魔杖"}}, terms, nil)
	if err != nil || !strings.Contains(prompt, "- wish → 願望") || strings.Contains(prompt, "魔杖") {
		t.Errorf("a term that is not spoken here was offered: %v\n%s", err, prompt)
	}
}

func TestWordListHasNoNeighbours(t *testing.T) {
	words := []string{"Perspective", "vanishing point", "Supreme Court"}
	if !strings.Contains(taiwanHints(words, "", nil), "Perspective → 透視") {
		t.Fatal("this list does not show the fault")
	}
	got := wordListHints(words, nil)
	if strings.Contains(got, "透視") || !strings.Contains(got, "Supreme Court → 最高法院") || strings.Count(got, "台灣用詞參考") != 1 {
		t.Errorf("hints:\n%s", got)
	}
}
