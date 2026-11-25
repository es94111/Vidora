package ai_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// replyScript replays canned model replies and records every request, so the
// prompts the Go port builds are compared against the Python baseline verbatim.
type replyScript struct {
	replies []string
	calls   []any
}

func newReplyScript(t *testing.T, fields map[string]any) *replyScript {
	t.Helper()
	script := &replyScript{}
	if recorded, present := fields["replies"]; present {
		script.replies = append(script.replies, textsOf(t, recorded)...)
	}
	return script
}

func (s *replyScript) complete(messages []ai.Message, jsonMode bool) (string, error) {
	recorded := make([]any, 0, len(messages))
	for _, message := range messages {
		recorded = append(recorded, map[string]any{"role": message.Role, "content": message.Content})
	}
	s.calls = append(s.calls, map[string]any{"messages": recorded, "json_mode": jsonMode})
	if len(s.replies) == 0 {
		return "", errors.New("complete() was called more times than the script allows")
	}
	reply := s.replies[0]
	s.replies = s.replies[1:]
	return reply, nil
}

// expectDetailedOutcome also compares the “detail“ an error explains itself
// with, which is the whole point of the stage's error type.
func expectDetailedOutcome(t *testing.T, want any, value func() any, failure func() error) {
	t.Helper()
	fields := mustMap(t, want)
	if recorded, present := fields["value"]; present {
		compareJSON(t, recorded, value())
		return
	}
	err := failure()
	if err == nil {
		t.Fatalf("expected an error, got nil")
	}
	wantErr := mustMap(t, fields["error"])
	if wantErr["message"] != err.Error() {
		t.Fatalf("error message differs\nwant: %v\n got: %v", wantErr["message"], err)
	}
	if detail, present := wantErr["detail"]; present {
		if got := errorDetail(err); got != detail {
			t.Fatalf("error detail differs\nwant: %v\n got: %v", detail, got)
		}
	}
}

func errorDetail(err error) any {
	switch typed := err.(type) {
	case *ai.TranslationFormatError:
		return typed.Detail
	case *ai.TranscriptCorrectionFormatError:
		return typed.Detail
	}
	return nil
}

// intsOf reads a recorded array of ids.
func intsOf(t *testing.T, value any) []int {
	t.Helper()
	items := mustSlice(t, value)
	result := make([]int, 0, len(items))
	for _, item := range items {
		result = append(result, int(numberOf(t, item)))
	}
	return result
}

// TestTranslateGolden replays the translation baseline captured from the
// Python service: prompts, replies, recovered ids and error details.
func TestTranslateGolden(t *testing.T) {
	translate := mustMap(t, mustMap(t, loadJSONFixture(t, "provider.json")["provider"])["translate"])
	t.Run("batch", func(t *testing.T) {
		for _, item := range mustSlice(t, translate["batch"]) {
			fields := mustMap(t, item)
			labels := stringField(t, fields, "label")
			t.Run(labels, func(t *testing.T) {
				segments := mapsOf(t, fields["segments"])
				glossary := ai.GlossaryTerms(fields["glossary"])
				context := stringField(t, fields, "preceding_context")
				script := newReplyScript(t, fields)
				result, err := ai.TranslateBatch(script.complete, segments, glossary, context)
				expectDetailedOutcome(t, fields["outcome"],
					func() any { return textsToAny(result) }, func() error { return err })
				compareJSON(t, fields["calls"], script.calls)
			})
		}
	})
	t.Run("glossary", func(t *testing.T) {
		for _, item := range mustSlice(t, translate["glossary"]) {
			fields := mustMap(t, item)
			segments := []map[string]any{mustMap(t, fields["segment"])}
			glossary := ai.GlossaryTerms(fields["glossary"])
			context := stringField(t, fields, "preceding_context")
			script := newReplyScript(t, fields)
			result, err := ai.TranslateBatch(script.complete, segments, glossary, context)
			expectDetailedOutcome(t, fields["outcome"],
				func() any { return textsToAny(result) }, func() error { return err })
			compareJSON(t, fields["calls"], script.calls)
		}
	})
	t.Run("cue_batch", func(t *testing.T) {
		for _, item := range mustSlice(t, translate["cue_batch"]) {
			fields := mustMap(t, item)
			segments := mapsOf(t, fields["segments"])
			glossary := ai.GlossaryTerms(fields["glossary"])
			context := stringField(t, fields, "preceding_context")
			script := newReplyScript(t, fields)
			result, err := ai.TranslateCueBatch(script.complete, segments, glossary, context)
			expectDetailedOutcome(t, fields["outcome"],
				func() any { return mapsToAny(result) }, func() error { return err })
			compareJSON(t, fields["calls"], script.calls)
		}
	})
	t.Run("clean_title", func(t *testing.T) {
		for _, item := range mustSlice(t, translate["clean_title"]) {
			fields := mustMap(t, item)
			raw := stringField(t, fields, "raw")
			expectOutcome(t, fields["outcome"],
				func() any { return ai.CleanTitleTranslation(raw) }, func() error { return nil })
		}
	})
	t.Run("translate_title", func(t *testing.T) {
		for _, item := range mustSlice(t, translate["translate_title"]) {
			fields := mustMap(t, item)
			title := stringField(t, fields, "title")
			script := newReplyScript(t, fields)
			result, err := ai.TranslateTitle(script.complete, title, ai.GlossaryTerms(fields["glossary"]))
			expectOutcome(t, fields["outcome"],
				func() any { return result }, func() error { return err })
			compareJSON(t, fields["calls"], script.calls)
		}
	})
	t.Run("detail", func(t *testing.T) {
		for _, item := range mustSlice(t, translate["detail"]) {
			fields := mustMap(t, item)
			expected := intsOf(t, fields["expected"])
			returned := intsOf(t, fields["returned"])
			raw := stringField(t, fields, "raw")
			blank := intsOf(t, fields["blank"])
			var missing []int
			if fields["missing"] != nil {
				missing = intsOf(t, fields["missing"])
			}
			expectOutcome(t, fields["outcome"], func() any {
				return ai.TranslationDetail(expected, returned, raw, blank, missing)
			}, func() error { return nil })
		}
	})
	t.Run("id_list", func(t *testing.T) {
		for _, item := range mustSlice(t, translate["id_list"]) {
			fields := mustMap(t, item)
			ids := intsOf(t, fields["ids"])
			expectOutcome(t, fields["outcome"],
				func() any { return ai.IDList(ids) }, func() error { return nil })
		}
	})
}

func textsToAny(values []string) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	return result
}

func mapsToAny(values []map[string]any) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	return result
}

// TestTranslateTitleGlossary covers the additive glossary block of the title
// prompt: with usable terms the prompt carries the 術語表 (a target that
// repeats its source is the keep-original convention), and without usable
// terms the prompt stays byte-identical to the captured Python baseline.
func TestTranslateTitleGlossary(t *testing.T) {
	const title = "Hello Vidora"
	const baseline = "把下面的影片標題翻譯成自然、精簡的台灣繁體中文。" +
		"保留人名、品牌、產品名、程式碼、專有名詞與數字；不要加引號、說明或原始標題。" +
		"只回傳翻譯後的一行標題。\n" +
		"標題：" + title
	promptOf := func(t *testing.T, glossary []ai.GlossaryTerm) string {
		t.Helper()
		userPrompt := ""
		complete := func(messages []ai.Message, jsonMode bool) (string, error) {
			if len(messages) != 2 {
				t.Fatalf("expected 2 messages, got %d", len(messages))
			}
			if jsonMode {
				t.Fatal("the title request must not use json mode")
			}
			content, _ := messages[1].Content.(string)
			userPrompt = content
			return "維多拉你好", nil
		}
		translated, err := ai.TranslateTitle(complete, title, glossary)
		if err != nil {
			t.Fatalf("TranslateTitle failed: %v", err)
		}
		if translated != "維多拉你好" {
			t.Fatalf("unexpected translation %q", translated)
		}
		return userPrompt
	}

	if got := promptOf(t, nil); got != baseline {
		t.Fatalf("an empty glossary changed the baseline prompt\nwant: %q\n got: %q", baseline, got)
	}
	if got := promptOf(t, ai.GlossaryTerms([]any{map[string]any{"source": "", "target": "x"}})); got != baseline {
		t.Fatalf("unusable entries must fall back to the baseline prompt\nwant: %q\n got: %q", baseline, got)
	}
	withGlossary := promptOf(t, ai.GlossaryTerms([]any{
		map[string]any{"source": "AI", "target": "人工智慧"},
		map[string]any{"source": "GPT", "target": "GPT"},
	}))
	want := "把下面的影片標題翻譯成自然、精簡的台灣繁體中文。" +
		"保留人名、品牌、產品名、程式碼、專有名詞與數字；不要加引號、說明或原始標題。" +
		"只回傳翻譯後的一行標題。\n" +
		"術語表：\n- AI → 人工智慧\n以下術語保留原文拼法，不要翻譯：GPT\n" +
		"標題：" + title
	if withGlossary != want {
		t.Fatalf("glossary prompt differs\nwant: %q\n got: %q", want, withGlossary)
	}
}

// Only the exact self-map an empty-target CSV row imports as means 保留原文;
// a pair that differs even just in case prescribes the target spelling.
func TestGlossaryDictionarySelfMapIsExact(t *testing.T) {
	userPrompt := ""
	complete := func(messages []ai.Message, jsonMode bool) (string, error) {
		content, _ := messages[1].Content.(string)
		userPrompt = content
		return "顯示卡新聞", nil
	}
	_, err := ai.TranslateTitle(complete, "GPU news", ai.GlossaryTerms([]any{
		map[string]any{"source": "gpu", "target": "GPU"},
		map[string]any{"source": "GPT", "target": "GPT"},
	}))
	if err != nil {
		t.Fatalf("TranslateTitle failed: %v", err)
	}
	want := "術語表：\n- gpu → GPU\n以下術語保留原文拼法，不要翻譯：GPT\n"
	if !strings.Contains(userPrompt, want) {
		t.Fatalf("glossary block differs:\n%s", userPrompt)
	}
}
