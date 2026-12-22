package captions

import (
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/segmentation"
)

// A source-only download must be independent of translation mappings. Keep
// whole sentences and dangling determiners together within two display lines.
func joinEnglishRows(rows []map[string]any, budget SplitBudget) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if len(out) > 0 {
			previous := out[len(out)-1]
			a, b := boundsOf(previous)
			c, d := boundsOf(row)
			left, right := strings.TrimSpace(stringOf(previous["source_text"])), strings.TrimSpace(stringOf(row["source_text"]))
			if a >= 0 && a < b && b <= c && c-b <= 500 && c < d && d-a <= 7000 && stringOf(previous["speaker"]) == stringOf(row["speaker"]) &&
				left != "" && right != "" && len(left)+len(right) <= 240 && !strings.ContainsAny(left+right, "\r\n") &&
				!strings.ContainsFunc(left+right, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) }) && !segmentation.HasSentenceBoundary(left) && len(segmentation.InternalSentenceBreaks(right)) == 0 &&
				(segmentation.WeakEnglishEnding(left) || (len(strings.Fields(left)) >= 3 && !strings.HasSuffix(left, ",") && !strings.HasSuffix(left, ":") && segmentation.EndsSentence(right))) &&
				segmentation.DisplayWidth(left+" "+right) <= 2*budgetWidth(budget.SourceWidth) {
				joined := cloneMap(previous)
				joined["source_text"] = JoinSourceWords([]string{left, right})
				joined["end_ms"] = d
				delete(joined, "word_timings")
				out[len(out)-1] = joined
				continue
			}
		}
		out = append(out, row)
	}
	return out
}
