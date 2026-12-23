package ai

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func alignRows(pairs ...string) (rows, drafts []map[string]any) {
	for i := 0; i+1 < len(pairs); i += 2 {
		rows = append(rows, map[string]any{"id": i/2 + 1, "source_text": pairs[i], "start_ms": i * 1000, "end_ms": i*1000 + 1800,
			TranslationContextKey: map[string]string{}})
		drafts = append(drafts, map[string]any{"id": i/2 + 1, "text": pairs[i+1]})
	}
	return rows, drafts
}

func misplacedRows(rows, drafts []map[string]any) []int {
	var found []int
	for _, item := range newAlignment(rows, drafts).misplaced() {
		if !slices.Contains(found, item.row) {
			found = append(found, item.row)
		}
	}
	slices.Sort(found)
	return found
}

func TestNeighbourContentIsFound(t *testing.T) {
	for name, tc := range map[string]struct {
		pairs []string
		want  []int
	}{
		"next sentence added": {[]string{
			"I always loved this binary red and green.", "我一直很喜歡這種紅綠分明的感覺，能說這個程式不能用，我修好錯誤就好了",
			"It's relaxing to say, this program doesn't work, I fix a bug.", "能說這個程式不能用，我修好錯誤就好了，很放鬆",
		}, []int{0, 1}},
		"previous sentence repeated": {[]string{
			"We rebuilt everything in fifteen minutes.", "我們在 15 分鐘內重做了全部內容",
			"And it was absolutely clear.", "我們在 15 分鐘內重做了全部內容，一切都很清楚",
		}, []int{0, 1}},
		"clean": {[]string{
			"How could you destroy it?", "你怎麼能毀掉它？",
			"So I huffed my way home and came in the next morning.", "我氣沖沖地回家，隔天早上再進來",
		}, nil},
		"the speaker repeats the line": {[]string{
			"Measure before you change anything.", "更改任何內容之前先測量",
			"Again, measure before you change anything.", "再說一次，更改任何內容之前先測量",
		}, nil},
		"short answers": {[]string{"Okay.", "好的", "Okay, sure.", "好的，沒問題"}, nil},
		"Chinese source": {[]string{
			"先测量再修改任何内容", "先測量再修改任何內容", "再说一次先测量再修改任何内容", "再說一次先測量再修改任何內容",
		}, nil},
	} {
		rows, drafts := alignRows(tc.pairs...)
		if got := misplacedRows(rows, drafts); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// The other sentences of a talk show how its words are translated. That is
// enough to see that a row speaks about its neighbour without repeating it.
func TestTalkIsItsOwnDictionary(t *testing.T) {
	pairs := []string{
		"The castle needs a gardener.", "這座城堡需要一位園丁",
		"A gardener plants seeds.", "園丁會播下種子",
		"Every castle has a tower.", "每座城堡都有高塔",
		"Seeds sleep all winter.", "種子整個冬天都在沉睡",
		"The tower is cold.", "高塔裡面很冷",
		"Winter is over.", "冬天結束了",
		"We buy seeds in winter.", "我們會在冬天購買種子",
		"The tower belongs to the castle.", "高塔屬於城堡",
		"Our gardener is happy.", "我們的園丁很開心",
	}
	rows, drafts := alignRows(pairs...)
	if got := misplacedRows(rows, drafts); len(got) != 0 {
		t.Fatalf("clean talk flagged: %v", got)
	}
	drafts[6]["text"] = "城堡擁有那座高塔"
	if got := misplacedRows(rows, drafts); !slices.Contains(got, 6) {
		t.Fatalf("shifted row not found: %v", got)
	}
}

// scriptedAnswers replies to every requested source and records the requests.
type scriptedAnswers struct {
	answers map[string]string
	prompts []string
}

func (s *scriptedAnswers) complete(messages []Message, _ bool) (string, error) {
	prompt := messages[len(messages)-1].Content.(string)
	s.prompts = append(s.prompts, prompt)
	var items []map[string]any
	_, payload, _ := strings.Cut(prompt, "待翻譯片段：\n")
	if err := json.Unmarshal([]byte(payload), &items); err != nil {
		return "", err
	}
	var parts []string
	for _, item := range items {
		if text, ok := s.answers[item["text"].(string)]; ok {
			parts = append(parts, fmt.Sprintf(`{"id":%v,"text":%q}`, item["id"], text))
		}
	}
	return `{"translations":[` + strings.Join(parts, ",") + `]}`, nil
}

func TestRepairTranslatesMisplacedRowsAlone(t *testing.T) {
	rows, drafts := alignRows(
		"How could you destroy it?", "你怎麼能毀掉它，我氣沖沖地回家，隔天早上又來上班",
		"So I huffed my way home and came in the next morning.", "我們大約花 15 分鐘把所有東西重新做好",
		"We rebuilt everything in about fifteen minutes.", "我們大約花 15 分鐘就把所有東西重新做好",
		"It was clear.", "一切都很清楚")
	script := &scriptedAnswers{answers: map[string]string{
		"How could you destroy it?":                             "你怎麼能毀掉它？",
		"So I huffed my way home and came in the next morning.": "我氣沖沖地回家，隔天早上再進來",
		"We rebuilt everything in about fifteen minutes.":       "我們大約花 15 分鐘就把一切重新做好",
	}}
	got, stats, err := RepairTranslations(script.complete, rows, drafts, nil, 8)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"你怎麼能毀掉它？", "我氣沖沖地回家，隔天早上再進來", "我們大約花 15 分鐘就把所有東西重新做好", "一切都很清楚"}
	for i, row := range got {
		if row["text"] != want[i] {
			t.Errorf("row %d = %q, want %q", i+1, row["text"], want[i])
		}
	}
	if stats.Repaired != 2 || drafts[0]["text"] == want[0] {
		t.Errorf("stats %+v; the caller's drafts must stay as they were", stats)
	}
	for _, prompt := range script.prompts {
		if strings.Count(prompt, `"id"`) != 2 { // the example and one row
			t.Errorf("a row was not asked for alone: %s", prompt)
		}
	}
}

func TestRepairKeepsTheDraftWhenNothingBetterComesBack(t *testing.T) {
	pairs := []string{
		"It cost 50 dollars, not more.", "只花了 50 美元，隔天早上我們又把它賣掉了",
		"We sold it the next morning.", "隔天早上我們又把它賣掉了",
	}
	for name, answers := range map[string]map[string]string{
		"no reply":      {},
		"still repeats": {pairs[0]: "它花了 50 美元，隔天早上我們又把它賣掉了", pairs[2]: "隔天早上我們又把它賣掉"},
		"wrong number":  {pairs[0]: "只花了 80 美元", pairs[2]: "隔天早上我們又把它賣掉了"},
	} {
		rows, drafts := alignRows(pairs...)
		script := &scriptedAnswers{answers: answers}
		got, stats, err := RepairTranslations(script.complete, rows, drafts, nil, 8)
		if err != nil || stats.Repaired != 0 || got[0]["text"] != pairs[1] || got[1]["text"] != pairs[3] || len(script.prompts) != 2 {
			t.Errorf("%s: %v %+v %v, %d requests", name, got, stats, err, len(script.prompts))
		}
	}
	rows, drafts := alignRows(pairs...)
	script := &scriptedAnswers{}
	got, _, err := RepairTranslations(script.complete, rows, drafts, nil, 1)
	if err != nil || len(script.prompts) != 1 {
		t.Errorf("the request limit was ignored: %d, %v", len(script.prompts), err)
	}
	// Only the row that the limit left over is asked for in the next pass.
	for range 2 {
		if got, _, err = RepairTranslations(script.complete, rows, got, nil, 8); err != nil || len(script.prompts) != 2 {
			t.Errorf("an unchanged row was asked for again: %d, %v", len(script.prompts), err)
		}
	}
}

func TestReviewCannotBringInTheNeighbour(t *testing.T) {
	rows, drafts := alignRows(
		"How could you destroy it?", "你怎麼能毀掉它？",
		"So I huffed my way home and came in the next morning.", "我氣沖沖地回家，隔天早上再進來")
	script := &scriptedAnswers{answers: map[string]string{
		"How could you destroy it?":                             "你怎麼能毀掉它？我氣沖沖地回家，隔天早上又再進來",
		"So I huffed my way home and came in the next morning.": "我氣沖沖地回家，隔天早上再進來",
	}}
	var stats ReviewStats
	got, err := ReviewTranslationBatch(script.complete, rows, drafts, nil, 1, &stats)
	if err != nil || got[0]["text"] != "你怎麼能毀掉它？" || stats.Reasons[issueRepeated] == 0 {
		t.Fatalf("%v %+v %v", got, stats, err)
	}
}

// When both rows hold both sentences, each answer alone still says what the
// other, wrong row says. Only together they are right.
func TestRepairOfTwoRowsThatBothHoldBoth(t *testing.T) {
	both := "她終於毀掉那台老機器，他那天晚上氣沖沖地回家"
	rows, drafts := alignRows("She finally destroyed the old machine.", both, "So he huffed his way home that night.", both)
	script := &scriptedAnswers{answers: map[string]string{textOf(rows[0]["source_text"]): "她終於毀掉那台老機器", textOf(rows[1]["source_text"]): "他那天晚上氣沖沖地回家"}}
	got, stats, err := RepairTranslations(script.complete, rows, drafts, nil, 8)
	if err != nil || got[0]["text"] != "她終於毀掉那台老機器" || got[1]["text"] != "他那天晚上氣沖沖地回家" || stats.Repaired != 2 || len(script.prompts) != 2 {
		t.Errorf("%v %+v %v, %d requests", got, stats, err, len(script.prompts))
	}
}

func TestRepairLosesNeitherTextNorTheOwnersTerm(t *testing.T) {
	long := "She finally destroyed the machine she had built with her own hands, and nobody in the village ever said a word about it."
	for name, tc := range map[string]struct {
		source, prior, answer string
		glossary              []GlossaryTerm
	}{
		"half a sentence": {long, "她終於毀掉親手打造的機器，村裡沒有人再提過這件事，他那天晚上氣沖沖地回家", "她毀了機器", nil},
		"the owner's term": {"We raise the gain before the show starts.", "演出前我們先調高增益，他那天晚上氣沖沖地回家", "演出開始前我們先提高收益",
			[]GlossaryTerm{{Source: "gain", Target: "增益"}}},
	} {
		rows, drafts := alignRows(tc.source, tc.prior, "So he huffed his way home that night.", "他那天晚上氣沖沖地回家")
		script := &scriptedAnswers{answers: map[string]string{tc.source: tc.answer, textOf(rows[1]["source_text"]): "他那天晚上氣沖沖地回家"}}
		got, _, err := RepairTranslations(script.complete, rows, drafts, tc.glossary, 8)
		if err != nil || got[0]["text"] != tc.prior {
			t.Errorf("%s: %v, %v", name, got[0]["text"], err)
		}
	}
}

// A fixed wording that this talk does not take is asked for three times, not in
// every row, and never before a row that stands in the wrong place.
func TestUnfitWordingDoesNotUseUpTheRepairs(t *testing.T) {
	var pairs []string
	for i := range 14 {
		pairs = append(pairs, fmt.Sprintf("Their craft number %c is old.", 'a'+i), fmt.Sprintf("他們的第%c門手藝很古老", rune(0x4E00+i*97)))
	}
	pairs = append(pairs, "She destroyed it at last.", "她終於毀掉它，他那天晚上氣沖沖地回家", "So he huffed his way home that night.", "他那天晚上氣沖沖地回家")
	rows, drafts := alignRows(pairs...)
	script := &scriptedAnswers{answers: map[string]string{"She destroyed it at last.": "她終於毀掉它"}}
	got, stats, err := RepairTranslations(script.complete, rows, drafts, []GlossaryTerm{{Source: "craft", Target: "工藝", Kind: "比喻"}}, 20)
	if err != nil || got[14]["text"] != "她終於毀掉它" {
		t.Errorf("the repeated sentence was not repaired: %v, %v", got[14]["text"], err)
	}
	if stats.Reasons[issueWording] != maxWordingRefusals {
		t.Errorf("%d requests for a wording nobody takes", stats.Reasons[issueWording])
	}
}

// Rows that the reviewer left out are asked for together, however far apart.
func TestReviewRetryDoesNotMixDistantRows(t *testing.T) {
	var pairs []string
	for i := range 10 {
		pairs = append(pairs, fmt.Sprintf("Plain sentence about %s.", strings.Repeat(string(rune('b'+i)), 4)), "這一句只談到"+strings.Repeat(string(rune(0x6A00+i*7)), 3))
	}
	pairs[4], pairs[5] = "She finally destroyed the old machine.", "她終於毀掉那台老機器"
	pairs[16], pairs[17] = "We went back to the village by boat.", "我們搭船回到村子裡"
	rows, drafts := alignRows(pairs...)
	calls := 0
	complete := func([]Message, bool) (string, error) {
		calls++
		var parts []string
		for i, draft := range drafts {
			text, far := textOf(draft["text"]), i == 2 || i == 8
			if calls <= 2 && far != (calls == 2) {
				continue
			}
			if calls == 2 && i == 2 {
				text = pairs[17]
			}
			parts = append(parts, fmt.Sprintf(`{"id":%d,"text":%q}`, i+1, text))
		}
		return `{"translations":[` + strings.Join(parts, ",") + `]}`, nil
	}
	var stats ReviewStats
	got, err := ReviewTranslationBatch(complete, rows, drafts, nil, 1, &stats)
	if err != nil || textOf(got[2]["text"]) != pairs[5] {
		t.Errorf("a right line became %q, %v", got[2]["text"], err)
	}
}
