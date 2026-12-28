package tidy

import (
	"slices"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/textlayout"
)

// All tables here are compared with folded text, so they hold for both scripts.
var (
	digitValues = map[rune]int64{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	scaleValues = map[rune]int64{'十': 10, '百': 100, '千': 1000, '万': 10_000, '亿': 100_000_000}

	// A measure takes figures from one on, a count only from ten on.
	measures = foldedList("公噸 噸 英里 海里 英吋 英寸 吋 英尺 公頃 週年 週歲 奈米 納米 微米 毫米 公分 厘米 公尺 公里 公斤 公克 毫克 微克 斤 " +
		"毫升 微升 公升 奈秒 微秒 毫秒 分鐘 小時 秒 倍 趴 折 歐元 美元 美金 台幣 日圓 日元 人民幣 塊錢 元 坪 伏特 瓦 赫茲 兆 樓 歲 度 像素 位元 大卡")
	counts = foldedList("碗 首 部 座 輛 棟 把 道 關 盤 杯 瓶 套 幅 幀 個 天 年 次 位 人 件 種 塊 條 張 支 隻 本 台 臺 組 筆 題 堂 集 期 家 間 " +
		"字 行 列 步 層 段 篇 句 根 顆 口 股 檔 班 屆 名 票 場 圈 格 封 頭 份 代 號 日 頁 週 章 倍 項 款 秒 分鐘 小時 萬 億")
	figureUnits = wordSet("kb mb gb tb pb kg g mg km m cm mm um nm s ms us ns hz khz mhz ghz thz v mv w kw mw a ma db px fps bit bits k d r x c p h t b")

	// Expressions that keep their words although the rules below would write figures.
	fixed = foldedList("十分 十足 十字 十全 十大 雙十一 雙十二 雙十 十八般 十八羅漢 十四行詩 十二指腸 十二生肖 十二星座 十一奉獻 二十四節氣 二十四孝 三十六計 七十二變 " +
		"三十而立 四十不惑 五十肩 五十步笑百步 一千零一夜 三分鐘熱度 三點一線 三度空間 二元 三元組 三元運算 一元一次 一元二次 五四三 二二八 九二一 三六九 " +
		"一三五 二四六 二百五 十萬火急 十萬八千里 三十三間堂 大三元 七零八落 七零八碎 九九八十一 一五一十 三三兩兩 三百六十行 三百六十五行 初一十五 五花八門 有一點 一點一滴 一點一點 差一點 早一點 晚一點 慢一點 快一點 多一點 少一點 這一點 那一點 哪一點 一點也 一點都 一點點 退一萬步 百分百 " +
		"一些 一起 一定 一樣 一直 一般 一下 一旦 一切 一共 一致 一律 一邊 一面 一開始 一口氣 一連串 一系列 一輩子 一會兒 一會 一時 一路 一再 一向 一來 統一 唯一 萬一")
)

func foldedList(text string) []string {
	list := strings.Fields(folded([]rune(text)))
	slices.SortStableFunc(list, func(a, b string) int { return len(b) - len(a) })
	return list
}

// number is one that somebody said.
type number struct {
	from, to int    // where it stands
	figure   string // what it looks like in figures
	value    int64  // a whole number, -1 for any other
	written  bool   // in figures
	percent  bool   // 百分之 stands before it
	spelled  bool   // a part of a telephone number
}

// numberLine is a subtitle while its numbers are read.
type numberLine struct {
	line  []rune // as it was written
	fold  []rune // the same in one script
	fixed []bool // part of a fixed expression
}

// Numbers writes amounts, dates, percentages and codes in figures, the way a reader in
// Taiwan expects them. Small counts, ordinals, rough amounts and fixed expressions stay
// words: 三個, 第一步, 兩三天, 十分.
func Numbers(text string) string {
	if !strings.ContainsFunc(text, func(r rune) bool { return isNumeral(textlayout.FoldRune(r)) }) {
		return text
	}
	said := newNumberLine([]rune(text))
	found := said.numbers()
	said.join(found)

	var out strings.Builder
	at := 0
	for _, n := range found {
		if !n.written {
			continue
		}
		from := n.from
		if n.percent && said.before(from, "百分之") {
			from -= len([]rune("百分之"))
		}
		sign := ""
		if said.before(from, "负") && said.after(n.to, "度") && !said.before(from, "正负") {
			from, sign = from-1, "-" // anything else may be owed or borne: 負五千元
		}
		out.WriteString(string(said.line[at:from]) + sign + n.figure)
		if n.percent {
			out.WriteByte('%')
		}
		at = n.to
		if at+1 < len(said.line) && said.line[at] == ' ' && isLatin(said.line[at+1]) && (at+2 == len(said.line) || !isLatin(said.line[at+2])) {
			at++ // 三 D becomes 3D
		}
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

// numbers finds what may stand in figures and decides where that alone says enough.
func (said numberLine) numbers() []*number {
	var found []*number
	for i := 0; i < len(said.fold); {
		to := said.run(i, isNumeral)
		if to == i {
			i++
			continue
		}
		if end := said.address(i); end > 0 {
			i = end
			continue
		}
		if to > i+1 && said.fold[to-1] == '两' && scaleValues[said.fold[to-2]] > 0 {
			to-- // 五百兩 of silver
		}
		if said.before(i, "星期", "礼拜", "周") {
			switch {
			case said.run(i, isDigit) == to:
				i = to // 週三, 週一三五
				continue
			case to > i+1 && said.fold[i+1] == '十' && said.after(to, "点"):
				i++ // 週三十點 is ten o'clock
			}
		}
		if clock, end := said.clock(i, to); end > 0 {
			found, i = append(found, clock...), end
			continue
		}
		if n := said.number(i, to); n != nil {
			found = append(found, n)
			i = n.to
			continue
		}
		i = to
	}
	return found
}

// address finds an address like 一九二點一六八點一點一, which keeps its words.
func (said numberLine) address(from int) int {
	at, points := from, 0
	for {
		end := said.run(at, isDigit)
		if end == at {
			break
		}
		at = end
		if !said.after(at, "点") || said.run(at+1, isDigit) == at+1 {
			break
		}
		at, points = at+1, points+1
	}
	if points < 2 {
		return 0
	}
	return at
}

// clock reads a time with minutes, 三點四十五分. The full hour stays in words.
func (said numberLine) clock(from, to int) ([]*number, int) {
	hour, ok := amount(said.fold[from:to])
	if !ok || hour > 24 || !said.after(to, "点") {
		return nil, 0
	}
	start := to + 1
	end := said.run(start, isNumeral)
	if end == start {
		return nil, 0
	}
	digits := said.fold[start:end]
	padded := digits[0] == '零' && len(digits) == 2
	minute, ok := amount([]rune(strings.TrimPrefix(string(digits), "零")))
	timed := said.after(end, "分") && !said.after(end, "分钟", "分之")
	ofDay := said.before(from, "早上", "上午", "中午", "下午", "晚上", "凌晨", "清晨", "傍晚", "半夜")
	switch {
	case !ok || minute > 59 || said.after(end, "多", "几", "倍", "度"):
		return nil, 0
	case slices.Contains(digits, '十'), padded && (timed || ofDay), len(digits) == 1 && timed && ofDay:
	case len(digits) == 1 && timed: // 兩點五分 is a time or a mark
		return nil, end
	default:
		return nil, 0
	}
	figure := strconv.FormatInt(minute, 10)
	if padded {
		figure = "0" + figure
	}
	return []*number{
		{from: from, to: to, figure: figures(hour), value: hour, written: true},
		{from: start, to: end, figure: figure, value: minute, written: true},
	}, end
}

func (said numberLine) number(from, to int) *number {
	run := said.fold[from:to]
	n := &number{from: from, to: to, value: -1, percent: said.before(from, "百分之")}
	value, whole := amount(run)
	switch {
	case said.rough(from, to):
		return nil
	case whole && said.decimal(n, value):
		n.written = true
		return n
	case whole:
		n.value, n.figure = value, figures(value)
		n.written = n.percent || said.wants(n)
		return n
	case said.run(from, isDigit) == to && !n.percent:
		n.figure = code(run)
		n.written = said.isCode(n)
		return n
	}
	return nil
}

// rough reports amounts nobody counted, 十幾個, and fractions, 四分之三.
func (said numberLine) rough(from, to int) bool {
	return said.after(to, "几", "多", "余", "来", "好几", "分之", "刻") ||
		said.before(from, "几", "数以") || said.fold[from] == '十' && said.before(from, "数") || said.listed(from, to) ||
		said.before(from, "分之") && !said.before(from, "百分之")
}

// listed reports the two numbers of a rough amount, 二、三十歲 or 十五、六歲.
func (said numberLine) listed(from, to int) bool {
	single := func(at int) bool { return at >= 0 && at < len(said.fold) && digitValues[said.fold[at]] > 0 }
	if said.before(from, "、") && single(from-2) && (from < 3 || !isNumeral(said.fold[from-3]) || to == from+1) {
		return true
	}
	return said.after(to, "、") && single(to+1) && (to+2 == len(said.fold) || !isNumeral(said.fold[to+2]) || to == from+1)
}

// decimal completes a number that goes on after the point: 三點一四, 兩百二十五點五萬.
func (said numberLine) decimal(n *number, value int64) bool {
	point := n.to
	if !said.after(point, "点") {
		return false
	}
	end := said.run(point+1, isDigit)
	digits := said.fold[min(point+1, end):end]
	rest := said.run(end, isNumeral)
	switch {
	case len(digits) == 0 || said.after(end, "刻", "几"):
		return false
	case rest > end && !(rest == end+1 && scaleValues[said.fold[end]] >= 10_000):
		return false
	case value <= 24 && !n.percent && (string(digits) == "一" || digits[0] == '零') && value > 0:
		// 九點一到, 三點零五開始 and 這兩點一個是 are no decimals. A measure would say so.
		if !said.measured(end) && !(string(digits) == "一" && (end == len(said.fold) || isMark(said.line[end]))) {
			return false
		}
	}
	n.to, n.value = end, -1
	n.figure = strconv.FormatInt(value, 10) + "." + code(digits)
	return true
}

func (said numberLine) measured(at int) bool {
	return slices.ContainsFunc(measures, func(measure string) bool { return said.after(at, measure) }) || said.after(at, "万", "亿", "%") ||
		figureUnits[said.latinAfter(at)]
}

// wants decides about a whole number by what stands around it.
func (said numberLine) wants(n *number) bool {
	from, to, value := n.from, n.to, n.value
	switch {
	case said.before(from, "第"):
		return value >= 10 || said.after(to, "章", "页", "题", "集", "条")
	case said.after(to, "月"):
		return said.month(n)
	case said.before(from, "月"):
		return said.after(to, "日", "号") && isNumeral(said.fold[max(from-2, 0)]) || !isNumeral(said.fold[max(from-2, 0)]) && value > 10 // the month sees the same day
	case value >= 10 && value <= 12 && said.after(to, "点"):
		return false // an hour, like 三點
	}
	unit := ""
	if at := slices.IndexFunc(measures, func(measure string) bool { return said.after(to, measure) }); at >= 0 {
		unit = measures[at]
	}
	latin := said.latinAfter(to)
	switch {
	case value > 10:
		return true
	case value == 1 && said.before(from, "每", "这", "那", "某", "下", "上", "同", "另", "哪", "任", "前", "后"):
		return false // 每一分鐘, 下一秒
	case unit == "倍" && value == 1:
		return false
	case unit == "度" && value <= 3:
		return said.before(from, "负", "零下") // otherwise it may count: 兩度奪冠
	case unit != "" || figureUnits[latin]:
		return value > 0
	case value == 10 && (latin != "" || slices.ContainsFunc(counts, func(count string) bool { return said.after(to, count) })):
		return true
	}
	// GPT 四, but not AI 一出來.
	return value > 0 && said.fold[from] != '两' && said.latinBefore(from) &&
		(to == len(said.fold) || isMark(said.line[to]) && latin == "" || said.after(to, "的", "是", "和", "跟", "与", "或", "版"))
}

// month needs a day or a year for figures: 一月十五號, but 一月的時候.
func (said numberLine) month(n *number) bool {
	if n.value < 1 || n.value > 12 {
		return false
	}
	if said.before(n.from, "年") && n.from > 1 && isNumeral(said.fold[n.from-2]) {
		return true
	}
	end := said.run(n.to+1, isNumeral)
	day, ok := amount(said.fold[n.to+1 : max(end, n.to+1)])
	return ok && day >= 1 && day <= 31 && said.after(end, "日", "号")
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

// isCode tells digits read one by one, 四八八, from a rough amount, 三四天, and from
// digits that are said for their rhythm, 七七八八.
func (said numberLine) isCode(n *number) bool {
	digits := said.fold[n.from:n.to]
	switch {
	case said.before(n.from, "第"):
		return false // 第一二四組
	case said.after(n.to, "折"):
		return true // 八五折
	case len(digits) == 2:
		return slices.Contains(digits, '零') && said.after(n.to, "年", "后")
	case slices.Contains(digits, '零'):
		return true
	}
	up, down, pairs := true, true, len(digits)%2 == 0
	for i := 1; i < len(digits); i++ {
		step := digitValues[digits[i]] - digitValues[digits[i-1]]
		up, down = up && step == 1, down && step == -1
		pairs = pairs && (i%2 == 0 || step == 0)
	}
	return !up && !down && !pairs
}

// join writes both ends of a range alike: 五到二十個, 百分之五到十, 一萬五到兩萬.
func (said numberLine) join(found []*number) {
	units := slices.Concat(measures, counts)
	for i := 1; i < len(found); i++ {
		a, b := found[i-1], found[i]
		between := string(said.fold[a.to:b.from])
		if between == "分" && a.value > 0 && said.after(b.to, "秒") {
			a.written, b.written = true, true
			continue
		}
		if slices.Contains(units, between) && a.value >= 0 && b.value >= 0 && !said.before(a.from, "第") && said.after(b.to, between) {
			a.written, b.written = false, false // 十年二十年 is a rough amount
			continue
		}
		if a.percent && a.written && (between == "到" || between == "至") && b.value >= 0 &&
			!slices.ContainsFunc(units, func(unit string) bool { return said.after(b.to, unit) }) {
			b.percent, b.written = true, true
		}
		if between == " " && a.written && a.value < 0 && b.value < 0 && (a.figure[0] == '0' || a.spelled) && len(b.figure) >= 2 {
			b.written, b.spelled = true, true // 零九一二 三四五 六七八
			continue
		}
		if !slices.Contains([]string{"到", "至", "比", "乘", "乘以", "除以", "加", "减"}, between) || !a.written && !b.written {
			continue
		}
		a.written, b.written = true, true
		if min(a.value, b.value) >= 10_000 && (a.value%10_000 == 0) != (b.value%10_000 == 0) {
			a.figure, b.figure = grouped(a.value), grouped(b.value)
		}
	}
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

// numberStutters drops the earlier copy of a number that was started twice: 一百一百一十斤.
func numberStutters(line []rune) []bool {
	drop := make([]bool, len(line))
	fold := []rune(folded(line))
	for from := 0; from < len(fold); from++ {
		to := from
		for to < len(fold) && isNumeral(fold[to]) {
			to++
		}
		for size := (to - from) / 2; size >= 2; size-- {
			for at := from; at+2*size <= to; at++ {
				first := string(fold[at : at+size])
				if first == string(fold[at+size:at+2*size]) && scaleValues[fold[at+size-1]] > 0 && scaleValues[fold[at]] == 0 && first != "五十" {
					for k := at; k < at+size; k++ {
						drop[k] = true
					}
				}
			}
		}
		from = max(from, to)
	}
	return drop
}
