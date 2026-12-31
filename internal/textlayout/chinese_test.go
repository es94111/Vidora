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
		// Recognisers write Traditional Chinese and leave the characters both scripts have.
		"這個价值要先确認，我推荐几種": "這個價值要先確認，我推薦幾種",
		"我后來跟着他去采訪范先生":   "我後來跟著他去採訪范先生",
		"你干嘛不問他的范例":      "你幹嘛不問他的範例",
		"系統里面的資料取決于你":    "系統裡面的資料取決於你",
		// 了 before 然後 and 然而 is not the 了然 of 一目了然.
		"他写完这封信了然后寄出":  "他寫完這封信了然後寄出",
		"他寫好了信了然後寄出这封": "他寫好了信了然後寄出這封",
		"他试了然而没有成功":    "他試了然而沒有成功",
		"图表让人一目了然":     "圖表讓人一目瞭然",
		"一目了然后来就懂了，这样": "一目瞭然後來就懂了，這樣",
		"他对结果了然于心":     "他對結果瞭然於心",
		// They are what was meant in these words.
		"皇后把茶几搬到十公里外":  "皇后把茶几搬到十公里外",
		"他經濟拮据，也不想當鄉愿": "他經濟拮据，也不想當鄉愿",
		"這是國家里程碑，若干部分": "這是國家里程碑，若干部分",
		"雅筑和怡苹去后里騎車":   "雅筑和怡苹去后里騎車",
		"上面包含方面條件":     "上面包含方面條件",
		"今日は着物を着ます":    "今日は着物を着ます",
		"会社の体育祭で国歌を歌う": "会社の体育祭で国歌を歌う",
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

func TestIsWord(t *testing.T) {
	for word, want := range map[string]bool{"研究": true, "開始": true, "开始": true, "問題": true, "題然": false, "，我": false} {
		pair := []rune(word)
		if got := IsWord(pair[0], pair[1]); got != want {
			t.Errorf("IsWord(%s) = %v", word, got)
		}
	}
}
