package tidy

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/textlayout"
)

// All tables here are compared with folded text, so they hold for both scripts.
var (
	digitValues = map[rune]int64{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	scaleValues = map[rune]int64{'十': 10, '百': 100, '千': 1000, '万': 10_000, '亿': 100_000_000}

	// A measure takes figures from one on, a count only from ten on: 三公里, but 三個.
	measures = foldedList("公噸 英里 海里 英吋 英寸 吋 英尺 公頃 奈米 納米 微米 毫米 公分 厘米 公釐 公尺 公里 公斤 公克 毫克 微克 毫升 微升 公升 奈秒 微秒 毫秒 " +
		"分鐘 小時 秒鐘 秒 倍 歐元 美元 美金 台幣 日圓 日元 人民幣 塊錢 坪 兆 樓 歲 位元 大卡")
	counts = foldedList("噸 斤 週年 週歲 趴 元 瓦 伏特 赫茲 像素 度 碗 首 部 座 輛 棟 把 道 關 盤 杯 瓶 套 幅 幀 個 天 年 次 位 人 件 種 塊 條 張 支 隻 本 台 臺 組 筆 題 堂 集 期 家 間 " +
		"字 行 列 步 層 段 篇 句 根 顆 口 股 檔 班 屆 名 票 場 圈 格 封 頭 份 代 號 日 頁 週 章 項 款 分 桌 趟 晚 夜 路 巷 弄 世紀 年代 項目 回合")
	// An amount may end before these: 五千二左右, 三十以上的, 賣一萬五了.
	limits = foldedList("左右 以上 以下 以內 以外 上下 出頭 之間 之內 漲到 跌到 升到 降到 漲至 跌至 升至 降至 跌破")
	bounds = foldedList("的 之後 版 了 啊 哦 喔 吧 呢 嗎 欸 耶 啦 嘛 而已")
	// Behind these an amount is expected. Behind others the figures may be a name: 路易十四的.
	leads = foldedList("是 有 到 至 要 約 概 過 破 近 達 於 為 成 剩 共 計 差 才 只 就 快 滿 逾 花 付 繳 收 賣 買 給 賺 賠 虧 漲 跌 加 減 乘 除 降 升 增 用 設 抓 拿 考 得 算 出 從 " +
		"已經 價 錢 高 低 重 長 寬 深 厚 速 今年 明年 去年 已 每 和 跟 或 比 我 他 她 後 負 說 講 喊 叫 小時")
	// These units number things as well. The price of thirty may be meant for one of the others.
	numbered = foldedList("年 歲 號 樓 度 分鐘 秒 日 頁 章 條 屆 週 世紀 年代 分 期 集 代 趴 元 塊 倍 路 巷 弄 週年 週歲")
	money    = foldedList("台幣 塊 元 美金 美元 歐元 日圓 日元 人民幣")
	// Foreign units behind an amount, and the few behind a single digit: 4K, 5G, 3D.
	figureUnits = wordSet("kb mb gb tb pb kg mg km cm mm um nm ms us ns hz khz mhz ghz thz mv kw mw ma db px fps bit bits k g d r x c p h t b m s v w a")
	shortUnits  = wordSet("2d 3d 4d 2k 4k 8k 3g 4g 5g 6g 3c")
	// Behind these a digit is a name: 高三 C 班, 週三, 策略二 R 倍數.
	labels = foldedList("大 高 國 小 初 單 第 週 拜 期 老 再 不 策略 方案 方法 條件 規則 公式 問題 假設 步驟 階段 版本 計畫 計劃 模式 類型 案例 範例 實驗 情境 重點 部分 選項 組 班 圖 表 章 課 題 型 式 號")
	// A share index is called by its number: 標普五百, 日經二二五.
	indexes  = foldedList("標普 標準普爾 標準普爾指數 日經 富時 羅素 滬深 中證 那斯達克 納斯達克")
	daytimes = foldedList("早上 上午 中午 下午 晚上 凌晨 清晨 傍晚 半夜 今晚 明早 今天 明天 昨天 後天")

	// Expressions that keep their words although they look like an amount.
	fixed = foldedList("十分 十足 十字 十全 十大 雙十一 雙十二 雙十 十八般 十八羅漢 十四行詩 十二指腸 十二生肖 十二星座 十一奉獻 二十四節氣 二十四孝 三十六計 七十二變 " +
		"三十而立 四十不惑 五十肩 五十步笑百步 一千零一夜 三分鐘熱度 三點一線 三度空間 二元 三元組 三元運算 一元一次 一元二次 一元復始 五四三 二二八 九二一 三六九 " +
		"一三五 二四六 二百五 十萬火急 十萬八千里 兩萬五千里 不怕一萬 十萬個為什麼 三十三間堂 大三元 七零八落 七零八碎 九九八十一 四四十六 一五一十 三三兩兩 三百六十行 三百六十五行 初一十五 一波三折 " +
		"十年寒窗 十年少 十年樹木 十年磨一劍 十人十色 十項全能 十位、百位 十位數 百位數 千位數 有一點 一點一滴 一點一點 差一點 早一點 晚一點 慢一點 快一點 多一點 少一點 這一點 那一點 哪一點 一點也 一點都 一點點 退一萬步 百分百 十二萬分 道一萬 三十六天罡 十天干 十四張站 七十二家房客 海底兩萬 二十世紀福斯 " +
		"大年三十 十年浩劫 十年動亂 十年河東 十年河西 三十年河東 三十年河西 十年怕 十年不晚 十年功 讀十年書 十年窗下 十年生聚 五百年前是一家 上下五千年 十八層地獄 十八代 十二分的 十八的姑娘 " +
		"東四十條 十萬大山 三秒膠 六二五 九一八 半九十 半於九十 躲不過十五 唐詩三百首 古詩十九首 四十二章經 第十二夜 八十天環遊 十六分音 十天半 正經八百 七老八十 連中三元 一磚一瓦 一目十行 十二萬分 路易十 八百年前 " +
		"一些 一起 一定 一樣 一直 一般 一下 一旦 一切 一共 一致 一律 一邊 一面 一開始 一口氣 一連串 一系列 一輩子 一會兒 一會 一時 一路 一再 一向 一來 統一 唯一 萬一")
)

func foldedList(text string) []string {
	list := strings.Fields(folded([]rune(text)))
	slices.SortStableFunc(list, func(a, b string) int { return len(b) - len(a) })
	return list
}

// figure replaces the runes from one place to another.
type figure struct {
	from, to int
	text     string
}

// numberLine is a subtitle while its numbers are read.
type numberLine struct {
	line  []rune // as it was written
	fold  []rune // the same in one script
	fixed []bool // part of a fixed expression
	units string // see unitsOf
}

// measured finds an amount that can only be one with the foreign letters behind it: 1.5R, 一點五 R.
var measured = regexp.MustCompile(`(?:[0-9]|[點点][零〇一二三四五六七八九]+) ?([A-Za-z]{1,3})(?:[^A-Za-z0-9]|$)`)

// unitsOf lists the foreign units a talk measures in, each between two spaces. Where it speaks
// of 1.5R, the 二 R in the next line is an amount as well.
func unitsOf(lines []Line) string {
	seen, units := map[string]int{}, ""
	for _, line := range lines {
		for _, match := range measured.FindAllStringSubmatch(line.Text, -1) {
			unit := strings.ToLower(match[1])
			if seen[unit]++; seen[unit] == 2 && figureUnits[unit] && unit != "k" { // 2330 K 線
				units = strings.TrimSuffix(units, " ") + " " + unit + " "
			}
		}
	}
	return units
}

// Numbers writes amounts, dates, percentages and codes in figures, the way a reader in
// Taiwan expects them. Words are never wrong, only longer. So a number becomes figures
// where it, what stands before it and what stands behind it leave no doubt, and any other
// stays: 三個, 第一步, 兩三天, 十分, 三萬一個月.
func Numbers(text string) string { return inFigures(text, "") }

func inFigures(text, units string) string {
	if !strings.ContainsFunc(text, func(r rune) bool { return isNumeral(textlayout.FoldRune(r)) }) {
		return text
	}
	said := newNumberLine([]rune(text))
	said.units = units
	var out strings.Builder
	at := 0
	for i := 0; i < len(said.fold); {
		if !isNumeral(said.fold[i]) || said.fixed[i] {
			i++
			continue
		}
		found, end := said.read(i)
		for _, f := range found {
			out.WriteString(string(said.line[at:f.from]))
			if f.from > 0 && said.line[f.from-1] != ' ' && said.latinLength(f.from) > 1 {
				out.WriteByte(' ') // YouTube十萬訂閱
			}
			out.WriteString(f.text)
			at = f.to
			if at+1 < len(said.line) && said.line[at] == ' ' && isLatin(said.line[at+1]) && !unicode.IsDigit(said.line[at+1]) && (at+2 == len(said.line) || !isLatin(said.line[at+2])) {
				at++ // 三 D becomes 3D
			}
		}
		i = max(end, i+1)
	}
	return out.String() + string(said.line[at:])
}

func newNumberLine(line []rune) numberLine {
	said := numberLine{line: line, fold: []rune(folded(line)), fixed: make([]bool, len(line))}
	for from := range said.fold {
		for _, expression := range fixed {
			size := len([]rune(expression))
			if !said.after(from, expression) || said.cutsNumber(from, from+size) {
				continue
			}
			for at := from; at < from+size; at++ {
				said.fixed[at] = true
			}
			break
		}
	}
	return said
}

// cutsNumber reports an expression that is only a part of a longer number: the 十分 of
// 二十分鐘, the 萬一 of 三萬一千.
func (said numberLine) cutsNumber(from, to int) bool {
	if isNumeral(said.fold[from]) && from > 0 {
		if isNumeral(said.fold[from-1]) || said.fold[from-1] == '点' && from > 1 && isNumeral(said.fold[from-2]) {
			return true
		}
	}
	if to == len(said.fold) {
		return false
	}
	if said.fold[to-1] == '点' && isNumeral(said.fold[to]) {
		return true // 有一點五倍
	}
	return isNumeral(said.fold[to-1]) && isNumeral(said.fold[to]) || said.after(from, "十分钟") || said.after(from, "十分之")
}

func (said numberLine) before(at int, words ...string) bool {
	return slices.ContainsFunc(words, func(word string) bool {
		size := len([]rune(word))
		return at >= size && string(said.fold[at-size:at]) == word
	})
}

func (said numberLine) after(at int, words ...string) bool {
	return slices.ContainsFunc(words, func(word string) bool {
		size := len([]rune(word))
		return at+size <= len(said.fold) && string(said.fold[at:at+size]) == word
	})
}

// numeral reports one at a place that is no part of an expression.
func (said numberLine) numeral(at int) bool {
	return at >= 0 && at < len(said.fold) && !said.fixed[at] && isNumeral(said.fold[at])
}

func isNumeral(r rune) bool {
	_, digit := digitValues[r]
	return digit || scaleValues[r] > 0
}

func isDigit(r rune) bool {
	_, digit := digitValues[r]
	return digit && r != '两'
}

func (said numberLine) run(from int, belongs func(rune) bool) int {
	to := from
	for to < len(said.fold) && !said.fixed[to] && belongs(said.fold[to]) {
		to++
	}
	return to
}

// extent is where everything that hangs together with a number ends: 三點十五, 五到十, 三分之二,
// 二、三十. All of it is read, or none.
func (said numberLine) extent(from int) int {
	to := said.run(from, isNumeral)
	for to < len(said.fold) {
		next := to
		switch {
		case said.after(to, "分之"):
			next += 2
		case strings.ContainsRune("点到至、又", said.fold[to]):
			next++
			if said.after(next, "百分之") {
				next += 3
			}
		}
		if next == to || !said.numeral(next) {
			break
		}
		to = said.run(next, isNumeral)
	}
	return to
}

// read turns what starts at a numeral into figures. Without any, it only says where to go on.
func (said numberLine) read(from int) ([]figure, int) {
	end := said.extent(from)
	switch {
	case said.behindFigures(from):
		if day, last := said.month(from); day != nil {
			return nil, last // 2024十二月二十五號
		}
		return nil, end // 0050二十年 is not 005020 年
	case said.broken(from, end), said.before(from, "兆") && said.numeral(from-2) && !slices.Contains(said.fold[from:end], '亿'),
		said.after(from, "百分之") && (said.before(from, "几") || said.before(from, "数") && !(from > 1 && strings.ContainsRune("指分人次倍总参基系点度位多半股票件", said.fold[from-2]))):
		return nil, end // 一兆兩千 leaves out its 億, 數百分之一
	case said.after(from, "百分之"):
		return said.percentage(from, end), end
	case said.before(from, "星期", "拜", "周", "几", "数以", "分之", "初", "又", "廿", "卅"), said.before(from, "多") && said.numeral(from-2),
		said.fold[from] == '十' && said.before(from, "数"), said.before(from, "比", "乘", "加", "减") && said.numeral(from-2), said.before(from, "乘以", "除以") && said.numeral(from-3),
		said.before(from, "分") && said.numeral(from-2), // 兩小時零一分三十秒 and 四分一毫米
		from > 1 && strings.ContainsRune("、, ", said.fold[from-1]) && digitValues[said.fold[from-2]] > 0 && !said.fixed[from-2] &&
			(said.short(from-2) || said.short(from) && strings.ContainsRune("、 ", said.fold[from-1])): // 四、五歲, 十五 六歲
		return nil, end
	}
	for _, reader := range []func(int, int) ([]figure, int){said.date, said.lapse, said.clock, said.code, said.amounts} {
		if found, to := reader(from, end); found != nil {
			return found, to
		}
	}
	return nil, end
}

// behindFigures reports a number right behind Arabic digits.
func (said numberLine) behindFigures(from int) bool {
	if from > 0 && said.line[from-1] == ' ' {
		from--
	}
	return from > 0 && unicode.IsDigit(said.line[from-1])
}

// broken reports a number with a sound inside: 一百呃二十個人.
func (said numberLine) broken(from, end int) bool {
	return from > 1 && isSound(said.line[from-1]) && isNumber(said.line[from-2]) || end+1 < len(said.line) && isSound(said.line[end]) && isNumber(said.line[end+1])
}

// short reports a digit that stands by itself.
func (said numberLine) short(at int) bool {
	return !said.numeral(at-1) && !said.numeral(at+1)
}

// percentage reads 百分之五, 百分之三點五 and 百分之五到十.
func (said numberLine) percentage(from, end int) []figure {
	found := []figure{}
	for at := from; at < end; {
		start := at
		if said.after(at, "百分之") {
			at += 3
		}
		n, ok := said.quantity(at)
		if !ok || n.tail {
			return nil
		}
		found = append(found, figure{start, n.to, n.text + "%"})
		if at = n.to; at < end {
			if !said.after(at, "到", "至") {
				return nil
			}
			at++
		}
	}
	last := found[len(found)-1].to
	if said.loose(last) || said.measure(last) != "" || said.after(last, "趴", "分", "度", "点") || len(found) > 1 && !said.after(found[1].from, "百分之") && said.unit(last) != "" {
		return nil // 百分之二十幾, 百分之一秒, 百分之五到十個
	}
	return found
}

// loose reports what makes an amount a rough one: 十幾, 一百多, 三點一刻.
func (said numberLine) loose(at int) bool {
	return said.after(at, "几", "多", "余", "来", "好几", "分之", "刻", "又")
}

// date reads 二零二六年十二月二十七號 and 一月十五號, but not 一月 or 八月十五.
func (said numberLine) date(from, end int) ([]figure, int) {
	to := said.run(from, isNumeral)
	if !said.after(to, "年") || said.after(to, "年级") {
		return said.month(from)
	}
	digits := said.fold[from:to]
	value, whole := amount(digits)
	year := figure{from, to, strconv.FormatInt(value, 10)}
	if spelled := said.spells(from, to); spelled {
		year.text = code(digits)
		if len(digits) == 2 && digits[1] == '零' && said.after(to, "年代") {
			return []figure{year}, to
		}
		whole = len(digits) == 3 || len(digits) == 4 && digitValues[digits[0]] >= 1 && digitValues[digits[0]] <= 2
	}
	day, last := said.month(to + 1)
	switch {
	case !whole:
		return nil, 0
	case len(day) > 1 && (value >= 10 || len(digits) > 2): // 一百零七年九月十一日
		return append([]figure{year}, day...), last
	case len(digits) == 3 && said.spells(from, to) && !rhythmic(digits): // 八六八年
	case len(digits) != 4 && !said.before(from, "民国"), len(digits) == 4 && !said.spells(from, to) && !said.before(from, "民国"):
		return nil, 0
	case day != nil:
		return append([]figure{year}, day...), last
	}
	if month := said.run(to+1, isNumeral); said.after(month, "月") && !said.after(month+1, "到", "至") {
		if value, ok := amount(said.fold[to+1 : month]); ok && value >= 1 && value <= 12 {
			return []figure{year, {to + 1, month, strconv.FormatInt(value, 10)}}, month
		}
	}
	return []figure{year}, to
}

// month reads a month with its day.
func (said numberLine) month(from int) ([]figure, int) {
	to := said.run(from, isNumeral)
	month, ok := amount(said.fold[from:max(from, to)])
	if !ok || month < 1 || month > 12 || !said.after(to, "月") {
		return nil, 0
	}
	end := said.run(to+1, isNumeral)
	day, ok := amount(said.fold[to+1 : max(to+1, end)])
	if !ok || day < 1 || day > 31 || !said.after(end, "日", "号") {
		return nil, 0
	}
	return []figure{{from, to, strconv.FormatInt(month, 10)}, {to + 1, end, strconv.FormatInt(day, 10)}}, end
}

// lapse reads 一分五十二秒.
func (said numberLine) lapse(from, end int) ([]figure, int) {
	minutes, ok := said.quantity(from)
	if !ok || minutes.tail || minutes.decimal || minutes.to != end || !said.after(end, "分") || !said.numeral(end+1) {
		return nil, 0
	}
	seconds, ok := said.quantity(end + 1)
	if !ok || seconds.tail || !said.after(seconds.to, "秒") || minutes.value == 1 && seconds.value == 1 { // 一分一秒
		return nil, 0
	}
	return []figure{{from, end, minutes.text}, {end + 1, seconds.to, seconds.text}}, seconds.to
}

// clock reads a time with minutes, 三點四十五分. The full hour stays in words, and so does
// what may be a full hour and something else: 兩點三個人.
func (said numberLine) clock(from, end int) ([]figure, int) {
	point := said.run(from, isNumeral)
	hour, ok := amount(said.fold[from:point])
	if !ok || !said.after(point, "点") || said.before(from, "第") {
		return nil, 0
	}
	to := said.run(point+1, isNumeral)
	digits := said.fold[point+1 : max(to, point+1)]
	padded := len(digits) == 2 && digits[0] == '零'
	minute, whole := amount([]rune(strings.TrimPrefix(string(digits), "零")))
	if to != end || !whole || !padded && digits[0] == '零' || said.loose(to) {
		return nil, 0
	}
	text := strconv.FormatInt(minute, 10)
	if padded {
		text = "0" + text
	}
	if slices.Contains(digits, '十') && said.latinBefore(from) {
		if minute%5 == 0 || !said.boundary(to) {
			return nil, 0 // meeting 三點十五
		}
		return []figure{{from, to, strconv.FormatInt(hour, 10) + "." + text}}, to // Python 三點十二
	}
	if hour == 1 && said.comparative(from) {
		return nil, 0 // 大一點三十分貝
	}
	timed := said.after(to, "分") && !said.after(to, "分钟", "分之", "分贝")
	ofDay := slices.ContainsFunc(daytimes, func(word string) bool { return said.before(from, word) })
	long := padded || slices.Contains(digits, '十')
	if string(digits) == "十" && !ofDay && !(timed && said.boundary(to+1)) {
		return nil, 0 // 這兩點十分重要
	}
	switch {
	case hour > 24 || minute > 59:
		return nil, 0
	case long && timed, timed && ofDay, long && (ofDay || minute%5 == 0 && !padded) && said.boundary(to):
		return []figure{{from, point, strconv.FormatInt(hour, 10)}, {point + 1, to, text}}, to
	}
	return nil, 0
}

// code reads digits said one by one, 四八八 and 零九一二. A rough amount, 三四天, and digits
// that are said for their rhythm, 七七八八, are none.
func (said numberLine) code(from, end int) ([]figure, int) {
	to := said.run(from, isNumeral)
	if to != end || !said.spells(from, to) || said.before(from, "第") {
		return nil, 0
	}
	digits := said.fold[from:to]
	if len(digits) == 2 && said.after(to, "折") && digitValues[digits[0]] >= 5 && digitValues[digits[1]]-digitValues[digits[0]] != 1 {
		return []figure{{from, to, code(digits)}}, to // 八五折, but 七八折
	}
	if len(digits) < 3 || rhythmic(digits) || said.after(to, "楼") {
		return nil, 0 // 一二四樓
	}
	if len(digits) > 4 && digits[0] != '零' && (from == 0 || !said.led(from)) {
		return nil, 0 // 九二九五九八 may be three numbers
	}
	found := []figure{{from, to, code(digits)}}
	for digits[0] == '零' && to+1 < len(said.fold) && strings.ContainsRune(" -,、", said.fold[to]) { // 零九一二 三四五 六七八
		next := said.run(to+1, isNumeral)
		if next < to+3 || !said.spells(to+1, next) {
			break
		}
		found, to = append(found, figure{to + 1, next, code(said.fold[to+1 : next])}), next
	}
	if said.boundary(to) || len(digits) > 3 && said.after(to, "跟", "和", "与") || said.after(to, "号", "巷", "室", "房", "班", "路", "专线", "人力", "大楼", "激光", "雷射") || said.measure(to) != "" || said.latinAfter(to) != "" {
		return found, to
	}
	return nil, 0
}

func (said numberLine) spells(from, to int) bool {
	return to > from+1 && !slices.ContainsFunc(said.fold[from:to], func(r rune) bool { return !isDigit(r) })
}

// rhythmic reports digits that are counted or listed: 三二一, 一三五七, 一二四, 五五六六.
func rhythmic(digits []rune) bool {
	if slices.Contains(digits, '零') {
		return false
	}
	step := func(at int) int64 { return digitValues[digits[at]] - digitValues[digits[at-1]] }
	even, rising, pairs := step(1) != 0, len(digits) == 3, len(digits)%2 == 0
	for i := 1; i < len(digits); i++ {
		even = even && step(i) == step(1)
		rising = rising && step(i) > 0
		pairs = pairs && (i%2 == 0 || step(i) == 0)
	}
	return even || rising || pairs
}

// quantity is one amount: 一千一百九十九萬, 五千二 or 三點五.
type quantity struct {
	to      int
	text    string
	value   int64 // of a whole number
	tail    bool  // it leaves out the last scale, 五千二
	decimal bool
}

func (said numberLine) quantity(from int) (quantity, bool) {
	to := said.run(from, isNumeral)
	if to > from+1 && said.fold[to-1] == '两' && scaleValues[said.fold[to-2]] > 0 {
		to-- // 五百兩 of silver
	}
	run := said.fold[from:to]
	value, ok := amount(run)
	if !ok {
		return quantity{}, false
	}
	n := quantity{to: to, text: figures(value), value: value}
	if last := len(run) - 1; last > 0 && digitValues[run[last]] > 0 && scaleValues[run[last-1]] >= 100 {
		n.tail = true
	}
	if !said.after(to, "点") {
		return n, true
	}
	end := said.run(to+1, isDigit)
	if end == to+1 {
		return n, true
	}
	n.text = strconv.FormatInt(value, 10) + "." + code(said.fold[to+1:end])
	n.to, n.decimal = end, true
	if end < len(said.fold) && !said.fixed[end] && scaleValues[said.fold[end]] >= 10_000 {
		n.to++ // 兩百二十五點五萬
		n.text += string(said.line[end])
	}
	return n, !n.tail && !said.numeral(n.to)
}

// amounts reads an amount or the two ends of a range.
func (said numberLine) amounts(from, end int) ([]figure, int) {
	first, ok := said.quantity(from)
	if !ok {
		return nil, 0
	}
	if first.to == end || end == first.to+1 && said.fold[first.to] == '两' {
		if !said.clear(from, first) {
			return nil, 0
		}
		return []figure{said.signed(from, first)}, first.to
	}
	if said.after(first.to, "、") && said.boundary(first.to) && first.value >= 10 && !said.listed(first.to) && said.clear(from, first) {
		return []figure{{from, first.to, first.text}}, first.to // 二十、三十、四十
	}
	if !said.after(first.to, "到", "至") {
		return nil, 0
	}
	start := first.to + 1
	second, ok := said.quantity(start)
	if !ok || second.to != end || !said.clear(start, second) || said.before(from, "第") {
		return nil, 0
	}
	if !first.decimal && !second.decimal && !said.apart(from, first, second) {
		return nil, 0
	}
	if min(first.value, second.value) >= 10_000 && (first.value%10_000 == 0) != (second.value%10_000 == 0) {
		first.text, second.text = grouped(first.value), grouped(second.value)
	}
	return []figure{{from, first.to, first.text}, {start, second.to, second.text}}, end
}

// apart reports a range whose ends do not share a word: 兩到三千 begins at two thousand, and
// 他一到三十歲就 has no beginning.
func (said numberLine) apart(from int, first, second quantity) bool {
	lead := digitValues[said.fold[first.to+1]]
	switch {
	case first.value >= second.value:
		return false
	case first.value == 0:
		return true
	case first.value == 1 && !first.tail:
		return said.before(from, "从", "由") && said.after(second.to, "的") || said.before(from, "从") && said.boundary(second.to)
	case first.value >= 10:
		return second.value/first.value < 100
	case second.value >= 10_000: // 三到五萬 shares its 萬 in figures as well
		return len([]rune(second.text)) == 2
	}
	return second.value < 20 || lead > 0 && lead <= first.value
}

// listed reports a single digit behind a mark, the second half of 十五、六歲.
func (said numberLine) listed(at int) bool {
	return said.numeral(at+1) && digitValues[said.fold[at+1]] > 0 && !said.numeral(at+2)
}

// signed writes minus for a temperature. Anything else may be owed or borne: 負五千元.
func (said numberLine) signed(from int, n quantity) figure {
	if said.before(from, "负") && said.after(n.to, "度") && !said.before(from, "正负") {
		return figure{from - 1, n.to, "-" + n.text}
	}
	return figure{from, n.to, n.text}
}

// clear decides whether an amount can only be read in one way.
func (said numberLine) clear(from int, n quantity) bool {
	unit, latin, last := said.unit(n.to), said.latinAfter(n.to), said.fold[n.to-1]
	behind := n.to + len([]rune(unit))
	switch {
	case said.loose(n.to), said.after(n.to, "到", "至"), said.after(n.to, " ", "、") && said.listed(n.to),
		unit != "" && (said.splits(behind) || said.series(from, n.to, unit) || said.repeats(from, behind)): // 一公尺八, 十年二十年, 一分鐘一分鐘地
		return false
	case said.before(from, "第"):
		return !n.decimal && !n.tail && !said.after(n.to, "集团", "集体") && (said.after(n.to, "章", "页", "题", "集", "条") || n.value >= 10 && (unit != "" || said.boundary(n.to)))
	case said.after(n.to, "倍体", "倍子", "倍性", "倍券", "大卡车", "兆丰"), unit == "年" && said.after(behind, "如一日"), unit == "个" && said.after(behind, "放心", "愿意", "不", "为什么"): // 一百個不願意
		return false
	case n.decimal:
		return said.clearDecimal(from, n)
	case n.value >= 100 && n.value%100 == 0 && !n.tail && slices.ContainsFunc(indexes, func(index string) bool { return said.before(from, index) }):
		return true
	case n.value >= 1_000_000 && n.value%10_000 > 0 && (n.tail || n.value%10_000 < 1000) && !slices.Contains(said.fold[from:n.to], '零'):
		return false // 一百萬五, 一千萬五百
	case n.tail: // 三萬一 and 個月 belong apart
		return said.whole(from, n.to) || said.before(from, "个") && said.boundary(n.to) || last != '一' && said.led(from) && slices.ContainsFunc(money, func(word string) bool { return said.after(n.to, word) })
	case n.value >= 13 && said.after(n.to, "点"):
		return !said.numeral(n.to + 1)
	case n.value >= 10_000 && scaleValues[last] >= 10_000:
		return true // 十萬觀看: nothing but an amount ends with 萬
	case n.value < 10:
		return said.clearDigit(from, n, unit, latin)
	case unit == "步" && n.value < 100, unit == "行" && n.value < 20, unit == "日" && n.value == 10: // 十步之內, 十行俱下, 十日談
		return false
	case unit == "位" && n.value == 10:
		return said.led(from) && !said.before(from, "和", "跟", "到") && !said.after(behind, "数", "上", "的", "和", "跟") // 個位和十位
	case unit == "位" && said.after(behind, "数"):
		return false // 個位數是三十位數是四
	case unit != "" && last == '一' && n.value > 20 && !slices.Contains(numbered, unit): // 停車費三十一小時 may be thirty an hour
		return said.led(from) && from > 0 && !isMark(said.line[from-1]) && !said.before(from, "价", "钱") && !(said.before(from, "到") && said.numeral(from-2))
	case unit != "", figureUnits[latin], slices.ContainsFunc(limits, func(word string) bool { return said.after(n.to, word) }) && !said.before(from, "月"):
		return true
	}
	return latin != "" && said.led(from) || n.value > 10 && said.whole(from, n.to) || said.latinBefore(from) && said.boundary(n.to)
}

// clearDigit decides about a single digit. It mostly stays a word: 三個, 四度奪冠, 三元鋰電池.
func (said numberLine) clearDigit(from int, n quantity, unit, latin string) bool {
	switch {
	case n.value == 0, said.pointed(from):
		return false
	case latin != "" && strings.Contains(said.units, " "+latin+" ") && !said.labelled(from, n.to, latin) && (n.value > 1 || said.led(from)):
		return true
	case latin != "":
		return !slices.Contains([]string{"k", "g", "d", "c"}, latin) && len(latin) > 1 && figureUnits[latin] ||
			shortUnits[n.text+latin] && !said.before(from, "大", "高", "国", "小", "初", "单", "第", "每") // 四 K, but 大三 C 班
	case said.latinBefore(from): // GPT 四, but not AI 一出來
		return said.fold[from] != '两' && said.latinLength(from) > 1 && (said.boundary(n.to) || said.after(n.to, "是", "和", "跟")) // not 一 V 一
	case said.after(n.to, "折"):
		return said.before(from, "打", "享", "约", "只要", "是") && said.boundary(n.to+1) // 三折其肱
	case unit == "度":
		return said.before(from, "负", "零下", "零上", "摄氏", "华氏", "气温", "温度", "低温", "高温") // otherwise it may count: 四度奪冠
	case unit == "元", unit == "趴":
		return n.value > 1 && said.led(from) && said.boundary(n.to+1) && !said.before(from, "到")
	case unit == "倍", unit == "秒":
		return n.value > 1
	}
	return said.measure(n.to) != ""
}

// labelled reports a digit that names something: 高三 C 班, 策略二 R 倍數, but 最高二 R.
func (said numberLine) labelled(from, to int, latin string) bool {
	behind := strings.TrimPrefix(strings.ToLower(string(said.fold[to:])), " ")
	behind = strings.TrimPrefix(strings.TrimPrefix(behind, latin), " ")
	return strings.HasPrefix(behind, "倍数") || strings.HasPrefix(behind, "值") ||
		!said.before(from, "最高", "最大", "预期") && slices.ContainsFunc(labels, func(word string) bool { return said.before(from, word) })
}

// whole reports an amount without a unit: 賣一萬五了, 三十，四十. At the start of a clause it
// may be a name or a title: 三十而已.
func (said numberLine) whole(from, to int) bool {
	if from == 0 || isMark(said.line[from-1]) {
		return said.boundary(to) && !slices.ContainsFunc(bounds, func(word string) bool { return said.after(to, word) })
	}
	scales := 0
	for _, r := range said.fold[from:to] {
		if scaleValues[r] > 0 {
			scales++
		}
	}
	return (said.led(from) || scales > 1) && said.boundary(to)
}

// led reports a place where an amount is expected.
func (said numberLine) led(from int) bool {
	return from == 0 || isMark(said.line[from-1]) || said.latinBefore(from) || slices.ContainsFunc(leads, func(word string) bool { return said.before(from, word) }) ||
		from > 1 && isNumeral(said.fold[from-2]) && said.unit(from-1) != "" // 一坪八十
}

// clearDecimal asks for a sign that 點 is the point of a number. It also is the hour, and
// 高一點 is a little higher.
func (said numberLine) clearDecimal(from int, n quantity) bool {
	switch {
	case said.before(from, "第"), slices.ContainsFunc(daytimes, func(word string) bool { return said.before(from, word) }), said.after(n.to, "楼"):
		return false // 早上六點五公里路跑, 五點三樓見
	case said.after(n.to, "分钟") && n.value > 0 && n.value <= 24:
		return false // 三點五分鐘講完
	case n.value > 24 && said.unit(n.to) == "":
		return true // no hour
	case n.value == 1 && (said.comparative(from) || said.before(from, "这", "那", "哪", "每") || said.before(from, "有") && said.after(n.to, "分", "秒", "岁")):
		return false // 快一點五分鐘到, 這一點五公分很重要
	case said.measure(n.to) != "", said.after(n.to, "趴", "级", "度", "元", "吨", "斤"), figureUnits[said.latinAfter(n.to)], scaleValues[said.fold[n.to-1]] > 0:
		return true
	}
	return said.boundary(n.to) && (n.value > 24 || n.value == 0 || said.latinBefore(from) || len(n.text)-strings.Index(n.text, ".") > 2 && !strings.Contains(n.text, ".0"))
}

// comparative reports 一點 as a little: 高一點, 往左邊一點.
func (said numberLine) comparative(from int) bool {
	if from > 1 && strings.ContainsRune("至最", said.fold[from-2]) && !said.before(from-1, "甚至") {
		return false // 至少一點五倍, 最低一點五 R, but 甚至少一點
	}
	return from > 0 && strings.ContainsRune("早晚快慢多少差高低大小远近长短贵宜深浅亮暗轻重厚薄宽窄热冷好么左右上下前后里外边旁", said.fold[from-1])
}

// pointed reports one that is picked out rather than counted: 每一分鐘, 下一秒.
func (said numberLine) pointed(from int) bool {
	return said.fold[from] == '一' && said.before(from, "每", "这", "那", "某", "下", "上", "同", "另", "哪", "任", "前", "后", "不到", "再", "第")
}

// repeats reports 一分鐘一分鐘地.
func (said numberLine) repeats(from, to int) bool {
	words := string(said.fold[from:to])
	return said.after(to, words) || said.before(from, words)
}

// splits reports a number right behind a unit that has none itself: 一公尺八, 三塊五.
func (said numberLine) splits(at int) bool {
	if !said.numeral(at) {
		return false
	}
	to := said.run(at, isNumeral)
	if n, ok := said.quantity(at); ok && n.decimal {
		to = n.to
	}
	if said.before(at, "兆") {
		return !slices.Contains(said.fold[at:to], '亿') // 一兆六千瓦
	}
	return said.unit(to) == "" || said.fold[at] == '零' || to == at+1 && said.after(to, "分") && !said.after(to, "分钟") // 兩小時零一分
}

// series reports a rough amount like 十年二十年.
func (said numberLine) series(from, to int, unit string) bool {
	size := len([]rune(unit))
	if next := to + size; said.numeral(next) && said.after(said.run(next, isNumeral), unit) {
		return true
	}
	return said.before(from, unit) && said.numeral(from-size-1)
}

func (said numberLine) unit(at int) string {
	if measure := said.measure(at); measure != "" {
		return measure
	}
	if at := slices.IndexFunc(counts, func(count string) bool { return said.after(at, count) }); at >= 0 {
		return counts[at]
	}
	return ""
}

func (said numberLine) measure(at int) string {
	if at := slices.IndexFunc(measures, func(measure string) bool { return said.after(at, measure) }); at >= 0 {
		return measures[at]
	}
	return ""
}

// boundary reports the end of an amount.
func (said numberLine) boundary(at int) bool {
	return at == len(said.fold) || isMark(said.line[at]) && said.latinAfter(at) == "" ||
		slices.ContainsFunc(bounds, func(word string) bool { return said.after(at, word) }) || slices.ContainsFunc(limits, func(word string) bool { return said.after(at, word) })
}

func (said numberLine) latinAfter(at int) string {
	if at < len(said.fold) && said.fold[at] == ' ' {
		at++
	}
	end := at
	for end < len(said.fold) && isLatin(said.fold[end]) {
		end++
	}
	return string(said.fold[at:end])
}

func (said numberLine) latinBefore(at int) bool { return said.latinLength(at) > 0 }

// latinLength is the length of the foreign word before a place.
func (said numberLine) latinLength(at int) int {
	if at > 0 && said.fold[at-1] == ' ' {
		at--
	}
	start := at
	for start > 0 && (isLatin(said.fold[start-1]) || start < at && said.fold[start-1] == '-') { // DALL-E 三
		start--
	}
	return at - start
}

// amount reads a number that is written out, 一千一百九十九萬. Two numbers in a row,
// 十五二十分鐘, are none.
func amount(run []rune) (int64, bool) {
	total, section, digit := int64(0), int64(0), int64(-1)
	below, belowBig, last := int64(10_000), int64(1)<<62, int64(0)
	zero := false
	for i, r := range run {
		value, isDigit := digitValues[r]
		scale := scaleValues[r]
		switch {
		case isDigit && value == 0:
			if len(run) == 1 {
				return 0, true
			}
			if i == 0 || i == len(run)-1 || digit >= 0 {
				return 0, false
			}
			zero = true
		case isDigit:
			if digit >= 0 {
				return 0, false
			}
			digit = value
		case scale == 0:
			return 0, false
		case scale < 10_000:
			if digit < 0 && scale == 10 && (section == 0 && total == 0 || zero || last == 100) {
				digit = 1
			}
			if digit < 0 || scale >= below {
				return 0, false
			}
			section, digit, below, last, zero = section+digit*scale, -1, scale, scale, false
		default:
			if digit > 0 {
				section += tail(digit, last, zero)
			}
			if section == 0 || scale >= belowBig {
				return 0, false
			}
			total, section, digit = total+section*scale, 0, -1
			below, belowBig, last, zero = 10_000, scale, scale, false
		}
	}
	if digit > 0 {
		section += tail(digit, last, zero)
	}
	if total >= 100_000_000 && total%100_000_000 == 0 && section > 0 && !slices.Contains(run, '零') {
		return 0, false // 三億五千 leaves out its 萬
	}
	return total + section, len(run) > 0
}

// tail is the last digit, which stands for the next scale in 五千二 and 一百八.
func tail(digit, last int64, zero bool) int64 {
	if zero || last <= 10 {
		return digit
	}
	return digit * last / 10
}

func code(digits []rune) string {
	out := make([]byte, len(digits))
	for i, r := range digits {
		out[i] = byte('0' + digitValues[r])
	}
	return string(out)
}

// figures keeps 萬 and 億 where the number is round: 1199萬, but 35,000.
func figures(value int64) string {
	const tenThousand, hundredMillion = 10_000, 100_000_000
	switch {
	case value >= hundredMillion && value%tenThousand == 0:
		text := strconv.FormatInt(value/hundredMillion, 10) + "億"
		if rest := value % hundredMillion / tenThousand; rest > 0 {
			text += strconv.FormatInt(rest, 10) + "萬"
		}
		return text
	case value >= tenThousand && value%tenThousand == 0:
		return strconv.FormatInt(value/tenThousand, 10) + "萬"
	case value >= tenThousand:
		return grouped(value)
	}
	return strconv.FormatInt(value, 10)
}

func grouped(value int64) string {
	text := strconv.FormatInt(value, 10)
	for at := len(text) - 3; at > 0; at -= 3 {
		text = text[:at] + "," + text[at:]
	}
	return text
}
