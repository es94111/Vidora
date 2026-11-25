package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
)

// unifyStub is a fake chat service for the two-phase consistency pass. It
// answers the mining request with canned terms and the fix request by mapping
// each item's current text to a corrected text.
type unifyStub struct {
	mu      sync.Mutex
	mined   string
	fixes   map[string]string
	prompts []string
}

func newUnifyStub(t *testing.T, mined string, fixes map[string]string) *httptest.Server {
	t.Helper()
	stub := &unifyStub{mined: mined, fixes: fixes}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &request)
		prompt := ""
		if len(request.Messages) > 0 {
			prompt = request.Messages[len(request.Messages)-1].Content
		}
		stub.mu.Lock()
		stub.prompts = append(stub.prompts, prompt)
		reply := `{"terms":[]}`
		if items := unifyStubItems(prompt, "待修正片段：\n"); items != nil {
			entries := []map[string]any{}
			for _, item := range items {
				current := textValue(item["text"])
				if corrected, ok := stub.fixes[current]; ok {
					entries = append(entries, map[string]any{"id": item["id"], "text": corrected})
				}
			}
			encoded, _ := json.Marshal(map[string]any{"fixes": entries})
			reply = string(encoded)
		} else if stub.mined != "" {
			reply = stub.mined
		}
		stub.mu.Unlock()
		answer, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": reply}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	}))
	t.Cleanup(server.Close)
	return server
}

func unifyStubItems(prompt, marker string) []map[string]any {
	index := strings.LastIndex(prompt, marker)
	if index < 0 {
		return nil
	}
	items := []map[string]any{}
	if err := json.Unmarshal([]byte(prompt[index+len(marker):]), &items); err != nil {
		return nil
	}
	return items
}

func translatedRows(rows ...map[string]any) []map[string]any {
	return rows
}

func TestUnifyTermsJobRewritesInconsistentRenderings(t *testing.T) {
	chat := newUnifyStub(t, "", map[string]string{"另一次測試的執行": "另一次基準測試的執行"})
	fixture := newTranslateJobFixture(t, translatedRows(
		map[string]any{"id": 1, "start_ms": 0, "end_ms": 1000,
			"source_text": "The benchmark result", "translated_text": "基準測試的結果"},
		map[string]any{"id": 2, "start_ms": 1000, "end_ms": 2000,
			"source_text": "Another benchmark run", "translated_text": "另一次測試的執行"},
		map[string]any{"id": 3, "start_ms": 2000, "end_ms": 3000,
			"source_text": "Stable wording here", "translated_text": "這裡的措辭穩定"},
	))
	fixture.useChat(chat)
	finished, logs := fixture.run("unify_terms", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	translations := fixture.translations()
	if translations["Another benchmark run"] != "另一次基準測試的執行" {
		t.Fatalf("fixed cue = %q", translations["Another benchmark run"])
	}
	if translations["The benchmark result"] != "基準測試的結果" ||
		translations["Stable wording here"] != "這裡的措辭穩定" {
		t.Fatalf("unchanged cues were rewritten: %v", translations)
	}
	if !containsMessage(logs, "已統一 1 段譯文的譯法") {
		t.Fatalf("missing summary in logs: %v", logs)
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	if numberOf(checkpoint["unified_count"]) != 1 {
		t.Fatalf("checkpoint = %v", checkpoint)
	}
}

func TestUnifyTermsJobKeepsConsistentVideoUntouched(t *testing.T) {
	chat := newUnifyStub(t, `{"terms":[]}`, nil)
	fixture := newTranslateJobFixture(t, translatedRows(
		map[string]any{"id": 1, "start_ms": 0, "end_ms": 1000,
			"source_text": "One benchmark", "translated_text": "一次基準測試"},
		map[string]any{"id": 2, "start_ms": 1000, "end_ms": 2000,
			"source_text": "Two benchmarks", "translated_text": "兩次基準測試"},
	))
	fixture.useChat(chat)
	finished, logs := fixture.run("unify_terms", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	if !containsMessage(logs, "譯法已一致，沒有需要修正的段落。") {
		t.Fatalf("missing consistency summary in logs: %v", logs)
	}
	translations := fixture.translations()
	if translations["One benchmark"] != "一次基準測試" || translations["Two benchmarks"] != "兩次基準測試" {
		t.Fatalf("consistent cues changed: %v", translations)
	}
}

func TestUnifyTermsJobRewritesGroupedCueAsOneUnit(t *testing.T) {
	chat := newUnifyStub(t, "", map[string]string{"舊的整合譯文": "統一後的整合譯文"})
	fixture := newTranslateJobFixture(t, translatedRows(
		map[string]any{"id": 1, "start_ms": 0, "end_ms": 1500,
			"source_text": "First half,", "translated_text": "舊的整合譯文"},
		map[string]any{"id": 2, "start_ms": 1500, "end_ms": 2500,
			"source_text": "second half.", "translated_text": ""},
		map[string]any{"id": 3, "start_ms": 2500, "end_ms": 3500,
			"source_text": "Trailing part.", "translated_text": ""},
	))
	// One grouped cue covering all three members, the layout the grouped
	// translation write produces.
	start, end := int64(0), int64(3500)
	_, err := fixture.server.store.ReplaceSegments(context.Background(), fixture.videoID, translatedRows(
		map[string]any{"id": 1, "start_ms": 0, "end_ms": 1500,
			"source_text": "First half,", "translated_text": "舊的整合譯文"},
		map[string]any{"id": 2, "start_ms": 1500, "end_ms": 2500,
			"source_text": "second half.", "translated_text": ""},
		map[string]any{"id": 3, "start_ms": 2500, "end_ms": 3500,
			"source_text": "Trailing part.", "translated_text": ""},
	), &fixture.owner, []store.TranslationCueInput{{
		StartMs: &start, EndMs: &end, Text: "舊的整合譯文",
		SourceSegmentIDs: []string{"1", "2", "3"},
	}})
	if err != nil {
		t.Fatalf("replace with grouped cue: %v", err)
	}
	fixture.useChat(chat)
	finished, logs := fixture.run("unify_terms", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	segments, err := fixture.server.store.ListSegments(context.Background(), fixture.videoID, &fixture.owner)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	if textValue(segments[0]["translated_text"]) != "統一後的整合譯文" ||
		textValue(segments[1]["translated_text"]) != "" || textValue(segments[2]["translated_text"]) != "" {
		t.Fatalf("group member texts = %v", segments)
	}
	cues, err := fixture.server.store.ListTranslationCues(context.Background(), fixture.videoID, &fixture.owner)
	if err != nil {
		t.Fatalf("list cues: %v", err)
	}
	if len(cues) != 1 || textValue(cues[0]["text"]) != "統一後的整合譯文" {
		t.Fatalf("cues = %v", cues)
	}
	ids, _ := cues[0]["source_segment_ids"].([]any)
	if len(ids) != 3 {
		t.Fatalf("cue covers %v, want all three members", ids)
	}
}

// A translation job (the 轉錄流程's translate step included) ends with the
// automatic consistency pass, and every request — translation and pass alike —
// carries the account glossary.
func TestTranslateJobAutoUnifiesWithGlossary(t *testing.T) {
	stub, chat := newTranslationStub(t)
	stub.answers = map[string]string{
		"Run a benchmark":   "跑一個測試",
		"Another benchmark": "另一個基準",
	}
	stub.mined = `{"terms":[{"source":"benchmark","variants":["測試","基準"],"unified":"基準"}]}`
	stub.renderings = `{"renderings":[{"source":"benchmark","rendering":"測試"},` +
		`{"source":"benchmark","rendering":"基準"}]}`
	stub.fixes = map[string]string{"跑一個測試": "跑一個基準"}
	fixture := newTranslateJobFixture(t, plainSegments("Run a benchmark", "Another benchmark"))
	fixture.useChat(chat)
	if _, err := fixture.server.store.SaveLexicon(context.Background(), fixture.owner, []any{
		map[string]any{"source": "benchmark", "target": "基準"},
		map[string]any{"source": "GPT", "target": "GPT"},
	}, nil); err != nil {
		t.Fatalf("save lexicon: %v", err)
	}
	finished, logs := fixture.run("translate", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	translations := fixture.translations()
	if translations["Run a benchmark"] != "跑一個基準" || translations["Another benchmark"] != "另一個基準" {
		t.Fatalf("translations = %v, want the drifted renderings unified", translations)
	}
	if !containsMessage(logs, "已統一 1 段譯文的譯法") {
		t.Fatalf("missing unify summary in logs: %v", logs)
	}
	stub.mu.Lock()
	prompts := append([]string{}, stub.prompts...)
	stub.mu.Unlock()
	sawGlossary := false
	for _, prompt := range prompts {
		if strings.Contains(prompt, "術語表：\n- benchmark → 基準\n以下術語保留原文拼法，不要翻譯：GPT\n") {
			sawGlossary = true
		}
	}
	if !sawGlossary {
		t.Fatal("no request carried the account glossary")
	}
}

// 補翻缺漏 promises to keep every existing translation, so the automatic pass
// is skipped for the fill scope.
func TestTranslateFillScopeKeepsExistingTranslationsUntouched(t *testing.T) {
	stub, chat := newTranslationStub(t)
	stub.answers = map[string]string{"missing cue": "補上的譯文"}
	stub.fixes = map[string]string{"既有譯文": "被改掉的譯文"}
	fixture := newTranslateJobFixture(t, []map[string]any{
		{"id": 1, "start_ms": 0, "end_ms": 1000,
			"source_text": "existing cue", "translated_text": "既有譯文"},
		{"id": 2, "start_ms": 1000, "end_ms": 2000,
			"source_text": "missing cue", "translated_text": ""},
	})
	fixture.useChat(chat)
	finished, logs := fixture.run("translate", map[string]any{"scope": translateScopeMissing}, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	translations := fixture.translations()
	if translations["existing cue"] != "既有譯文" || translations["missing cue"] != "補上的譯文" {
		t.Fatalf("translations = %v", translations)
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	if checkpoint["unify_skipped"] != "fill_scope" {
		t.Fatalf("checkpoint = %v, want the pass skipped for the fill scope", checkpoint)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	for _, prompt := range stub.prompts {
		if strings.Contains(prompt, "待檢查片段：\n") {
			t.Fatalf("the fill scope must not run the consistency pass:\n%s", prompt)
		}
	}
}

// The automatic pass is polish: its failure warns and lets the translation job
// complete, while the standalone unify_terms job fails loudly.
func TestAutoUnifyFailureWarnsWhileStandaloneFails(t *testing.T) {
	stub, chat := newTranslationStub(t)
	stub.breakUnify = true
	stub.answers = map[string]string{"one": "一個"}
	fixture := newTranslateJobFixture(t, plainSegments("one"))
	fixture.useChat(chat)
	finished, logs := fixture.run("translate", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	if fixture.translations()["one"] != "一個" {
		t.Fatalf("translations = %v, want the translation retained", fixture.translations())
	}
	if !containsMessage(logs, "自動統一譯法未完成") {
		t.Fatalf("missing soft-failure warning: %v", logs)
	}

	standalone := newTranslateJobFixture(t, translatedRows(
		map[string]any{"id": 1, "start_ms": 0, "end_ms": 1000,
			"source_text": "one", "translated_text": "一個"},
	))
	standalone.useChat(chat)
	finished, _ = standalone.run("unify_terms", nil, standalone.server.runVideoJob)
	if textValue(finished["status"]) != "failed" {
		t.Fatalf("standalone job = %v, want failed", finished)
	}
}

// A transcription whose translate step was skipped (no chat AI) has nothing
// to unify: the step skips cleanly instead of warning about a retry.
func TestUnifyStepSkipsWhenTranslationWasSkipped(t *testing.T) {
	fixture := newTranslateJobFixture(t, translatedRows(
		map[string]any{"id": 1, "start_ms": 0, "end_ms": 1000,
			"source_text": "one", "translated_text": "一個"},
	))
	finished, logs := fixture.run("transcribe", nil, func(ctx context.Context, job *jobs.Context) error {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{
			"translate": true, "translate_skipped": "no_chat_provider",
		}); err != nil {
			return err
		}
		return fixture.server.jobStepUnifyTerms(ctx, job)
	})
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	if checkpoint["unify_skipped"] != "no_chat_provider" {
		t.Fatalf("checkpoint = %v", checkpoint)
	}
	if containsMessage(logs, "自動統一譯法未完成") {
		t.Fatalf("false-alarm warning: %v", logs)
	}
}

// A word-aligned fragment cue keeps its source word ranges: the rewritten text
// can no longer split at the old cuts, but the word correspondence survives
// on the replacement cue (README: 保留來源片段與字詞範圍的對應).
func TestUnifyTermsKeepsWordRangesOnReplacedCue(t *testing.T) {
	chat := newUnifyStub(t, "", map[string]string{"舊的片段譯文": "統一後的片段譯文"})
	rows := translatedRows(
		map[string]any{"id": 1, "start_ms": 0, "end_ms": 2000,
			"source_text": "two words here", "translated_text": "舊的片段譯文"},
	)
	fixture := newTranslateJobFixture(t, rows)
	startA, endA := int64(0), int64(1000)
	startB, endB := int64(1000), int64(2000)
	_, err := fixture.server.store.ReplaceSegments(context.Background(), fixture.videoID,
		translatedRows(rows[0]), &fixture.owner, []store.TranslationCueInput{
			{StartMs: &startA, EndMs: &endA, Text: "舊的",
				SourceSegmentIDs: []string{"1"},
				SourceWordRanges: []any{map[string]any{"segment_id": "1", "word_start": 0, "word_end": 0}}},
			{StartMs: &startB, EndMs: &endB, Text: "片段譯文",
				SourceSegmentIDs: []string{"1"},
				SourceWordRanges: []any{map[string]any{"segment_id": "1", "word_start": 1, "word_end": 2}}},
		})
	if err != nil {
		t.Fatalf("replace with fragment cues: %v", err)
	}
	fixture.useChat(chat)
	finished, logs := fixture.run("unify_terms", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	cues, err := fixture.server.store.ListTranslationCues(context.Background(), fixture.videoID, &fixture.owner)
	if err != nil {
		t.Fatalf("list cues: %v", err)
	}
	if len(cues) != 1 || textValue(cues[0]["text"]) != "統一後的片段譯文" {
		t.Fatalf("cues = %v", cues)
	}
	ranges, _ := cues[0]["source_word_ranges"].([]any)
	if len(ranges) != 2 {
		t.Fatalf("source_word_ranges = %v, want both fragment ranges kept in order", ranges)
	}
	first, _ := ranges[0].(map[string]any)
	second, _ := ranges[1].(map[string]any)
	if numberOf(first["word_start"]) != 0 || numberOf(first["word_end"]) != 0 ||
		numberOf(second["word_start"]) != 1 || numberOf(second["word_end"]) != 2 {
		t.Fatalf("ranges = %v, want word ranges of [0 0] then [1 2]", ranges)
	}
}

// A merged word-aligned cue (MergeTranslationCues layout) is ONE unit: its
// text is rewritten once, its concatenated word ranges ride along, and every
// member segment mirrors the new text like refreshSegmentTranslationText.
func TestUnifyTermsRewritesMergedCueAsOneUnit(t *testing.T) {
	chat := newUnifyStub(t, "", map[string]string{"合併的舊譯文": "統一後的合併譯文"})
	rows := translatedRows(
		map[string]any{"id": 1, "start_ms": 0, "end_ms": 1000,
			"source_text": "first half", "translated_text": "合併的舊譯文"},
		map[string]any{"id": 2, "start_ms": 1000, "end_ms": 2000,
			"source_text": "second half", "translated_text": "合併的舊譯文"},
	)
	fixture := newTranslateJobFixture(t, rows)
	start, end := int64(0), int64(2000)
	_, err := fixture.server.store.ReplaceSegments(context.Background(), fixture.videoID,
		translatedRows(rows[0], rows[1]), &fixture.owner, []store.TranslationCueInput{{
			StartMs: &start, EndMs: &end, Text: "合併的舊譯文",
			SourceSegmentIDs: []string{"1", "2"},
			SourceWordRanges: []any{
				map[string]any{"segment_id": "1", "word_start": 0, "word_end": 1},
				map[string]any{"segment_id": "2", "word_start": 0, "word_end": 1},
			},
		}})
	if err != nil {
		t.Fatalf("replace with merged cue: %v", err)
	}
	fixture.useChat(chat)
	finished, logs := fixture.run("unify_terms", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	if logs != nil && containsMessage(logs, "已統一 2 段") {
		t.Fatalf("the merged cue must be one unit, not one per member: %v", logs)
	}
	cues, err := fixture.server.store.ListTranslationCues(context.Background(), fixture.videoID, &fixture.owner)
	if err != nil {
		t.Fatalf("list cues: %v", err)
	}
	if len(cues) != 1 || textValue(cues[0]["text"]) != "統一後的合併譯文" {
		t.Fatalf("cues = %v", cues)
	}
	ids, _ := cues[0]["source_segment_ids"].([]any)
	ranges, _ := cues[0]["source_word_ranges"].([]any)
	if len(ids) != 2 || len(ranges) != 2 {
		t.Fatalf("merged shape lost: ids=%v ranges=%v", ids, ranges)
	}
	segments, err := fixture.server.store.ListSegments(context.Background(), fixture.videoID, &fixture.owner)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	for _, segment := range segments {
		if textValue(segment["translated_text"]) != "統一後的合併譯文" {
			t.Fatalf("member texts = %v, want every member to mirror the merged text", segments)
		}
	}
	if !containsMessage(logs, "已統一 1 段譯文的譯法") {
		t.Fatalf("missing summary: %v", logs)
	}
}
