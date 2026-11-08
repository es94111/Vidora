package web

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
)

// correctTranscriptBatch runs ai.CorrectTranscriptBatch and repeats it, at
// most ai.CorrectionRetryLimit more times, when the model's first reply for
// the batch could not be read at all. A format error after a single call can
// only come from that first reply: a readable but short reply has already used
// the library's own recovery calls, and transport failures are retried by the
// provider layer, so neither is repeated here. onRetry may be nil.
func correctTranscriptBatch(ctx context.Context, complete ai.CompleteFunc, items []ai.CorrectionItem, request ai.CorrectionRequest, onRetry func(attempt, replyRunes int, err error)) ([]ai.CorrectionItem, error) {
	for attempt := 0; ; attempt++ {
		calls, replyRunes := 0, 0
		counted := func(messages []ai.Message, jsonMode bool) (string, error) {
			calls++
			reply, err := complete(messages, jsonMode)
			replyRunes = utf8.RuneCountInString(reply)
			return reply, err
		}
		corrected, err := ai.CorrectTranscriptBatch(counted, items, request)
		if err == nil {
			return corrected, nil
		}
		var format *ai.TranscriptCorrectionFormatError
		if calls != 1 || attempt >= ai.CorrectionRetryLimit || !errors.As(err, &format) {
			return nil, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if onRetry != nil {
			onRetry(attempt+1, replyRunes, err)
		}
	}
}

// correctRetryMessage is the job-log line for a repeated batch. It reports the
// length of the unreadable reply, never its content.
func correctRetryMessage(batch, total, attempt, replyRunes int, err error) string {
	return fmt.Sprintf("第 %d／%d 批校正結果無法使用（回應 %d 字元）；第 %d 次額外重試即將進行。錯誤：%v", batch, total, replyRunes, attempt, err)
}
