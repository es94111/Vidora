package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
)

// wordingStub answers the request for the wording of the video and translates
// every row by the table, or by the row itself.
type wordingStub struct {
	mu      sync.Mutex
	wording string
	answers map[string]string
	asked   int
	prompts []string // requests for a translation
	others  []string // and all others
	down    bool
	onRows  func() // before a translation is answered
}

func newWordingStub(t *testing.T, wording string, answers map[string]string) (*wordingStub, *httptest.Server) {
	t.Helper()
	stub := &wordingStub{wording: wording, answers: answers}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct{ Messages []struct{ Content string } }
		_ = json.Unmarshal(body, &request)
		prompt := request.Messages[len(request.Messages)-1].Content
		if stub.onRows != nil && strings.Contains(prompt, "待翻譯片段：\n") {
			stub.onRows()
		}
		stub.mu.Lock()
		defer stub.mu.Unlock()
		if stub.down {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		reply := `{"renderings":[],"terms":[],"fixes":[]}`
		if strings.Contains(prompt, "候選詞：\n") {
			stub.asked++
			reply = stub.wording
		} else if _, payload, found := strings.Cut(prompt, "待翻譯片段：\n"); found {
			stub.prompts = append(stub.prompts, prompt)
			var items []map[string]any
			_ = json.Unmarshal([]byte(payload), &items)
			var parts []string
			for _, item := range items {
				text := stub.answers[textValue(item["text"])]
				if text == "" || len(items) > 1 && stub.answers["batch:"+textValue(item["text"])] != "" {
					text = stub.answers["batch:"+textValue(item["text"])]
				}
				if text == "" {
					text = fmt.Sprintf("第 %v 句", item["id"])
				}
				parts = append(parts, fmt.Sprintf(`{"id":%v,"text":%q}`, item["id"], text))
			}
			reply = `{"translations":[` + strings.Join(parts, ",") + `]}`
		} else {
			stub.others = append(stub.others, prompt)
		}
		answer, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	}))
	t.Cleanup(server.Close)
	return stub, server
}

func genieRows() []map[string]any {
	var rows []map[string]any
	for i, text := range []string{"The genie grants a wish.", "We went home.", "Ask the genie again.", "GenAI is a word.", "Genies are not GenAI."} {
		rows = append(rows, englishSource(i+1, i*40_000, i*40_000+3000, text))
	}
	return rows
}

func TestJobDecidesTheWordingOnce(t *testing.T) {
	stub, chat := newWordingStub(t, `{"terms":[{"source":"genie","means":"AI 助理","kind":"比喻","target":"精靈"}]}`, nil)
	fixture := newTranslateJobFixture(t, genieRows())
	fixture.useChat(chat)
	finished, logs := fixture.run("translate", nil, func(ctx context.Context, job *jobs.Context) error {
		provider, err := fixture.server.chatProvider(ctx)
		if err != nil {
			return err
		}
		segments, err := fixture.server.store.ListSegments(ctx, fixture.videoID, &fixture.owner)
		if err != nil {
			return err
		}
		for range 2 { // the batches and, later, the fill pass or a resumed job
			terms, err := fixture.server.videoTerms(ctx, job, provider, segments)
			if err != nil {
				return err
			}
			if last := terms[len(terms)-1]; last != (ai.GlossaryTerm{Source: "genie", Target: "精靈", Kind: "比喻"}) {
				return fmt.Errorf("terms = %v", terms)
			}
		}
		return nil
	})
	if textValue(finished["status"]) != "completed" || stub.asked != 1 {
		t.Fatalf("%d requests, job: %v", stub.asked, finished["error"])
	}
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	if saved := ai.WordingTerms(checkpoint[wordingCheckpoint]); len(saved) != 1 || saved[0].Target != "精靈" {
		t.Fatalf("checkpoint = %v", checkpoint)
	}
	if log := strings.Join(logs, " "); strings.Contains(log, "精靈") || strings.Contains(log, "genie") || !strings.Contains(log, "1 個關鍵詞") {
		t.Fatalf("the log must only say how many words were fixed: %v", logs)
	}
}

func TestWordingFailureDoesNotStopTheJob(t *testing.T) {
	stub, chat := newWordingStub(t, "private reply", nil)
	fixture := newTranslateJobFixture(t, genieRows())
	fixture.useChat(chat)
	finished, logs := fixture.run("translate", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" || stub.asked != 1 || !containsMessage(logs, "未能先決定全片用詞") {
		t.Fatalf("%d requests, job: %v (%v)", stub.asked, finished["error"], logs)
	}
}

// Rows on both sides of a batch boundary meet for the first time when the
// whole translation is checked.
func TestRepeatAcrossBatchesIsRepaired(t *testing.T) {
	const spill, home = "She destroyed it at last.", "So he huffed his way home that night."
	answers := map[string]string{home: "他那天晚上氣沖沖地回家", "batch:" + spill: "她終於毀掉它，他那天晚上氣沖沖地回家", spill: "她終於毀掉它"}
	rows := []map[string]any{}
	for i := range transcriptBatchSize - 1 {
		rows = append(rows, englishSource(i+1, i*4000, i*4000+2000, fmt.Sprintf("Sentence %c.", 'A'+i)))
	}
	at := len(rows) * 4000
	rows = append(rows, englishSource(len(rows)+1, at, at+2000, spill), englishSource(len(rows)+2, at+4000, at+7000, home))
	_, chat := newWordingStub(t, `{"terms":[]}`, answers)
	fixture := newTranslateJobFixture(t, rows)
	fixture.useChat(chat)
	finished, logs := fixture.run("translate", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" {
		t.Fatalf("job: %v (%v)", finished["error"], logs)
	}
	if got := fixture.translations(); got[spill] != answers[spill] || got[home] != answers[home] || !containsMessage(logs, "單獨重譯") {
		t.Fatalf("translations = %q, %q (%v)", got[spill], got[home], logs)
	}
}

func TestWholeTrackCheckLeavesHandEditsAlone(t *testing.T) {
	const spill, home = "She destroyed it at last.", "So he huffed his way home that night."
	stub, chat := newWordingStub(t, `{"terms":[]}`, map[string]string{spill: "她終於毀掉它"})
	fixture := newTranslateJobFixture(t, []map[string]any{
		{"start_ms": 0, "end_ms": 2000, "source_text": spill, "translated_text": "她終於毀掉它，他那天晚上氣沖沖地回家"},
		{"start_ms": 2000, "end_ms": 4000, "source_text": home, "translated_text": "他那天晚上氣沖沖地回家"},
	})
	fixture.useChat(chat)
	finished, _ := fixture.run("translate", nil, func(ctx context.Context, job *jobs.Context) error {
		if _, err := job.SaveCheckpoint(ctx, map[string]any{"translate": true, "subtitle_revision": 0}); err != nil {
			return err
		}
		return fixture.server.jobStepUnifyTerms(ctx, job)
	})
	if textValue(finished["status"]) != "completed" || len(stub.prompts) != 0 || !strings.Contains(fixture.translations()[spill], "回家") {
		t.Fatalf("job: %v, %d requests, %v", finished["error"], len(stub.prompts), fixture.translations())
	}
}

func TestDraftRepairStopsWithTheJob(t *testing.T) {
	rows := []map[string]any{
		{"id": 1, "source_text": "She destroyed it at last.", ai.TranslationContextKey: map[string]string{}},
		{"id": 2, "source_text": "So he huffed his way home that night.", ai.TranslationContextKey: map[string]string{}},
	}
	drafts := []map[string]any{{"id": 1, "text": "她終於毀掉它，他那天晚上氣沖沖地回家"}, {"id": 2, "text": "他那天晚上氣沖沖地回家"}}
	for _, tc := range []struct{ failure, want error }{{jobs.ErrCancelled, jobs.ErrCancelled}, {errors.New("service down"), nil}} {
		got, err := repairDrafts(context.Background(), func([]ai.Message, bool) (string, error) { return "", tc.failure }, rows, drafts, nil, 4)
		if !errors.Is(err, tc.want) || tc.want == nil && (err != nil || len(got) != 2 || got[0]["text"] != drafts[0]["text"]) {
			t.Errorf("%v: %v, %v", tc.failure, got, err)
		}
	}
}

// The inline editor works while a job runs. A line that a person saves then
// belongs to that person, whatever the checks at the end of the job think of it.
func TestLineSavedDuringTheJobSurvives(t *testing.T) {
	const human = "神燈大人開口了"
	for _, during := range []int{1, 2, 3} {
		rows, answers := []map[string]any{}, map[string]string{"The genie speaks.": "精靈說話了", "Ask the genie.": "去問精靈", "My genie sleeps.": "我的精靈睡了"}
		for i := range 45 {
			text := fmt.Sprintf("Number line %c%c.", 'a'+i%26, 'a'+i/26)
			if i == 2 || i == 20 || i == 40 {
				text = []string{"The genie speaks.", "Ask the genie.", "My genie sleeps."}[i/20]
			}
			rows = append(rows, englishSource(i+1, i*4000, i*4000+2500, text))
		}
		stub, chat := newWordingStub(t, `{"terms":[{"source":"genie","means":"AI","kind":"比喻","target":"精靈"}]}`, answers)
		fixture := newTranslateJobFixture(t, rows)
		fixture.useChat(chat)
		cookie := signedIn(t, fixture.server.sessions, fixture.owner)
		segments, err := fixture.server.store.ListSegments(context.Background(), fixture.videoID, &fixture.owner)
		if err != nil {
			t.Fatal(err)
		}
		drafts := 0
		stub.onRows = func() {
			if drafts++; drafts == during {
				path := fmt.Sprintf("/api/videos/%s/transcript/%d", fixture.videoID, numberOf(segments[2]["id"]))
				if resp := adminRequest(t, fixture.server, http.MethodPut, path, cookie, "application/json", map[string]any{"translated_text": human}); resp.Code != http.StatusOK {
					t.Errorf("saving the line: %d %s", resp.Code, resp.Body)
				}
			}
		}
		finished, logs := fixture.run("translate", map[string]any{"review_rounds": 0}, fixture.server.runVideoJob)
		if got := fixture.translations()["The genie speaks."]; textValue(finished["status"]) != "completed" || got != human || !containsMessage(logs, "有人修改字幕") {
			t.Errorf("saved during request %d: job %v, line %q (%v)", during, finished["status"], got, logs)
		}
	}
}

func TestWordingIsAskedForAgainAfterAnOutage(t *testing.T) {
	fastJobRetries(t)
	stub, chat := newWordingStub(t, `{"terms":[{"source":"genie","means":"AI","kind":"比喻","target":"精靈"}]}`, nil)
	stub.down = true
	fixture := newTranslateJobFixture(t, genieRows())
	fixture.useChat(chat)
	finished, _ := fixture.run("translate", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "failed" {
		t.Fatalf("status = %v", finished["status"])
	}
	stub.down = false
	retried, err := fixture.server.store.RetryJob(context.Background(), textOf(finished["id"]), &fixture.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.pool.RunJob(context.Background(), textOf(retried["id"])); err != nil {
		t.Fatal(err)
	}
	if stub.asked != 1 {
		t.Errorf("the wording was decided %d times after the outage", stub.asked)
	}
}

// 統一譯法 keeps what the subtitles say. It does not bring in a wording that a
// person has replaced.
func TestUnifyKeepsTheWordingInUse(t *testing.T) {
	stub, chat := newWordingStub(t, `{"terms":[{"source":"genie","means":"AI","kind":"比喻","target":"精靈"}]}`, nil)
	rows := genieRows()
	for _, row := range rows {
		row["translated_text"] = "燈神"
	}
	fixture := newTranslateJobFixture(t, rows)
	fixture.useChat(chat)
	finished, _ := fixture.run("unify_terms", nil, fixture.server.runVideoJob)
	if textValue(finished["status"]) != "completed" || stub.asked != 1 {
		t.Fatalf("status = %v, %d requests", finished["status"], stub.asked)
	}
	for _, prompt := range stub.others {
		if strings.Contains(prompt, "精靈") {
			t.Errorf("the job was told to write 精靈: %s", prompt)
		}
	}
}

func TestPreviewIsCheckedAsAWhole(t *testing.T) {
	const spill, home = "She destroyed it at last.", "So he huffed his way home that night."
	answers := map[string]string{home: "他那天晚上氣沖沖地回家", "batch:" + spill: "她終於毀掉它，他那天晚上氣沖沖地回家", spill: "她終於毀掉它"}
	rows := []map[string]any{}
	for i := range transcriptBatchSize - 1 {
		rows = append(rows, englishSource(i+1, i*4000, i*4000+2000, fmt.Sprintf("Sentence %c.", 'A'+i)))
	}
	at := len(rows) * 4000
	rows = append(rows, englishSource(len(rows)+1, at, at+2000, spill), englishSource(len(rows)+2, at+4000, at+7000, home))
	_, chat := newWordingStub(t, `{"terms":[]}`, answers)
	fixture := newTranslateJobFixture(t, rows)
	fixture.useChat(chat)
	finished, _ := fixture.run("translate_preview", nil, fixture.server.runVideoJob)
	checkpoint, _ := finished["checkpoint"].(map[string]any)
	preview, err := fixture.server.store.GetTranslationPreview(context.Background(), fixture.videoID, textValue(checkpoint["translation_preview_id"]), &fixture.owner)
	if err != nil || preview == nil {
		t.Fatalf("job %v: %v", finished["status"], err)
	}
	for _, item := range mapsOf(preview.Items) {
		if textValue(item["source_text"]) == spill && textValue(item["candidate_text"]) != answers[spill] {
			t.Errorf("the candidate repeats its neighbour: %v", item["candidate_text"])
		}
	}
}
