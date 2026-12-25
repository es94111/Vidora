package ai

import (
	"slices"
	"testing"
)

// A summary has to repeat the titles of the chapters, and somebody else counted what they
// name. Only what the summary says itself has to be in the transcript.
func TestChapterTitlesAreNoClaims(t *testing.T) {
	rows := []map[string]any{
		{"start_ms": 0, "end_ms": 60000, "source_text": "先下載，再安裝，然後上傳，最後下指令。"},
		{"start_ms": 60000, "end_ms": 120000, "source_text": "這支影片剪了 20 分鐘。"},
	}
	proof := indexReadingProof(rows, "[00:00:00] 四步驟總結與 12 個建議\n[00:01:00] 剪輯時間\n")
	full := func(chapters string) string {
		return "## 核心結論\n照順序做就好。\n\n## 章節重點\n" + chapters + "\n\n## 關鍵引述\n無\n\n## 行動項目\n無"
	}
	const second = "\n### [00:01:00] 剪輯時間\n- 剪了 20 分鐘。"
	for name, c := range map[string]struct {
		body  string
		fault bool
	}{
		"as a heading":              {"### [00:00:00] 四步驟總結與 12 個建議\n- 先下載再安裝。" + second, false},
		"in a list":                 {"- [00:00:00] 四步驟總結與 12 個建議\n  - 先下載再安裝。" + second, false},
		"in bold":                   {"- **[00:00:00] 四步驟總結與 12 個建議**\n  - 先下載再安裝。" + second, false},
		"a title of its own":        {"### [00:00:00] 十五步驟總結\n- 先下載再安裝。" + second, true},
		"a count below the heading": {"### [00:00:00] 四步驟總結與 12 個建議\n- 講者給了 12 個建議。" + second, true},
		"the title and a claim":     {"- [00:00:00] 四步驟總結與 12 個建議：共花 45 分鐘。" + second, true},
	} {
		faults := proof.fieldFaults("summary_full_zh", full(c.body))
		if got := slices.ContainsFunc(faults, func(f readingFault) bool { return f.reason == "重要數字或單位沒有原文依據" }); got != c.fault {
			t.Errorf("%s: %+v", name, faults)
		}
	}
}
