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

func safeModelLabel(model string) string {
	if !modelLabel.MatchString(model) || strings.Contains(model, "://") || strings.HasPrefix(model, "sk-") {
		model = "自訂模型"
	}
	return model
}

func logQualitySettings(ctx context.Context, job *jobs.Context, stage, model string) {
	job.Note(ctx, fmt.Sprintf("處理階段 %s，模型 %s，提示詞 %s，翻譯與摘要設定 %d 輪。", stage, safeModelLabel(model), ai.QualityPromptVersion, reviewRounds(job)))
}

var errReviewRounds = errors.New("AI 複審輪數只支援 0、1 或 2。")

func pinBodyReviewRounds(params, body map[string]any) error {
	rounds, err := bodyReviewRounds(body)
	if err != nil {
		return err
	}
	params["review_rounds"] = rounds
	return nil
}

func bodyReviewRounds(body map[string]any) (int, error) {
	raw, present := body["review_rounds"]
	if !present {
		return store.DefaultReviewRounds, nil
	}
	if rounds, ok := bodyDigit(raw, ai.MaxReviewRounds); ok {
		return rounds, nil
	}
	return 0, errReviewRounds
}

// bodyDigit reads a whole number from 0 to most, at most 9, out of a JSON body.
// JSON Schema accepts 1.0 and 1e0 as integers. Digits are compared exactly:
// rounding a fractional value could enable paid work.
func bodyDigit(raw any, most int) (int, bool) {
	n, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	mantissa, exponent, scientific := strings.Cut(strings.ToLower(n.String()), "e")
	if strings.Trim(mantissa, "-0.") == "" {
		return 0, true
	}
	power := 0
	if scientific {
		var err error
		if power, err = strconv.Atoi(exponent); err != nil {
			return 0, false
		}
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	significant := strings.TrimRight(digits, "0")
	trailingZeros := len(digits) - len(significant)
	if power != len(fraction)-trailingZeros {
		return 0, false
	}
	return parseDigit(significant, most)
}

// parseDigit reads one digit from 0 to most.
func parseDigit(value string, most int) (int, bool) {
	if len(value) != 1 || value[0] < '0' || int(value[0]-'0') > most {
		return 0, false
	}
	return int(value[0] - '0'), true
}

func reviewRounds(job *jobs.Context) int {
	return min(ai.MaxReviewRounds, int(numberOf(job.Params["review_rounds"])))
}

func reviewTranslations(ctx context.Context, job *jobs.Context, complete ai.CompleteFunc, input, drafts []map[string]any, terms []ai.GlossaryTerm) ([]map[string]any, error) {
	var err error
	for round := 1; round <= reviewRounds(job); round++ {
		if drafts, err = reviewRound(ctx, job, complete, input, drafts, terms, round); err != nil {
			return nil, err
		}
	}
	if reviewRounds(job) == 0 {
		if drafts, err = retryChangedMeaning(ctx, job, complete, input, drafts, terms); err != nil {
			return nil, err
		}
	}
	return markDoubtedTranslations(ctx, job, input, drafts, terms), nil
}

// reviewRound returns the drafts with every accepted revision. It only fails
// when the job has to stop.
func reviewRound(ctx context.Context, job *jobs.Context, complete ai.CompleteFunc, input, drafts []map[string]any, terms []ai.GlossaryTerm, round int) ([]map[string]any, error) {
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
			message += fmt.Sprintf("補修後仍未通過的原因 %v。", stats.Unresolved)
			job.Warn(ctx, message)
		} else {
			job.Note(ctx, message)
		}
	}
	switch {
	case err == nil:
		return revised, nil
	case jobStopError(ctx, err):
		return nil, err
	case revised != nil:
		job.Warn(ctx, "局部補譯未完成，已保留通過複審的段落。")
		return revised, nil
	}
	job.Warn(ctx, fmt.Sprintf("第 %d 輪翻譯複審%s，這批保留上一版譯文並核對疑點。", round, ai.TranslationFailureReason(err)))
	return drafts, nil
}

// retryChangedMeaning gives standard processing, which has no review, one look
// at the cues whose translation states another fact than the source.
func retryChangedMeaning(ctx context.Context, job *jobs.Context, complete ai.CompleteFunc, input, drafts []map[string]any, terms []ai.GlossaryTerm) ([]map[string]any, error) {
	sources := rowsByID(input)
	var rows, changed []map[string]any
	for _, draft := range drafts {
		row, text := sources[numberOf(draft["id"])], textValue(draft["text"])
		if ai.MeaningChanged(ai.TranslationCueIssue(row, text, text, terms)) {
			rows, changed = append(rows, row), append(changed, draft)
		}
	}
	if len(rows) == 0 {
		return drafts, nil
	}
	job.Note(ctx, fmt.Sprintf("有 %d 段譯文可能改變原意，集中補譯一次。", len(rows)))
	changed, err := reviewRound(ctx, job, complete, rows, changed, terms, 1)
	if err != nil {
		return nil, err
	}
	repaired := rowsByID(changed)
	result := make([]map[string]any, len(drafts))
	for i, draft := range drafts {
		result[i] = draft
		if row := repaired[numberOf(draft["id"])]; row != nil {
			result[i] = row
		}
	}
	return result, nil
}

func rowsByID(rows []map[string]any) map[int64]map[string]any {
	byID := make(map[int64]map[string]any, len(rows))
	for _, row := range rows {
		byID[numberOf(row["id"])] = row
	}
	return byID
}

// translationDoubt is set on a translation that did not pass the checks.
const translationDoubt = "doubt"

// markDoubtedTranslations reports what the checks still find. It never drops a
// translation: a viewer is better served by a doubtful line than by none. The
// review only replaces a draft by a version without findings, so the draft is
// the best candidate. saveTranslatedBatch keeps existing text over a doubt.
func markDoubtedTranslations(ctx context.Context, job *jobs.Context, input, drafts []map[string]any, terms []ai.GlossaryTerm) []map[string]any {
	sources := rowsByID(input)
	issues := map[string]int{}
	var changed []int
	earliest := int64(0)
	for _, draft := range drafts {
		row, text := sources[numberOf(draft["id"])], textValue(draft["text"])
		issue := ai.TranslationCueIssue(row, text, text, terms)
		if issue == "" {
			continue
		}
		issues[issue]++
		draft[translationDoubt] = issue
		if ai.MeaningChanged(issue) {
			if start := numberOf(row["start_ms"]); len(changed) == 0 || start < earliest {
				earliest = start
			}
			changed = append(changed, int(numberOf(draft["id"])))
		}
	}
	if len(issues) == 0 {
		return drafts
	}
	message := fmt.Sprintf("譯文核對疑點 %v，仍採用目前最好的譯文。", issues)
	if len(changed) > 0 {
		message += fmt.Sprintf("其中 %d 段可能改變原意，請檢查（最早位於 %s，字幕 ID：%s）。", len(changed), clockText(earliest), ai.IDList(changed))
	}
	job.Warn(ctx, message)
	return drafts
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
