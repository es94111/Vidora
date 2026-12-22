package web

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
)

// translateCueBatch retries unreadable single-cue replies and splits larger
// batches after a translation-format failure, including partial replies that
// remain incomplete after the library's recovery calls. Transport failures are
// retried by the provider layer. Every segment must be translated: a segment
// that still fails fails the whole batch.
func translateCueBatch(ctx context.Context, complete ai.CompleteFunc, segments []map[string]any, terms []ai.GlossaryTerm, preceding string, onRetry func(attempt, replyRunes int, err error), onSplit func(leftSize, rightSize int)) ([]map[string]any, error) {
	drafts, err := translateWholeBatch(ctx, complete, segments, terms, preceding, onRetry, onSplit)
	if err != nil {
		return nil, err
	}
	return repairDrafts(ctx, complete, segments, drafts, terms, draftRepairLimit)
}

// draftRepairLimit bounds the extra requests for rows of one batch that say
// what a neighbour says. Later checks see whatever is left.
const draftRepairLimit = 4

// repairDrafts never fails for the sake of a repair: the draft is still there.
func repairDrafts(ctx context.Context, complete ai.CompleteFunc, segments, drafts []map[string]any, terms []ai.GlossaryTerm, limit int) ([]map[string]any, error) {
	repaired, _, err := ai.RepairTranslations(complete, segments, nil, drafts, terms, limit)
	if err != nil && jobStopError(ctx, err) {
		return nil, err
	}
	return repaired, nil
}

func translateWholeBatch(ctx context.Context, complete ai.CompleteFunc, segments []map[string]any, terms []ai.GlossaryTerm, preceding string, onRetry func(attempt, replyRunes int, err error), onSplit func(leftSize, rightSize int)) ([]map[string]any, error) {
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
			left, err := translateWholeBatch(ctx, complete, segments[:middle], terms, preceding, onRetry, onSplit)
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
			right, err := translateWholeBatch(ctx, complete, segments[middle:], terms, strings.Join(contextParts, " "), onRetry, onSplit)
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

const (
	backgroundTranslationCallLimit = 8
	translationRepairBatchSize     = 5
)

type backgroundTranslationResult struct {
	translated []map[string]any
	unresolved []map[string]any
	lastErr    error
}

// translateCueBatchTolerant keeps validated cues from each reply and only
// spends the repair budget on unresolved IDs. A terminal provider error may
// accompany partial results that are still safe to persist.
func translateCueBatchTolerant(ctx context.Context, complete ai.CompleteFunc, segments []map[string]any, terms []ai.GlossaryTerm, preceding string, onRepair func(count int), onSplit func(leftSize, rightSize int)) (backgroundTranslationResult, error) {
	type request struct {
		segments []map[string]any
		textOnly bool
	}
	byID := make(map[int64]map[string]any, len(segments))
	pending := func() []map[string]any {
		var missing []map[string]any
		for _, segment := range segments {
			if strings.TrimSpace(textOf(segment["source_text"])) != "" && byID[numberOf(segment["id"])] == nil {
				missing = append(missing, segment)
			}
		}
		return missing
	}
	var outcome backgroundTranslationResult
	calls := 0
	run := func(queue []request) error {
		for len(queue) > 0 && calls < backgroundTranslationCallLimit {
			if err := ctx.Err(); err != nil {
				return err
			}
			next := queue[0]
			queue = queue[1:]
			counted := func(messages []ai.Message, jsonMode bool) (string, error) {
				calls++
				return complete(messages, jsonMode)
			}
			before := preceding
			if numberOf(next.segments[0]["id"]) != numberOf(segments[0]["id"]) {
				before = "" // the batch context belongs to its first row
			}
			replies, err := ai.TranslateCueBatchOnce(counted, next.segments, terms, before, next.textOnly)
			for _, result := range replies {
				if strings.TrimSpace(textValue(result["text"])) != "" {
					byID[numberOf(result["id"])] = result
				}
			}
			if err == nil {
				continue
			}
			var format *ai.TranslationFormatError
			overflow := ai.IsContextOverflow(err)
			if !overflow && !errors.As(err, &format) {
				return err
			}
			outcome.lastErr = err
			if replies == nil && len(next.segments) > 1 && calls < backgroundTranslationCallLimit {
				middle := len(next.segments) / 2
				if onSplit != nil {
					onSplit(middle, len(next.segments)-middle)
				}
				compact := next.textOnly || overflow
				queue = append(queue, request{next.segments[:middle], compact}, request{next.segments[middle:], compact})
			}
		}
		return ctx.Err()
	}

	err := run([]request{{segments: pending()}})
	if missing := pending(); err == nil && len(missing) > 0 && calls < backgroundTranslationCallLimit {
		if onRepair != nil {
			onRepair(len(missing))
		}
		err = run([]request{{missing, true}})
	}
	if missing := pending(); err == nil && len(missing) > 0 && calls < backgroundTranslationCallLimit {
		if onRepair != nil {
			onRepair(len(missing))
		}
		var final []request
		for chunk := range slices.Chunk(missing, translationRepairBatchSize) {
			final = append(final, request{chunk, true})
		}
		err = run(final)
	}
	outcome.unresolved = pending()
	for _, segment := range segments {
		if result := byID[numberOf(segment["id"])]; result != nil {
			outcome.translated = append(outcome.translated, result)
		}
	}
	if err == nil && len(outcome.translated) > 0 {
		limit := min(draftRepairLimit, backgroundTranslationCallLimit-calls)
		outcome.translated, err = repairDrafts(ctx, complete, segments, outcome.translated, terms, limit)
	}
	if err != nil && !jobStopError(ctx, err) {
		// The provider already handled transport retries. Replaying the job
		// stage would restart the logical-request budget for this batch.
		return outcome, &translationExhaustedError{message: "這批字幕的翻譯請求已停止。", cause: err}
	}
	return outcome, err
}

// translateRetryMessage is the job-log line for a repeated batch. It reports
// the length of the unreadable reply, never its content.
func translateRetryMessage(batch, total, attempt, replyRunes int, err error) string {
	return fmt.Sprintf("第 %d／%d 批翻譯結果無法使用（回應 %d 字元）；第 %d 次額外重試即將進行。錯誤：%v", batch, total, replyRunes, attempt, err)
}

func translateSplitMessage(batch, total, leftSize, rightSize int) string {
	return fmt.Sprintf("第 %d／%d 批翻譯回覆無法使用，將拆成前 %d 段與後 %d 段字幕分批重試。", batch, total, leftSize, rightSize)
}
