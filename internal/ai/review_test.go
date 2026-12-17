package ai_test

import (
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

func TestReviewedAssetsKeepValidatedDraft(t *testing.T) {
	first := repairFields(nil)
	second := repairFields(map[string]any{"summary_zh": "已核對的摘要。"})
	third := repairFields(map[string]any{"summary_full_original": "missing sections"})
	script := &repairScript{replies: []repairReply{repairReplyOf(t, first), repairReplyOf(t, second), repairReplyOf(t, third)}}
	assets, err := ai.GenerateReviewedAssets(script.complete, repairSegments(), nil, "[00:00:00] 測試流程", 2)
	if err == nil || len(assets) != 6 || assets["summary_zh"] != second["summary_zh"] || len(script.calls) != 3 {
		t.Fatalf("review: %v %v", assets, err)
	}
	for _, call := range script.calls {
		repairExpectContains(t, "evidence", call.messages[1].Content.(string), "測試流程", repairTranscript)
	}
	repairExpectContains(t, "revision", script.calls[2].messages[2].Content.(string), "已核對的摘要")
	repairExpectContains(t, "prompt", script.calls[0].messages[0].Content.(string), "自然英文", "實際例子", "時間標記", "產品全名")
}

func TestShortResponseRejectsNextSentence(t *testing.T) {
	row := map[string]any{"id": 3, "source_text": "Okay?", ai.TranslationContextKey: map[string]string{"after": "The next sentence."}, "start_ms": 100, "end_ms": 600}
	complete := func(messages []ai.Message, mode bool) (string, error) {
		if !strings.Contains(messages[1].Content.(string), "The next sentence.") {
			return `{"translations":[{"id":3,"text":"好嗎？"}]}`, nil
		}
		return `{"translations":[{"id":3,"text":"現在你可以在這個介面設定全新的工作階段"}]}`, nil
	}
	if got, err := ai.TranslateCueBatchOnce(complete, []map[string]any{row}, nil, "", false); err == nil || len(got) > 0 {
		t.Fatalf("spill accepted %v", got)
	}
	preview, err := ai.TranslateCueBatch(complete, []map[string]any{row}, nil, "")
	if err != nil || len(preview) != 1 || preview[0]["text"] != "好嗎？" {
		t.Fatalf("preview %v %v", preview, err)
	}
	row["source_text"] = "Do do do do do."
	humming := func([]ai.Message, bool) (string, error) {
		return `{"translations":[{"id":3,"text":"它馬上就能偵測到我安裝了 Claude、Codex、Gemini 和 OpenCode"}]}`, nil
	}
	if got, err := ai.TranslateCueBatchOnce(humming, []map[string]any{row}, nil, "", false); err == nil || len(got) > 0 {
		t.Fatalf("product list accepted: %v", got)
	}
	row["source_text"] = "Okay?"
	got, err := ai.TranslateCueBatchOnce(complete, []map[string]any{row}, nil, "", true)
	if err != nil || len(got) != 1 || got[0]["text"] != "好嗎？" {
		t.Fatalf("repair %v %v", got, err)
	}
}

func TestTranslationReviewPreservesIDsAndTimes(t *testing.T) {
	rows := []map[string]any{
		{"id": 11, "source_text": "No need to restart.", ai.TranslationContextKey: map[string]string{}, "start_ms": 80, "end_ms": 2200},
		{"id": 12, "source_text": "Another line."},
	}
	draft := []map[string]any{{"id": 11, "text": "不用重開。"}, {"id": 12, "text": "下一行。"}}
	check := func(messages []ai.Message, mode bool) (string, error) {
		repairExpectContains(t, "input", messages[1].Content.(string), "draft", "不用重開", "No need")
		return `{"translations":[{"id":11,"text":"不用重新啟動","start_ms":0,"fragments":[{"text":"錯"}]}]}`, nil
	}
	got, err := ai.ReviewTranslations(check, rows, draft, nil, 1)
	if err != nil || len(got) != 2 || got[1]["text"] != "下一行。" || draft[0]["text"] != "不用重開。" {
		t.Fatalf("bad draft %v %v", got, err)
	}
	cue := got[0]["cues"].([]any)[0].(map[string]any)
	if cue["start_ms"] != 80 || cue["end_ms"] != 2200 || cue["text"] != "不用重新啟動" {
		t.Fatal(cue)
	}
	invalid := func([]ai.Message, bool) (string, error) {
		return `{"translations":[{"id":11,"text":"甲"},{"id":11,"text":"乙"}]}`, nil
	}
	if _, err := ai.ReviewTranslations(invalid, rows, draft, nil, 2); err == nil {
		t.Fatal("ambiguous review accepted")
	}
}
