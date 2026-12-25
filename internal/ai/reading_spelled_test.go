package ai

import (
	"strings"
	"testing"
)

// People say 五十小時 and 萬分之一, a summary writes 50 小時 and 1/10,000. Both are the
// same fact; another value or another unit is not.
func TestSpokenNumbersSupportWrittenOnes(t *testing.T) {
	proof := indexReadingProof([]map[string]any{
		{"start_ms": 0, "end_ms": 60000, "source_text": "我一個禮拜練琴五十小時，休息四個小時。"},
		{"start_ms": 60000, "end_ms": 120000, "source_text": "中獎的機率是萬分之一，每次跑二十五公里。"},
	}, "[00:00:00] 練琴\n")
	for claim, reason := range map[string]string{
		"每週練琴 50 小時。":     "",
		"中間休息 4 小時。":      "",
		"每次跑 25 公里。":      "",
		"中獎機率約 1/10,000。": "",
		"每週練琴 60 小時。":     "計量單位沒有原文依據",
		"每週練琴 50 分鐘。":     "計量單位沒有原文依據",
		"每次跑 25 公尺。":      "計量單位沒有原文依據",
		"中獎機率約 1/20,000。": "重要數字或單位沒有原文依據",
	} {
		var got []string
		for _, f := range proof.fieldFaults("summary_zh", claim) {
			got = append(got, f.reason)
		}
		if reason == "" && len(got) > 0 || reason != "" && !strings.Contains(strings.Join(got, "、"), reason) {
			t.Errorf("%s: %v, want %q", claim, got, reason)
		}
	}
}
