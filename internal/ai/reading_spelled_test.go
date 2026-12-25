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

// 五千多 is 5,000 多, and 破百萬 is 破 100 萬: a number may be round on both sides.
func TestSpokenRoundNumbersSupportWrittenOnes(t *testing.T) {
	proof := indexReadingProof([]map[string]any{
		{"start_ms": 0, "end_ms": 60000, "source_text": "這篇文章有五千多個讚，流量已經破百萬了。"},
	}, "[00:00:00] 數字\n")
	for claim, supported := range map[string]bool{
		"文章有 5,000 多個讚。": true, "流量破 100 萬。": true, "文章有 6,000 多個讚。": false, "流量破 200 萬。": false,
	} {
		if faults := proof.fieldFaults("summary_zh", claim); (len(faults) == 0) != supported {
			t.Errorf("%s: %+v", claim, faults)
		}
	}
}

// 把 Facebook 做一個起來 gives Facebook no figure that a summary could change.
func TestAnArticleIsNoFigureOfAName(t *testing.T) {
	proof := indexReadingProof([]map[string]any{
		{"start_ms": 0, "end_ms": 60000, "source_text": "你先把 Facebook 做一個起來。Podcast 有 30 集，錄了 40 次。我們四年前搬家。"},
	}, "[00:00:00] 貼文\n")
	for claim, reason := range map[string]string{
		"講者分析自己的 Facebook 貼文：內容寫四年前搬家": "",
		"Podcast 有 30 集": "",
		"Podcast 有 40 集": "數字與原文對象不符",
	} {
		var got []string
		for _, f := range proof.fieldFaults("summary_zh", claim+"。") {
			got = append(got, f.reason)
		}
		if strings.Join(got, "、") != reason {
			t.Errorf("%s: %v, want %q", claim, got, reason)
		}
	}
}
