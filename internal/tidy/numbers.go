package tidy

import (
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

	// A measure takes figures from one on, a count only from ten on.
	measures = foldedList("公噸 噸 英里 海里 英吋 英寸 吋 英尺 公頃 週年 週歲 奈米 納米 微米 毫米 公分 厘米 公尺 公里 公斤 公克 毫克 微克 斤 " +
		"毫升 微升 公升 奈秒 微秒 毫秒 分鐘 小時 秒 倍 趴 歐元 美元 美金 台幣 日圓 日元 人民幣 塊錢 元 坪 伏特 瓦 赫茲 兆 樓 歲 度 像素 位元 大卡")
	counts = foldedList("碗 首 部 座 輛 棟 把 道 關 盤 杯 瓶 套 幅 幀 個 天 年 次 位 人 件 種 塊 條 張 支 隻 本 台 臺 組 筆 題 堂 集 期 家 間 " +
		"字 行 列 步 層 段 篇 句 根 顆 口 股 檔 班 屆 名 票 場 圈 格 封 頭 份 代 號 日 頁 週 章 項 款 分 桌 趟 晚 夜 路 巷 弄 世紀 年代 兩 項目 回合")
	// These may follow any amount: 五千二左右, 三十以上的.
	bounds      = foldedList("的 左右 以上 以下 以內 以外 上下 出頭 之間 之內 之後 版 了 啊 哦 喔 吧 呢 嗎 欸 耶 啦 嘛 而已")
	money       = foldedList("台幣 塊 元 美金 美元 歐元 日圓 日元 人民幣")
	figureUnits = wordSet("kb mb gb tb pb kg g mg km m cm mm um nm s ms us ns hz khz mhz ghz thz v mv w kw mw a ma db px fps bit bits k d r x c p h t b")
	daytimes    = foldedList("早上 上午 中午 下午 晚上 凌晨 清晨 傍晚 半夜 今晚 明早 今天 明天 昨天 後天")

	// Expressions that keep their words although they look like an amount.
	fixed = foldedList("十分 十足 十字 十全 十大 雙十一 雙十二 雙十 十八般 十八羅漢 十四行詩 十二指腸 十二生肖 十二星座 十一奉獻 二十四節氣 二十四孝 三十六計 七十二變 " +
		"三十而立 四十不惑 五十肩 五十步笑百步 一千零一夜 三分鐘熱度 三點一線 三度空間 二元 三元組 三元運算 一元一次 一元二次 一元復始 五四三 二二八 九二一 三六九 " +
		"一三五 二四六 二百五 十萬火急 十萬八千里 兩萬五千里 不怕一萬 十萬個為什麼 三十三間堂 大三元 七零八落 七零八碎 九九八十一 四四十六 一五一十 三三兩兩 三百六十行 三百六十五行 初一十五 一波三折 " +
		"十年寒窗 十年樹木 十年磨一劍 十人十色 十項全能 十位、百位 十位數 百位數 千位數 有一點 一點一滴 一點一點 差一點 早一點 晚一點 慢一點 快一點 多一點 少一點 這一點 那一點 哪一點 一點也 一點都 一點點 退一萬步 百分百 " +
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
}

// Numbers writes amounts, dates, percentages and codes in figures, the way a reader in
// Taiwan expects them. Words are never wrong, only longer. So a number becomes figures
// where it, what stands before it and what stands behind it leave no doubt, and any other
// stays: 三個, 第一步, 兩三天, 十分, 三萬一個月.
func Numbers(text string) string {
	if !strings.ContainsFunc(text, func(r rune) bool { return isNumeral(textlayout.FoldRune(r)) }) {
		return text
	}
	said := newNumberLine([]rune(text))
	var out strings.Builder
	at := 0
	for i := 0; i < len(said.fold); {
		if !isNumeral(said.fold[i]) || said.fixed[i] {
			i++
			continue
		}
		found, end := said.read(i)
		for _, f := range found {
			out.WriteString(string(said.line[at:f.from]) + f.text)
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
	case said.after(from, "百分之"):
		return said.percentage(from, end), end
	case said.before(from, "星期", "礼拜", "周", "几", "数以", "分之", "初", "又"),
		said.fold[from] == '十' && said.before(from, "数"), said.before(from, "比", "乘", "加", "减") && said.numeral(from-2), said.before(from, "乘以", "除以") && said.numeral(from-3),
		from > 1 && strings.ContainsRune("、, 分", said.fold[from-1]) && digitValues[said.fold[from-2]] > 0 && !said.fixed[from-2] &&
			(said.short(from-2) || said.short(from) && strings.ContainsRune("、 ", said.fold[from-1])): // 四、五歲, 十五 六歲, 四分一毫米
		return nil, end
	}
	for _, reader := range []func(int, int) ([]figure, int){said.date, said.lapse, said.clock, said.code, said.amounts} {
		if found, to := reader(from, end); found != nil {
			return found, to
		}
	}
	return nil, end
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
	if said.loose(last) || len(found) > 1 && !said.after(found[1].from, "百分之") && said.unit(last) != "" {
		return nil // 百分之二十幾, 百分之五到十個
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
	if month := said.run(to+1, isNumeral); said.after(month, "月") {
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
	if !ok || seconds.tail || !said.after(seconds.to, "秒") {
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
	if slices.Contains(digits, '十') && said.latinBefore(from) && said.boundary(to) {
		return []figure{{from, to, strconv.FormatInt(hour, 10) + "." + text}}, to // Python 三點十二
	}
	if hour == 1 && said.comparative(from) {
		return nil, 0 // 大一點三十分貝
	}
	timed := said.after(to, "分") && !said.after(to, "分钟", "分之", "分贝")
	ofDay := slices.ContainsFunc(daytimes, func(word string) bool { return said.before(from, word) })
	long := padded || slices.Contains(digits, '十')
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
	if len(digits) == 2 && said.after(to, "折") && digits[0] >= 0 && digitValues[digits[0]] >= 5 {
		return []figure{{from, to, code(digits)}}, to // 八五折
	}
	if len(digits) < 3 || rhythmic(digits) {
		return nil, 0
	}
	found := []figure{{from, to, code(digits)}}
	for digits[0] == '零' && to+1 < len(said.fold) && strings.ContainsRune(" -,、", said.fold[to]) { // 零九一二 三四五 六七八
		next := said.run(to+1, isNumeral)
		if next < to+3 || !said.spells(to+1, next) {
			break
		}
		found, to = append(found, figure{to + 1, next, code(said.fold[to+1 : next])}), next
	}
	if said.boundary(to) || said.after(to, "号", "巷", "室", "房", "班", "路", "专线", "人力", "大楼", "激光", "雷射") || said.measure(to) != "" || said.latinAfter(to) != "" {
		return found, to
	}
	return nil, 0
}

func (said numberLine) spells(from, to int) bool {
	return to > from+1 && !slices.ContainsFunc(said.fold[from:to], func(r rune) bool { return !isDigit(r) })
}

func rhythmic(digits []rune) bool {
	up, down, pairs := true, true, len(digits)%2 == 0
	for i := 1; i < len(digits); i++ {
		step := digitValues[digits[i]] - digitValues[digits[i-1]]
		up, down = up && step == 1, down && step == -1
		pairs = pairs && (i%2 == 0 || step == 0)
	}
	return (up || down || pairs) && !slices.Contains(digits, '零')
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
	unit, latin := said.unit(n.to), said.latinAfter(n.to)
	switch {
	case said.loose(n.to), said.after(n.to, "到", "至"), said.after(n.to, " ", "、") && said.listed(n.to):
		return false
	case said.after(n.to, "元素", "元数", "元化", "元及", "元件", "元老"), unit != "" && (said.splits(n.to+len([]rune(unit))) || said.series(from, n.to, unit)):
		return false // 一公尺八, 十年二十年
	case said.before(from, "第"):
		return !n.decimal && !n.tail && (said.after(n.to, "章", "页", "题", "集", "条") || n.value >= 10 && (unit != "" || said.boundary(n.to)))
	case n.decimal:
		return said.clearDecimal(from, n)
	case n.tail: // 三萬一 and 個月 belong apart
		return said.boundary(n.to) || said.fold[n.to-1] != '一' && slices.ContainsFunc(money, func(word string) bool { return said.after(n.to, word) })
	case n.value >= 13 && said.after(n.to, "点"):
		return !said.numeral(n.to + 1)
	case n.value >= 10_000 && scaleValues[said.fold[n.to-1]] >= 10_000:
		return true // 十萬觀看: nothing but an amount ends with 萬
	case n.value >= 10:
		return unit != "" || latin != "" || n.value > 10 && said.boundary(n.to) || n.value == 10 && said.latinBefore(from) && said.boundary(n.to)
	case n.value == 0:
		return false
	case figureUnits[latin]:
		return n.value > 1 || !said.pointed(from)
	case said.latinBefore(from): // GPT 四, but not AI 一出來
		return latin == "" && said.fold[from] != '两' && (said.boundary(n.to) || said.after(n.to, "是", "和", "跟"))
	case said.after(n.to, "折"):
		return said.before(from, "打", "享", "约", "只要", "是")
	}
	switch measure := said.measure(n.to); {
	case measure == "", measure == "倍" && n.value == 1:
		return false
	case measure == "度" && n.value <= 3:
		return said.before(from, "负", "零下") // otherwise it may count: 兩度奪冠
	case n.value == 1 && said.pointed(from), said.repeats(from, n.to+len([]rune(measure))):
		return false
	}
	return true
}

// clearDecimal asks for a sign that 點 is the point of a number. It also is the hour, and
// 高一點 is a little higher.
func (said numberLine) clearDecimal(from int, n quantity) bool {
	switch {
	case said.before(from, "第"), slices.ContainsFunc(daytimes, func(word string) bool { return said.before(from, word) }):
		return false
	case n.value == 1 && said.comparative(from):
		return false
	case said.measure(n.to) != "", said.after(n.to, "级"), figureUnits[said.latinAfter(n.to)], scaleValues[said.fold[n.to-1]] > 0:
		return true
	}
	return said.boundary(n.to) && (n.value > 24 || n.value == 0 || said.latinBefore(from) || len(n.text)-strings.Index(n.text, ".") > 2 && !strings.Contains(n.text, ".0"))
}

// comparative reports 一點 as a little: 高一點, 往左邊一點.
func (said numberLine) comparative(from int) bool {
	return from > 0 && strings.ContainsRune("高低大小远近长短贵宜深浅亮暗轻重厚薄宽窄热冷好么有左右上下前后里外边旁", said.fold[from-1])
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
	return said.unit(to) == ""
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
	return at == len(said.fold) || isMark(said.line[at]) && said.latinAfter(at) == "" || slices.ContainsFunc(bounds, func(word string) bool { return said.after(at, word) })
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

func (said numberLine) latinBefore(at int) bool {
	if at > 0 && said.fold[at-1] == ' ' {
		at--
	}
	return at > 0 && isLatin(said.fold[at-1])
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
