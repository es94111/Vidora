package web

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
)

// unresolvedSegmentLimit is how many single segments one top-level batch may
// leave without a translation before the failure is treated as systemic.
const unresolvedSegmentLimit = 3

// unresolvedSegments collects the segments a tolerant batch could not
// translate even after every retry and split.
type unresolvedSegments struct {
	segments []map[string]any
	lastErr  error
}

// translateCueBatch retries unreadable single-cue replies and splits larger
// batches after a translation-format failure, including partial replies that
// remain incomplete after the library's recovery calls. Transport failures are
// retried by the provider layer. Every segment must be translated: a segment
// that still fails fails the whole batch.
func translateCueBatch(ctx context.Context, complete ai.CompleteFunc, segments []map[string]any, terms []ai.GlossaryTerm, preceding string, onRetry func(attempt, replyRunes int, err error), onSplit func(leftSize, rightSize int)) ([]map[string]any, error) {
	return translateCueBatchWith(ctx, complete, segments, terms, preceding, onRetry, onSplit, nil)
}

// translateCueBatchTolerant is translateCueBatch for the background
// translation job: a single segment that still has no usable translation after
// every retry is returned as unresolved instead of failing the batch, so one
// stubborn cue never leaves the rest of the video untranslated. More than
// unresolvedSegmentLimit such segments, or a batch of two or more translatable
// segments that produced no translation at all, still fails with the format
// error. Transport errors and cancellation fail exactly as before.
func translateCueBatchTolerant(ctx context.Context, complete ai.CompleteFunc, segments []map[string]any, terms []ai.GlossaryTerm, preceding string, onRetry func(attempt, replyRunes int, err error), onSplit func(leftSize, rightSize int)) ([]map[string]any, []map[string]any, error) {
	skipped := &unresolvedSegments{}
	translated, err := translateCueBatchWith(ctx, complete, segments, terms, preceding, onRetry, onSplit, skipped)
	if err != nil {
		return nil, nil, err
	}
	if len(skipped.segments) > 0 {
		translatable, answered := 0, 0
		for _, segment := range segments {
			if strings.TrimSpace(textOf(segment["source_text"])) != "" {
				translatable++
			}
		}
		for _, result := range translated {
			if strings.TrimSpace(textValue(result["text"])) != "" {
				answered++
			}
		}
		if translatable >= 2 && answered == 0 {
			return nil, nil, skipped.lastErr
		}
	}
	return translated, skipped.segments, nil
}

func translateCueBatchWith(ctx context.Context, complete ai.CompleteFunc, segments []map[string]any, terms []ai.GlossaryTerm, preceding string, onRetry func(attempt, replyRunes int, err error), onSplit func(leftSize, rightSize int), skipped *unresolvedSegments) ([]map[string]any, error) {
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
		if !errors.As(err, &format) {
			return nil, err
		}
		if calls != 1 && len(segments) == 1 {
			return skipUnresolved(skipped, segments, err)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if len(segments) > 1 {
			middle := len(segments) / 2
			if onSplit != nil {
				onSplit(middle, len(segments)-middle)
			}
			left, err := translateCueBatchWith(ctx, complete, segments[:middle], terms, preceding, onRetry, onSplit, skipped)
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
			right, err := translateCueBatchWith(ctx, complete, segments[middle:], terms, strings.Join(contextParts, " "), onRetry, onSplit, skipped)
			if err != nil {
				return nil, err
			}
			return append(left, right...), nil
		}
		if attempt >= ai.TranslationRetryLimit {
			return skipUnresolved(skipped, segments, err)
		}
		if onRetry != nil {
			onRetry(attempt+1, replyRunes, err)
		}
	}
}

// skipUnresolved records a single segment that has no usable translation, or
// returns err when the batch is strict or already skipped its share.
func skipUnresolved(skipped *unresolvedSegments, segments []map[string]any, err error) ([]map[string]any, error) {
	if skipped == nil || len(skipped.segments) >= unresolvedSegmentLimit {
		return nil, err
	}
	skipped.segments = append(skipped.segments, segments...)
	skipped.lastErr = err
	return []map[string]any{}, nil
}

// translateRetryMessage is the job-log line for a repeated batch. It reports
// the length of the unreadable reply, never its content.
func translateRetryMessage(batch, total, attempt, replyRunes int, err error) string {
	return fmt.Sprintf("第 %d／%d 批翻譯結果無法使用（回應 %d 字元）；第 %d 次額外重試即將進行。錯誤：%v", batch, total, replyRunes, attempt, err)
}

func translateSplitMessage(batch, total, leftSize, rightSize int) string {
	return fmt.Sprintf("第 %d／%d 批翻譯回覆無法使用，將拆成前 %d 段與後 %d 段字幕分批重試。", batch, total, leftSize, rightSize)
}
