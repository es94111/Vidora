package ai_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// unifyScript replays canned replies and records every user prompt.
type unifyScript struct {
	replies []string
	prompts []string
}

func (s *unifyScript) complete(messages []ai.Message, jsonMode bool) (string, error) {
	if !jsonMode {
		return "", errors.New("unify requests must use json mode")
	}
	s.prompts = append(s.prompts, promptText(messages[len(messages)-1]))
	if len(s.replies) == 0 {
		return "", errors.New("complete() was called more times than the script allows")
	}
	reply := s.replies[0]
	s.replies = s.replies[1:]
	return reply, nil
}

func promptText(message ai.Message) string {
	text, _ := message.Content.(string)
	return text
}

func TestUnifyMinesTermsAcrossChunks(t *testing.T) {
	items := make([]ai.UnifyItem, 0, 61)
	for index := 0; index < 61; index++ {
		items = append(items, ai.UnifyItem{ID: int64(index + 1), Source: "term", Text: "譯法"})
	}
	script := &unifyScript{replies: []string{
		`{"terms":[{"source":"term","variants":["譯法甲"],"unified":"譯法甲"}]}`,
		`{"terms":[{"source":"term","variants":["譯法乙"],"unified":"譯法乙"},` +
			`{"source":"","variants":[],"unified":"x"},{"source":"other","variants":["別的"],"unified":"別的"}]}`,
	}}
	stages := []int{}
	terms, err := ai.MineUnifyTerms(script.complete, items, nil, func(done, total int) error {
		stages = append(stages, done)
		return nil
	})
	if err != nil {
		t.Fatalf("MineUnifyTerms failed: %v", err)
	}
	if len(terms) != 2 || terms[0].Source != "term" || terms[0].Unified != "譯法甲" || terms[1].Source != "other" {
		t.Fatalf("terms = %v, want first chunk to win and empty sources dropped", terms)
	}
	if len(stages) != 2 || stages[1] != 2 {
		t.Fatalf("progress callbacks = %v", stages)
	}
	if got := len(script.prompts); got != 2 {
		t.Fatalf("prompts = %d, want one per chunk", got)
	}
}

func TestUnifyFixesOnlyReportedCues(t *testing.T) {
	script := &unifyScript{replies: []string{
		`{"fixes":[{"id":2,"text":"這是基準測試"},` +
			`{"id":3,"text":"保留這個工作階段"},{"id":99,"text":"不是輸入的 id"},` +
			`{"id":4,"text":""},{"id":2,"text":"重複忽略"}]}`,
	}}
	items := []ai.UnifyItem{
		{ID: 1, Source: "This is a benchmark.", Text: "這是測試。"},
		{ID: 2, Source: "Run the benchmark again.", Text: "再跑一次測試。"},
		{ID: 3, Source: "Keep this session.", Text: "保留這個工作階段"},
		{ID: 4, Source: "Nothing to change.", Text: "不用改"},
	}
	glossary := ai.GlossaryTerms([]any{map[string]any{"source": "GPT", "target": "GPT"}})
	terms := []ai.UnifyTerm{{Source: "benchmark", Unified: "基準"}}
	fixes, err := ai.UnifyTranslations(script.complete, items, terms, glossary, nil)
	if err != nil {
		t.Fatalf("UnifyTranslations failed: %v", err)
	}
	// id 3 echoes its current text (no change), 99 is foreign, 4 is blank.
	if len(fixes) != 1 || fixes[2] != "這是基準測試" {
		t.Fatalf("fixes = %v", fixes)
	}
	prompt := script.prompts[0]
	if !strings.Contains(prompt, "術語表：\n- GPT → GPT\n") {
		t.Fatalf("prompt missing the glossary block:\n%s", prompt)
	}
	if !strings.Contains(prompt, "統一譯法表：\n- benchmark → 基準\n") {
		t.Fatalf("prompt missing the unified term map:\n%s", prompt)
	}
	if !strings.Contains(prompt, "待修正片段：\n") || !strings.Contains(prompt, `"source": "This is a benchmark."`) {
		t.Fatalf("prompt missing the item payload:\n%s", prompt)
	}
}

func TestUnifyCueTextsRunsBothPhasesAndStopsOnAbort(t *testing.T) {
	script := &unifyScript{replies: []string{
		`{"terms":[{"source":"benchmark","variants":["基準"],"unified":"基準"}]}`,
		`{"fixes":[{"id":1,"text":"統一後的譯文"}]}`,
	}}
	items := []ai.UnifyItem{{ID: 1, Source: "A benchmark.", Text: "測試。"}}
	stages := []string{}
	fixes, err := ai.UnifyCueTexts(script.complete, items, nil, func(stage string, done, total int) error {
		stages = append(stages, stage)
		return nil
	})
	if err != nil {
		t.Fatalf("UnifyCueTexts failed: %v", err)
	}
	if len(stages) != 2 || stages[0] != "mine" || stages[1] != "fix" {
		t.Fatalf("stages = %v", stages)
	}
	if len(fixes) != 1 || fixes[1] != "統一後的譯文" {
		t.Fatalf("fixes = %v", fixes)
	}

	script = &unifyScript{replies: []string{`{"terms":[]}`}}
	_, err = ai.UnifyCueTexts(script.complete, items, nil, func(stage string, done, total int) error {
		return errors.New("cancelled")
	})
	if err == nil || err.Error() != "cancelled" {
		t.Fatalf("err = %v, want cancelled", err)
	}
	if len(script.prompts) != 1 {
		t.Fatalf("prompts = %d, want the pass to stop after the abort", len(script.prompts))
	}
}

func TestUnifyRejectsUnreadableReplies(t *testing.T) {
	script := &unifyScript{replies: []string{"not json"}}
	_, err := ai.MineUnifyTerms(script.complete, []ai.UnifyItem{{ID: 1, Source: "s", Text: "t"}}, nil, nil)
	var formatErr *ai.TranslationFormatError
	if !errors.As(err, &formatErr) {
		t.Fatalf("err = %v, want TranslationFormatError", err)
	}
	if !strings.Contains(formatErr.Error(), "JSONDecodeError") {
		t.Fatalf("error message = %s", formatErr.Error())
	}
}
