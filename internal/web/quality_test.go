package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
)

func TestNewJobReviewDefault(t *testing.T) {
	for _, rounds := range []string{"", "0", "1", "2"} {
		opts := map[string]any{}
		body := map[string]any{}
		if rounds != "" {
			body["review_rounds"] = json.Number(rounds)
		}
		want := 2
		if rounds != "" {
			want = int(rounds[0] - '0')
		}
		if err := pinBodyReviewRounds(opts, body); err != nil || opts["review_rounds"] != want {
			t.Errorf("%q: %v %v", rounds, opts, err)
		}
	}
}

func TestLegacyJobAndUploadReviewSettings(t *testing.T) {
	for _, n := range []int{0, 1, 2} {
		if got := reviewRounds(&jobs.Context{Params: map[string]any{"review_rounds": n}}); got != n {
			t.Fatal(got)
		}
	}
	if got := reviewRounds(&jobs.Context{Params: map[string]any{}}); got != 0 {
		t.Fatalf("legacy retry gained %d rounds", got)
	}
	s := &Server{}
	for query, want := range map[string]int{"": 2, "&review_rounds=0": 0, "&review_rounds=1": 1, "&review_rounds=2": 2} {
		req := httptest.NewRequest("POST", "/complete?auto_process=1"+query, nil)
		opts, ok := s.readProcessingOptions(httptest.NewRecorder(), req)
		if !ok || opts.reviewRounds != want {
			t.Fatal(query, opts)
		}
	}
}

func TestPartialRepairDoesNotSkipSecondRound(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("It's fine.", "Try again."))
	units := subtitleTranslationUnits([]map[string]any{
		englishSource(1, 0, 1900, "Très bien."),
		englishSource(2, 2000, 4600, "Essayez encore."),
	}, "fr", nil)
	rows := []map[string]any{units[0].input, units[1].input}
	drafts := []map[string]any{{"id": 1, "text": "還可以。"}, {"id": 2, "text": "再試試看。"}}
	calls := 0
	complete := func(messages []ai.Message, _ bool) (string, error) {
		calls++
		switch calls {
		case 1:
			return `{"translations":[{"id":1,"text":"沒問題。"}]}`, nil
		case 2:
			if strings.Contains(messages[1].Content.(string), "沒問題") {
				t.Error("repaired a passing cue")
			}
			return "", errors.New("repair unavailable")
		default:
			if !strings.Contains(messages[1].Content.(string), "沒問題") || !strings.Contains(messages[0].Content.(string), "朗讀") {
				t.Error("second review did not use the accepted revision")
			}
			return `{"translations":[{"id":1,"text":"沒問題。"},{"id":2,"text":"再試一次。"}]}`, nil
		}
	}
	var result []map[string]any
	_, notes := f.run("translate", map[string]any{"review_rounds": 2}, func(ctx context.Context, job *jobs.Context) error {
		var err error
		result, err = reviewTranslations(ctx, job, complete, rows, drafts, nil)
		return err
	})
	if calls != 3 || len(result) != 2 || result[1]["text"] != "再試一次" || !strings.Contains(strings.Join(notes, " "), "第 2 輪") {
		t.Fatalf("calls=%d result=%v notes=%v", calls, result, notes)
	}
}

func TestKeepDraftAfterExhaustedRepair(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("It cost 50 dollars.", "Keep it."))
	rows := []map[string]any{
		{"id": 1, "source_text": "It cost 50 dollars.", ai.TranslationContextKey: map[string]string{}},
		{"id": 2, "source_text": "Keep it.", ai.TranslationContextKey: map[string]string{}},
	}
	calls := 0
	complete := func(messages []ai.Message, _ bool) (string, error) {
		calls++
		if strings.Contains(messages[1].Content.(string), "Keep it.") {
			return `{"translations":[{"id":1,"text":"花了 80 美元"},{"id":2,"text":"保留它"}]}`, nil
		}
		return `{"translations":[{"id":1,"text":"花了 80 美元"}]}`, nil
	}
	var got backgroundTranslationResult
	_, notes := f.run("translate", map[string]any{"review_rounds": 2}, func(ctx context.Context, job *jobs.Context) error {
		var err error
		got, err = translateBackgroundBatch(ctx, job, complete, rows, nil, "", 1, 1)
		return err
	})
	if calls != 5 || len(got.translated) != 2 || got.translated[0]["text"] != "花了 80 美元" || len(got.unresolved) != 0 || !containsMessage(notes, "其中 1 段可能改變原意") {
		t.Fatalf("%d calls: %v %v", calls, got, notes)
	}
}

// Standard processing has no review, but a changed number still gets one look.
func TestChangedMeaningIsRetriedWithoutReviewRounds(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("It cost 50 dollars.", "Keep it."))
	rows := []map[string]any{
		{"id": 1, "source_text": "Keep it.", ai.TranslationContextKey: map[string]string{}},
		{"id": 2, "source_text": "It cost 50 dollars.", ai.TranslationContextKey: map[string]string{}},
	}
	drafts := []map[string]any{{"id": 1, "text": "保留它"}, {"id": 2, "text": "花了 80 美元"}}
	calls := 0
	complete := func(messages []ai.Message, _ bool) (string, error) {
		calls++
		if strings.Contains(messages[1].Content.(string), "Keep it.") {
			t.Error("asked again for a cue without a finding")
		}
		return `{"translations":[{"id":2,"text":"花了 50 美元"}]}`, nil
	}
	for _, params := range []map[string]any{{"review_rounds": 0}, {}} {
		calls = 0
		var got []map[string]any
		_, notes := f.run("translate", params, func(ctx context.Context, job *jobs.Context) error {
			var err error
			got, err = reviewTranslations(ctx, job, complete, rows, drafts, nil)
			return err
		})
		if calls != 1 || len(got) != 2 || got[0]["text"] != "保留它" || got[1]["text"] != "花了 50 美元" {
			t.Fatalf("%d calls: %v %v", calls, got, notes)
		}
	}
}

func TestUnreadableFirstReviewStillRunsSecondRound(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("Try again."))
	rows := []map[string]any{{"id": 1, "source_text": "Try again.", ai.TranslationContextKey: map[string]string{}}}
	drafts := []map[string]any{{"id": 1, "text": "再試試看"}}
	calls := 0
	complete := func(_ []ai.Message, _ bool) (string, error) {
		calls++
		if calls == 1 {
			return "private provider text", nil
		}
		return `{"translations":[{"id":1,"text":"再試一次"}]}`, nil
	}
	var result []map[string]any
	_, notes := f.run("translate", map[string]any{"review_rounds": 2}, func(ctx context.Context, job *jobs.Context) error {
		var err error
		result, err = reviewTranslations(ctx, job, complete, rows, drafts, nil)
		return err
	})
	log := strings.Join(notes, " ")
	if calls != 2 || len(result) != 1 || result[0]["text"] != "再試一次" || !strings.Contains(log, "回覆格式") || strings.Contains(log, "private") {
		t.Fatalf("calls=%d result=%v notes=%v", calls, result, notes)
	}
}

func TestReviewLogsFinalIssue(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("We sold 3 books.", "Read them."))
	rows := []map[string]any{
		{"id": 1, "source_text": "We sold 3 books.", ai.TranslationContextKey: map[string]string{}},
		{"id": 2, "source_text": "Read them.", ai.TranslationContextKey: map[string]string{}},
	}
	draft := []map[string]any{{"id": 1, "text": "賣了 3 本書"}, {"id": 2, "text": "讀一讀"}}
	calls := 0
	complete := func(_ []ai.Message, _ bool) (string, error) {
		calls++
		if calls == 1 {
			return `{"translations":[{"id":2,"text":"讀一讀"}]}`, nil
		}
		return `{"translations":[{"id":1,"text":"賣了 7 本書"}]}`, nil
	}
	_, events := f.run("translate", map[string]any{"review_rounds": 1}, func(ctx context.Context, job *jobs.Context) error {
		got, err := reviewTranslations(ctx, job, complete, rows, draft, nil)
		if len(got) != 2 || got[0]["text"] != draft[0]["text"] {
			t.Errorf("lost verified draft: %v", got)
		}
		return err
	})
	log := strings.Join(events, " ")
	if calls != 2 || !strings.Contains(log, "回覆缺漏") || !strings.Contains(log, "數量或單位") {
		t.Fatal(calls, log)
	}
}
