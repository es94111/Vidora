package corrections_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/corrections"
)

func TestDictionaryLines(t *testing.T) {
	text := strings.Join([]string{
		"王小名,王曉名， 王曉銘 、王孝明 > 王曉明", "", "扣八  尼提斯→Kubernetes", `"好,謝謝" -> 好，謝謝大家`, "甲 => 乙", "丙＞丁",
	}, "\n")
	rules, problems := corrections.ParseDictionary(text, false)
	want := []corrections.Rule{
		{Source: "王小名", Target: "王曉明"}, {Source: "王曉名", Target: "王曉明"}, {Source: "王曉銘", Target: "王曉明"}, {Source: "王孝明", Target: "王曉明"},
		{Source: "扣八 尼提斯", Target: "Kubernetes"}, {Source: "甲", Target: "乙"}, {Source: "丙", Target: "丁"},
	}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("rules %+v", rules)
	}
	// Only quotation marks tell a comma in a word from one between two words.
	if len(problems) != 1 || problems[0].Line != 4 || !strings.Contains(problems[0].Reason, "引號") {
		t.Errorf("problems %+v", problems)
	}
}

func TestDictionaryProblemsNameTheLine(t *testing.T) {
	long := strings.Repeat("長", corrections.MaxFieldLength+1)
	for text, reason := range map[string]string{
		"王小名":          "少了「>」",
		"> 王曉明":        "左邊",
		"王小名 >":        "右邊",
		"甲 > 乙 > 丙":    "只能有一個「>」",
		"甲 > 甲":        "相同",
		"甲 > 乙\n甲 > 丙": "兩個不同的正確文字",
		long + " > 乙":  "120",
		`"沒有結尾 > 乙`:    "引號",
	} {
		rules, problems := corrections.ParseDictionary(text, false)
		if len(problems) != 1 || problems[0].Line != strings.Count(text, "\n")+1 || !strings.Contains(problems[0].Reason, reason) {
			t.Errorf("%.20q: rules %+v, problems %+v, want %q", text, rules, problems, reason)
		}
	}
}

// For the proofreading a line may only name words that are right.
func TestRightWordsAlone(t *testing.T) {
	rules, problems := corrections.ParseDictionary("林語辰、王曉明\n人文 > 仁文\n甲 > 甲", true)
	want := []corrections.Rule{{Source: "林語辰", Target: "林語辰"}, {Source: "王曉明", Target: "王曉明"}, {Source: "人文", Target: "仁文"}, {Source: "甲", Target: "甲"}}
	if !reflect.DeepEqual(rules, want) || len(problems) != 0 {
		t.Errorf("rules %+v, problems %+v", rules, problems)
	}
}

// What the page shows can be edited and read again.
func TestDictionaryTextReadsBack(t *testing.T) {
	rules := []corrections.Rule{
		{Source: "乙二", Target: "乙"}, {Source: "好,謝謝", Target: "好，謝謝"}, {Source: "人文", Target: "仁文"}, {Source: "仁聞", Target: "仁文"}, {Source: "仁文", Target: "仁文"}, {Source: "林語辰", Target: "林語辰"},
	}
	entries := corrections.Entries(rules)
	text := corrections.FormatDictionary(entries)
	if want := "乙二 > 乙\n人文,仁聞 > 仁文\n\"好,謝謝\" > \"好，謝謝\"\n林語辰"; text != want {
		t.Errorf("text\n%s\nwant\n%s", text, want)
	}
	again, problems := corrections.ParseDictionary(text, true)
	if len(problems) != 0 || corrections.FormatDictionary(corrections.Entries(again)) != text {
		t.Errorf("read back %+v, problems %+v", again, problems)
	}
}

func TestDictionaryLiteralQuotesRoundTrip(t *testing.T) {
	want := []corrections.Entry{{Wrong: []string{"A,\"B\"", "C>D"}, Right: "“資料”"}}
	rules, problems := corrections.ParseDictionary(corrections.FormatDictionary(want), false)
	if len(problems) != 0 || !reflect.DeepEqual(corrections.Entries(rules), want) {
		t.Fatalf("rules %+v, problems %+v", rules, problems)
	}
}
