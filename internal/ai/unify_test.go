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

// Drift that never repeats inside one chunk is still visible: every chunk's
// term renderings merge into one inventory and a single analysis decides.
func TestMineUnifyTermsBuildsGlobalInventory(t *testing.T) {
	items := make([]ai.UnifyItem, 0, 61)
	for index := 0; index < 61; index++ {
		items = append(items, ai.UnifyItem{ID: int64(index + 1), Source: "term", Text: "譯法"})
	}
	script := &unifyScript{replies: []string{
		`{"renderings":[{"source":"term","rendering":"譯法甲"}]}`,
		`{"renderings":[{"source":"term","rendering":"譯法乙"},{"source":"other","rendering":"別的"},` +
			`{"source":"","rendering":"x"}]}`,
		`{"terms":[{"source":"term","variants":["譯法甲","譯法乙"],"unified":"譯法甲"},` +
			`{"source":"","variants":[],"unified":"x"},{"source":"term","variants":["譯法甲"],"unified":"忽略"}]}`,
	}}
	stages := []int{}
	terms, err := ai.MineUnifyTerms(script.complete, items, nil, func(done, total int) error {
		stages = append(stages, done)
		return nil
	})
	if err != nil {
		t.Fatalf("MineUnifyTerms failed: %v", err)
	}
	if len(terms) != 1 || terms[0].Source != "term" || terms[0].Unified != "譯法甲" {
		t.Fatalf("terms = %v, want the single whole-video verdict", terms)
	}
	if len(stages) != 2 || stages[1] != 2 {
		t.Fatalf("progress callbacks = %v", stages)
	}
	if got := len(script.prompts); got != 3 {
		t.Fatalf("prompts = %d, want one extraction per chunk plus one analysis", got)
	}
	analysis := script.prompts[2]
	if !strings.Contains(analysis, "譯法清單：\n") {
		t.Fatalf("analysis prompt missing the inventory:\n%s", analysis)
	}
	// Both chunks' renderings of the same term sit side by side, so a drift
	// split across the video is visible in one place.
	if !strings.Contains(analysis, "譯法甲") || !strings.Contains(analysis, "譯法乙") {
		t.Fatalf("analysis prompt misses cross-chunk renderings:\n%s", analysis)
	}
	if !strings.Contains(script.prompts[0], "待檢查片段：\n") {
		t.Fatalf("extraction prompt missing the item payload:\n%s", script.prompts[0])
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
	if !strings.Contains(prompt, "術語表：\n以下術語保留原文拼法，不要翻譯：GPT\n") {
		t.Fatalf("prompt missing the glossary keep-original list:\n%s", prompt)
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
		`{"renderings":[{"source":"benchmark","rendering":"測試"}]}`,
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

	script = &unifyScript{replies: []string{`{"renderings":[]}`}}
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

// The glossary is authoritative: a mined verdict contradicting it is dropped
// instead of reaching 統一譯法表 as a conflicting mapping.
func TestAnalyzeUnifyTermsYieldsToGlossary(t *testing.T) {
	script := &unifyScript{replies: []string{
		`{"renderings":[{"source":"benchmark","rendering":"測試"}]}`,
		`{"terms":[` +
			`{"source":"benchmark","variants":["測試"],"unified":"測試"},` +
			`{"source":"session","variants":["環節"],"unified":"工作階段"}]}`,
	}}
	glossary := ai.GlossaryTerms([]any{map[string]any{"source": "benchmark", "target": "基準"}})
	items := []ai.UnifyItem{{ID: 1, Source: "A benchmark.", Text: "測試。"}}
	terms, err := ai.MineUnifyTerms(script.complete, items, glossary, nil)
	if err != nil {
		t.Fatalf("MineUnifyTerms failed: %v", err)
	}
	if len(terms) != 1 || terms[0].Source != "session" || terms[0].Unified != "工作階段" {
		t.Fatalf("terms = %v, want the glossary-protected term dropped", terms)
	}
}
