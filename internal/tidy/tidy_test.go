package tidy

import (
	"testing"
	"unicode/utf8"
)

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
		{"他還還沒有吃飯", "他還沒有吃飯"},
		{"我我要先走", "我要先走"},
		{"我們再、再講一次", "我們再講一次"},
		{"因為再、再過兩年就畢業", "因為再過兩年就畢業"},
		{"個性，呃，個性很好", "個性很好"},
		{"所以它是這個這個變數", "所以它是這個變數"},
		{"這邊我覺得我覺得不錯", "這邊我覺得不錯"},
		{"這是一個很有趣的的現象", "這是一個很有趣的現象"},
		{"這是他給給我的", "這是他給我的"},
		{"他跟跟老師討論", "他跟老師討論"},
		{"我們有有幾個問題", "我們有幾個問題"},
		{"今天的數學很，很難", "今天的數學很難"},
		{"那我就，就先這樣", "那我就先這樣"},
		{"他們一一一聽就笑了", "他們一聽就笑了"},
		{"這一一張照片是舊的", "這一張照片是舊的"},
		{"車子在經經過大橋之後", "車子在經過大橋之後"},
		{"呃我們嗯先看這張圖", "我們先看這張圖"},
		{"我我我這邊的資資料", "我這邊的資料"},
		{"因為因為它有健身中心", "因為它有健身中心"},
		{"我我我覺得可以", "我覺得可以"},
		{"這個，這個方法", "這個方法"},
		{"這個，呃，呃，我，我，我在那個，呃，跟，跟這個老師討論", "這個，我在那個，跟這個老師討論"},
		{"我、我現在很忙", "我現在很忙"},
		{"圖書-圖書館員", "圖書館員"},
		{"我-我-我再來看", "我再來看"},
		{"有累- 累積", "有累積"},
		{"如果，如果有學過的話", "如果有學過的話"},
		{"我覺得，我覺得現在很好", "我覺得現在很好"},
		{"我們要把，呃，樣本放進去", "我們要把樣本放進去"},
		{"是說，欸你是用什麼畫", "是說，你是用什麼畫"},
		{"他打給醫生，呃，醫生說沒事", "他打給醫生，醫生說沒事"},
		{"左邊是紅色的，嗯，右邊是藍色的", "左邊是紅色的，右邊是藍色的"},
		{"鑰匙放在呃這個抽屜裡面", "鑰匙放在這個抽屜裡面"},
		{"這盆花我是呃跟鄰居借的", "這盆花我是跟鄰居借的"},
		{"那就呃，先去喝杯茶", "那就，先去喝杯茶"},
		{"小貓跟小狗在，呃，小狗在院子裡睡覺", "小貓跟小狗在院子裡睡覺"},
		{"蘋果、香蕉、呃，橘子都有", "蘋果、香蕉、橘子都有"},
		{"有一個嗯，很好的方法", "有一個，很好的方法"},
		{"用Claude呃GPT都可以", "用 Claude GPT 都可以"},
		{"蘋果、呃、香蕉都有", "蘋果、香蕉都有"},
		{"他在五呃五月份才說", "他在五月份才說"},
		{"這是一個呃一個很好的例子", "這是一個很好的例子"},
		{"他的呃他的媽媽是老師", "他的媽媽是老師"},
		{"你要呃要先想清楚", "你要先想清楚"},
		{"我們用呃用戶的回饋來改", "我們用用戶的回饋來改"},
		{"你可以問呃問題", "你可以問問題"},
		{"一隻呃一隻地數", "一隻一隻地數"},
		{"又出了一種新的呃一種新的菜", "又出了一種新的菜"},
		{"買一個呃一個一百塊", "買一個一個 100 塊"},
		{"我們一個呃一個來", "我們一個一個來"},
		{"十分鐘講了五十個呃", "10 分鐘講了 50 個呃"},
		{"好。嗯。我們繼續", "好。我們繼續"},
		{"有一次嗯，回家的時候", "有一次，回家的時候"},
		{"他們就說嗯就這樣吧", "他們就說就這樣吧"},
		{"他是八嗯八八年生的", "他是八八年生的"},
		{"呃，這段剪掉", "這段剪掉"},
		{"剪刀石頭布也是一個呃常見的例子", "剪刀石頭布也是一個常見的例子"},
		{"大家都、大家都有遇過", "大家都有遇過"},
		{"嗯……好", "好"},
		{"嗯。", ""},
		{"呃，", ""},
		{"哦，原來如此。", "原來如此。"},
	})
}

func TestTextKeepsWhatIsMeant(t *testing.T) {
	for _, text := range []string{
		"這是唯一一個方法", "不要要求太多", "方方面面都要顧到", "我們一個一個來看", "這非常非常重要", "對對對，就是這樣",
		"對對對", "是是是", "你有看到嗎", "我們來看看", "的的確確是這樣", "常常發生", "媽媽說", "現在在做什麼", "他會會長",
		"明天再說吧，明天再說吧。", "這就是停損的意思", "那個按鈕不要按", "先存檔，然後關機", "很貴齁？", "對市場的影響",
		"跌破的話就出場", "不是進口，是出口", "好啊", "是喔？",
		"人人都可以", "一天一天進步", "慢慢來", "妹妹跟弟弟", "banana", "bye bye", "大概是 um 等級",
		"好，那謝謝，謝謝大家", "影片給他，他就可以學會", "你要是告訴我，我現在就會告訴你", "他喜歡那個歌手，那個歌手給他回信",
		"你喜歡我們，我們也喜歡你", "我不是，是他", "他不會，會的是我", "拿來用，用完就丟", "我買了車，車子很貴", "我不清楚欸，沒聽說。",
		"沒有人告訴我我要做什麼", "門就哐哐哐哐的響", "誰誰誰說的", "設定什麼什麼的", "啊？", "哈哈哈哈！", "我一一說明",
		"有，有三個", "手機、手機殼", "來來來，坐這邊", "第一個，我們先看", "沉痾難起", "先做到，到最後再說",
	} {
		if got := chinese.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
}

// Two words may meet at the same character, or a word may be made of two.
func TestWordsThatMeetAreNoStutter(t *testing.T) {
	for _, text := range []string{
		"原告被被告打傷", "老師沒沒收手機", "你要對對方有禮貌", "請按按鈕", "你可以回家做做看", "大家可以用用看",
		"我後來念了研究所，所以比較晚工作", "我去年去土耳其，其實很好玩", "我一而再，再而三地提醒你", "他老神在在", "要面面俱到", "他一生沒沒無聞",
		"他是我的曾曾祖父", "我朋友的朋友的朋友", "加入兩匙可可粉", "戰爭和和平", "這裡有有機蔬菜", "我們請林美美的團隊來說明。",
		"這在在顯示他很認真", "再再提醒大家", "告訴我我要做什麼", "告訴他們他們可以走了", "如果是我我會去", "為了了解大家", "他的目的的確是這樣",
		"民國幾幾年", "又又又漲價了", "關關難過關關過", "他有過過好日子", "請他把把關", "這是是否要做的問題", "最最重要的", "我每每想到",
		"一而再、再而三", "我父親的父親的弟弟", "不斷地不斷地重複", "他看著我，他看著我爸媽", "這就是我，這就是我的水準", "怎麼做就怎麼做就好", "響當當的人物",
		"我們選中了你、你、你，還有你", "如果你、你的家人都來", "研討會會在台中舉辦", "太陽能能發電", "他還還了錢", "請讓讓貴賓", "兩任任期", "他說是，是因為下雨", "一對一一堂課", "一直有嗯這個字", "以以色列為例", "老神在在地坐著", "他他媽是個瘋子", "老師一一點名", "請一一個別說明", "重要的是，是否有這個指標",
		"自以為是，是如此讓人討厭", "是，是的，沒錯", "我、我們都會去", "沒有，有", "他的的確確說過", "密碼是 1212 不要忘記", "呼叫 ABAB 函式", "密碼是 123123 不要忘記", "要要，我要", "問題是，是誰決定的", "一百一百地存", "你是不是不曾想過", "我們能不能不要去", "你會不會不舒服", "漫漫長夜", "出去透透氣", "喝水解解渴", "很重要很重要的事", "一張圖一張圖地看", "一篇又一篇又一篇的研究",
		"以以我的經驗來看", "以以巴衝突為例", "是慢慢慢慢轉變的", "可可是巧克力的原料", "你去跟他要要看", "他說他說話比較直", "我看我看錯了", "我們有有經驗的工程師嗎", "我跟跟我一起來的人說好了", "現在不要、要的人再說", "終於了了一樁心願",
		"亞利桑那那邊的廠", "加德滿都都是灰塵", "量產產品的良率", "國產產品", "咖啡因因為會刺激神經", "李博博士", "人資資料外洩", "他不得已已經走了", "後視視角", "我們的人才觀觀念", "里歐歐洲巡演", "麥地那那個城市", "根據門規規定", "蠶絲被被貓抓破", "腳後跟跟腳尖都痛", "近年來來台灣的移工",
		"我們辦了研討會、會議和工作坊", "董事會、會計師都同意", "太陽能、能源產業", "棉被、被單", "轉動門把，把門打開", "拿起拖把，把地板擦乾淨", "羽絨被，被貓抓破了", "他功成名就，就忘了朋友", "有借有還，還要附利息",
		"實事求是，是我們公司的文化", "到處都是，是海洋裡的大麻煩", "我住在成都，都在吃火鍋", "未來何去何從，從現在就要想", "這個分數是，是會自動送出的", "想避避雨嗎", "你、你跟你都出來", "我、我太太跟兩個小孩", "因為我，我媽才會生病", "你們、你們家人都可以參加", "你跟你跟你三個一組", "這個，這個還有這個都要勾", "想做、做得到的事", "他不很，很好相處", "自己會用、用過的工具", "他跟跟屁蟲一樣", "這個、這個還有這個都要勾", "說明會、說明會簡報", "要跟跟拍的攝影師溝通", "我怎麼怎麼樣",
		"我跟老闆跟老闆娘都很熟", "我們有蘋果有蘋果汁還有柳丁", "緩和種族和種族主義的影響", "打一二三或打二三或打一三都可以", "我爸爸，我爸爸的朋友都來了", "在家裡、在學校、 在學校外、在社團中", "這個，這個跟這個都要", "請你打開這個，打開這個檔案",
		"最難的，最難的是培養態度", "這是我們的牛奶，這是我們的牛奶包裝", "80-80 任務", "他提醒了我，提醒了我們大家", "人人為我、我為人人", "對我、我的家人都好",
		"就是她，她在這裡", "我的意見是，是的，沒錯", "百百種問題", "他痛得該該叫", "太太太合理了", "最好好好找出來", "投資基礎建設 - 基礎建設並非原因", "直升機機隊", "原住民民俗",
		"我們、我、我們，全都是你", "他們，他們的家庭都很開心", "謝謝你們謝謝你們", "你可以從從前說起", "與與會者討論", "他還還款了", "今天天氣很好", "大學學生", "打開開始鍵",
	} {
		if got := chinese.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
	check(t, chinese.Text, [][2]string{
		{"我我們先看", "我們先看"}, {"那個就就是這樣", "那個就是這樣"}, {"所所以我們", "所以我們"}, {"我們要在在這裡停", "我們要在這裡停"},
		{"這這個很好", "這個很好"}, {"我知知道", "我知道"}, {"很很好用", "很好用"},
	})
}

// Cantonese denies with 唔, and 呃逆 is a hiccup.
func TestSoundsThatAreWords(t *testing.T) {
	for _, text := range []string{"他只是嗯了一聲就走了", "他就嗯一聲", "你不要一直說嗯跟呃", "他說嗯", "你就回答嗯或是不要就好", "講話不要嗯嗯啊啊的", "阿嬤說伊嗯知影", "然後他就嗯，沒有講話", "觀眾：嗯！", "他說「嗯」就掛電話了", "她每次都回我一個嗯", "贅詞像是嗯、呃、啊", "把嗯跟呃都剪掉", "這個嗯不用剪", "它會把所有的嗯跟呃都標出來", "他只回我嗯", "我每句話都會呃一下", "寶寶想嗯嗯就去廁所", "她回嗯哼，代表有在聽", "（呃）這是逐字稿", "大概有三呃四個步驟", "下週五嗯五點半集合", "第一呃一定要先想清楚", "比數是一呃一", "一共十一呃一個", "講話不要一直呃", "他支支吾吾，呃了半天", "啊！我忘了", "喔？真的嗎",
		"我唔同意呢個方案", "呢隻藥唔可以空肚食", "病人一直呃逆"} {
		if got := chinese.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
}

func TestTextWritesFigures(t *testing.T) {
	check(t, chinese.Text, [][2]string{
		{"十五分鐘", "15 分鐘"},
		{"至少一點八 R", "至少 1.8R"},
		{"報酬最低一點二 R 才做", "報酬最低 1.2R 才做"},
		{"最多一點五倍", "最多 1.5 倍"},
		{"標普五百昨天收高", "標普 500 昨天收高"},
		{"羅素兩千指數", "羅素 2000 指數"},
		{"一點五R", "1.5R"},
		{"百分之三百零五點一", "305.1%"},
		{"漲了百分之二到三", "漲了 2% 到 3%"},
		{"二零二六年十二月二十七號", "2026 年 12 月 27 號"},
		{"在二零一一年開館", "在 2011 年開館"},
		{"民國一一一年", "民國 111 年"},
		{"民國九年五月四日", "民國 9 年 5 月 4 日"},
		{"買兩個打八折", "買兩個打 8 折"},
		{"買0050二十年了", "買 0050 二十年了"},
		{"標普500十年漲三倍", "標普 500 十年漲 3 倍"},
		{"機率約為8千5百分之一", "機率約為 8 千 5 百分之一"},
		{"大概有3呃4個步驟", "大概有 3 呃 4 個步驟"},
		{"一兆兩千億美元", "1 兆 2000 億美元"},
		{"YouTube十萬訂閱", "YouTube 10 萬訂閱"},
		{"編號四四零零", "編號 4400"},
		{"毛利率從四十九點五升到五十二點三", "毛利率從 49.5 升到 52.3"},
		{"我四十九點五賣掉的", "我 49.5 賣掉的"},
		{"大概有一點五倍", "大概有 1.5 倍"},
		{"還有一點五公里就到了", "還有 1.5 公里就到了"},
		{"有一點五萬個訂閱", "有 1.5 萬個訂閱"},
		{"三億五千萬", "3 億 5000 萬"},
		{"三億零五百", "300,000,500"},
		{"下午四點十分", "下午 4 點 10 分"},
		{"三點十分，不要遲到", "3 點 10 分，不要遲到"},
		{"四 K 螢幕跟五 G 網路", "4K 螢幕跟 5G 網路"},
		{"氣溫只有八度，攝氏四度", "氣溫只有八度，攝氏 4 度"},
		{"只要三元", "只要 3 元"},
		{"打八八折", "打 88 折"},
		{"十位學生", "10 位學生"},
		{"從五十漲到一百", "從 50 漲到 100"},
		{"身高一百八", "身高 180"},
		{"寶寶三千二百公克", "寶寶 3200 公克"},
		{"十五點開始", "15 點開始"},
		{"數字從一到一百", "數字從 1 到 100"},
		{"在六一八年建國", "在 618 年建國"},
		{"超過十萬居民", "超過 10 萬居民"},
		{"有三百萬欸", "有 300 萬欸"},
		{"已經一萬五了", "已經 15,000 了"},
		{"換成兩萬四台幣", "換成 24,000 台幣"},
		{"火車是兩點四十，還有時間", "火車是 2 點 40，還有時間"},
		{"零到五百塊", "0 到 500 塊"},
		{"一百零七年九月十一日", "107 年 9 月 11 日"},
		{"一一一年一月一號", "111 年 1 月 1 號"},
		{"民國八十四年五月", "民國 84 年 5 月"},
		{"密碼是一一一五", "密碼是 1115"},
		{"三到五萬塊", "3 到 5 萬塊"},
		{"一百二到一百三", "120 到 130"},
		{"兩小時三十分鐘", "2 小時 30 分鐘"},
		{"我們用的是 Python 三點十二版", "我們用的是 Python 3.12 版"},
		{"一分五十二秒", "1 分 52 秒"},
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
		{"對方要負百分之七十的責任", "對方要負 70% 的責任"},
		{"每個人要負五千元", "每個人要負 5000 元"},
		{"成長率是負百分之三", "成長率是負 3%"},
		{"零九一二 三四五 六七八", "0912 345 678"},
		{"圓周率大概是三點一四", "圓周率大概是 3.14"},
		{"波長五百三十二奈米", "波長 532 奈米"},
		{"四八八的雷射", "488 的雷射"},
		{"零九一二三四五六七八", "0912345678"},
		{"第二十五頁", "第 25 頁"},
		{"第三章", "第 3 章"},
		{"四K螢幕", "4K 螢幕"},
		{"三 D 列印", "3D 列印"},
		{"五千二", "5200"},
		{"身高一百八", "身高 180"},
		{"五到二十個", "5 到 20 個"},
		{"一萬五到兩萬", "15,000 到 20,000"},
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
		"七七八八", "三四五個", "一二三四", "每一分鐘", "下一秒", "漲了一倍", "這一 part", "AI 一出來", "十五二十分鐘", "雙十一特價", "早一點八點到", "往後的十年二十年",
		"從零開始", "一千零一夜", "十四行詩", "在二、三十歲時達成", "大概十五、六歲", "靠一點一滴累積", "初一十五要拜拜", "八月十五吃月餅",
		"營收三億五千", "兩億五千人", "這兩點十分重要", "這一點十分重要", "以上三點十分關鍵", "三元鋰電池", "單一 K 棒", "大三 C 班", "正經八百的", "他都七老八十了", "一磚一瓦蓋起來的", "連中三元", "四度贏得奧運", "時間一分一秒過去",
		"大概打個七八折", "一二四樓都有廁所", "下午的 meeting 三點十五，你要來嗎", "差了百分之一秒", "他一趴下去就睡著了", "個位和十位", "個位數是三十位數是四", "停車費三十一小時", "快一點五分鐘到", "講三點五分鐘就好", "一 V 一", "路易十四的皇宮",
		"祖宗十八代", "載了六大卡車", "大年三十", "廿四歲", "唐詩三百首", "第一集團", "二倍體", "十年如一日", "三十年河東", "躲不過十五", "十步之內", "一百個不願意", "今天是八月十五，中秋節", "三十而已很好看", "高八度", "這一點五公分很重要", "九二九五九八",
		"市值一兆兩千", "一兆六千瓦", "五點三樓見", "幾百分之一", "只有數百分之一的機會", "他存了一百萬五", "一千萬五百", "2024 十二月二十五號", "一百呃二十個人", "笑一笑，十年少", "他一到十八歲就搬出去", "只考了八分三十個人都在笑", "三十點五十", "早上六點五公里路跑", "晚上八點三公分厚的雪", "再往左邊一點五公分", "聲音小一點十五分再開始", "大概百分之五、六", "五到十幾個人", "大概三五百塊", "十五點三個人到", "這件三折", "有零個人", "二十到十個",
		"薪水才三萬一個月", "八十萬一坪", "兩百一小時", "五千萬一次", "下禮拜三十五號", "禮拜三三十一號", "兩到三千塊", "三到四十分鐘", "他一到三十歲就結婚", "五到六千萬人", "快門五百分之一秒",
		"下午兩點三個人", "第二點三個重點", "再高一點十公分", "那麼一點四處浮動", "聲音大一點三十分貝", "身高一公尺八", "十五 六歲", "四 五歲", "四元數", "三元及第", "一元復始", "十位、百位、千位",
		"四四十六", "十位數是七", "一波三折", "二十一比十九", "一九二零乘一零八零", "不要用三點十二，因為", "一分鐘一分鐘地過", "第一二四組先上台", "會議三點零五開始", "早上九點一到就要進辦公室", "九點一過就關門", "一九二點一六八點一點一", "十萬火急", "他是個二百五",
		"三十三間堂", "三百六十行", "分割得七零八落", "大三元", "數以十億計",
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
		{"四周一片漆黑", "四周一片漆黑"},
		{"那個周杰倫的歌", "那個周杰倫的歌"},
		{"我跟周六福珠寶合作", "我跟周六福珠寶合作"},
		{"這個周長要怎麼算", "這個周長要怎麼算"},
		{"周一到周五，上周五", "週一到週五，上週五"},
		{"周六周日都可以", "週六週日都可以"},
		{"我訂了一本商業周刊", "我訂了一本商業周刊"},
		{"鏈接到這個網站，點鏈接", "連結到這個網站，點連結"},
		{"資金鏈接近斷裂，用鐵鏈接起來", "資金鏈接近斷裂，用鐵鏈接起來"},
		{"公鏈接下來會很熱", "公鏈接下來會很熱"},
		{"我一周工作五天", "我一週工作五天"},
		{"一周兩周吧，每周給一次", "一週兩週吧，每週給一次"},
		{"第一周杰倫就唱了", "第一周杰倫就唱了"},
		{"這裡有 3 隻會飛的鳥", "這裡有 3 隻會飛的鳥"},
		{"上周先生說的", "上周先生說的"},
		{"點擊鏈接", "點擊連結"},
		{"概率很高", "機率很高"},
		{"賬戶裏的錢", "帳戶裡的錢"},
		{"隻有一隻", "只有一隻"},
		{"那三隻有毛", "那三隻有毛"},
		{"茶几在后面", "茶几在後面"},
		{"皇后和太后", "皇后和太后"},
		{"蘋果供應鏈接單暢旺", "蘋果供應鏈接單暢旺"},
		{"犬隻要植入晶片", "犬隻要植入晶片"},
		{"船隻要進港", "船隻要進港"},
		{"西周末年", "西周末年"},
		{"夏商周三代", "夏商周三代"},
		{"那周杰倫呢", "那周杰倫呢"},
		{"周一鳴老師", "周一鳴老師"},
		{"周一早上開會", "週一早上開會"},
		{"金鐘視后", "金鐘視后"},
		{"王后這樣愛他", "王后這樣愛他"},
		{"蜂后會產卵", "蜂后會產卵"},
		{"呂后專權", "呂后專權"},
		{"用AI做PPT很快", "用 AI 做 PPT 很快"},
		{"賺了25%就賣", "賺了 25% 就賣"},
	})
}

func TestEnglish(t *testing.T) {
	check(t, english.Text, [][2]string{
		{"Um, so the the lens is, uh, in the way.", "So the lens is, in the way."},
		{"It works, uh.", "It works."},
		{"Hmm. That is odd.", "That is odd."},
		{"Um.", ""},
		{"Look in the in the lens.", "Look in the lens."},
		{"I, I think so.", "I think so."},
		{"And, and then we go.", "And then we go."},
		{"You, you know it.", "You know it."},
		{"It it works.", "It works."},
		{"Um — I think so.", "— I think so."},
		{"Um, “yes” is what they said.", "“Yes” is what they said."},
		{"Uh, £5 for that.", "£5 for that."},
		{"Um, élan is the word.", "Élan is the word."},
		{"Um, .NET is good.", ".NET is good."},
		{"We put it in in in the sample.", "We put it in the sample."},
		{"Um I think so.", "I think so."},
		{"What we we need is time.", "What we need is time."},
		{"Um, eBay is fine with that.", "eBay is fine with that."},
		{"And here is the the the image.", "And here is the image."},
	})
	for _, text := range []string{
		"I told you you have to go.", "I told you, you have to go.", "Thank you, you too.", "What it is is a test.", "What he did did not work.",
		"It was so so.", "It is so so good.", "Do this this week.", "Log in, in the morning.", "I think that that is right.", "I had had enough.",
		"If I can help it, it will.", "It is for you, for you.", "It is very, very slow.", "No no no.", "Uh huh, I see.", "The gum is 5 um thick.",
		"We use C#, .NET, and Java.", "Values like .1, .2, .3 are fine.", "The range is 0, .5, 1.", "I studied at UM in Ann Arbor.",
		"It goes on and on and on.", "And on and on it goes.", "Um Ahmad is a woman.", "But, uh oh, there is a dolphin.", "Hmm?", "Indeed, that that would be right.", "Like this, this, this and this.",
		"It was so so so good.", "People say um and uh when they are nervous.", "I cut out every um and uh that they said.", "It makes you go hmm.", "The feature is about ten um wide.", "World War I I think started in 1914.",
		"In Python you write and and or.", "Umm al-Quwain is a city, and it is hot.", "We are so, so, so happy about it.", "You can log in in the morning.", "She got an A, a B and a C.", "Go on on your own.", "Look forward to to it.", "I am thinking of of course that.",
		"What ?", "Use .NET for this.", ".NET is fine.", "Open the .env file.", "Save it as .md, please.", "Well... maybe.", "1, 2, 3", "♪",
	} {
		if got := english.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
}

// Um is a word in German and Portuguese, and the French set a space before some marks.
func TestAForeignLineInAnEnglishTalk(t *testing.T) {
	lines := []Line{}
	for _, text := range []string{"So this is the lens that you want.", "And they have it for you.", "What are we doing with this?", "It is not that hard to do.", "You have what they are for."} {
		lines = append(lines, Line{Text: text}, Line{Text: text})
	}
	for _, text := range []string{"Okay, um drei Uhr treffen wir uns.", "Es geht um die IT-Abteilung.", "Um diese These geht es.", "Wir haben das Know-how, um das zu bauen.", "Yes, um momento por favor.", "Look, um dia de cada vez.", "That's it, sagte er, um für alle zu zahlen."} {
		lines = append(lines, Line{Text: text})
	}
	for i, got := range Of(lines).Lines(lines) {
		if got != lines[i].Text {
			t.Errorf("%s became %s", lines[i].Text, got)
		}
	}
}

// Music behind a talk may be heard as words of another language.
func TestAChineseTalkWithMusic(t *testing.T) {
	lines := []Line{{Text: "呃，我們先看這個呃，聲音的部分"}, {Text: "嗯，一共十五分鐘"}, {Text: "這這個很好"}, {Text: "君の声が、声が聞こえる"}}
	want := []string{"我們先看這個，聲音的部分", "一共 15 分鐘", "這個很好", "君の声が、声が聞こえる"}
	for i, got := range Of(lines).Lines(lines) {
		if got != want[i] {
			t.Errorf("%s became %s, want %s", lines[i].Text, got, want[i])
		}
	}
}

func TestOtherLanguagesStayAsTheyAre(t *testing.T) {
	for _, talk := range [][]string{
		{"Wir treffen uns um acht Uhr.", "Es geht um die die Linse.", "Um das zu sehen, was was ist."},
		{"Isto é um teste.", "Eu tenho um carro.", "Um, dois, três."},
		{"Quoi ? Vraiment !", "On y va , d'accord ?", "Il y a a priori un problème."},
		{"一人で行きました", "二十歳", "五十個", "いろいろいろいろある", "了解了解", "そうですね"},
		{"안녕하세요", "네네네", "감사합니다"},
	} {
		lines := []Line{}
		for _, text := range talk {
			lines = append(lines, Line{Text: text})
		}
		for i, got := range Of(lines).Lines(lines) {
			if got != talk[i] || Of(lines).Text(talk[i]) != talk[i] {
				t.Errorf("%s became %s or %s", talk[i], got, Of(lines).Text(talk[i]))
			}
		}
	}
}

func TestOneLineInAnotherLanguage(t *testing.T) {
	for _, text := range []string{"Wir treffen uns um acht Uhr.", "Eu tenho um carro.", "Um dois três.", "Cada um de nós deve ser um herói.", "Samochód działa, a ja jestem."} {
		if got := english.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
}

func TestTextStaysReadable(t *testing.T) {
	for _, talk := range []Speech{chinese, english, {chinese: true, english: true}} {
		for _, text := range []string{"Um — so", "Uh, “the the” one", "呃，“我我”說", "嗯…é", "uh é é", "Um, 🙂 that is it", "一一一一二點五點", "負", "百分之", "第", "點五"} {
			if got := talk.Text(text); !utf8.ValidString(got) {
				t.Errorf("%q became %q", text, got)
			} else if again := talk.Text(got); again != got {
				t.Errorf("%q became %q and then %q", text, got, again)
			}
		}
	}
}

// A talk that measures in R says 二 R as well. Nothing else tells that this is an amount.
func TestForeignUnitsOfATalk(t *testing.T) {
	talk := []Line{{Text: "停損抓一點二 R。"}, {Text: "這筆賺了 3.8R。"}}
	speech := Of(talk)
	for text, want := range map[string]string{
		"目標在 1.2R 到二 R 之間": "目標在 1.2R 到 2R 之間",
		"這次拿到六 R。":         "這次拿到 6R。",
		"兩 R 也可以":          "2R 也可以",
		"漲一 R 就走":          "漲 1R 就走",
		"統一 R 值的寫法":        "統一 R 值的寫法",
		"這裡有兩個重點，第二 R 是什麼": "這裡有兩個重點，第二 R 是什麼",
		"唯一 R 的定義":         "唯一 R 的定義",
		"三 K 線":            "三 K 線", // nobody measured in K
	} {
		if got := speech.Text(text); got != want {
			t.Errorf("%q becomes %q, want %q", text, got, want)
		}
	}
	if got := Of(talk[:1]).Text("二 R 是什麼"); got != "二 R 是什麼" { // one mention is no habit
		t.Errorf("after one mention: %q", got)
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
