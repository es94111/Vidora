package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/jobs"
)

var errReviewRounds = errors.New("AI 複審輪數只支援 0、1 或 2。")

func pinBodyReviewRounds(params, body map[string]any) error {
	raw, present := body["review_rounds"]
	if !present {
		return nil
	}
	n, ok := raw.(json.Number)
	if !ok {
		return errReviewRounds
	}
	// JSON Schema accepts 1.0 and 1e0. Compare decimal digits exactly:
	// rounding a fractional value could enable a paid review.
	mantissa, exponent, scientific := strings.Cut(strings.ToLower(n.String()), "e")
	if strings.Trim(mantissa, "-0.") == "" {
		return nil
	}
	power := 0
	if scientific {
		var err error
		power, err = strconv.Atoi(exponent)
		if err != nil {
			return errReviewRounds
		}
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	significant := strings.TrimRight(digits, "0")
	trailingZeros := len(digits) - len(significant)
	if power != len(fraction)-trailingZeros {
		return errReviewRounds
	}
	return pinReviewRounds(params, significant)
}

func pinReviewRounds(params map[string]any, value string) error {
	switch value {
	case "0":
	case "1", "2":
		params["review_rounds"] = int(value[0] - '0')
	default:
		return errReviewRounds
	}
	return nil
}

func reviewRounds(job *jobs.Context) int {
	return min(ai.MaxReviewRounds, int(numberOf(job.Params["review_rounds"])))
}

func reviewTranslations(ctx context.Context, job *jobs.Context, complete ai.CompleteFunc, input, drafts []map[string]any, terms []ai.GlossaryTerm) ([]map[string]any, error) {
	for round := 1; round <= reviewRounds(job); round++ {
		if err := job.Check(ctx); err != nil {
			return nil, err
		}
		revised, err := ai.ReviewTranslations(complete, input, drafts, terms, round)
		if err != nil {
			if jobStopError(ctx, err) {
				return nil, err
			}
			job.Warn(ctx, fmt.Sprintf("第 %d 輪翻譯複審未通過，這批保留上一版譯文。", round))
			break
		}
		drafts = revised
	}
	return drafts, nil
}

// Pair a full translation with every source row it covers, once. Only use
// current chapter titles for navigation, not as evidence for new claims.
func (s *Server) readingEvidence(ctx context.Context, id string, owner *string, segments []map[string]any) ([]map[string]any, string, error) {
	cues, err := s.store.ListTranslationCues(ctx, id, owner)
	if err != nil {
		return nil, "", err
	}
	rows := captions.GroupedTranscript(segments, cues)
	chapters, err := s.store.GetChapters(ctx, id, owner)
	if err != nil {
		return nil, "", err
	}
	if chapters == nil || chapters["needs_update"] != false {
		return rows, "", nil
	}
	var index strings.Builder
	entries, _ := chapters["chapters"].([]any)
	for _, entry := range entries {
		chapter, _ := entry.(map[string]any)
		sec := numberOf(chapter["start_ms"]) / 1000
		fmt.Fprintf(&index, "[%02d:%02d:%02d] %s\n", sec/3600, sec/60%60, sec%60, textValue(chapter["title"]))
		if index.Len() > 12000 {
			break
		}
	}
	return rows, index.String(), nil
}
