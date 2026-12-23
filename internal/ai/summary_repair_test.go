package ai_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

const (
	repairValidOriginal = "## Core conclusion\nThe talk is about testing.\n\n" +
		"## Chapter highlights\n- Setup\n\n" +
		"## Key quotes\n" + repairNoQuoteEN + "\n\n" +
		"## Action items\n- Write tests"
	repairValidChinese = "## 核心結論\n這場演講談測試。\n\n" +
		"## 章節重點\n- 設定\n\n" +
		"## 關鍵引述\n" + repairNoQuoteZH + "\n\n" +
		"## 行動項目\n- 撰寫測試"

	repairTranscript = "[00:00:00] hello / 你好\n[01:01:01] world"

	repairMessageOriginal = "摘要服務回傳的「summary_full_original」格式不正確或內容不完整，請稍後重試。"
	repairMessageChinese  = "摘要服務回傳的「summary_full_zh」格式不正確或內容不完整，請稍後重試。"

	repairNoQuoteEN = "No verifiable direct quote was provided."
	repairNoQuoteZH = "未提供可核對的直接引述。"
)

type repairCall struct {
	messages []ai.Message
	jsonMode bool
}

type repairReply struct {
	body string
	err  error
}

// repairScript answers each model call with the next scripted reply and fails
// any call beyond the script, so a test also pins how many calls were made.
type repairScript struct {
	replies []repairReply
	calls   []repairCall
}

func (s *repairScript) complete(messages []ai.Message, jsonMode bool) (string, error) {
	s.calls = append(s.calls, repairCall{messages: messages, jsonMode: jsonMode})
	if len(s.calls) > len(s.replies) {
		return "", errors.New("unexpected extra model call")
	}
	reply := s.replies[len(s.calls)-1]
	return reply.body, reply.err
}

func repairFields(overrides map[string]any) map[string]any {
	fields := map[string]any{
		"intro_original":        "An intro.",
		"intro_zh":              "簡介。",
		"summary_original":      "A summary.",
		"summary_zh":            "摘要。",
		"summary_full_original": repairValidOriginal,
		"summary_full_zh":       repairValidChinese,
	}
	for key, value := range overrides {
		fields[key] = value
	}
	return fields
}

func repairReplyOf(t *testing.T, fields map[string]any) repairReply {
	t.Helper()
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal reply: %v", err)
	}
	return repairReply{body: string(encoded)}
}

func repairSegments() []map[string]any {
	return []map[string]any{
		{"source_text": "hello", "start_ms": 0, "translated_text": "你好"},
		{"source_text": "world", "start_ms": 3661000, "translated_text": ""},
	}
}

func repairRun(replies ...repairReply) (map[string]string, *repairScript, error) {
	script := &repairScript{replies: replies}
	result, err := ai.GenerateReadingAssets(script.complete, repairSegments(), nil)
	return result, script, err
}

func repairMessage(t *testing.T, call repairCall, role string) string {
	t.Helper()
	for _, message := range call.messages {
		if message.Role != role {
			continue
		}
		content, ok := message.Content.(string)
		if !ok {
			t.Fatalf("%s message content is %T, want string", role, message.Content)
		}
		return content
	}
	t.Fatalf("call has no %s message: %#v", role, call.messages)
	return ""
}

func repairExpectPlainError(t *testing.T, err error, message string) *ai.PlainError {
	t.Helper()
	var plain *ai.PlainError
	if !errors.As(err, &plain) {
		t.Fatalf("error = %T (%v), want *ai.PlainError", err, err)
	}
	if plain.Error() != message {
		t.Fatalf("message = %q, want %q", plain.Error(), message)
	}
	if plain.Status != 0 {
		t.Fatalf("status = %d, want 0", plain.Status)
	}
	return plain
}

func repairExpectCalls(t *testing.T, script *repairScript, want int) {
	t.Helper()
	if len(script.calls) != want {
		t.Fatalf("model calls = %d, want %d", len(script.calls), want)
	}
}

func repairExpectContains(t *testing.T, label, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s does not contain %q:\n%s", label, want, text)
		}
	}
}

func repairExpectAbsent(t *testing.T, label, text string, unwanted ...string) {
	t.Helper()
	for _, value := range unwanted {
		if strings.Contains(text, value) {
			t.Errorf("%s unexpectedly contains %q:\n%s", label, value, text)
		}
	}
}

func TestFullSummaryAcceptsHeadingVariants(t *testing.T) {
	cases := []struct {
		name string
		kind string
		body string
	}{
		{
			name: "numbered headings",
			kind: "summary_full_original",
			body: "## 1. Core conclusion\nA.\n\n## 2. Chapter highlights\n- B\n\n## 3. Key quotes\n\"C\"\n\n## 4. Action items\n- D",
		},
		{
			name: "chinese numerals",
			kind: "summary_full_zh",
			body: "## 一、核心結論\nA。\n\n## 二、章節重點\n- B\n\n## 三、關鍵引述\n「C」\n\n## 四、行動項目\n- D",
		},
		{
			name: "numbered bilingual headings",
			kind: "summary_full_zh",
			body: "## 1. 核心結論 / Core conclusion\nA。\n\n## 2. 章節重點 / Chapter highlights\n- B\n\n## 3. 關鍵引述 / Key quotes\n「C」\n\n## 4. 行動項目 / Action items\n- D",
		},
		{
			name: "bilingual headings joined by a full-width slash",
			kind: "summary_full_original",
			body: "## Core conclusion／核心結論\nA.\n\n## Chapter highlights／章節重點\n- B\n\n## Key quotes／關鍵引述\n\"C\"\n\n## Action items／行動項目\n- D",
		},
		{
			name: "english heading with a chinese gloss in parentheses",
			kind: "summary_full_original",
			body: "## Core Conclusion (核心結論)\nA.\n\n## Chapter Highlights (章節重點)\n- B\n\n## Key Quotes (關鍵引述)\n\"C\"\n\n## Action Items (行動項目)\n- D",
		},
		{
			name: "chinese heading followed by english",
			kind: "summary_full_zh",
			body: "## 核心結論 Core conclusion\nA。\n\n## 章節重點 Chapter highlights\n- B\n\n## 關鍵引述 Key quotes\n「C」\n\n## 行動項目 Action items\n- D",
		},
		{
			name: "bold labels with the colon outside",
			kind: "summary_full_original",
			body: "**Core conclusion**:\nA.\n\n**Chapter highlights**:\n- B\n\n**Key quotes**:\n\"C\"\n\n**Action items**:\n- D",
		},
		{
			name: "bold labels with the colon inside",
			kind: "summary_full_original",
			body: "**Core conclusion:**\nA.\n\n**Chapter highlights:**\n- B\n\n**Key quotes:**\n\"C\"\n\n**Action items:**\n- D",
		},
		{
			name: "bold labels with a full-width colon",
			kind: "summary_full_zh",
			body: "**核心結論**：\nA。\n\n**章節重點**：\n- B\n\n**關鍵引述**：\n「C」\n\n**行動項目**：\n- D",
		},
		{
			name: "closing hashes and other heading levels",
			kind: "summary_full_original",
			body: "# Core conclusion #\nA.\n\n### Chapter highlights ###\n- B\n\n## Key quotes\n\"C\"\n\n#### Action items\n- D",
		},
		{
			name: "upper case headings",
			kind: "summary_full_original",
			body: "## CORE CONCLUSION\nA.\n\n## CHAPTER HIGHLIGHTS\n- B\n\n## KEY QUOTES\n\"C\"\n\n## ACTION ITEMS\n- D",
		},
		{
			name: "short headings",
			kind: "summary_full_original",
			body: "## Conclusion\nA.\n\n## Chapter points\n- B\n\n## Quotes\n\"C\"\n\n## Actions\n- D",
		},
		{
			name: "sub-headings and bold lines inside a section",
			kind: "summary_full_original",
			body: "## Core conclusion\nA.\n\n## Chapter highlights\n### Setup\n- B\n\n**Wrap-up**\n- C\n\n## Key quotes\n\"D\"\n\n## Action items\n- E",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ai.NormalizeReadingAsset(tc.kind, tc.body, false)
			if !ok {
				t.Fatalf("body was rejected:\n%s", tc.body)
			}
			if got != tc.body {
				t.Fatalf("body was rewritten:\n got: %q\nwant: %q", got, tc.body)
			}
		})
	}
}

func TestFullSummaryFillsEmptyKeyQuotes(t *testing.T) {
	const originalWithQuoteLine = "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n" +
		"## Key quotes\n\n" + repairNoQuoteEN + "\n\n## Action items\n- D"
	cases := []struct {
		name string
		kind string
		body string
		want string
	}{
		{
			name: "english, followed by another section",
			kind: "summary_full_original",
			body: "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n## Key quotes\n\n## Action items\n- D",
			want: originalWithQuoteLine,
		},
		{
			name: "chinese, followed by another section",
			kind: "summary_full_zh",
			body: "## 核心結論\nA。\n\n## 章節重點\n- B\n\n## 關鍵引述\n\n## 行動項目\n- D",
			want: "## 核心結論\nA。\n\n## 章節重點\n- B\n\n## 關鍵引述\n\n" + repairNoQuoteZH + "\n\n## 行動項目\n- D",
		},
		{
			name: "body made only of whitespace",
			kind: "summary_full_original",
			body: "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n## Key quotes\n  \n\n## Action items\n- D",
			want: originalWithQuoteLine,
		},
		{
			name: "heading at the end of the text",
			kind: "summary_full_original",
			body: "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n## Action items\n- D\n\n## Key quotes",
			want: "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n## Action items\n- D\n\n## Key quotes\n\n" + repairNoQuoteEN,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ai.NormalizeReadingAsset(tc.kind, tc.body, false)
			if !ok {
				t.Fatalf("body was rejected:\n%s", tc.body)
			}
			if got != tc.want {
				t.Fatalf("body = %q\nwant   %q", got, tc.want)
			}
		})
	}
}

func TestFullSummaryStillRejectsIncompleteBodies(t *testing.T) {
	cases := []struct {
		name string
		kind string
		body any
	}{
		{
			name: "two sections merged into one heading",
			kind: "summary_full_original",
			body: "## Conclusion / Actions\nA.\n\n## Chapter highlights\n- B\n\n## Key quotes\n\"C\"",
		},
		{
			name: "action items missing",
			kind: "summary_full_original",
			body: "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n## Key quotes\n\"C\"",
		},
		{
			name: "unrecognised fourth heading",
			kind: "summary_full_original",
			body: "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n## Key quotes\n\"C\"\n\n## Nope\n- D",
		},
		{
			name: "empty core conclusion",
			kind: "summary_full_original",
			body: "## Core conclusion\n\n## Chapter highlights\n- B\n\n## Key quotes\n\"C\"\n\n## Action items\n- D",
		},
		{
			name: "empty chapter highlights",
			kind: "summary_full_original",
			body: "## Core conclusion\nA.\n\n## Chapter highlights\n\n## Key quotes\n\"C\"\n\n## Action items\n- D",
		},
		{
			name: "empty action items",
			kind: "summary_full_zh",
			body: "## 核心結論\nA。\n\n## 章節重點\n- B\n\n## 關鍵引述\n「C」\n\n## 行動項目",
		},
		{
			name: "empty key quotes and empty action items",
			kind: "summary_full_original",
			body: "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n## Key quotes\n\n## Action items",
		},
		{
			name: "no headings at all",
			kind: "summary_full_zh",
			body: "這是一段沒有任何標題的摘要。",
		},
		{
			name: "list instead of text",
			kind: "summary_full_zh",
			body: []any{"x"},
		},
		{
			name: "object without chapters or actions",
			kind: "summary_full_zh",
			body: map[string]any{"core_conclusion": "A"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := ai.NormalizeReadingAsset(tc.kind, tc.body, false); ok {
				t.Fatalf("body was accepted as %q", got)
			}
		})
	}
}

func TestGenerateReadingAssetsAsksOnceWhenFormatIsValid(t *testing.T) {
	result, script, err := repairRun(repairReplyOf(t, repairFields(nil)))
	if err != nil {
		t.Fatalf("GenerateReadingAssets() error = %v", err)
	}
	repairExpectCalls(t, script, 1)
	if !script.calls[0].jsonMode {
		t.Fatal("first call was not made in JSON mode")
	}
	if result["summary_full_original"] != repairValidOriginal || result["summary_full_zh"] != repairValidChinese {
		t.Fatalf("full summaries = %q / %q", result["summary_full_original"], result["summary_full_zh"])
	}
}

func TestGenerateReadingAssetsAcceptsEmptyKeyQuotes(t *testing.T) {
	original := "## Core conclusion\nA.\n\n## Chapter highlights\n- B\n\n## Key quotes\n\n## Action items\n- D"
	chinese := "## 核心結論\nA。\n\n## 章節重點\n- B\n\n## 關鍵引述\n\n## 行動項目\n- D"
	result, script, err := repairRun(repairReplyOf(t, repairFields(map[string]any{
		"summary_full_original": original,
		"summary_full_zh":       chinese,
	})))
	if err != nil {
		t.Fatalf("GenerateReadingAssets() error = %v", err)
	}
	repairExpectCalls(t, script, 1)
	repairExpectContains(t, "summary_full_original", result["summary_full_original"], repairNoQuoteEN)
	repairExpectContains(t, "summary_full_zh", result["summary_full_zh"], repairNoQuoteZH)
}

func TestGenerateReadingAssetsRepairsBadFullSummary(t *testing.T) {
	bad := "PREVIOUS-BODY-MARKER 這份摘要沒有照格式分段。"
	result, script, err := repairRun(
		repairReplyOf(t, repairFields(map[string]any{"summary_full_original": bad})),
		repairReplyOf(t, map[string]any{"summary_full_original": repairValidOriginal}),
	)
	if err != nil {
		t.Fatalf("GenerateReadingAssets() error = %v", err)
	}
	repairExpectCalls(t, script, 2)

	want := map[string]string{
		"intro_original":        "An intro.",
		"intro_zh":              "簡介。",
		"summary_original":      "A summary.",
		"summary_zh":            "摘要。",
		"summary_full_original": repairValidOriginal,
		"summary_full_zh":       repairValidChinese,
	}
	for key, value := range want {
		if result[key] != value {
			t.Errorf("%s = %q, want %q", key, result[key], value)
		}
	}

	if !script.calls[1].jsonMode {
		t.Error("repair call was not made in JSON mode")
	}
	if got, first := repairMessage(t, script.calls[1], "system"), repairMessage(t, script.calls[0], "system"); got != first {
		t.Errorf("repair system prompt differs from the first call:\n%s", got)
	}
	prompt := repairMessage(t, script.calls[1], "user")
	repairExpectContains(t, "repair prompt", prompt, "summary_full_original", repairTranscript, "PREVIOUS-BODY-MARKER")
	repairExpectAbsent(t, "repair prompt", prompt, "summary_full_zh", "intro_zh", "summary_zh")
}

func TestGenerateReadingAssetsRepairsBothFullSummariesInOneCall(t *testing.T) {
	result, script, err := repairRun(
		repairReplyOf(t, repairFields(map[string]any{
			"summary_full_original": "沒有標題的內容",
			"summary_full_zh":       map[string]any{"overview": "只有概述"},
		})),
		repairReplyOf(t, map[string]any{
			"summary_full_original": repairValidOriginal,
			"summary_full_zh":       repairValidChinese,
		}),
	)
	if err != nil {
		t.Fatalf("GenerateReadingAssets() error = %v", err)
	}
	repairExpectCalls(t, script, 2)
	if result["summary_full_original"] != repairValidOriginal || result["summary_full_zh"] != repairValidChinese {
		t.Fatalf("full summaries = %q / %q", result["summary_full_original"], result["summary_full_zh"])
	}
	repairExpectContains(t, "repair prompt", repairMessage(t, script.calls[1], "user"),
		"summary_full_original", "summary_full_zh")
}

func TestGenerateReadingAssetsRepairsRemainingSummaryAgain(t *testing.T) {
	result, script, err := repairRun(
		repairReplyOf(t, repairFields(map[string]any{
			"summary_full_original": "FIRST-ORIGINAL-MARKER",
			"summary_full_zh":       "FIRST-ZH-MARKER",
		})),
		repairReplyOf(t, map[string]any{
			"summary_full_original": repairValidOriginal,
			"summary_full_zh":       "SECOND-ZH-MARKER",
		}),
		repairReplyOf(t, map[string]any{"summary_full_zh": repairValidChinese}),
	)
	if err != nil {
		t.Fatalf("GenerateReadingAssets() error = %v", err)
	}
	repairExpectCalls(t, script, 3)
	if result["summary_full_original"] != repairValidOriginal || result["summary_full_zh"] != repairValidChinese {
		t.Fatalf("full summaries = %q / %q", result["summary_full_original"], result["summary_full_zh"])
	}

	first := repairMessage(t, script.calls[1], "user")
	repairExpectContains(t, "first repair prompt", first,
		"summary_full_original", "summary_full_zh", "FIRST-ORIGINAL-MARKER", "FIRST-ZH-MARKER")

	second := repairMessage(t, script.calls[2], "user")
	repairExpectContains(t, "second repair prompt", second, "summary_full_zh", "SECOND-ZH-MARKER", repairTranscript)
	repairExpectAbsent(t, "second repair prompt", second, "summary_full_original", "FIRST-ZH-MARKER", "FIRST-ORIGINAL-MARKER")
}

func TestGenerateReadingAssetsReportsFaultWhenRepairFails(t *testing.T) {
	bad := "## Zusammenfassung\nSECRET-BODY-MARKER\n\n## Kapitel\n- x\n\n## Zitate\n\"y\"\n\n## Aufgaben\n- z"
	reply := repairReplyOf(t, repairFields(map[string]any{"summary_full_original": bad}))
	_, script, err := repairRun(reply, reply, reply)

	repairExpectCalls(t, script, 3)
	plain := repairExpectPlainError(t, err, repairMessageOriginal)
	detail := plain.Detail()
	repairExpectContains(t, "detail", detail,
		"首次回覆", "第 1 次修復", "第 2 次修復", "summary_full_original", "「Zusammenfassung」→（未對應）", "缺少")
	repairExpectAbsent(t, "detail", detail, "SECRET-BODY-MARKER")
	repairExpectAbsent(t, "message", plain.Error(), "SECRET-BODY-MARKER", "Zusammenfassung")
}

func TestGenerateReadingAssetsFaultDescribesTheShapeReceived(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{
			name:  "object",
			value: map[string]any{"overview": "SECRET-BODY-MARKER", "notes": []any{"a"}},
			want:  "型別 dict，頂層鍵 notes、overview",
		},
		{
			name:  "array",
			value: []any{"SECRET-BODY-MARKER", "b"},
			want:  "型別 list，共 2 項",
		},
		{
			name:  "null",
			value: nil,
			want:  "型別 NoneType",
		},
		{
			name:  "blank text",
			value: "  ",
			want:  "型別 str，長度 0 字",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reply := repairReplyOf(t, repairFields(map[string]any{"summary_full_zh": tc.value}))
			_, script, err := repairRun(reply, reply, reply)

			repairExpectCalls(t, script, 3)
			plain := repairExpectPlainError(t, err, repairMessageChinese)
			repairExpectContains(t, "detail", plain.Detail(), "summary_full_zh："+tc.want)
			repairExpectAbsent(t, "detail", plain.Detail(), "SECRET-BODY-MARKER")
		})
	}
}

func TestGenerateReadingAssetsRepairReplyIsNotAnObject(t *testing.T) {
	first := repairReplyOf(t, repairFields(map[string]any{"summary_full_zh": "沒有標題"}))
	_, script, err := repairRun(first, repairReply{body: `["x"]`}, repairReply{body: "抱歉，我無法處理這個請求。"})

	repairExpectCalls(t, script, 3)
	plain := repairExpectPlainError(t, err, repairMessageChinese)
	repairExpectContains(t, "detail", plain.Detail(), "第 1 次修復：回覆不是 JSON 物件", "第 2 次修復：回覆不是 JSON 物件")
	if one, two := repairMessage(t, script.calls[1], "user"), repairMessage(t, script.calls[2], "user"); one != two {
		t.Errorf("a reply that could not be read changed the next prompt:\n%s\n---\n%s", one, two)
	}
}

func TestGenerateReadingAssetsRepairTransportErrorIsReturned(t *testing.T) {
	boom := errors.New("upstream unavailable")
	_, script, err := repairRun(
		repairReplyOf(t, repairFields(map[string]any{"summary_full_original": nil})),
		repairReply{err: boom},
	)
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want %v", err, boom)
	}
	repairExpectCalls(t, script, 2)
}

// A short body the reply left unusable is not patched by the full-summary
// repair: the whole request is asked again with the rule it broke, and only a
// reply that stays unusable after summaryReplyAttempts requests fails.
func TestGenerateReadingAssetsRetriesUnusableShortFields(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{name: "blank text", value: "", want: "intro_zh：內容為空白"},
		{name: "array", value: []any{"x"}, want: "intro_zh：型別 list"},
		{name: "null", value: nil, want: "intro_zh：型別 NoneType"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := repairReplyOf(t, repairFields(map[string]any{
				"intro_zh":              tc.value,
				"summary_full_original": "沒有標題",
			}))
			_, script, err := repairRun(bad, bad, bad)

			repairExpectCalls(t, script, 3)
			plain := repairExpectPlainError(t, err, "摘要服務回傳的「intro_zh」格式不正確或內容不完整，請稍後重試。")
			repairExpectContains(t, "detail", plain.Detail(), tc.want)
			last := script.calls[2].messages
			if len(last) != 6 || last[2].Role != "assistant" || last[2].Content != bad.body {
				t.Fatalf("third call does not echo the rejected replies: %#v", last)
			}
			correction, _ := last[5].Content.(string)
			repairExpectContains(t, "correction", correction, "未通過檢查", "「intro_zh」必須是非空字串")
		})
	}
}

func TestGenerateReadingAssetsRecoversAfterUnusableReply(t *testing.T) {
	cases := []struct {
		name   string
		first  repairReply
		reason string
	}{
		{name: "not json", first: repairReply{body: "抱歉，我無法處理這個請求。"}, reason: "回應不是有效 JSON"},
		{name: "not an object", first: repairReply{body: `["x"]`}, reason: "回應必須是單一 JSON 物件"},
		{name: "blank short field", reason: "「summary_zh」必須是非空字串"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first := tc.first
			if first.body == "" {
				first = repairReplyOf(t, repairFields(map[string]any{"summary_zh": " "}))
			}
			result, script, err := repairRun(first, repairReplyOf(t, repairFields(nil)))
			if err != nil {
				t.Fatalf("GenerateReadingAssets() error = %v", err)
			}
			repairExpectCalls(t, script, 2)
			if result["summary_zh"] != "摘要。" || result["summary_full_zh"] != repairValidChinese {
				t.Fatalf("result = %v", result)
			}
			second := script.calls[1].messages
			correction, _ := second[len(second)-1].Content.(string)
			repairExpectContains(t, "correction", correction, tc.reason)
		})
	}
}

func TestSummariseChunksRetriesUnusablePart(t *testing.T) {
	script := &repairScript{replies: []repairReply{
		{body: "not json"},
		{body: `{"points":[],"quotes":[]}`},
		{body: `{"points":["[00:00:00] 重點"],"quotes":[]}`},
	}}
	summaries, err := ai.SummariseChunks(script.complete, [][]string{{"[00:00:00] a"}}, nil)
	if err != nil {
		t.Fatalf("SummariseChunks() error = %v", err)
	}
	repairExpectCalls(t, script, 3)
	if len(summaries) != 1 || len(summaries[0].Points) != 1 {
		t.Fatalf("summaries = %#v", summaries)
	}
}

func TestSummariseChunksKeepsTheCallErrorType(t *testing.T) {
	unavailable := &ai.PlainError{Message: "AI 服務回應 502；暫時無法使用。", Status: 502}
	script := &repairScript{replies: []repairReply{{err: unavailable}}}
	_, err := ai.SummariseChunks(script.complete, [][]string{{"[00:00:00] a"}}, nil)
	var plain *ai.PlainError
	if !errors.As(err, &plain) || plain.Status != 502 {
		t.Fatalf("error = %#v, want the call's PlainError behind the part message", err)
	}
	if !strings.HasPrefix(err.Error(), "第 1／1 段摘要失敗：") {
		t.Fatalf("message = %q", err.Error())
	}
}

func TestPlainErrorKeepsDiagnosticsOutOfTheMessage(t *testing.T) {
	err := &ai.PlainError{Message: "公開訊息", Info: "內部細節"}
	if err.Error() != "公開訊息" {
		t.Errorf("Error() = %q", err.Error())
	}
	if err.Detail() != "內部細節" {
		t.Errorf("Detail() = %q", err.Detail())
	}
	if got := (&ai.PlainError{Message: "公開訊息"}).Detail(); got != "" {
		t.Errorf("Detail() without Info = %q, want empty", got)
	}
}
