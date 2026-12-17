package ai_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

func TestReviewedAssetsKeepValidatedDraft(t *testing.T) {
	first := repairFields(nil)
	second := repairFields(map[string]any{"summary_zh": "已核對的摘要。"})
	// Both broken fields must retain their most recently verified values.
	third := repairFields(map[string]any{"summary_zh": "", "summary_full_original": "missing sections"})
	script := &repairScript{replies: []repairReply{repairReplyOf(t, first), repairReplyOf(t, second), repairReplyOf(t, third), repairReplyOf(t, third)}}
	assets, err := ai.GenerateReviewedAssets(script.complete, repairSegments(), nil, "[00:00:00] 測試流程", 2)
	if err == nil || len(assets) != 6 || assets["summary_zh"] != second["summary_zh"] || assets["summary_full_original"] != repairValidOriginal || len(script.calls) != 4 {
		t.Fatalf("review: %v %v", assets, err)
	}
	for _, call := range script.calls {
		repairExpectContains(t, "evidence", call.messages[1].Content.(string), "測試流程", repairTranscript)
	}
	repairExpectContains(t, "revision", script.calls[2].messages[2].Content.(string), "已核對的摘要")
	repairExpectContains(t, "prompt", script.calls[0].messages[0].Content.(string), "自然英文", "實際例子", "時間標記", "產品全名")
}

func TestReviewedAssetsRepairOnlyMissingFields(t *testing.T) {
	updated := repairFields(map[string]any{"summary_zh": "已修正的摘要。"})
	delete(updated, "intro_zh")
	repaired := map[string]any{"intro_zh": "重新核對的簡介。", "summary_zh": "不應取代有效的欄位。"}
	script := &repairScript{replies: []repairReply{
		repairReplyOf(t, repairFields(nil)), repairReplyOf(t, updated), repairReplyOf(t, repaired),
	}}
	var stats ai.ReadingStats
	assets, err := ai.GenerateReadingWithStats(script.complete, repairSegments(), nil, "", 1, &stats)
	if err != nil || assets["summary_zh"] != updated["summary_zh"] || assets["intro_zh"] != repaired["intro_zh"] || stats.Completed != 1 || stats.Repaired != 1 || len(script.calls) != 3 {
		t.Fatalf("review: %v %v %v", assets, stats, err)
	}
}

func TestShortResponseRejectsNextSentence(t *testing.T) {
	row := map[string]any{"id": 3, "source_text": "Okay?", ai.TranslationContextKey: map[string]string{"after": "The next sentence."}, "start_ms": 100, "end_ms": 600}
	complete := func(messages []ai.Message, mode bool) (string, error) {
		if !strings.Contains(messages[1].Content.(string), "The next sentence.") {
			if strings.Contains(messages[1].Content.(string), "Earlier context") {
				t.Fatal("retry leaked preceding context")
			}
			return `{"translations":[{"id":3,"text":"好嗎？"}]}`, nil
		}
		return `{"translations":[{"id":3,"text":"現在你可以在這個介面設定全新的工作階段"}]}`, nil
	}
	if got, err := ai.TranslateCueBatchOnce(complete, []map[string]any{row}, nil, "Earlier context", false); err == nil || len(got) > 0 {
		t.Fatalf("spill accepted %v", got)
	}
	preview, err := ai.TranslateCueBatch(complete, []map[string]any{row}, nil, "Earlier context")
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
	got, err := ai.TranslateCueBatchOnce(complete, []map[string]any{row}, nil, "Earlier context", true)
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

func TestLongReviewRechecksEachSourceChunk(t *testing.T) {
	rows := repairSegments()
	for _, row := range rows {
		row["source_text"] = row["source_text"].(string) + strings.Repeat("!", ai.TranscriptBudget/2)
	}
	point := func(text string) repairReply { return repairReplyOf(t, map[string]any{"points": []string{text}}) }
	draft := repairReplyOf(t, repairFields(nil))
	script := &repairScript{replies: []repairReply{point("one"), point("two"), draft, point("fixed A"), point("fixed B"), draft, point("final A"), point("final B"), draft}}
	assets, err := ai.GenerateReviewedAssets(script.complete, rows, nil, "章節", 2)
	if err != nil || len(assets) != 6 || len(script.calls) != 9 {
		t.Fatalf("calls=%d: %v", len(script.calls), err)
	}
	for i, pair := range map[int][]string{3: {"hello", "one", "An intro."}, 4: {"world", "two"}, 5: {"章節", "fixed A", "fixed B", "hello", "world"}, 6: {"hello", "fixed A"}, 7: {"world", "fixed B", "An intro."}, 8: {"章節", "final A", "final B", "hello", "world"}} {
		repairExpectContains(t, "review evidence", script.calls[i].messages[1].Content.(string), pair...)
	}
	script = &repairScript{replies: script.replies[:4]}
	if assets, err := ai.GenerateReviewedAssets(script.complete, rows, nil, "", 1); err == nil || assets["summary_zh"] != "摘要。" {
		t.Fatalf("lost previous version: %v %v", assets, err)
	}
}

func TestShortReviewCanRemoveMisplacedClause(t *testing.T) {
	input := []map[string]any{{"id": 7, "source_text": "Agreed.", ai.TranslationContextKey: map[string]string{"after": "Turn it off."}}}
	draft := []map[string]any{{"id": 7, "text": "我同意關閉該功能"}}
	reply := func(text string) ai.CompleteFunc {
		return func([]ai.Message, bool) (string, error) {
			return `{"translations":[{"id":7,"text":"` + text + `"}]}`, nil
		}
	}
	got, err := ai.ReviewTranslations(reply("同意"), input, draft, nil, 1)
	if err != nil || len(got) != 1 || got[0]["text"] != "同意" {
		t.Fatal(got, err)
	}
	type example struct{ source, prior, next string }
	review := func(tc example) ([]map[string]any, error) {
		input[0]["source_text"] = tc.source
		draft[0]["text"] = tc.prior
		return ai.ReviewTranslations(reply(tc.next), input, draft, nil, 1)
	}
	for _, tc := range []example{
		{"This does not require confirmation.", "這不需要確認。", "此操作無須確認"},
		{"He does not drink tea, he drinks coffee.", "他不喝茶，他喝咖啡。", "他喝咖啡，他不喝茶"},
		{"Not bad.", "不錯。", "挺好的"},
		{"When the light is on, the door cannot open.", "燈亮時，門打不開。", "門打不開，只要燈亮著"},
	} {
		if got, err := review(tc); err != nil || got[0]["text"] != tc.next {
			t.Fatalf("rejected %q for %q: %v %v", tc.next, tc.source, got, err)
		}
	}
	for _, tc := range []example{
		{"It cannot be deleted and cannot be shared.", "不能刪除這份文件，也不能分享。", "不能刪除或分享這份文件"},
		{"It cannot be deleted and cannot be shared with anyone.", "不能刪除，也不能分享給任何人。", "不能刪除或分享給任何人"},
		{"Public files cannot be deleted, and unpublished files cannot be shared.", "不能刪除公開文件，也不能分享未公開文件。", "不能刪除或分享未公開文件"},
		{"You cannot delete this file and cannot share this file with anyone.", "不能刪除這份文件，也不能分享這份文件給任何人。", "不能刪除或分享這份文件給任何人"},
		{"This does not require confirmation.", "這不需要確認。", "這需要確認。"},
		{"It cannot be deleted and cannot be shared with anyone.", "不能刪除這份文件，也不能分享給任何人。", "不能刪除或分享給外部人員"},
		{"Do not delete; do not share.", "別刪除；別分享。", "別刪除；可以分享。"},
		{"He does not drink tea, he drinks coffee.", "他不喝茶，他喝咖啡。", "他喝茶，他不喝咖啡。"},
		{"It cannot be deleted and cannot be shared.", "不能刪除，也不能分享。", "不能刪除，可以分享。"},
		{"It is not safe and not cheap.", "它不安全，也不便宜。", "不能算便宜，但很安全。"},
		{"It is not safe and not cheap.", "它不安全，也不便宜。", "它很安全但不便宜。"},
		{"It is not safe and not cheap.", "它不安全，也不便宜。", "它很安全，也不便宜。"},
		{"The door cannot open when the light is on.", "燈亮時，門打不開。", "燈還沒亮時，門能打開。"},
		{"The door cannot open.", "門打不開", "門能打開"},
		{"Do not open.", "請勿開啟", "開"},
		{"Do not open.", "請勿開啟", "打開"},
		{"Do not open.", "請勿開啟", "不久後開啟"},
		{"Don't go.", "不要走。", "不妨走。"},
		{"Don't turn it off.", "別把它關掉", "把它關掉"},
	} {
		if got, err := review(tc); err != nil || len(got) != 1 || got[0]["text"] != tc.prior {
			t.Fatalf("expected retained draft for %q → %q: %v %v", tc.source, tc.next, got, err)
		}
	}
	for _, tc := range []example{
		{"Agreed.", "我同意關閉該功能", "好嗎？"},
		{"Agreed.", "我同意現在就關閉那項功能", "同意？"},
		{"Agreed.", "我同意現在就關閉那項功能", "當然"},
	} {
		if _, err := review(tc); err == nil {
			t.Fatalf("accepted mismatched reply %q for %q", tc.next, tc.source)
		}
	}
}

func TestAmbiguousNegationKeepsOnlyAffectedCue(t *testing.T) {
	input := []map[string]any{
		{"id": 7, "source_text": "You cannot delete this file and cannot share this file with anyone.", ai.TranslationContextKey: map[string]string{"before": "Earlier.", "after": "Start here."}},
		{"id": 8, "source_text": "Start here.", ai.TranslationContextKey: map[string]string{}},
	}
	draft := []map[string]any{
		{"id": 7, "text": "不能刪除這份文件，也不能分享這份文件給任何人。", "cues": []any{map[string]any{"start_ms": 100, "end_ms": 2000}}},
		{"id": 8, "text": "在這開始"},
	}
	calls := 0
	complete := func(messages []ai.Message, _ bool) (string, error) {
		calls++
		if calls == 1 {
			repairExpectContains(t, "review context", messages[1].Content.(string), "Earlier.", "Start here.")
		}
		if calls == 2 {
			body := messages[1].Content.(string)
			repairExpectContains(t, "targeted repair", body, "You cannot delete", "不能刪除這份文件")
			if strings.Contains(body, "Start here.") || strings.Contains(body, "Earlier.") || !strings.Contains(messages[0].Content.(string), "各動作的否定詞") {
				t.Fatal("expected targeted repair")
			}
			return `{"translations":[{"id":7,"text":"不能刪除或分享這份文件給任何人。"}]}`, nil
		}
		return `{"translations":[{"id":7,"text":"不能刪除或分享這份文件給任何人。"},{"id":8,"text":"從這裡開始"}]}`, nil
	}
	got, err := ai.ReviewTranslations(complete, input, draft, nil, 1)
	if err != nil || calls != 2 || len(got) != 2 || got[0]["text"] != draft[0]["text"] || !reflect.DeepEqual(got[0]["cues"], draft[0]["cues"]) || got[1]["text"] != "從這裡開始" {
		t.Fatal(got, err)
	}
}

func TestReviewRepairsCompressedRestrictions(t *testing.T) {
	input := []map[string]any{{"id": 7, "source_text": "This file cannot be deleted and cannot be shared.", ai.TranslationContextKey: map[string]string{}}}
	draft := []map[string]any{{"id": 7, "text": "這份文件不能刪除，也不能分享給外部人員。"}}
	script := &repairScript{replies: []repairReply{
		repairReplyOf(t, map[string]any{"translations": []any{map[string]any{"id": 7, "text": "這份文件不能刪除或分享。"}}}),
		repairReplyOf(t, map[string]any{"translations": []any{map[string]any{"id": 7, "text": "這份文件不能刪除，也不能分享。"}}}),
	}}
	got, err := ai.ReviewTranslations(script.complete, input, draft, nil, 1)
	if err != nil || len(script.calls) != 2 || got[0]["text"] != "這份文件不能刪除，也不能分享" {
		t.Fatal(got, err)
	}
}

func TestReadingRepairFailureRetainsVerifiedFields(t *testing.T) {
	newIntro := "另一份已完成的簡介。"
	review := repairFields(map[string]any{"intro_zh": newIntro})
	delete(review, "summary_full_original")
	script := &repairScript{replies: []repairReply{
		repairReplyOf(t, repairFields(nil)), repairReplyOf(t, review), {body: "{}"},
	}}
	assets, err := ai.GenerateReviewedAssets(script.complete, repairSegments(), nil, "", 1)
	if err == nil || len(assets) != 6 || assets["summary_full_original"] != repairValidOriginal || assets["intro_zh"] != newIntro || len(script.calls) != 3 {
		t.Fatalf("failed field recovery: %v %v", assets, err)
	}
}

func TestTimedReviewKeepsWordRanges(t *testing.T) {
	input := []map[string]any{{"id": 1, "source_text": "本を読む", "start_ms": 0, "end_ms": 2200,
		"word_timings": []any{map[string]any{"text": "本を", "start_ms": 0}, map[string]any{"text": "読む", "start_ms": 950}}}}
	replies := []string{
		`{"translations":[{"id":1,"text":"看書","fragments":[{"word_start":0,"word_end":0,"text":"書"},{"word_start":1,"word_end":1,"text":"看"}]}]}`,
		`{"translations":[{"id":1,"text":"讀書"}]}`,
		`{"translations":[{"id":1,"text":"讀書","fragments":[{"word_start":0,"word_end":0,"text":"書"},{"word_start":1,"word_end":1,"text":"閱讀"}]}]}`,
	}
	calls := 0
	complete := func(messages []ai.Message, _ bool) (string, error) {
		if !strings.Contains(messages[1].Content.(string), "word_start") || calls >= len(replies) {
			t.Fatalf("call %d omitted timed prompt", calls)
		}
		calls++
		return replies[calls-1], nil
	}
	draft, err := ai.TranslateCueBatchOnce(complete, input, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	var stats ai.ReviewStats
	result, err := ai.ReviewTranslationBatch(complete, input, draft, nil, 1, &stats)
	if err != nil || stats.Checked != 1 || stats.Repaired != 1 || calls != 3 {
		t.Fatalf("review %v %v calls=%d", err, stats, calls)
	}
	cues := result[0]["cues"].([]any)
	if len(cues) != 2 || cues[1].(map[string]any)["start_ms"] != 950 || cues[1].(map[string]any)["text"] != "閱讀" {
		t.Fatalf("timed cues %v", cues)
	}
}

func TestPartialReadingRepairKeepsEveryVerifiedField(t *testing.T) {
	first := repairFields(nil)
	review := repairFields(map[string]any{"summary_original": "Checked conclusion."})
	delete(review, "intro_zh")
	delete(review, "summary_zh")
	fixed := map[string]any{"intro_zh": "已補好的簡介。"}
	script := &repairScript{replies: []repairReply{repairReplyOf(t, first), repairReplyOf(t, review), repairReplyOf(t, fixed)}}
	var stats ai.ReadingStats
	got, err := ai.GenerateReadingWithStats(script.complete, repairSegments(), nil, "", 1, &stats)
	if err == nil || len(got) != 6 || got["summary_original"] != review["summary_original"] || got["intro_zh"] != fixed["intro_zh"] || got["summary_zh"] != first["summary_zh"] || stats.Flagged != 2 || stats.Repaired != 1 || stats.Reason == "" || len(script.calls) != 3 {
		t.Fatal(err, got, stats, len(script.calls))
	}
}

func TestReadingSecondRoundAfterFirstReviewFails(t *testing.T) {
	first := repairReplyOf(t, repairFields(nil))
	finish := repairReplyOf(t, repairFields(map[string]any{"summary_zh": "第二輪核對完成。"}))
	for _, failed := range []repairReply{{err: errors.New("private failure")}, {body: "malformed"}} {
		script := &repairScript{replies: []repairReply{first, failed, finish}}
		var stats ai.ReadingStats
		result, err := ai.GenerateReadingWithStats(script.complete, repairSegments(), nil, "", 2, &stats)
		if err == nil || len(script.calls) != 3 || stats.Completed != 1 || result["summary_zh"] != "第二輪核對完成。" || stats.Reason == "" || strings.Contains(stats.Reason, "private") {
			t.Fatal(err, stats, len(script.calls))
		}
	}
}
