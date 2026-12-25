package ai

import (
	"reflect"
	"strings"
	"testing"
)

// talkOf is a talk with a line every ten seconds.
func talkOf(lines ...string) []map[string]any {
	rows := []map[string]any{}
	for i, line := range lines {
		rows = append(rows, map[string]any{"id": int64(i + 1), "start_ms": int64(i) * 10000, "end_ms": int64(i)*10000 + 9000, "source_text": line, "translated_text": ""})
	}
	return rows
}

var priceTalk = talkOf(
	"大家好，今天談高價成交。", "第一步是建立信任感。", "客戶信任你才願意聽你說話。", "很多人一開口就報價格。", "這樣客戶只會跟別人比價。",
	"所以先問客戶的痛點。", "痛點問得越深，成交越容易。", "接著說明你的解決方案。", "方案要對應剛才問到的痛點。", "最後才談價格與付款方式。",
	"分期付款可以降低門檻。", "如果客戶說太貴，先不要降價。", "請他說出是跟什麼比較。", "售後服務也是信任感的一部分。", "今天就先講到這裡。")

func TestTimesOfAnAnswerPointToWhatItSays(t *testing.T) {
	for name, c := range map[string]struct{ answer, want string }{
		"right ones stay":                      {"- **先建立信任感**：客戶信任你才願意聽你說話 [00:00:10–00:00:29]", "- **先建立信任感**：客戶信任你才願意聽你說話 [00:00:10–00:00:29]"},
		"another passage says it":              {"- 如果客戶說太貴，先不要降價 [00:00:20]", "- 如果客戶說太貴，先不要降價 [00:01:50]"},
		"minutes written as hours":             {"- 分期付款可以降低門檻 [01:40:00]", "- 分期付款可以降低門檻 [00:01:40]"},
		"behind the end, but the talk says it": {"- 先問客戶的痛點，痛點問得越深成交越容易 [09:00:00–09:20:00]", "- 先問客戶的痛點，痛點問得越深成交越容易 [00:00:50–00:01:09]"},
		"behind the end, and nobody said it":   {"- 記得多喝水多運動 [09:00:00]。", "- 記得多喝水多運動。"},
		"a heading speaks for its list":        {"### 1. 付款 [00:00:00–00:00:09]\n\n- 分期付款可以降低門檻\n- 最後才談價格與付款方式", "### 1. 付款 [00:01:30–00:01:49]\n\n- 分期付款可以降低門檻\n- 最後才談價格與付款方式"},
		"two times in one mark":                {"- 先建立信任感，最後才談價格與付款方式 [00:00:10、00:01:30]", "- 先建立信任感，最後才談價格與付款方式 [00:00:10、00:01:30]"},
		"a clock in the text":                  {"- 早上（8:30）開始上課，先建立信任感 [00:00:10]", "- 早上（8:30）開始上課，先建立信任感 [00:00:10]"},
		"only its end is behind the end":       {"- 售後服務也是信任感的一部分 [00:02:10–00:02:45]", "- 售後服務也是信任感的一部分 [00:02:10–00:02:45]"},
		"several passages":                     {"- 分期付款可以降低門檻，最後才談價格與付款方式 [00:00:00–00:00:05, 00:00:20–00:00:25]", "- 分期付款可以降低門檻，最後才談價格與付款方式 [00:01:30–00:01:49]"},
		"code is left alone":                   {"```\nt = [09:00:00]\n```", "```\nt = [09:00:00]\n```"},
		"nothing to compare with":              {"- See the first part [00:00:20]", "- See the first part [00:00:20]"},
	} {
		if got, _ := IndexEvidence(priceTalk, 150000).Ground(c.answer); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

// A translated talk is compared with what the viewer reads.
func TestTimesOfAnAnswerInAnotherLanguage(t *testing.T) {
	rows := talkOf("Trust comes first.", "Then ask what hurts.", "Never lower the price.")
	for i, text := range []string{"信任感最重要。", "接著詢問客戶的痛點。", "絕對不要降低價格。"} {
		rows[i]["translated_text"] = text
	}
	if got, _ := IndexEvidence(rows, 30000).Ground("- 絕對不要降低價格 [00:00:00]"); got != "- 絕對不要降低價格 [00:00:20]" {
		t.Error(got)
	}
	for i := range rows {
		rows[i]["translated_text"] = ""
	}
	if got, _ := IndexEvidence(rows, 30000).Ground("- 絕對不要降低價格 [00:00:00]"); got != "- 絕對不要降低價格 [00:00:00]" {
		t.Errorf("without a translation there is nothing to compare: %s", got)
	}
}

func TestAnswerNamesItsOwnSources(t *testing.T) {
	_, cited := IndexEvidence(priceTalk, 150000).Ground("## 重點\n\n- 先問客戶的痛點 [00:00:50–00:01:09]\n- 分期付款可以降低門檻 [00:01:40]\n- 痛點問得越深，成交越容易 [00:01:00]")
	ids := []any{}
	for _, row := range cited {
		ids = append(ids, row["id"])
	}
	if !reflect.DeepEqual(ids, []any{int64(6), int64(7), int64(11)}) {
		t.Errorf("sources %v", ids)
	}
	if _, cited := IndexEvidence(priceTalk, 150000).Ground("影片沒有提到講者的名字。"); len(cited) != 0 {
		t.Errorf("nobody said that: %v", cited)
	}
	if _, cited := IndexEvidence(priceTalk, 150000).Ground("可以。分期付款能降低門檻。"); len(cited) != 1 || cited[0]["id"] != int64(11) {
		t.Errorf("an answer without times still rests on a line: %v", cited)
	}
	if got, cited := IndexEvidence(nil, 0).Ground("答案 [00:00:10]"); got != "答案 [00:00:10]" || len(cited) != 0 {
		t.Errorf("%s %v", got, cited)
	}
	many := strings.Repeat("- 第一步是建立信任感 [00:00:10]\n", 3)
	if _, cited := IndexEvidence(priceTalk, 150000).Ground(many); len(cited) != 1 {
		t.Errorf("one line, cited three times: %v", cited)
	}
}

// Times are written in whole seconds. The line that begins within that second is meant,
// not the one that ends in it.
func TestSourceIsTheLineThatBeginsThere(t *testing.T) {
	rows := talkOf("先講信任感。", "再講客戶的痛點。", "最後談價格。")
	for i := range rows {
		rows[i]["start_ms"], rows[i]["end_ms"] = int64(i)*10000+900, int64(i)*10000+10800
	}
	for answer, want := range map[string]int64{"- 客戶的痛點 [00:00:10]": 2, "- 接著是這個 [00:00:10]": 2, "- 最後談到價格 [00:00:20–00:00:30]": 3} {
		if _, cited := IndexEvidence(rows, 31000).Ground(answer); len(cited) != 1 || cited[0]["id"] != want {
			t.Errorf("%s rests on %v", answer, cited)
		}
	}
}
