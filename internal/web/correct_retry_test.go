package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/jobs"
)

const batchValidCorrectionReply = `{"corrections":[{"id":101,"text":"Hello world"}]}`

func correctionItems() []ai.CorrectionItem {
	return []ai.CorrectionItem{{ID: 101, Text: "Helo world"}}
}

func runCorrectBatch(script *batchScript) ([]ai.CorrectionItem, []batchRetry, error) {
	var retries []batchRetry
	got, err := correctTranscriptBatch(context.Background(), script.complete, correctionItems(), ai.CorrectionRequest{}, func(attempt, replyRunes int, err error) {
		retries = append(retries, batchRetry{attempt, replyRunes, err})
	}, nil)
	return got, retries, err
}

func correctUnreadableThenValid(unreadable int) []string {
	replies := make([]string, 0, unreadable+1)
	for range unreadable {
		replies = append(replies, "not json")
	}
	return append(replies, batchValidCorrectionReply)
}

func correctedWanted(t *testing.T) []ai.CorrectionItem {
	t.Helper()
	want, err := ai.CorrectTranscriptBatch(newBatchScript(t, batchValidCorrectionReply).complete, correctionItems(), ai.CorrectionRequest{})
	if err != nil {
		t.Fatalf("reference correction failed: %v", err)
	}
	if len(want) != 1 || want[0] != (ai.CorrectionItem{ID: 101, Text: "Hello world"}) {
		t.Fatalf("reference correction = %#v", want)
	}
	return want
}

var correctUnreadableReplies = []struct {
	name  string
	reply string
}{
	{"empty", ""},
	{"whitespace", "   "},
	{"prose", "not json"},
	{"multibyte prose", "校正失敗，沒有 JSON"},
	{"array", "[1]"},
	{"non-numeric id", `{"corrections":[{"id":"abc","text":"x"}]}`},
	{"truncated", `{"corrections":[{"id":101,"text":"你`},
}

func TestCorrectTranscriptBatchRetriesUnreadableFirstReply(t *testing.T) {
	want := correctedWanted(t)
	for _, tc := range correctUnreadableReplies {
		t.Run(tc.name, func(t *testing.T) {
			script := newBatchScript(t, tc.reply, batchValidCorrectionReply)
			got, retries, err := runCorrectBatch(script)
			if err != nil {
				t.Fatalf("correctTranscriptBatch() error = %v after %d calls", err, script.calls)
			}
			if script.calls != 2 {
				t.Fatalf("model calls = %d, want 2", script.calls)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("correctTranscriptBatch() = %#v, want %#v", got, want)
			}
			if len(retries) != 1 || retries[0].attempt != 1 || retries[0].replyRunes != utf8.RuneCountInString(tc.reply) {
				t.Fatalf("retries = %+v, want one attempt-1 retry reporting %d runes", retries, utf8.RuneCountInString(tc.reply))
			}
			var format *ai.TranscriptCorrectionFormatError
			if !errors.As(retries[0].err, &format) {
				t.Errorf("retry error = %T, want *ai.TranscriptCorrectionFormatError", retries[0].err)
			}
		})
	}
}

func TestCorrectTranscriptBatchRecoversOnLastAttempt(t *testing.T) {
	want := correctedWanted(t)
	script := newBatchScript(t, correctUnreadableThenValid(ai.CorrectionRetryLimit)...)
	got, retries, err := runCorrectBatch(script)
	if err != nil {
		t.Fatalf("correctTranscriptBatch() error = %v after %d calls", err, script.calls)
	}
	if script.calls != ai.CorrectionRetryLimit+1 {
		t.Errorf("model calls = %d, want %d", script.calls, ai.CorrectionRetryLimit+1)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("correctTranscriptBatch() = %#v, want %#v", got, want)
	}
	if len(retries) != ai.CorrectionRetryLimit {
		t.Fatalf("retries = %+v, want %d", retries, ai.CorrectionRetryLimit)
	}
	for index, retry := range retries {
		if retry.attempt != index+1 {
			t.Errorf("retries[%d].attempt = %d, want %d", index, retry.attempt, index+1)
		}
	}
}

func TestCorrectTranscriptBatchGivesUpAfterRetryLimit(t *testing.T) {
	reference := &batchScript{t: t, replies: []string{"not json"}, repeatLast: true}
	_, referenceErr := ai.CorrectTranscriptBatch(reference.complete, correctionItems(), ai.CorrectionRequest{})
	var referenceFormat *ai.TranscriptCorrectionFormatError
	if !errors.As(referenceErr, &referenceFormat) || reference.calls != 1 {
		t.Fatalf("reference run = %v after %d calls, want one *ai.TranscriptCorrectionFormatError", referenceErr, reference.calls)
	}

	script := &batchScript{t: t, replies: []string{"not json"}, repeatLast: true}
	_, retries, err := runCorrectBatch(script)
	if script.calls != ai.CorrectionRetryLimit+1 {
		t.Errorf("model calls = %d, want %d", script.calls, ai.CorrectionRetryLimit+1)
	}
	var format *ai.TranscriptCorrectionFormatError
	if !errors.As(err, &format) {
		t.Fatalf("error = %v (%T), want *ai.TranscriptCorrectionFormatError", err, err)
	}
	if err.Error() != referenceErr.Error() {
		t.Errorf("error message = %q, want %q", err.Error(), referenceErr.Error())
	}
	if len(retries) != ai.CorrectionRetryLimit {
		t.Fatalf("retries = %+v, want %d", retries, ai.CorrectionRetryLimit)
	}
	for index, retry := range retries {
		if retry.attempt != index+1 {
			t.Errorf("retries[%d].attempt = %d, want %d", index, retry.attempt, index+1)
		}
	}
}

func TestCorrectTranscriptBatchSplitsPersistentlyMalformedBatch(t *testing.T) {
	items := []ai.CorrectionItem{
		{ID: 101, Text: "source 101"},
		{ID: 102, Text: "source 102"},
		{ID: 103, Text: "source 103"},
		{ID: 104, Text: "source 104"},
	}
	calls := 0
	var split struct{ left, right int }
	var rightContext string
	complete := func(messages []ai.Message, _ bool) (string, error) {
		calls++
		if calls <= ai.CorrectionRetryLimit+1 {
			return "not json", nil
		}
		prompt, ok := messages[1].Content.(string)
		if !ok {
			t.Fatalf("user prompt has type %T, want string", messages[1].Content)
		}
		const marker = "待校正片段：\n"
		index := strings.LastIndex(prompt, marker)
		if index < 0 {
			t.Fatalf("prompt is missing correction items: %s", prompt)
		}
		var requested []struct {
			ID   int    `json:"id"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(prompt[index+len(marker):]), &requested); err != nil {
			t.Fatalf("decode requested items: %v", err)
		}
		if requested[0].ID == 103 {
			rightContext = prompt
		}
		corrections := make([]map[string]any, 0, len(requested))
		for _, item := range requested {
			corrections = append(corrections, map[string]any{"id": item.ID, "text": fmt.Sprintf("corrected-%d", item.ID)})
		}
		reply, err := json.Marshal(map[string]any{"corrections": corrections})
		if err != nil {
			t.Fatalf("encode correction reply: %v", err)
		}
		return string(reply), nil
	}
	got, err := correctTranscriptBatch(context.Background(), complete, items, ai.CorrectionRequest{}, nil, func(left, right int) {
		split = struct{ left, right int }{left: left, right: right}
	})
	if err != nil {
		t.Fatalf("correctTranscriptBatch() error = %v", err)
	}
	if calls != ai.CorrectionRetryLimit+3 {
		t.Errorf("model calls = %d, want %d (full batch retries plus two split batches)", calls, ai.CorrectionRetryLimit+3)
	}
	if split != (struct{ left, right int }{left: 2, right: 2}) {
		t.Errorf("split = %+v, want two halves of two cues", split)
	}
	want := []ai.CorrectionItem{
		{ID: 101, Text: "corrected-101"},
		{ID: 102, Text: "corrected-102"},
		{ID: 103, Text: "corrected-103"},
		{ID: 104, Text: "corrected-104"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("correctTranscriptBatch() = %#v, want %#v", got, want)
	}
	if !strings.Contains(rightContext, "corrected-101 corrected-102") {
		t.Errorf("second split request did not receive corrected preceding context: %s", rightContext)
	}
}

func TestCorrectTranscriptBatchSplitRecoveryIsBounded(t *testing.T) {
	items := []ai.CorrectionItem{{ID: 101, Text: "source 101"}, {ID: 102, Text: "source 102"}}
	script := &batchScript{t: t, replies: []string{"not json"}, repeatLast: true}
	_, err := correctTranscriptBatch(context.Background(), script.complete, items, ai.CorrectionRequest{}, nil, nil)
	var format *ai.TranscriptCorrectionFormatError
	if !errors.As(err, &format) {
		t.Fatalf("error = %v, want *ai.TranscriptCorrectionFormatError", err)
	}
	if want := (ai.CorrectionRetryLimit + 1) * 2; script.calls != want {
		t.Errorf("model calls = %d, want %d (one full batch and one bounded failing half)", script.calls, want)
	}
}

func TestCorrectTranscriptBatchDoesNotRetryIncompleteReply(t *testing.T) {
	const incomplete = `{"corrections":[]}`
	reference := &batchScript{t: t, replies: []string{incomplete}, repeatLast: true}
	_, referenceErr := ai.CorrectTranscriptBatch(reference.complete, correctionItems(), ai.CorrectionRequest{})
	if referenceErr == nil || reference.calls < 2 {
		t.Fatalf("reference run = %v after %d calls, want a failure after the recovery calls", referenceErr, reference.calls)
	}

	script := &batchScript{t: t, replies: []string{incomplete}, repeatLast: true}
	_, retries, err := runCorrectBatch(script)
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

func TestCorrectTranscriptBatchDoesNotRetryTransportError(t *testing.T) {
	boom := errors.New("無法連線至 AI 服務")

	t.Run("first call", func(t *testing.T) {
		script := &batchScript{t: t, failures: map[int]error{0: boom}}
		_, retries, err := runCorrectBatch(script)
		if !errors.Is(err, boom) {
			t.Errorf("error = %v, want %v", err, boom)
		}
		if script.calls != 1 || len(retries) != 0 {
			t.Errorf("calls = %d, retries = %+v, want 1 call and no retries", script.calls, retries)
		}
	})

	t.Run("during a retry", func(t *testing.T) {
		script := &batchScript{t: t, replies: []string{"not json"}, failures: map[int]error{1: boom}}
		_, retries, err := runCorrectBatch(script)
		if !errors.Is(err, boom) {
			t.Errorf("error = %v, want %v", err, boom)
		}
		if script.calls != 2 || len(retries) != 1 {
			t.Errorf("calls = %d, retries = %+v, want 2 calls and one retry", script.calls, retries)
		}
	})
}

func TestCorrectTranscriptBatchStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls, retried := 0, false
	complete := func([]ai.Message, bool) (string, error) {
		calls++
		cancel()
		return "not json", nil
	}
	_, err := correctTranscriptBatch(ctx, complete, correctionItems(), ai.CorrectionRequest{}, func(int, int, error) { retried = true }, nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if calls != 1 || retried {
		t.Errorf("calls = %d, retried = %v, want 1 call and no retry", calls, retried)
	}
}

func TestCorrectTranscriptBatchAllowsNilCallback(t *testing.T) {
	want := correctedWanted(t)
	script := newBatchScript(t, "not json", batchValidCorrectionReply)
	got, err := correctTranscriptBatch(context.Background(), script.complete, correctionItems(), ai.CorrectionRequest{}, nil, nil)
	if err != nil {
		t.Fatalf("correctTranscriptBatch() error = %v", err)
	}
	if script.calls != 2 || !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %d, got = %#v, want 2 calls and %#v", script.calls, got, want)
	}
}

func TestCorrectTranscriptBatchFailureEvidenceReachesJobLog(t *testing.T) {
	const marker = "模型沒有回 JSON：標記-7f3a"
	script := &batchScript{t: t, replies: []string{marker}, repeatLast: true}
	_, _, err := runCorrectBatch(script)
	if err == nil {
		t.Fatal("correctTranscriptBatch() succeeded, want a format error")
	}
	detail := jobs.ErrorDetail(err)
	for _, want := range []string{"JSONDecodeError", "預期字幕數：1", marker} {
		if !strings.Contains(detail, want) {
			t.Errorf("job log detail is missing %q:\n%s", want, detail)
		}
	}
}

func TestCorrectRetryMessage(t *testing.T) {
	cause := errors.New("校正服務回傳的內容無法解析")
	got := correctRetryMessage(4, 49, 2, 17, cause)
	for _, want := range []string{"第 4／49 批", "回應 17 字元", "第 2 次額外重試", cause.Error()} {
		if !strings.Contains(got, want) {
			t.Errorf("correctRetryMessage() = %q, missing %q", got, want)
		}
	}
}

func TestCorrectSplitMessage(t *testing.T) {
	got := correctSplitMessage(4, 49, 15, 15)
	for _, want := range []string{"第 4／49 批", "前 15 段", "後 15 段", "分批重試"} {
		if !strings.Contains(got, want) {
			t.Errorf("correctSplitMessage() = %q, missing %q", got, want)
		}
	}
}

func TestCorrectRetryMessageKeepsReplyOutOfTheLine(t *testing.T) {
	const marker = "標記-9c1d"
	reply := marker + " not json"
	script := newBatchScript(t, reply, batchValidCorrectionReply)
	_, retries, err := runCorrectBatch(script)
	if err != nil || len(retries) != 1 {
		t.Fatalf("runCorrectBatch() = %v, retries = %+v, want one retry", err, retries)
	}
	got := correctRetryMessage(1, 1, retries[0].attempt, retries[0].replyRunes, retries[0].err)
	if strings.Contains(got, marker) {
		t.Errorf("retry line quotes the reply: %q", got)
	}
	if want := fmt.Sprintf("回應 %d 字元", utf8.RuneCountInString(reply)); !strings.Contains(got, want) {
		t.Errorf("retry line = %q, missing %q", got, want)
	}
}
