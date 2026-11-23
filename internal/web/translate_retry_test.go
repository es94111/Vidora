package web

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
)

const (
	batchValidReply      = `{"translations":[{"id":0,"text":"你好"}]}`
	batchIncompleteReply = `{"translations":[]}`
)

func batchSegments() []map[string]any {
	return []map[string]any{{"id": 0, "source_text": "Hello", "start_ms": 0, "end_ms": 1000}}
}

// batchScript answers each model call in order. repeatLast keeps answering
// with the final reply so a run that would otherwise over-call still ends.
type batchScript struct {
	t          *testing.T
	replies    []string
	repeatLast bool
	failures   map[int]error
	calls      int
}

func newBatchScript(t *testing.T, replies ...string) *batchScript {
	return &batchScript{t: t, replies: replies}
}

func (s *batchScript) complete(_ []ai.Message, _ bool) (string, error) {
	index := s.calls
	s.calls++
	if err, ok := s.failures[index]; ok {
		return "", err
	}
	if index < len(s.replies) {
		return s.replies[index], nil
	}
	if s.repeatLast && len(s.replies) > 0 {
		return s.replies[len(s.replies)-1], nil
	}
	s.t.Errorf("unexpected model call %d", index+1)
	return "", errors.New("batchScript exhausted")
}

type batchRetry struct {
	attempt, replyRunes int
	err                 error
}

type batchSplit struct {
	left, right int
}

func runBatch(script *batchScript) ([]map[string]any, []batchRetry, error) {
	var retries []batchRetry
	got, err := translateCueBatch(context.Background(), script.complete, batchSegments(), nil, "", func(attempt, replyRunes int, err error) {
		retries = append(retries, batchRetry{attempt, replyRunes, err})
	}, nil)
	return got, retries, err
}

func batchUnreadableThenValid(unreadable int) []string {
	replies := make([]string, 0, unreadable+1)
	for range unreadable {
		replies = append(replies, "not json")
	}
	return append(replies, batchValidReply)
}

func batchWantedCues(t *testing.T) []map[string]any {
	t.Helper()
	want, err := ai.TranslateCueBatch(newBatchScript(t, batchValidReply).complete, batchSegments(), nil, "")
	if err != nil {
		t.Fatalf("reference translation failed: %v", err)
	}
	if len(want) != 1 || want[0]["text"] != "你好" {
		t.Fatalf("reference translation = %#v", want)
	}
	return want
}

var batchUnreadableReplies = []struct {
	name  string
	reply string
}{
	{"empty", ""},
	{"whitespace", "   "},
	{"prose", "not json"},
	{"multibyte prose", "翻譯失敗，沒有 JSON"},
	{"array", "[1]"},
	{"non-numeric id", `{"translations":[{"id":"abc","text":"x"}]}`},
	{"duplicate id", `{"translations":[{"id":0,"text":"a"},{"id":0,"text":"b"}]}`},
	{"truncated", `{"translations":[{"id":0,"text":"你`},
}

func TestTranslateCueBatchSplitsUnreadableMultiCueReply(t *testing.T) {
	segments := []map[string]any{
		{"id": 0, "source_text": "left source", "start_ms": 0, "end_ms": 1000},
		{"id": 1, "source_text": "right source", "start_ms": 1000, "end_ms": 2000},
	}
	script := newBatchScript(t,
		`{"translations":[`,
		`{"translations":[{"id":0,"text":"你好"}]}`,
		`{"translations":[{"id":1,"text":"世界"}]}`,
	)
	var splits []batchSplit
	got, err := translateCueBatch(context.Background(), script.complete, segments, nil, "prior context", nil, func(left, right int) {
		splits = append(splits, batchSplit{left, right})
	})
	if err != nil {
		t.Fatalf("translateCueBatch() error = %v after %d calls", err, script.calls)
	}
	if script.calls != 3 {
		t.Fatalf("model calls = %d, want one failed batch call and two split calls", script.calls)
	}
	if len(got) != 2 || got[0]["id"] != 0 || got[0]["text"] != "你好" || got[1]["id"] != 1 || got[1]["text"] != "世界" {
		t.Errorf("translateCueBatch() = %#v, want translations in input order", got)
	}
	if !reflect.DeepEqual(splits, []batchSplit{{left: 1, right: 1}}) {
		t.Errorf("splits = %+v, want one even split of the unreadable original batch", splits)
	}
}

func TestTranslateCueBatchRetriesUnreadableFirstReply(t *testing.T) {
	want := batchWantedCues(t)
	for _, tc := range batchUnreadableReplies {
		t.Run(tc.name, func(t *testing.T) {
			script := newBatchScript(t, tc.reply, batchValidReply)
			got, retries, err := runBatch(script)
			if err != nil {
				t.Fatalf("translateCueBatch() error = %v after %d calls", err, script.calls)
			}
			if script.calls != 2 {
				t.Fatalf("model calls = %d, want 2", script.calls)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("translateCueBatch() = %#v, want %#v", got, want)
			}
			if len(retries) != 1 || retries[0].attempt != 1 || retries[0].replyRunes != utf8.RuneCountInString(tc.reply) {
				t.Fatalf("retries = %+v, want one attempt-1 retry reporting %d runes", retries, utf8.RuneCountInString(tc.reply))
			}
			var format *ai.TranslationFormatError
			if !errors.As(retries[0].err, &format) {
				t.Errorf("retry error = %T, want *ai.TranslationFormatError", retries[0].err)
			}
		})
	}
}

func TestTranslateCueBatchRecoversOnLastAttempt(t *testing.T) {
	want := batchWantedCues(t)
	script := newBatchScript(t, batchUnreadableThenValid(ai.TranslationRetryLimit)...)
	got, retries, err := runBatch(script)
	if err != nil {
		t.Fatalf("translateCueBatch() error = %v after %d calls", err, script.calls)
	}
	if script.calls != ai.TranslationRetryLimit+1 {
		t.Errorf("model calls = %d, want %d", script.calls, ai.TranslationRetryLimit+1)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("translateCueBatch() = %#v, want %#v", got, want)
	}
	if len(retries) != ai.TranslationRetryLimit {
		t.Fatalf("retries = %+v, want %d", retries, ai.TranslationRetryLimit)
	}
	for index, retry := range retries {
		if retry.attempt != index+1 {
			t.Errorf("retries[%d].attempt = %d, want %d", index, retry.attempt, index+1)
		}
	}
}

func TestTranslateCueBatchGivesUpAfterRetryLimit(t *testing.T) {
	reference := &batchScript{t: t, replies: []string{"not json"}, repeatLast: true}
	_, referenceErr := ai.TranslateCueBatch(reference.complete, batchSegments(), nil, "")
	var referenceFormat *ai.TranslationFormatError
	if !errors.As(referenceErr, &referenceFormat) || reference.calls != 1 {
		t.Fatalf("reference run = %v after %d calls, want one *ai.TranslationFormatError", referenceErr, reference.calls)
	}

	script := &batchScript{t: t, replies: []string{"not json"}, repeatLast: true}
	_, retries, err := runBatch(script)
	if script.calls != ai.TranslationRetryLimit+1 {
		t.Errorf("model calls = %d, want %d", script.calls, ai.TranslationRetryLimit+1)
	}
	var format *ai.TranslationFormatError
	if !errors.As(err, &format) {
		t.Fatalf("error = %v (%T), want *ai.TranslationFormatError", err, err)
	}
	if err.Error() != referenceErr.Error() {
		t.Errorf("error message = %q, want %q", err.Error(), referenceErr.Error())
	}
	if len(retries) != ai.TranslationRetryLimit {
		t.Fatalf("retries = %+v, want %d", retries, ai.TranslationRetryLimit)
	}
	for index, retry := range retries {
		if retry.attempt != index+1 {
			t.Errorf("retries[%d].attempt = %d, want %d", index, retry.attempt, index+1)
		}
	}
}

func TestTranslateCueBatchDoesNotRetryIncompleteReply(t *testing.T) {
	reference := &batchScript{t: t, replies: []string{batchIncompleteReply}, repeatLast: true}
	_, referenceErr := ai.TranslateCueBatch(reference.complete, batchSegments(), nil, "")
	if referenceErr == nil || reference.calls < 2 {
		t.Fatalf("reference run = %v after %d calls, want a failure after the recovery calls", referenceErr, reference.calls)
	}

	script := &batchScript{t: t, replies: []string{batchIncompleteReply}, repeatLast: true}
	_, retries, err := runBatch(script)
	if script.calls != reference.calls {
		t.Errorf("model calls = %d, want %d (same as without the wrapper)", script.calls, reference.calls)
	}
	if len(retries) != 0 {
		t.Errorf("retries = %+v, want none", retries)
	}
	if fmt.Sprint(err) != fmt.Sprint(referenceErr) {
		t.Errorf("error = %v, want %v", err, referenceErr)
	}
}

func TestTranslateCueBatchSplitsPersistentBlankTranslation(t *testing.T) {
	ids := []int{12876, 12877, 12878, 12879, 12880, 12881, 12882, 12883, 12884, 12885}
	segments := make([]map[string]any, 0, len(ids))
	for index, id := range ids {
		segments = append(segments, map[string]any{
			"id": id, "source_text": fmt.Sprintf("source %d", id),
			"start_ms": index * 1000, "end_ms": (index + 1) * 1000,
		})
	}
	replyFor := func(replyIDs []int, blankID int) string {
		entries := make([]string, 0, len(replyIDs))
		for _, id := range replyIDs {
			text := fmt.Sprintf("translated %d", id)
			if id == blankID {
				text = ""
			}
			entries = append(entries, fmt.Sprintf(`{"id":%d,"text":%q}`, id, text))
		}
		return `{"translations":[` + strings.Join(entries, ",") + `]}`
	}
	blankReply := replyFor([]int{12882}, 12882)
	replies := []string{replyFor(ids, 12882)}
	for range ai.TranslationRetryLimit {
		replies = append(replies, blankReply)
	}
	replies = append(replies, blankReply, replyFor(ids[:5], -1), replyFor(ids[5:], -1))
	script := newBatchScript(t, replies...)
	var splits []batchSplit
	got, err := translateCueBatch(context.Background(), script.complete, segments, nil, "", nil, func(left, right int) {
		splits = append(splits, batchSplit{left, right})
	})
	if err != nil {
		t.Fatalf("translateCueBatch() error = %v after %d calls", err, script.calls)
	}
	if script.calls != ai.TranslationRetryLimit+4 {
		t.Errorf("model calls = %d, want %d", script.calls, ai.TranslationRetryLimit+4)
	}
	if len(got) != len(ids) {
		t.Fatalf("translated cues = %d, want %d", len(got), len(ids))
	}
	for index, id := range ids {
		if got[index]["id"] != id || got[index]["text"] != fmt.Sprintf("translated %d", id) {
			t.Errorf("translated cue %d = %#v, want id %d with translated text", index, got[index], id)
		}
	}
	if !reflect.DeepEqual(splits, []batchSplit{{left: 5, right: 5}}) {
		t.Errorf("splits = %+v, want one even split", splits)
	}
}

func TestTranslateCueBatchDoesNotRetryTransportError(t *testing.T) {
	boom := errors.New("無法連線至 AI 服務")

	t.Run("first call", func(t *testing.T) {
		script := &batchScript{t: t, failures: map[int]error{0: boom}}
		_, retries, err := runBatch(script)
		if !errors.Is(err, boom) {
			t.Errorf("error = %v, want %v", err, boom)
		}
		if script.calls != 1 || len(retries) != 0 {
			t.Errorf("calls = %d, retries = %+v, want 1 call and no retries", script.calls, retries)
		}
	})

	t.Run("during a retry", func(t *testing.T) {
		script := &batchScript{t: t, replies: []string{"not json"}, failures: map[int]error{1: boom}}
		_, retries, err := runBatch(script)
		if !errors.Is(err, boom) {
			t.Errorf("error = %v, want %v", err, boom)
		}
		if script.calls != 2 || len(retries) != 1 {
			t.Errorf("calls = %d, retries = %+v, want 2 calls and one retry", script.calls, retries)
		}
	})
}

func TestTranslateCueBatchStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls, retried := 0, false
	complete := func([]ai.Message, bool) (string, error) {
		calls++
		cancel()
		return "not json", nil
	}
	_, err := translateCueBatch(ctx, complete, batchSegments(), nil, "", func(int, int, error) { retried = true }, nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if calls != 1 || retried {
		t.Errorf("calls = %d, retried = %v, want 1 call and no retry", calls, retried)
	}
}

func TestTranslateCueBatchStopsWhenCancelledDuringSplit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	segments := []map[string]any{
		{"id": 0, "source_text": "left source", "start_ms": 0, "end_ms": 1000},
		{"id": 1, "source_text": "right source", "start_ms": 1000, "end_ms": 2000},
	}
	script := newBatchScript(t, `{"translations":[`, batchValidReply, batchValidReply)
	_, err := translateCueBatch(ctx, script.complete, segments, nil, "", nil, func(int, int) {
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("translateCueBatch() error = %v, want context.Canceled", err)
	}
	if script.calls != 1 {
		t.Errorf("model calls = %d, want no calls after cancellation", script.calls)
	}
}

func TestTranslateCueBatchAllowsNilCallback(t *testing.T) {
	want := batchWantedCues(t)
	script := newBatchScript(t, "not json", batchValidReply)
	got, err := translateCueBatch(context.Background(), script.complete, batchSegments(), nil, "", nil, nil)
	if err != nil {
		t.Fatalf("translateCueBatch() error = %v", err)
	}
	if script.calls != 2 || !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %d, got = %#v, want 2 calls and %#v", script.calls, got, want)
	}
}

func TestTranslateCueBatchFailureEvidenceReachesJobLog(t *testing.T) {
	const marker = "模型沒有回 JSON：標記-7f3a"
	script := &batchScript{t: t, replies: []string{marker}, repeatLast: true}
	_, _, err := runBatch(script)
	if err == nil {
		t.Fatal("translateCueBatch() succeeded, want a format error")
	}
	detail := jobs.ErrorDetail(err)
	for _, want := range []string{"JSONDecodeError", "預期字幕數：1", marker} {
		if !strings.Contains(detail, want) {
			t.Errorf("job log detail is missing %q:\n%s", want, detail)
		}
	}
}

func TestTranslateRetryMessage(t *testing.T) {
	cause := errors.New("翻譯服務回傳的內容無法解析")
	got := translateRetryMessage(3, 49, 2, 17, cause)
	for _, want := range []string{"第 3／49 批", "回應 17 字元", "第 2 次額外重試", cause.Error()} {
		if !strings.Contains(got, want) {
			t.Errorf("translateRetryMessage() = %q, missing %q", got, want)
		}
	}
}

func TestTranslateSplitMessage(t *testing.T) {
	got := translateSplitMessage(14, 43, 10, 10)
	for _, want := range []string{"第 14／43 批", "前 10 段", "後 10 段", "分批重試"} {
		if !strings.Contains(got, want) {
			t.Errorf("translateSplitMessage() = %q, missing %q", got, want)
		}
	}
}

func TestTranslateRetryMessageKeepsReplyOutOfTheLine(t *testing.T) {
	const marker = "標記-9c1d"
	reply := marker + " not json"
	script := newBatchScript(t, reply, batchValidReply)
	_, retries, err := runBatch(script)
	if err != nil || len(retries) != 1 {
		t.Fatalf("runBatch() = %v, retries = %+v, want one retry", err, retries)
	}
	got := translateRetryMessage(1, 1, retries[0].attempt, retries[0].replyRunes, retries[0].err)
	if strings.Contains(got, marker) {
		t.Errorf("retry line quotes the reply: %q", got)
	}
	if want := fmt.Sprintf("回應 %d 字元", utf8.RuneCountInString(reply)); !strings.Contains(got, want) {
		t.Errorf("retry line = %q, missing %q", got, want)
	}
}

// stubbornResponder answers every translation request for the ids it is asked
// about, except that the stubborn ids always come back blank.
func stubbornResponder(stubborn ...int) (ai.CompleteFunc, *int) {
	calls := 0
	blank := map[string]bool{}
	for _, id := range stubborn {
		blank[fmt.Sprint(id)] = true
	}
	idPattern := regexp.MustCompile(`"id": (\d+)`)
	return func(messages []ai.Message, _ bool) (string, error) {
		calls++
		prompt, _ := messages[len(messages)-1].Content.(string)
		if index := strings.LastIndex(prompt, "待翻譯片段："); index >= 0 {
			prompt = prompt[index:]
		}
		entries := []string{}
		for _, match := range idPattern.FindAllStringSubmatch(prompt, -1) {
			text := "譯文 " + match[1]
			if blank[match[1]] {
				text = ""
			}
			entries = append(entries, fmt.Sprintf(`{"id":%s,"text":%q}`, match[1], text))
		}
		return `{"translations":[` + strings.Join(entries, ",") + `]}`, nil
	}, &calls
}

func numberedSegments(ids ...int) []map[string]any {
	segments := make([]map[string]any, 0, len(ids))
	for index, id := range ids {
		segments = append(segments, map[string]any{
			"id": id, "source_text": fmt.Sprintf("source %d", id),
			"start_ms": index * 1000, "end_ms": (index + 1) * 1000,
		})
	}
	return segments
}

func resultIDs(results []map[string]any) []int {
	ids := make([]int, 0, len(results))
	for _, result := range results {
		ids = append(ids, int(numberOf(result["id"])))
	}
	return ids
}

// A segment the model keeps answering blank is skipped by the tolerant batch,
// while the strict batch (preview and the synchronous route) still fails.
func TestTranslateCueBatchTolerantSkipsStubbornSegment(t *testing.T) {
	segments := numberedSegments(1, 2, 3, 4, 5)
	strict, _ := stubbornResponder(3)
	if _, err := translateCueBatch(context.Background(), strict, segments, nil, "", nil, nil); err == nil {
		t.Fatal("strict translateCueBatch() succeeded, want the blank segment to fail the batch")
	}
	complete, _ := stubbornResponder(3)
	batch, err := translateCueBatchTolerant(context.Background(), complete, segments, nil, "", nil, nil)
	if err != nil {
		t.Fatalf("translateCueBatchTolerant() error = %v", err)
	}
	if !reflect.DeepEqual(resultIDs(batch.translated), []int{1, 2, 4, 5}) {
		t.Errorf("translated ids = %v, want 1, 2, 4, 5", resultIDs(batch.translated))
	}
	for _, result := range batch.translated {
		if result["text"] != fmt.Sprintf("譯文 %d", numberOf(result["id"])) {
			t.Errorf("result = %#v, want its own translation", result)
		}
	}
	if !reflect.DeepEqual(resultIDs(batch.unresolved), []int{3}) {
		t.Errorf("unresolved ids = %v, want 3", resultIDs(batch.unresolved))
	}
}

func TestTranslateCueBatchTolerantBoundsUnreadableReplies(t *testing.T) {
	replies := &batchScript{t: t, replies: []string{"not json"}, repeatLast: true}
	ids := make([]int, transcriptBatchSize)
	for i := range ids {
		ids[i] = i + 1
	}
	batch, err := translateCueBatchTolerant(context.Background(), replies.complete, numberedSegments(ids...), nil, "", nil, nil)
	if err != nil || replies.calls != 8 || len(batch.unresolved) != len(ids) {
		t.Fatalf("error = %v, calls = %d, unresolved = %v", err, replies.calls, resultIDs(batch.unresolved))
	}
}

func TestTranslateCueBatchTolerantKeepsValidIDsAndUsesCompactRepair(t *testing.T) {
	segments := numberedSegments(1, 2, 3)
	segments[1]["word_timings"] = []map[string]any{{"text": "word", "start_ms": 1000, "end_ms": 2000}}
	replies := newBatchScript(t,
		`{"translations":[{"id":1,"text":"保留"},{"id":2,"text":"甲"},{"id":2,"text":"乙"},{"id":3.5,"text":"錯的 ID"}]}`,
		`{"translations":[{"id":2,"text":"補回"},{"id":3,"text":"完成"}]}`,
	)
	complete := func(messages []ai.Message, mode bool) (string, error) {
		prompt, _ := messages[len(messages)-1].Content.(string)
		if replies.calls == 1 {
			parts := strings.SplitN(prompt, "待翻譯片段：\n", 2)
			if len(parts) != 2 || strings.Contains(parts[1], `"id": 1`) || strings.Contains(parts[1], `"words"`) ||
				!strings.Contains(prompt, "若整段只有語助詞或停頓") {
				t.Errorf("unexpected repair prompt: %s", prompt)
			}
		}
		return replies.complete(messages, mode)
	}
	batch, err := translateCueBatchTolerant(context.Background(), complete, segments, nil, "", nil, func(int, int) {
		t.Error("a readable partial reply should not be split")
	})
	if err != nil || len(batch.unresolved) != 0 || replies.calls != 2 ||
		!reflect.DeepEqual(resultIDs(batch.translated), []int{1, 2, 3}) {
		t.Fatalf("batch = %+v, error = %v, calls = %d", batch, err, replies.calls)
	}
}

func TestTranslateCueBatchTolerantSplitsOnContextOverflow(t *testing.T) {
	script := newBatchScript(t, "",
		`{"translations":[{"id":1,"text":"左"}]}`,
		`{"translations":[{"id":2,"text":"右"}]}`,
	)
	script.failures = map[int]error{0: &ai.PlainError{Message: "context window", Overflow: true}}
	splits := 0
	batch, err := translateCueBatchTolerant(context.Background(), script.complete, numberedSegments(1, 2), nil, "", nil, func(left, right int) {
		if left != 1 || right != 1 {
			t.Errorf("unexpected split %d / %d", left, right)
		}
		splits++
	})
	if err != nil || splits != 1 || len(batch.unresolved) != 0 || !reflect.DeepEqual(resultIDs(batch.translated), []int{1, 2}) {
		t.Fatalf("batch = %+v, error = %v, splits = %d", batch, err, splits)
	}
}

func TestTranslateCueBatchTolerantReportsEmptyBatchToCaller(t *testing.T) {
	complete, _ := stubbornResponder(1, 2)
	batch, err := translateCueBatchTolerant(context.Background(), complete, numberedSegments(1, 2), nil, "", nil, nil)
	var format *ai.TranslationFormatError
	if err != nil || !errors.As(batch.lastErr, &format) || len(batch.translated) != 0 ||
		!reflect.DeepEqual(resultIDs(batch.unresolved), []int{1, 2}) {
		t.Fatalf("batch = %+v, error = %v", batch, err)
	}
}

// Transport errors are never treated as a stubborn segment.
func TestTranslateCueBatchTolerantStopsOnTransportError(t *testing.T) {
	boom := errors.New("無法連線至 AI 服務")
	script := &batchScript{t: t, failures: map[int]error{0: boom}}
	batch, err := translateCueBatchTolerant(context.Background(), script.complete, batchSegments(), nil, "", nil, nil)
	if !errors.Is(err, boom) || len(batch.translated) != 0 || script.calls != 1 {
		t.Fatalf("error = %v, translated = %v, calls = %d; want the transport error after one call", err, batch.translated, script.calls)
	}
}

func TestTranslateCueBatchTolerantCannotRestartItsRequestBudget(t *testing.T) {
	boom := &ai.PlainError{Message: "upstream unavailable", Status: 503}
	script := &batchScript{t: t, replies: []string{"not json"}, repeatLast: true, failures: map[int]error{7: boom}}
	ids := make([]int, transcriptBatchSize)
	for i := range ids {
		ids[i] = i + 1
	}
	ctx := context.Background()
	_, err := translateCueBatchTolerant(ctx, script.complete, numberedSegments(ids...), nil, "", nil, nil)
	if !errors.Is(err, boom) || script.calls != 8 || resumableStageError(ctx, err) {
		t.Fatalf("error = %v, calls = %d, resumable = %v", err, script.calls, resumableStageError(ctx, err))
	}
}
