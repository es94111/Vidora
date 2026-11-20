package web

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
)

// correctTranscriptBatch retries unreadable replies, then gives a persistently
// malformed batch one bounded recovery by splitting it in half.
func correctTranscriptBatch(ctx context.Context, complete ai.CompleteFunc, items []ai.CorrectionItem, request ai.CorrectionRequest, onRetry func(attempt, replyRunes int, err error), onSplit func(leftSize, rightSize int)) ([]ai.CorrectionItem, error) {
	corrected, err := correctTranscriptBatchAttempts(ctx, complete, items, request, onRetry)
	if err == nil {
		return corrected, nil
	}
	var format *ai.TranscriptCorrectionFormatError
	if len(items) < 2 || !errors.As(err, &format) {
		return nil, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	middle := len(items) / 2
	leftItems, rightItems := items[:middle], items[middle:]
	if onSplit != nil {
		onSplit(len(leftItems), len(rightItems))
	}
	left, err := correctTranscriptBatchAttempts(ctx, complete, leftItems, request, onRetry)
	if err != nil {
		return nil, err
	}

	rightRequest := request
	contextParts := []string{request.PrecedingContext}
	for _, item := range left {
		contextParts = append(contextParts, item.Text)
	}
	rightRequest.PrecedingContext = strings.TrimSpace(strings.Join(contextParts, " "))
	right, err := correctTranscriptBatchAttempts(ctx, complete, rightItems, rightRequest, onRetry)
	if err != nil {
		return nil, err
	}
	return append(left, right...), nil
}

func correctTranscriptBatchAttempts(ctx context.Context, complete ai.CompleteFunc, items []ai.CorrectionItem, request ai.CorrectionRequest, onRetry func(attempt, replyRunes int, err error)) ([]ai.CorrectionItem, error) {
	for attempt := 0; ; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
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

func correctSplitMessage(batch, total, leftSize, rightSize int) string {
	return fmt.Sprintf("第 %d／%d 批校正回覆多次無法解析，將拆成前 %d 段與後 %d 段字幕分批重試。", batch, total, leftSize, rightSize)
}

// correctSkipMessage is the job-log line for a batch whose correction was
// given up: its subtitles keep their current text and the job carries on.
func correctSkipMessage(batch, total int, err error) string {
	return fmt.Sprintf("第 %d／%d 批校正仍無法取得可用結果，保留這批原字幕並繼續。錯誤：%v", batch, total, err)
}
