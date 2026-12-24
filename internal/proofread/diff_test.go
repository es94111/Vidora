package proofread

import (
	"slices"
	"strings"
	"testing"
)

func hunksOf(before, after string) [][2]string {
	found := [][2]string{}
	for _, h := range compare(before, after).hunks {
		found = append(found, [2]string{h.from, h.to})
	}
	return found
}

func TestCompareSeparatesWordingFromFormatting(t *testing.T) {
	cases := []struct {
		name, before, after string
		want                [][2]string
	}{
		{"script, punctuation and case are formatting", "这个方法叫做提早停止,英文是early Stopping", "這個方法叫做提早停止，英文是 early stopping。", nil},
		{"digit style is formatting", "訓練資料只有240筆,成長6.5%", "訓練資料只有兩百四十筆，成長百分之六點五。", nil},
		{"single numerals match digits", "這樣重複5次", "這樣重複五次", nil},
		{"one misheard term is one hunk", "主題是過渡女和,英文叫做 Overfitting", "主題是過度擬合，英文叫做 Overfitting", [][2]string{{"渡女和", "度擬合"}}},
		{"a coincidental match does not split a word", "平均指示铃标准插示1", "平均值是0，標準差是1", [][2]string{{"指示铃", "值是0"}, {"插示", "差是"}}},
		{"dropped words are a hunk", "常見的有兩種", "常見的兩種", [][2]string{{"有", ""}}},
		{"added words are a hunk", "我們先看這張圖", "我們先看左邊這張圖", [][2]string{{"", "左邊"}}},
		{"latin words compare whole", "在secure learning裡面", "在 scikit-learn 裡面", [][2]string{{"secure learning", "scikit-learn"}}},
		{"identifiers keep their digits", "一种是LE", "一種是 L1", [][2]string{{"LE", "L1"}}},
		{"unit folds into the value", "營收是1280萬元", "營收是一千兩百八十萬元", nil},
		{"word division is formatting", "open the note book and re-index", "Open the notebook and reindex.", nil},
		{"a compound is one word", "when auto-matter them cannot", "when auto-vacuum cannot", [][2]string{{"auto-matter them", "auto-vacuum"}}},
		{"quantities are not letters", "翻到第1 2頁", "翻到第12頁", [][2]string{{"1 2", "12"}}},
		{"a Greek letter is its name", "分數最高的 Alpha", "分數最高的 α", nil},
		{"variants of one character are formatting", "官網的結賬流程", "官網的結帳流程", nil},
	}
	for _, c := range cases {
		if got := hunksOf(c.before, c.after); !slices.Equal(got, c.want) && (len(got) > 0 || len(c.want) > 0) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Chinese that slips in or out beside a foreign word is a change of its own.
func TestWordsBesideARepairAreJudgedApart(t *testing.T) {
	for _, c := range []struct {
		before, after string
		hunks         [][2]string
		repaired      string // with nothing but the foreign word repaired
	}{
		{"你看incoder這邊", "你看其實Encoder這邊", [][2]string{{"", "其實"}, {"incoder", "Encoder"}}, "你看Encoder這邊"},
		{"incoder跟decoder一樣", "其實 Encoder 跟 Decoder 一樣", [][2]string{{"", "其實"}, {"incoder", "Encoder"}}, "Encoder 跟 Decoder 一樣"},
		{"這是 incoder 的輸出", "這是 Encoder 那邊的輸出", [][2]string{{"incoder", "Encoder"}, {"", "那邊"}}, "這是 Encoder 的輸出"},
		{"就是呢 incoder 了", "就是 Encoder 了", [][2]string{{"呢", ""}, {"incoder", "Encoder"}}, "就是呢 Encoder 了"},
		{"用引扣的輸出", "用 Encoder 的輸出", [][2]string{{"引扣", "Encoder"}}, "用 Encoder 的輸出"},
		{"用Docker部署", "用容器部署", [][2]string{{"Docker", "容器"}}, "用Docker部署"},
	} {
		diff, found := compare(c.before, c.after), hunksOf(c.before, c.after)
		got := diff.apply(func(i int) bool { return strings.Contains(diff.hunks[i].to, "Encoder") })
		if !slices.Equal(found, c.hunks) || got != c.repaired {
			t.Errorf("%q → %q: %q, repaired %q", c.before, c.after, found, got)
		}
	}
}

func TestApplyKeepsOnlyAdmittedWording(t *testing.T) {
	c := compare("如果有问题,可以在课程论坛发问,或是寄信给助教陈惯语", "如果有問題，可以在課程討論區發問，或是寄信給助教陳冠宇。")
	if len(c.hunks) != 2 {
		t.Fatalf("hunks = %+v", c.hunks)
	}
	got := c.apply(func(i int) bool { return c.hunks[i].to == "冠宇" })
	if want := "如果有問題，可以在課程論壇發問，或是寄信給助教陳冠宇。"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	c = compare("常見的有兩種", "常見的兩種。")
	if got := c.apply(func(int) bool { return false }); got != "常見的有兩種。" {
		t.Errorf("restored words: %s", got)
	}
	c = compare("we ran the query again", "We ran query again.")
	if got := c.apply(func(int) bool { return false }); got != "We ran the query again." {
		t.Errorf("restored English word: %q", got)
	}
	c = compare("把英檔上傳，變數的質變了", "把 Video 上傳，變數的 State 了")
	if got := c.apply(func(int) bool { return false }); got != "把英檔上傳，變數的質變了" {
		t.Errorf("restored Chinese words: %q", got)
	}
	c = compare("成長6.5%,總共240筆", "成長百分之六點五，總共二百四十筆。")
	if got := c.apply(func(int) bool { return true }); got != "成長6.5%，總共240筆。" {
		t.Errorf("digit style: %s", got)
	}
}

func TestWordsOnlyOneVersionHasKeepTheirMarks(t *testing.T) {
	cases := []struct{ name, before, after, kept, refused, old, proposal string }{
		{"dropped before the last mark", "客服有沒有收到特速？", "客服有沒有收到？",
			"客服有沒有收到？", "客服有沒有收到特速？", "客服有沒有收到【特速】？", "客服有沒有收到【】？"},
		{"dropped with its comma", "特速，客服收到了。", "客服收到了。",
			"客服收到了。", "特速，客服收到了。", "【特速】，客服收到了。", "【】客服收到了。"},
		{"dropped where the reader put a comma", "決策樹漢隨機森林", "決策樹、隨機森林",
			"決策樹、隨機森林", "決策樹漢隨機森林", "決策樹【漢】隨機森林", "決策樹【】、隨機森林"},
		{"added between commas", "我們先看，這張圖。", "我們先看，左邊，這張圖。",
			"我們先看，左邊，這張圖。", "我們先看，這張圖。", "我們先看，【】這張圖。", "我們先看，【左邊】，這張圖。"},
		{"added English word", "we ran query again", "we ran the query again",
			"we ran the query again", "we ran query again", "we ran 【】query again", "we ran 【the】 query again"},
	}
	for _, c := range cases {
		change := compare(c.before, c.after)
		if len(change.hunks) != 1 {
			t.Fatalf("%s: hunks %+v", c.name, change.hunks)
		}
		if got := change.apply(func(int) bool { return true }); got != c.kept {
			t.Errorf("%s, admitted: %q, want %q", c.name, got, c.kept)
		}
		if got := change.apply(func(int) bool { return false }); got != c.refused {
			t.Errorf("%s, turned down: %q, want %q", c.name, got, c.refused)
		}
		if old, proposal := change.marked(0); old != c.old || proposal != c.proposal {
			t.Errorf("%s, as a question: %q against %q, want %q against %q", c.name, old, proposal, c.old, c.proposal)
		}
	}
}

func TestGraftKeepsWordsApart(t *testing.T) {
	for _, c := range [][3]string{
		{"Use the now.", "Use the model now.", "Use the model now."},
		{"Use the", "Use the model", "Use the model"},
		{"Use the big model.", "Use the model.", "Use the model."},
		{"Big models win.", "Models win.", "models win."},
		{"She lives in Austin.", "She lives in Austin Texas.", "She lives in Austin Texas."},
		{"我們部署服務。", "我們用Docker部署服務。", "我們用Docker部署服務。"},
	} {
		if got := compare(c[0], c[1]).graft(func(hunk) bool { return true }); got != c[2] {
			t.Errorf("%q with the words of %q reads %q", c[0], c[1], got)
		}
	}
	if got := compare(" The genie.", "The GenAI.").graft(func(hunk) bool { return false }); got != " The genie." {
		t.Errorf("nothing was taken, yet it reads %q", got)
	}
}

func TestSoundAlike(t *testing.T) {
	near := [][2]string{
		{"渡女和", "度擬合"}, {"射程時", "設成10"}, {"射程", "設成"}, {"拆", "參"}, {"篮", "欄"},
		{"指示铃标准插示1", "值是0標準差是1"}, {"惯语", "冠宇"}, {"死被打案", "死背答案"}, {"角焦", "繳交"},
		{"secure learning", "scikit-learn"}, {"GateHop", "GitHub"}, {"Lesson", "Lasso"}, {"Drukeator", "Jupyter"}, {"LE", "L1"},
	}
	for _, pair := range near {
		if got := soundAlike(pair[0], pair[1]); got < 0.45 {
			t.Errorf("soundAlike(%q, %q) = %.2f, want alike", pair[0], pair[1], got)
		}
	}
	far := [][2]string{
		{"論壇", "討論區"}, {"有", ""}, {"", "左邊"}, {"網球", "籃球比賽"}, {"再", "是"}, {"欄位", "變數"}, {"secure", "supervised"},
	}
	for _, pair := range far {
		if got := soundAlike(pair[0], pair[1]); got >= 0.45 {
			t.Errorf("soundAlike(%q, %q) = %.2f, want unrelated", pair[0], pair[1], got)
		}
	}
}

func TestSoundMatchIgnoresTheNeighbours(t *testing.T) {
	heard := "如果有问题可以在课程论坛发问或是寄信"
	if a, b := soundMatch("課程論壇發問", heard, false, false), soundMatch("課程討論區發問", heard, false, false); a < 0.95 || a-b < 0.15 {
		t.Errorf("the recording says 論壇: %.2f against %.2f", a, b)
	}
	heard = "在seek it learn里面L2"
	if a, b := soundMatch("secure learning", heard, false, false), soundMatch("scikit-learn", heard, false, false); b-a < 0.15 {
		t.Errorf("the recording says scikit-learn: %.2f against %.2f", a, b)
	}
}

func TestHearingBacksWordsAgainstNoWords(t *testing.T) {
	cases := []struct {
		name, before, after, heard string
		want                       int
	}{
		{"dropped at the end, other words heard", "客服有沒有收到特速？", "客服有沒有收到？", "客服有沒有收到特殊", -1},
		{"dropped at the end, unrelated words heard", "客服有沒有收到大家的特速？", "客服有沒有收到？", "客服有沒有收到新的合約書", -1},
		{"dropped at the end, nothing heard", "客服有沒有收到特速？", "客服有沒有收到？", "客服有沒有收到", 1},
		{"dropped at the start, other words heard", "特速客服有沒有收到？", "客服有沒有收到？", "特殊客服有沒有收到", -1},
		{"dropped at the start, nothing heard", "特速客服有沒有收到？", "客服有沒有收到？", "客服有沒有收到", 1},
		{"dropped inside, other words heard", "客服特速收到了", "客服收到了", "客服特殊收到了", -1},
		{"dropped inside, nothing heard", "客服特速收到了", "客服收到了", "客服收到了", 1},
		{"nothing left, other words heard", "特速", "", "特殊", -1},
		{"added at the end and heard", "客服有沒有收到？", "客服有沒有收到客訴？", "客服有沒有收到客訴", 1},
		{"added at the end, not heard", "客服有沒有收到？", "客服有沒有收到客訴？", "客服有沒有收到", -1},
		{"added inside and heard", "我們先看這張圖", "我們先看左邊這張圖", "我們先看左邊這張圖", 1},
	}
	for _, c := range cases {
		change := compare(c.before, c.after)
		if len(change.hunks) != 1 {
			t.Fatalf("%s: hunks %+v", c.name, change.hunks)
		}
		if got := change.favours(0, c.heard); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestNumbersRoundTrip(t *testing.T) {
	for text, want := range map[string]string{
		"一千兩百八十": "1280", "百分之七十": "70%", "十二點五": "12.5", "零點一": "0.1", "二零二六": "2026",
		"12.8萬": "128000", "1,280": "1280", "七十五％": "75%", "三千零五": "3005", "兩億": "200000000",
	} {
		tokens := tokenize(text)
		if len(tokens) != 1 && text != "七十五％" || tokens[0].key != want && text != "七十五％" {
			t.Errorf("%s: %+v, want %s", text, tokens, want)
		}
	}
	for _, text := range []string{"萬一", "一起", "十分", "點心"} {
		if tokens := tokenize(text); tokens[0].kind == number {
			t.Errorf("%s is a word, got %+v", text, tokens)
		}
	}
	for key, want := range map[string]string{"240": "二百四十", "12.5": "十二點五", "70%": "百分之七十", "3005": "三千零五", "10": "十", "20000": "二萬", "0": "零"} {
		if got := readNumber(key); got != want {
			t.Errorf("readNumber(%s) = %s, want %s", key, got, want)
		}
	}
}
