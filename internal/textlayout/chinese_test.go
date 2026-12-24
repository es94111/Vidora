package textlayout

import "testing"

func TestPunctuate(t *testing.T) {
	for _, c := range [][2]string{
		{"有,總共收到23件,其中5件要求退款", "有，總共收到23件，其中5件要求退款"}, {"有, 總共", "有，總共"}, {"這樣可以嗎?", "這樣可以嗎？"},
		{"真的?!好", "真的？！好"}, {"他說:「好」,然後走了.", "他說：「好」，然後走了。"}, {"用 Python,然後", "用 Python，然後"}, {"這樣 OK?", "這樣 OK？"},
		{"從10:30到12:00,共1,500人", "從10:30到12:00，共1,500人"}, {"第2.0版.", "第2.0版。"},
		{"用 Python, Go 都行", "用 Python, Go 都行"}, {"嗯...好", "嗯...好"}, {"看 https://a.tw/b?c=1 這頁", "看 https://a.tw/b?c=1 這頁"},
		{"OK, let's go.", "OK, let's go."}, {"謝謝大家。", "謝謝大家。"}, {"", ""},
	} {
		if got := Punctuate(c[0]); got != c[1] {
			t.Errorf("Punctuate(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestTraditional(t *testing.T) {
	for text, want := range map[string]string{
		"他理发之后头发变短": "他理髮之後頭髮變短",
		"皇后住在公里之外":  "皇后住在公里之外",
		"用 AI 做分析":  "用 AI 做分析",
		"the genie": "the genie",
	} {
		if got := Traditional(text); got != want {
			t.Errorf("Traditional(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestChineseTalk(t *testing.T) {
	lines := func(chinese, english int) []string {
		all := []string{""}
		for range chinese {
			all = append(all, "這裡用 agent 來做分析。")
		}
		for range english {
			all = append(all, "That is what he told me.")
		}
		return all
	}
	for name, tc := range map[string]struct {
		lines []string
		want  bool
	}{
		"a lecture with English terms":   {lines(20, 0), true},
		"a few foreign lines":            {lines(18, 2), true},
		"an interview in two languages":  {lines(12, 8), false},
		"a Chinese name in another talk": {lines(1, 30), false},
		"a Japanese talk":                {[]string{"今日は天気がいいです", "東京大学", "そうですね"}, false},
		"nothing said":                   {[]string{"", " "}, false},
	} {
		if got := ChineseTalk(tc.lines); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
