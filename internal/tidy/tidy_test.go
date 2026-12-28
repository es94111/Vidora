package tidy

import "testing"

var chinese, english = Speech{chinese: true}, Speech{english: true}

func check(t *testing.T, tidy func(string) string, cases [][2]string) {
	t.Helper()
	for _, c := range cases {
		if got := tidy(c[0]); got != c[1] {
			t.Errorf("%s\n got %s\nwant %s", c[0], got, c[1])
		}
	}
}

func TestTextDropsSoundsAndStutters(t *testing.T) {
	check(t, chinese.Text, [][2]string{
		{"好，呃，這是我呃目目前整理的", "好，這是我目前整理的"},
		{"目目前的趨勢是往上", "目前的趨勢是往上"},
		{"呃我們嗯先看這張圖", "我們先看這張圖"},
		{"我我我這邊要舉的例例子", "我這邊要舉的例子"},
		{"因為因為它有健身中心", "因為它有健身中心"},
		{"外國人吃飯是用兩隻是用兩隻手", "外國人吃飯是用兩隻手"},
		{"我我我覺我覺得可以", "我覺得可以"},
		{"這個，這個方法", "這個方法"},
		{"是慢慢慢慢轉變的", "是慢慢轉變的"},
		{"我看看看這個", "我看看這個"},
		{"大家一一一聽就知道", "大家一聽就知道"},
		{"這個，呃，呃，我，我，我在那個，呃，跟，跟這個老師討論", "這個，我在那個，跟這個老師討論"},
		{"我、我現在很忙", "我現在很忙"},
		{"心理-心理諮商師", "心理諮商師"},
		{"我-我-我再來看", "我再來看"},
		{"有累- 累積", "有累積"},
		{"如果，如果有學過的話", "如果有學過的話"},
		{"我覺得，我覺得現在很好", "我覺得現在很好"},
		{"你就複製這個，複製這個圖片", "你就複製這個圖片"},
		{"更好的一個，呃，結果", "更好的一個結果"},
		{"這個分數是，是會自動送出的", "這個分數是會自動送出的"},
		{"用這個來來做分析", "用這個來做分析"},
		{"是說，欸你是用什麼畫", "是說，你是用什麼畫"},
		{"嗯。", ""},
		{"呃，", ""},
		{"哦，原來如此。", "原來如此。"},
	})
}

func TestTextKeepsWhatIsMeant(t *testing.T) {
	for _, text := range []string{
		"這是唯一一個方法", "不要要求太多", "方方面面都要顧到", "我們一個一個來看", "這非常非常重要", "對對對，就是這樣",
		"對對對", "是是是", "你有看到嗎", "我們來看看", "的的確確是這樣", "常常發生", "媽媽說", "現在在做什麼", "他會會長",
		"真的不一定，真的不一定。", "這就是停損的意思", "那個按鈕不要按", "先存檔，然後關機", "很貴齁？", "對市場的影響",
		"跌破的話就出場", "不是進口，是出口", "好啊", "是喔？",
		"人人都可以", "一天一天進步", "慢慢來", "妹妹跟弟弟", "banana", "bye bye", "大概是 um 等級",
		"好，那謝謝，謝謝大家", "影片給他，他就可以學會", "你要是告訴我，我現在就會告訴你", "他喜歡那個歌手，那個歌手給他回信",
		"你喜歡我們，我們也喜歡你", "我不是，是他", "他不會，會的是我", "拿來用，用完就丟", "我買了車，車子很貴", "我不知道欸，沒看到。",
		"沒有人告訴我我要做什麼", "門就哐哐哐哐的響", "誰誰誰說的", "設定什麼什麼的", "啊？", "哈哈哈哈！", "我一一說明",
		"有，有三個", "手機、手機殼", "來來來，坐這邊", "第一個，我們先看", "沉痾難起", "先做到，到最後再說",
	} {
		if got := chinese.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
}

func TestTextWritesFigures(t *testing.T) {
	check(t, chinese.Text, [][2]string{
		{"十五分鐘", "15 分鐘"},
		{"一點五R", "1.5R"},
		{"百分之三百零五點一", "305.1%"},
		{"漲了百分之二到三", "漲了 2% 到 3%"},
		{"二零二六年十二月二十七號", "2026 年 12 月 27 號"},
		{"民國一百一十五年", "民國 115 年"},
		{"下午三點四十五分", "下午 3 點 45 分"},
		{"晚上十點零八分", "晚上 10 點 08 分"},
		{"一月十五號開會", "1 月 15 號開會"},
		{"兩百五十塊", "250 塊"},
		{"三萬五千元", "35,000 元"},
		{"一千一百九十九萬", "1199 萬"},
		{"三億五千萬", "3 億 5000 萬"},
		{"兩百二十五點五萬", "225.5 萬"},
		{"負五點三度", "-5.3 度"},
		{"波長五百三十二奈米", "波長 532 奈米"},
		{"四八八的雷射", "488 的雷射"},
		{"零九一二三四五六七八", "0912345678"},
		{"第二十五頁", "第 25 頁"},
		{"第三章", "第 3 章"},
		{"四K螢幕", "4K 螢幕"},
		{"三 D 列印", "3D 列印"},
		{"五千二", "5200"},
		{"身高一百八", "身高 180"},
		{"一一一百倍", "100 倍"},
		{"一百一百一十斤", "110 斤"},
		{"五到二十個", "5 到 20 個"},
		{"一萬五到兩萬", "15,000 到 20,000"},
		{"二十比一", "20 比 1"},
		{"打八五折", "打 85 折"},
		{"等個二十分鐘", "等個 20 分鐘"},
		{"零下五度", "零下 5 度"},
		{"三十二 GB 的記憶體", "32 GB 的記憶體"},
		{"GPT 四的能力", "GPT 4 的能力"},
		{"星期三十點開會", "星期三十點開會"},
		{"週三二十點開會", "週三二十點開會"},
	})
}

func TestTextKeepsNumberWords(t *testing.T) {
	for _, text := range []string{
		"我有一些問題", "我們一起看", "第一步先開檔案", "一月的時候", "十二月的時候", "三個重點", "兩點之間的距離", "這一點很重要", "有一點難",
		"十分重要", "萬一失敗了", "千萬不要賣", "三心二意", "七嘴八舌", "星期三開會", "週五收盤", "每週一三五上課", "四點開會", "十點半開會",
		"四分之三", "二十分之一", "兩三天就好", "十一二點才睡", "十幾個人", "幾十萬元", "一百多人", "三分鐘熱度", "三點一線", "唯一的方法",
		"一度跌破", "兩度奪冠", "一對一教學", "二手車", "三維影像", "二元分類", "百分之百確定", "三點一刻", "這兩點一個是錯的", "五十五十的機會",
		"七七八八", "三四五個", "一二三四", "每一分鐘", "下一秒", "漲了一倍", "這一 part", "AI 一出來", "十五二十分鐘", "雙十一特價", "早一點八點到", "接下來的十年二十年",
		"從零開始", "一千零一夜", "十四行詩",
	} {
		if got := chinese.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
}

func TestTextUsesTheCharactersOfTaiwan(t *testing.T) {
	check(t, chinese.Text, [][2]string{
		{"看一下周線", "看一下週線"},
		{"三周後", "三週後"},
		{"這個周末", "這個週末"},
		{"周圍的環境", "周圍的環境"},
		{"圓周率", "圓周率"},
		{"四周都是人", "四周都是人"},
		{"上周先生說的", "上周先生說的"},
		{"點擊鏈接", "點擊連結"},
		{"概率很高", "機率很高"},
		{"賬戶裏的錢", "帳戶裡的錢"},
		{"隻有一隻", "只有一隻"},
		{"那三隻有毛", "那三隻有毛"},
		{"然後有几几萬個", "然後有幾萬個"},
		{"茶几在后面", "茶几在後面"},
		{"皇后和太后", "皇后和太后"},
		{"用AI做PPT很快", "用 AI 做 PPT 很快"},
		{"賺了25%就賣", "賺了 25% 就賣"},
	})
}

func TestEnglish(t *testing.T) {
	check(t, english.Text, [][2]string{
		{"Um, so the the lens is, uh, in in the way.", "So the lens is, in the way."},
		{"It works, uh.", "It works."},
		{"Hmm. That is odd.", "That is odd."},
		{"Um.", ""},
		{"Look in the in the lens.", "Look in the lens."},
		{"I, I think so.", "I think so."},
		{"And, and then we go.", "And then we go."},
		{"You, you know it.", "You know it."},
		{"It it works.", "It works."},
	})
	for _, text := range []string{
		"I told you you have to go.", "I told you, you have to go.", "Thank you, you too.", "What it is is a test.", "What he did did not work.",
		"It was so so.", "It is so so good.", "Do this this week.", "Log in, in the morning.", "I think that that is right.", "I had had enough.",
		"If I can help it, it will.", "It is for you, for you.", "It is very, very slow.", "No no no.", "Uh huh, I see.", "The gum is 5 um thick.",
		"Use .NET for this.", ".NET is fine.", "Open the .env file.", "Save it as .md, please.", "Well... maybe.", "1, 2, 3", "♪",
	} {
		if got := english.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
}

// Um is a word in German and Portuguese, and the French set a space before some marks.
func TestOtherLanguagesStayAsTheyAre(t *testing.T) {
	for _, talk := range [][]string{
		{"Wir treffen uns um acht Uhr.", "Es geht um die die Linse.", "Um das zu sehen, was was ist."},
		{"Isto é um teste.", "Eu tenho um carro.", "Um, dois, três."},
		{"Quoi ? Vraiment !", "On y va , d'accord ?", "Il y a a priori un problème."},
		{"一人で行きました", "二十歳", "いろいろいろいろある", "了解了解", "そうですね"},
		{"안녕하세요", "네네네", "감사합니다"},
	} {
		lines := []Line{}
		for _, text := range talk {
			lines = append(lines, Line{Text: text})
		}
		for i, got := range Of(lines).Lines(lines) {
			if got != talk[i] {
				t.Errorf("%s became %s", talk[i], got)
			}
		}
	}
}

func TestOfHearsTheLanguage(t *testing.T) {
	for _, c := range []struct {
		talk []string
		want Speech
	}{
		{[]string{"The lens is in the way.", "We have to move it, and this is how.", "OK."}, Speech{english: true}},
		{[]string{"我們先看這張圖", "嗯。", "這是第一點", "再來看", "然後呢", "Thank you."}, Speech{chinese: true}},
		{[]string{"我們先看這張圖", "What do you think of it?", "我覺得可以", "And this is the one I like."}, Speech{chinese: true, english: true}},
		{[]string{"Das ist die Linse.", "Es geht um das Bild."}, Speech{}},
	} {
		lines := []Line{}
		for _, text := range c.talk {
			lines = append(lines, Line{Text: text})
		}
		if got := Of(lines); got != c.want {
			t.Errorf("%q is %+v, want %+v", c.talk, got, c.want)
		}
	}
}

func TestLinesKeepAnswers(t *testing.T) {
	got := chinese.Lines([]Line{
		{"你有看到嗎？", "A"}, {"嗯。", "B"}, {"好，那我們繼續。", "A"}, {"嗯。", "B"}, {"對。", "B"},
		{"可以嗎？", "A"}, {"嗯。", "A"},
	})
	want := []string{"你有看到嗎？", "嗯。", "好，那我們繼續。", "", "對。", "可以嗎？", ""}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d is %q, want %q", i, got[i], want[i])
		}
	}
}
