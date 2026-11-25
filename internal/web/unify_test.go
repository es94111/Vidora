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
