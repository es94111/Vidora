package ai_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// correctionsOf reads recorded “{"id", "text"}“ cues.
func correctionsOf(t *testing.T, value any) []ai.CorrectionItem {
	t.Helper()
	result := []ai.CorrectionItem{}
	for _, item := range mapsOf(t, value) {
		result = append(result, ai.CorrectionItem{
			ID:   int(numberOf(t, item["id"])),
			Text: textOfJSON(t, item["text"]),
		})
	}
	return result
}

// originalsOf reads a recorded id → pre-correction text map. A nil keeps the
// "no originals" pass, which omits the comparison block from the prompt.
func originalsOf(t *testing.T, value any) map[int]string {
	t.Helper()
	if value == nil {
		return nil
	}
	fields := mustMap(t, value)
	result := make(map[int]string, len(fields))
	for key, text := range fields {
		id, err := strconv.Atoi(key)
		if err != nil {
			t.Fatalf("original id %q: %v", key, err)
		}
		result[id] = textOfJSON(t, text)
	}
	return result
}

// errorDetailOf also compares the “detail“ of a correction failure.
func expectCorrectionOutcome(t *testing.T, want any, value func() any, failure func() error) {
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

// TestCorrectionGolden replays the transcript-correction baseline: the prompts,
// the retry rounds and the evidence an unusable reply is reported with.
func TestCorrectionGolden(t *testing.T) {
	correction := mustMap(t, mustMap(t, loadJSONFixture(t, "provider.json")["provider"])["correction"])
	t.Run("cases", func(t *testing.T) {
		for _, item := range mustSlice(t, correction["cases"]) {
			fields := mustMap(t, item)
			t.Run(stringField(t, fields, "label"), func(t *testing.T) {
				items := correctionsOf(t, fields["items"])
				request := ai.CorrectionRequest{
					Dictionary:       ai.GlossaryTerms(fields["glossary"]),
					Terms:            ai.GlossaryTerms(fields["terms"]),
					Theme:            stringField(t, fields, "theme"),
					Language:         stringField(t, fields, "language"),
					PrecedingContext: stringField(t, fields, "preceding_context"),
					Originals:        originalsOf(t, fields["originals"]),
				}
				script := newReplyScript(t, fields)
				result, err := ai.CorrectTranscriptBatch(script.complete, items, request)
				expectCorrectionOutcome(t, fields["outcome"],
					func() any { return correctionsToAny(result) }, func() error { return err })
				compareJSON(t, fields["calls"], script.calls)
			})
		}
	})
	t.Run("empty", func(t *testing.T) {
		fields := mustMap(t, correction["empty"])
		result, err := ai.CorrectTranscriptBatch(nil, nil, ai.CorrectionRequest{})
		expectCorrectionOutcome(t, fields["outcome"],
			func() any { return correctionsToAny(result) }, func() error { return err })
	})
	t.Run("usable", func(t *testing.T) {
		for _, item := range mustSlice(t, correction["usable"]) {
			fields := mustMap(t, item)
			text := textOfJSON(t, fields["text"])
			corrected := textOfJSON(t, fields["corrected"])
			expectOutcome(t, fields["outcome"], func() any {
				return ai.CorrectionUsable(text, corrected)
			}, func() error { return nil })
		}
	})
	t.Run("dictionary", func(t *testing.T) {
		for _, item := range mustSlice(t, correction["dictionary"]) {
			fields := mustMap(t, item)
			rules := ai.GlossaryTerms(fields["rules"])
			terms := ai.GlossaryTerms(fields["terms"])
			expectOutcome(t, fields["outcome"], func() any {
				block, extra := ai.CorrectionDictionary(rules, terms)
				return []any{block, extra}
			}, func() error { return nil })
		}
	})
	t.Run("detail", func(t *testing.T) {
		for _, item := range mustSlice(t, correction["detail"]) {
			fields := mustMap(t, item)
			expected := intsOf(t, fields["expected"])
			returned := intsOf(t, fields["returned"])
			missing := intsOf(t, fields["missing"])
			invalid := intsOf(t, fields["invalid"])
			raw := stringField(t, fields, "raw")
			expectOutcome(t, fields["outcome"], func() any {
				return ai.CorrectionDetail(expected, returned, raw, missing, invalid)
			}, func() error { return nil })
		}
	})
}

func TestCorrectionPromptAppliesChineseRulesConditionally(t *testing.T) {
	for _, tc := range []struct {
		language string
		chinese  bool
	}{
		{language: "zh-TW", chinese: true},
		{language: "Chinese (Simplified)", chinese: true},
		{language: "Mandarin", chinese: true},
		{language: "English", chinese: false},
	} {
		t.Run(tc.language, func(t *testing.T) {
			var prompt string
			complete := func(messages []ai.Message, _ bool) (string, error) {
				var ok bool
				prompt, ok = messages[1].Content.(string)
				if !ok {
					t.Fatalf("user prompt has type %T, want string", messages[1].Content)
				}
				return `{"corrections":[{"id":1,"text":"hello"}]}`, nil
			}
			_, err := ai.CorrectTranscriptBatch(complete, []ai.CorrectionItem{{ID: 1, Text: "hello"}}, ai.CorrectionRequest{Language: tc.language})
			if err != nil {
				t.Fatalf("CorrectTranscriptBatch() error = %v", err)
			}
			for _, rule := range []string{
				"移除各語言中不承載語意的語助詞",
				"不要在 text 欄位手動加入換行",
			} {
				if !strings.Contains(prompt, rule) {
					t.Errorf("prompt does not contain shared rule %q", rule)
				}
			}
			if got := strings.Contains(prompt, "若逐字稿語言為中文"); got != tc.chinese {
				t.Errorf("Chinese-specific rule present = %v, want %v", got, tc.chinese)
			}
		})
	}
}

func correctionsToAny(values []ai.CorrectionItem) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, map[string]any{"id": value.ID, "text": value.Text})
	}
	return result
}
