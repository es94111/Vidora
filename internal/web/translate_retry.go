package web

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
)

// translateCueBatch retries unreadable single-cue replies and splits larger
// batches after an unreadable reply so truncated model output does not repeat
// the same oversized request. Readable partial replies use the library's own
// recovery calls, and transport failures are retried by the provider layer.
func translateCueBatch(ctx context.Context, complete ai.CompleteFunc, segments []map[string]any, terms []ai.GlossaryTerm, preceding string, onRetry func(attempt, replyRunes int, err error), onSplit func(leftSize, rightSize int)) ([]map[string]any, error) {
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
		translated, err := ai.TranslateCueBatch(counted, segments, terms, preceding)
		if err == nil {
			return translated, nil
		}
		var format *ai.TranslationFormatError
		if calls != 1 || !errors.As(err, &format) {
			return nil, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if len(segments) > 1 {
			middle := len(segments) / 2
			if onSplit != nil {
				onSplit(middle, len(segments)-middle)
			}
			left, err := translateCueBatch(ctx, complete, segments[:middle], terms, preceding, onRetry, onSplit)
			if err != nil {
				return nil, err
			}
			rightContext := preceding
			contextStart := middle - 4
			if contextStart < 0 {
				contextStart = 0
			}
			contextParts := []string{}
			if rightContext != "" {
				contextParts = append(contextParts, rightContext)
			}
			for _, segment := range segments[contextStart:middle] {
				if text := textOf(segment["source_text"]); text != "" {
					contextParts = append(contextParts, text)
				}
			}
			right, err := translateCueBatch(ctx, complete, segments[middle:], terms, strings.Join(contextParts, " "), onRetry, onSplit)
			if err != nil {
				return nil, err
			}
			return append(left, right...), nil
		}
		if attempt >= ai.TranslationRetryLimit {
			return nil, err
		}
		if onRetry != nil {
			onRetry(attempt+1, replyRunes, err)
		}
	}
}

// translateRetryMessage is the job-log line for a repeated batch. It reports
// the length of the unreadable reply, never its content.
func translateRetryMessage(batch, total, attempt, replyRunes int, err error) string {
	return fmt.Sprintf("第 %d／%d 批翻譯結果無法使用（回應 %d 字元）；第 %d 次額外重試即將進行。錯誤：%v", batch, total, replyRunes, attempt, err)
}

func translateSplitMessage(batch, total, leftSize, rightSize int) string {
	return fmt.Sprintf("第 %d／%d 批翻譯回覆無法解析，將拆成前 %d 段與後 %d 段字幕分批重試。", batch, total, leftSize, rightSize)
}
