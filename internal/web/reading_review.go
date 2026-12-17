package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
)

var modelLabel = regexp.MustCompile("^[A-Za-z0-9_.:/-]{1,96}$")

func noteQuality(ctx context.Context, job *jobs.Context, stage, model string) {
	if !modelLabel.MatchString(model) || strings.Contains(model, "://") || strings.HasPrefix(model, "sk-") {
		model = "自訂模型"
	}
	job.Note(ctx, fmt.Sprintf("處理階段 %s，模型 %s，提示詞 %s，翻譯與摘要設定 %d 輪。", stage, model, ai.QualityPromptVersion, reviewRounds(job)))
}

var errReviewRounds = errors.New("AI 複審輪數只支援 0、1 或 2。")

func pinBodyReviewRounds(params, body map[string]any) error {
	raw, present := body["review_rounds"]
	if !present {
		params["review_rounds"] = store.DefaultReviewRounds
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
		params["review_rounds"] = 0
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
	case "0", "1", "2":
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
	if reviewRounds(job) == 0 {
		// Do not issue quality repair calls for an opted-out or legacy job.
		sources := map[int64]string{}
		for _, row := range input {
			sources[numberOf(row["id"])] = textValue(row["source_text"])
		}
		issues := map[string]int{}
		for _, draft := range drafts {
			text := textValue(draft["text"])
			if issue := ai.TranslationIssue(sources[numberOf(draft["id"])], text, text, terms); issue != "" {
				issues[issue]++
			}
		}
		if len(issues) > 0 {
			job.Warn(ctx, fmt.Sprintf("未開啟翻譯複審，以下疑點保留初稿。%v。", issues))
		}
		return drafts, nil
	}
	for round := 1; round <= reviewRounds(job); round++ {
		if err := job.Check(ctx); err != nil {
			return nil, err
		}
		var stats ai.ReviewStats
		revised, err := ai.ReviewTranslationBatch(complete, input, drafts, terms, round, &stats)
		if stats.Checked > 0 && revised != nil {
			message := fmt.Sprintf("翻譯複審第 %d 輪，檢查 %d 段，標記 %d 段，補修 %d 段，沿用前稿 %d 段。", round, stats.Checked, stats.Flagged, stats.Repaired, stats.Flagged-stats.Repaired)
			if stats.Flagged > 0 {
				message += fmt.Sprintf("原因 %v。", stats.Reasons)
			}
			if stats.Flagged > stats.Repaired {
				job.Warn(ctx, message)
			} else {
				job.Note(ctx, message)
			}
		}
		if err != nil {
			if jobStopError(ctx, err) {
				return nil, err
			}
			if revised != nil {
				drafts = revised
				job.Warn(ctx, "局部補譯未完成，已保留通過複審的段落。")
				break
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
