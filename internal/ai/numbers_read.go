package ai

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// amountReader replaces every number it understands with a {index} marker, so
// that later rules can combine markers with the words around them.
type amountReader struct {
	text  string
	found []amount
	// excused numbers belong to a code or an idiom. The other side may repeat
	// or omit them.
	excused []float64
}

// phrase is one match of a rule: its groups and the text on both sides.
type phrase struct {
	group         []string
	before, after string
}

type amountRule struct {
	pattern *regexp.Regexp
	replace func(r *amountReader, p phrase) string
}

func rule(pattern string, replace func(r *amountReader, p phrase) string) amountRule {
	return amountRule{regexp.MustCompile(pattern), replace}
}

func (r *amountReader) apply(rules ...amountRule) {
	for _, rule := range rules {
		var out strings.Builder
		end := 0
		for _, at := range rule.pattern.FindAllStringSubmatchIndex(r.text, -1) {
			p := phrase{group: make([]string, len(at)/2), before: r.text[:at[0]], after: r.text[at[1]:]}
			for i := range p.group {
				if at[2*i] >= 0 {
					p.group[i] = r.text[at[2*i]:at[2*i+1]]
				}
			}
			out.WriteString(r.text[end:at[0]])
			out.WriteString(rule.replace(r, p))
			end = at[1]
		}
		r.text = out.String() + r.text[end:]
	}
}

func (r *amountReader) mark(a amount) string {
	r.found = append(r.found, a)
	return "{" + strconv.Itoa(len(r.found)-1) + "}"
}

func (r *amountReader) at(index string) *amount {
	i, _ := strconv.Atoi(index)
	return &r.found[i]
}

// merge replaces the amounts of one phrase by a single one.
func (r *amountReader) merge(a amount, indexes ...string) string {
	for _, index := range indexes {
		if index != "" {
			*r.at(index) = amount{}
		}
	}
	return r.mark(a)
}

// value is the main reading of an amount. An article has no marker and is 1.
func (r *amountReader) value(index string) float64 {
	if index == "" {
		return 1
	}
	if a := r.at(index); len(a.values) > 0 {
		return a.values[0]
	}
	return r.at(index).lo
}

func (r *amountReader) scale(index string, factor float64) *amount {
	a := r.at(index)
	for i := range a.values {
		a.values[i] *= factor
	}
	a.lo, a.hi = a.lo*factor, a.hi*factor
	return a
}

var amountCleanup = strings.NewReplacer("{", " ", "}", " ", "\u00a0", " ", "’", "'", "‘", "'", "％", "%", "＄", "$", "．", ".", "：", ":",
	"０", "0", "１", "1", "２", "2", "３", "3", "４", "4", "５", "5", "６", "6", "７", "7", "８", "8", "９", "9",
	"−", "-", "‐", "-", "‑", "-", "–", "-", "—", " , ", "○", "〇", "两", "兩", "万", "萬", "亿", "億", "几", "幾", "数", "數", "余", "餘",
	"点", "點", "个", "個", "负", "負", "零下", "負", "钟", "鐘", "时", "時", "欧", "歐", "吨", "噸", "周年", "年", "週年", "年", "周", "週",
	"千克", "公斤", "千米", "公里", "厘米", "公分", "千瓦", "kilowatt ", "百分之", "percentof ", "百份之", "percentof ", "個百分點", "percent ", "百分點", "percent ", "個百分比", "percent ", "百分比", "percent ",
	"一半", " half ", "半數", " half ",
	// These contain a number character but no number. "twentysomething" does.
	"里程", " ", "千赫", " ", "千卡", " ", "無數", " ", "多數", " ", "something", " something")

const (
	mark         = `\{([0-9]+)\}`
	rangeWord    = `(?: ?(?:-|~|to|or|到|至) ?)`
	numberWords  = `zero|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety|` + scaleWords
	scaleWords   = `hundred|thousand|million|billion|trillion|quadrillion|quintillion`
	ordinalWords = `first|second|third|fourth|fifth|sixth|seventh|eighth|ninth|tenth|eleventh|twelfth|thirteenth|fourteenth|fifteenth|sixteenth|seventeenth|eighteenth|nineteenth|twentieth|thirtieth|fortieth|fiftieth|sixtieth|seventieth|eightieth|ninetieth|hundredth|thousandth|millionth|billionth`
	orderWords   = `(?:tens|dozens|hundreds|thousands|millions|billions|trillions)`

	hanDigit  = `[一二兩三四五六七八九]`
	digitAtom = `(?:[0-9]{1,3}(?:,[0-9]{3})+(?:\.[0-9]+)?|[0-9]+(?:\.[0-9]+)?|\.[0-9]+)`
	numAtom   = `(?:` + digitAtom + `|[〇零一二兩三四五六七八九十廿百千萬億兆幾數多餘]+)`
	numeral   = numAtom + `(?:點[〇零一二三四五六七八九]+)?` + numAtom + `*`
)

// wordValue maps number words, ordinals and fractions to their value.
var wordValue = func() map[string]float64 {
	values := map[string]float64{"oh": 0, "tens": 10, "dozen": 12, "dozens": 10, "percent": 0.01, "half": 2, "halve": 2, "quarter": 4}
	scales := []float64{1e2, 1e3, 1e6, 1e9, 1e12, 1e15, 1e18}
	for i, word := range strings.Split(numberWords, "|") {
		switch {
		case i <= 20:
			values[word] = float64(i)
		case i < 28:
			values[word] = float64(10*i - 180)
		default:
			values[word], values[word+"s"] = scales[i-28], scales[i-28]
		}
	}
	for i, word := range strings.Split(ordinalWords, "|") {
		switch {
		case i < 20:
			values[word] = float64(i + 1)
		case i < 27:
			values[word] = float64(10*i - 170)
		default:
			values[word] = scales[i-27]
		}
	}
	return values
}()

func readAmounts(text string) *amountReader {
	r := &amountReader{text: amountCleanup.Replace(text)}
	r.apply(nameRules...)
	r.text = calendarMonth.ReplaceAllStringFunc(r.text, func(month string) string {
		if month == "may" || month == "march" {
			return month
		}
		return " "
	})
	r.text = strings.ToLower(r.text)
	r.apply(numeralRules...)
	r.apply(phraseRules...)
	r.shareScale()
	r.apply(contextRules...)
	return r
}

// excuse hides an idiom. Its number may be repeated, translated or dropped.
func excuse(pattern string, numbers ...float64) amountRule {
	return rule(pattern, func(r *amountReader, p phrase) string {
		if numberBefore.MatchString(p.before) || numberAfter.MatchString(p.after) {
			return p.group[0]
		}
		r.excused = append(r.excused, numbers...)
		return " , "
	})
}

var (
	numberBefore = regexp.MustCompile(`[0-9〇零一二兩三四五六七八九十百千萬億][/.]?$`)
	numberAfter  = regexp.MustCompile(`^[/.]?[0-9〇零一二兩三四五六七八九十百千萬億]`)
	codeDigits   = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?`)
)

var nameRules = []amountRule{
	// Digits in H100, GPT-4, v1.2, 4K or 5G are part of a name.
	rule(`\b(?:[A-Z][A-Za-z]*-?[0-9]|v[0-9])[\w.]*|\b[0-9]+[DGKPp]\b`, func(r *amountReader, p phrase) string {
		for _, digits := range codeDigits.FindAllString(p.group[0], -1) {
			v, _ := strconv.ParseFloat(digits, 64)
			r.excused = append(r.excused, v, v*1000)
		}
		return " , "
	}),
	excuse(`\b24/7\b|(?i)\btwenty[- ]four[- /]seven\b`, 24, 7),
	excuse(`(?i)\b(?:9[/·‧・]11|nine[- ]eleven|september (?:the )?(?:11|eleven)(?:th)?)\b`, 911, 9, 11, 2001),
	excuse(`(?i)\b(?:seven|7)[- ]eleven\b`, 7, 11),
	excuse(`(?i)\b(?:nine|9)[- ]to[- ](?:five|5)\b`, 9, 5),
	excuse(`(?i)\b(?:fifty[- ]fifty|50[-/]50)\b`, 50, 0.5),
	excuse(`\b80/20\b`, 80, 20, 0.8, 0.2),
	excuse(`(?i)\bcatch[- ](?:22|twenty[- ]two)\b`, 22),
	excuse(`(?i)\b(?:one|1) in an? [mb]illion\b`, 1e6, 1e-6, 1e9, 1e-9),
	excuse(`(?i)\ba (?:360|180|three[- ]sixty|one[- ]eighty)\b|一百八十度`, 360, 180),
	excuse(`(?i)\b24[- ]hour\b`, 24),
	excuse(`(?i)\b[a-z]+ 101\b`, 101),
	excuse(`(?i)\b(?:100 ?%|(?:100|(?:a|one) hundred) percent\b)|percentof +(?:一百|百)`, 1, 100),
	excuse(`(?i)\beleventh hour\b|\ba dime a dozen\b|\bcloud nine\b|\b(?:two|2) cents\b|\b[0-9]'[0-9]{1,2}"`, 11, 12, 9, 2),
	excuse(`(?:星期|週|禮拜)[一二三四五六]|三三兩兩|一五一十|三七二十一|七七八八|三不五時|十之八九|千千萬萬|成千上[百萬]|成百上千|數以[百千萬億]計|十萬(?:八千里|火急)`),
}

func joinGroups(_ *amountReader, p phrase) string { return strings.Join(p.group[1:], "") }

var numeralRules = []amountRule{
	rule(`([0-9]) +([十百千萬億兆多餘])`, joinGroups),
	rule(`([百千萬億兆]) +([0-9]+[百千萬])`, joinGroups),
	rule(`(`+hanDigit+`)、(`+hanDigit+`[十百千萬億])`, joinGroups), // 三、四十年
	rule(`\b([0-9]{1,2}):([0-9]{2})\b`, func(r *amountReader, p phrase) string {
		hour, _ := strconv.ParseFloat(p.group[1], 64)
		minute, _ := strconv.ParseFloat(p.group[2], 64)
		return r.clock(hour, minute, firmAmount)
	}),
	rule(`萬分之`, func(_ *amountReader, p phrase) string {
		if numberBefore.MatchString(p.before) { // 百萬分之一
			return p.group[0]
		}
		return "10000分之"
	}),
	rule(`'([0-9]{2})\b`, func(r *amountReader, p phrase) string { // '98 and '60s
		v, _ := strconv.ParseFloat(p.group[1], 64)
		return r.mark(firm(v, 1900+v, 2000+v))
	}),
	rule(numeral, func(r *amountReader, p phrase) string {
		run := strings.TrimLeft(p.group[0], "萬億兆多餘")
		lead := strings.TrimSuffix(p.group[0], run)
		if run == "" {
			return lead
		}
		// 三點三十分 is a time, 三點五 a decimal.
		whole, rest, decimal := strings.Cut(run, "點")
		if decimal && (strings.Contains(rest, "十") || strings.HasPrefix(strings.TrimSpace(p.after), "分")) {
			return lead + r.mark(readNumeral(whole)) + "點" + r.mark(readNumeral(rest))
		}
		return lead + r.mark(readNumeral(run))
	}),
	rule(`\b`+orderWords+`\b(?: (?:of|and|upon) `+orderWords+`\b)*`, func(r *amountReader, p phrase) string {
		size, last := 1.0, ""
		for _, word := range strings.Fields(p.group[0]) {
			if v := wordValue[word]; v > 0 && word != last {
				size, last = size*v, word
			}
		}
		span := 1000.0
		if wordValue[last] <= 100 {
			span = 10
		}
		return r.mark(magnitude(size, size*span))
	}),
	rule(`\b(half|quarter)(?:[ -]of)?(?:[ -]an?)?[ -](`+scaleWords+`|dozen|percent)\b`, func(r *amountReader, p phrase) string {
		if strings.HasSuffix(strings.ReplaceAll(p.before, "-", " "), " and a ") {
			return p.group[0]
		}
		return r.mark(firm(wordValue[p.group[2]] / wordValue[p.group[1]]))
	}),
	scaledDigits, scaledDigits, // "3 hundred thousand"
	rule(`\b(?:an? (?:`+scaleWords+`)|`+numberWords+`)\b(?:(?:[ -]| and |-and-)(?:`+numberWords+`|oh|point)\b)*`, func(r *amountReader, p phrase) string {
		if strings.HasSuffix(p.before, "half ") { // "two and a half million"
			return p.group[0]
		}
		words := strings.FieldsFunc(p.group[0], func(c rune) bool { return c == ' ' || c == '-' })
		if words[0] == "a" || words[0] == "an" {
			words = words[1:]
		}
		return r.readWords(words)
	}),
}

var scaledDigits = rule(mark+`[ -](`+scaleWords+`)\b`, func(r *amountReader, p phrase) string {
	r.scale(p.group[1], wordValue[p.group[2]]).weight = firmAmount
	return "{" + p.group[1] + "}"
})

// clock covers 3:30 as three, fifteen and half past. Whole and half hours do
// not need their minutes spelled out.
func (r *amountReader) clock(hour, minute float64, weight amountWeight) string {
	a := loose(hour, hour+12, hour-12, hour+minute/60, hour+12+minute/60, hour-12+minute/60)
	a.weight = weight
	out := r.mark(a)
	if minute != 0 && minute != 30 {
		out += " , " + r.mark(amount{values: []float64{minute}, weight: weight})
	}
	return out + " , "
}

var (
	plainDigits   = regexp.MustCompile(`^` + digitAtom + `$`)
	neighbourPair = regexp.MustCompile(`(` + hanDigit + `)(` + hanDigit + `)`)
	shortTail     = regexp.MustCompile(`([百千萬億])(` + hanDigit + `)$`)
	hanToDigits   = strings.NewReplacer("〇", "0", "零", "0", "一", "1", "二", "2", "兩", "2", "三", "3", "四", "4", "五", "5", "六", "6", "七", "7", "八", "8", "九", "9", "點", ".", ",", "")
	withoutMore   = strings.NewReplacer("多", "", "餘", "")
)

// readNumeral reads digits and Chinese numerals, exact or approximate.
func readNumeral(run string) amount {
	if strings.ContainsAny(run, "幾數") {
		fill := func(digit string) float64 {
			return numeralValue(strings.NewReplacer("幾", digit, "數", digit).Replace(withoutMore.Replace(run)))
		}
		return approximate(fill("一"), 1.12*fill("九"))
	}
	if exact := withoutMore.Replace(run); exact != run { // 二十多, 300 餘
		v, step := numeralValue(exact), 1.0
		for v >= 10*step && math.Mod(v, 10*step) == 0 {
			step *= 10
		}
		return amount{values: []float64{v}, lo: v, hi: v + step}
	}
	digits := hanToDigits.Replace(run)
	spelledOut := digits != strings.ReplaceAll(run, ",", "")
	if spelledOut && plainDigits.MatchString(digits) && !strings.Contains(digits, ".") && (len(digits) > 2 || strings.HasSuffix(digits, "0") && digits != "0") {
		a := firm(numeralValue(run)) // 二〇二四, 三二一
		for _, digit := range digits {
			a.parts = append(a.parts, float64(digit-'0'))
		}
		return a
	}
	if pair := neighbourPair.FindStringSubmatchIndex(run); pair != nil { // 三五百, 十五六
		first, second := numeralValue(run[:pair[4]]+run[pair[5]:]), numeralValue(run[:pair[2]]+run[pair[3]:])
		a := approximate(min(first, second), max(first, second))
		if plainDigits.MatchString(digits) {
			a.values = []float64{numeralValue(run)}
		}
		return a
	}
	v := numeralValue(run)
	if strings.Trim(run, "百千萬億兆") == "" { // 百萬人
		a := magnitude(v, 10*v)
		a.values = []float64{v}
		return a
	}
	a := loose(v)
	if !smallWhole(v) || !spelledOut && v > 2 && run != "十" {
		a.weight = firmAmount
	}
	if tail := shortTail.FindStringSubmatch(run); tail != nil { // 三萬五
		digit := numeralValue(tail[2])
		a.values = append(a.values, v-digit+digit*numeralValue(tail[1])/10)
	}
	return a
}

// numeralValue reads digits, Chinese numerals and their mixtures (7千3百萬).
func numeralValue(run string) float64 {
	for i, scale := range []string{"兆", "億", "萬", "千", "百", "十", "廿"} {
		if at := strings.LastIndex(run, scale); at >= 0 {
			left := 1.0
			if at > 0 {
				left = numeralValue(run[:at])
			}
			unit := []float64{1e12, 1e8, 1e4, 1000, 100, 10, 20}[i]
			return left*unit + numeralValue(run[at+len(scale):])
		}
	}
	v, _ := strconv.ParseFloat(hanToDigits.Replace(run), 64)
	return v
}

// readWords reads one run of English number words. A run can hold several
// numbers: "nineteen eighty-four", "four oh four", "two and three".
func (r *amountReader) readWords(words []string) string {
	var out strings.Builder
	var values []float64
	bare := false
	flush := func() {
		if len(values) > 0 {
			out.WriteString(" " + r.mark(joinSpelled(values, bare)))
		}
		values = nil
	}
	for len(words) > 0 {
		if words[0] == "and" || words[0] == "point" {
			flush()
			out.WriteString(" " + words[0])
			words = words[1:]
			continue
		}
		v, used := spelledValue(words)
		if len(values) > 0 && (v >= 100 || values[0] >= 100) {
			flush()
		}
		bare = used == 1 && v >= 100
		values, words = append(values, v), words[used:]
	}
	flush()
	return strings.TrimSpace(out.String())
}

func joinSpelled(values []float64, bare bool) amount {
	first, last := values[0], values[len(values)-1]
	if len(values) == 1 {
		a := loose(first)
		if bare && first >= 1000 { // "a million ways"
			a.lo, a.hi, a.order = first, 10*first, true
		} else if !bare && !smallWhole(first) {
			a.weight = firmAmount
		}
		return a
	}
	digits := !slices.ContainsFunc(values, func(v float64) bool { return v >= 10 })
	if !digits && len(values) == 3 && values[1] == 0 { // "nineteen oh five"
		values = []float64{first, last}
	}
	base := 100.0
	if digits {
		base = 10
	}
	joined := 0.0
	for _, v := range values {
		joined = joined*base + v
	}
	if digits && len(values) == 2 { // "two three"
		return amount{values: []float64{joined}, lo: min(first, last), hi: max(first, last)}
	}
	return amount{values: []float64{joined}, parts: values, weight: firmAmount}
}

// spelledValue reads the longest single number at the start of words and says
// how many words it took.
func spelledValue(words []string) (float64, int) {
	total, current := 0.0, 0.0
	room := math.Inf(1) // the next word must be smaller than this
	for i := 0; i < len(words); i++ {
		word, v := words[i], wordValue[words[i]]
		switch {
		case word == "and":
			// "a hundred and three", but not "one hundred and two hundred".
			joins := room >= 100 && i+1 < len(words) && words[i+1] != "point" && wordValue[words[i+1]] < 100
			if !joins || i+2 < len(words) && wordValue[words[i+2]] >= room {
				return total + current, i
			}
		case word == "point":
			for place := 0.1; i+1 < len(words) && words[i+1] != "and" && wordValue[words[i+1]] < 10; place /= 10 {
				i++
				current += place * wordValue[words[i]]
			}
			current, room = math.Round(current*1e9)/1e9, 0
		case v >= 1000:
			if i > 0 && current == 0 {
				return total, i
			}
			total, current, room = total+max(current, 1)*v, 0, v
		case v == 100:
			if i > 0 && current == 0 || current >= 100 {
				return total + current, i
			}
			current, room = 100*max(current, 1), 100
		case i > 0 && v == 0, v >= room, v >= 10 && room == 10:
			return total + current, i
		default:
			current += v
			room = 1
			if v >= 20 {
				room = 10
			}
		}
	}
	return total + current, len(words)
}

// decade reads 1960s and 60s alike. The century is only implied.
func decade(v float64) amount {
	a := firm(v)
	if v < 100 {
		a = firm(v, 1900+v, 2000+v)
	}
	a.lo, a.hi = v, v+9
	return a
}

// percent divides an amount by 100 once, also in 百分之 5%.
func (r *amountReader) percent(index string) *amount {
	a := r.at(index)
	if !a.percent {
		r.scale(index, 0.01).percent = true
		if a.hi == 0 {
			a.weight = firmAmount
		}
	}
	return a
}

func (r *amountReader) fraction(part, whole string) string {
	return r.merge(ratio(r.value(part), r.value(whole)), part, whole)
}

// phraseRules combine a number with the words that change its value.
var phraseRules = []amountRule{
	rule(mark+`('?s|k|m|b|bn|st|nd|rd|th)\b`, func(r *amountReader, p phrase) string {
		a, v := r.at(p.group[1]), r.value(p.group[1])
		switch p.group[2] {
		case "s", "'s":
			*a = decade(v)
			// 1980s is 20 世紀 80 年代, 1900s is 20 世紀初.
			if century := math.Floor(v/100) + 1; v >= 1000 && math.Mod(v, 100) == 0 {
				a.values = append(a.values, century)
			} else {
				r.excused = append(r.excused, century)
			}
		case "k":
			a.values = append(a.values, v*1e3)
		case "m":
			a.values = append(a.values, v*1e6)
		case "b", "bn":
			a.values = append(a.values, v*1e9)
		default:
			if v <= 10 {
				a.weight = looseAmount
			}
		}
		return "{" + p.group[1] + "}"
	}),
	rule(`\b(?:`+mark+` )?(twent|thirt|fort|fift|sixt|sevent|eight|ninet)ies\b`, func(r *amountReader, p phrase) string {
		tens := wordValue[p.group[2]+"y"]
		if p.group[1] != "" { // "nineteen sixties"
			tens += 100 * r.value(p.group[1])
		}
		return r.merge(decade(tens), p.group[1])
	}),
	rule(mark+` ?年代`, func(r *amountReader, p phrase) string { return r.merge(decade(r.value(p.group[1])), p.group[1]) + " " }),
	rule(mark+`[ -]and[ -]a[ -]half(?:[ -](`+scaleWords+`)\b)?`, func(r *amountReader, p phrase) string {
		v := r.value(p.group[1]) + 0.5
		if v > 1000 { // "a billion and a half"
			v = 1.5 * (v - 0.5)
		}
		if p.group[2] != "" {
			v *= wordValue[p.group[2]]
		}
		return r.merge(firm(v), p.group[1])
	}),
	rule(`(?:\ban?|`+mark+`) (hour|year|mile|month|day|week|decade|minute)s? and a half\b`, func(r *amountReader, p phrase) string {
		return r.merge(firm(r.value(p.group[1])+0.5), p.group[1]) + " " + p.group[2]
	}),
	rule(mark+` ?(個|年|天|小時|個小時|個月|週|倍|分|公里|英里|公尺)半`, func(r *amountReader, p phrase) string {
		return r.merge(firm(r.value(p.group[1])+0.5), p.group[1]) + strings.TrimSuffix(p.group[2], "個")
	}),
	rule(`半 ?(個|年|天|小時|分鐘|公里|英里|公斤|公升|世紀)`, func(r *amountReader, p phrase) string {
		return r.mark(loose(0.5)) + strings.TrimSuffix(p.group[1], "個")
	}),
	rule(`(?:`+mark+`|\ban?)[ -]dozen\b`, func(r *amountReader, p phrase) string {
		if p.group[1] == "" {
			return r.mark(amount{values: []float64{12}, lo: 10, hi: 19})
		}
		a := firm(12 * r.value(p.group[1]))
		a.lo, a.hi = a.values[0], a.values[0]+11
		return r.merge(a, p.group[1])
	}),
	rule(mark+` ?點(?:鐘|(半)|`+mark+` ?分?)?`, func(r *amountReader, p phrase) string {
		minute := 0.0
		if p.group[2] != "" {
			minute = 30
		} else if p.group[3] != "" {
			minute = r.value(p.group[3])
		}
		hour, weight := r.value(p.group[1]), r.at(p.group[1]).weight
		r.merge(amount{}, p.group[1], p.group[3])
		return r.clock(hour, minute, weight)
	}),
	rule(`(?:`+mark+`[ -])?\b(half|halve|quarter|`+ordinalWords+`)(s?)\b`, readOrdinal),
	rule(mark+` ?/ ?`+mark, func(r *amountReader, p phrase) string { return r.fraction(p.group[1], p.group[2]) }),
	rule(mark+` (?:out of|in)(?: every)? `+mark, func(r *amountReader, p phrase) string {
		if whole := r.value(p.group[2]); r.value(p.group[1]) >= whole || whole > 1000 {
			return p.group[0]
		}
		return r.fraction(p.group[1], p.group[2])
	}),
	rule(`percentof +`+mark+`(?:(?:`+rangeWord+`|、)(?:percentof +)?`+mark+`)?`, func(r *amountReader, p phrase) string {
		r.percent(p.group[1])
		if p.group[2] == "" {
			return "{" + p.group[1] + "} "
		}
		r.percent(p.group[2])
		return "{" + p.group[1] + "} {" + p.group[2] + "} "
	}),
	rule(mark+` ?分之 ?`+mark, func(r *amountReader, p phrase) string { return r.fraction(p.group[2], p.group[1]) }),
	rule(mark+` ?成(?: ?`+mark+`)?`, func(r *amountReader, p phrase) string {
		tenths := r.value(p.group[1])
		if tenths > 10 || strings.ContainsAny(firstRune(p.after), "為立功長本員果熟形就績") {
			return p.group[0]
		}
		if p.group[2] == "" {
			return r.merge(ratio(tenths, 10), p.group[1])
		}
		return r.merge(firm(tenths/10+r.value(p.group[2])/100), p.group[1], p.group[2]) // 八成五
	}),
	rule(mark+` ?折`, func(r *amountReader, p phrase) string {
		v := r.value(p.group[1]) / 10
		if v > 1 { // 八五折
			v /= 10
		}
		return r.merge(firm(v, 1-v), p.group[1])
	}),
	rule(mark+`[ -]?(?:%|percent(?:age)?\b|per cent\b|趴)( off\b| discount\b)?`, func(r *amountReader, p phrase) string {
		if a := r.percent(p.group[1]); p.group[2] != "" && len(a.values) > 0 {
			a.values = append(a.values, 1-a.values[0])
		}
		return "{" + p.group[1] + "}"
	}),
}

func firstRune(text string) string {
	for _, c := range text {
		return string(c)
	}
	return ""
}

// readOrdinal tells "twenty-first", "two thirds" and "the third" apart.
func readOrdinal(r *amountReader, p phrase) string {
	index, word, plural := p.group[1], p.group[2], p.group[3] != ""
	v := wordValue[word]
	alone := loose(v, 1/v)
	if v > 10 && v < 100 {
		alone.weight = firmAmount
	}
	if index == "" {
		if word == "second" && plural {
			return p.group[0]
		}
		return r.mark(alone)
	}
	first := r.value(index)
	fraction := word == "half" || word == "halve" || word == "quarter"
	switch {
	case !plural && !fraction && v < 10 && first >= 20 && math.Mod(first, 10) == 0:
		return r.merge(firm(first+v), index)
	case word == "second": // "30 seconds" is a duration
		return p.group[0]
	case v > 1 && first < 10*v && (first == 1 || plural):
		return r.merge(ratio(first, v), index)
	}
	return "{" + index + "} " + r.mark(alone)
}

var (
	anyMark = regexp.MustCompile(mark)
	listGap = regexp.MustCompile(`^-?[ ,]*(?:-|~|、|to|or|and|even|到|至|甚至)?[ ,]*$`)
)

// shareScale lets "one to two million" and "20, even 30 percent" apply the last
// scale to the earlier numbers of the list as well.
func (r *amountReader) shareScale() {
	marks := anyMark.FindAllStringSubmatchIndex(r.text, -1)
	for i := len(marks) - 2; i >= 0; i-- {
		first, next := r.at(r.text[marks[i][2]:marks[i][3]]), r.at(r.text[marks[i+1][2]:marks[i+1][3]])
		if len(first.values) == 0 || len(next.values) == 0 || !listGap.MatchString(r.text[marks[i][1]:marks[i+1][0]]) {
			continue
		}
		v, last := first.values[0], next.values[len(next.values)-1]
		switch {
		case next.percent && !first.percent:
			first.values, first.percent = append(first.values, v/100), true
		case v > 0 && v < 1000:
			for _, size := range []float64{1e2, 1e3, 1e4, 1e6, 1e8, 1e9, 1e12} {
				if v*size <= last {
					first.values = append(first.values, v*size)
				}
			}
		case v >= 1000 && v < 2100 && last < 100: // 2019-20
			next.values = append(next.values, math.Floor(v/100)*100+last)
		}
	}
}

// In "x - 57" and "4 minus 3" the sign belongs to the operation.
var operand = regexp.MustCompile(`(?:[a-z0-9})]|(?:\}|(?:^|[^a-z'])[b-z]) +)$`)

// contextRules add signs, units and nouns to the finished numbers.
var contextRules = []amountRule{
	rule(`(?:\b(?:minus|negative) |-|負 ?)`+mark, func(r *amountReader, p phrase) string {
		if !operand.MatchString(p.before) {
			if a := r.scale(p.group[1], -1); a.hi == 0 {
				a.weight = firmAmount
			}
		}
		return " {" + p.group[1] + "}"
	}),
	rule(`(?:`+mark+`|\ban?) dollars? (?:and )?`+mark+`(?: cents?\b)?`, func(r *amountReader, p phrase) string {
		cents := r.value(p.group[2])
		if cents < 10 || cents > 99 {
			return p.group[0]
		}
		return r.merge(firm(r.value(p.group[1])+cents/100), p.group[1], p.group[2]) + " dollars"
	}),
	rule(`(\$|€) ?`+mark, func(r *amountReader, p phrase) string {
		r.at(p.group[2]).unit = measureUnits[map[string]string{"$": "dollar", "€": "euro"}[p.group[1]]]
		return "{" + p.group[2] + "} , "
	}),
	rule(`(?:`+mark+rangeWord+`)?`+mark+`[ -]?`+unitPattern, func(r *amountReader, p phrase) string {
		for _, index := range p.group[1:3] {
			// 1984 年 is a date.
			if index != "" && (p.group[4] != "年" || r.value(index) < 1000) {
				r.at(index).unit = measureUnits[p.group[3]+p.group[4]]
			}
		}
		return p.group[0]
	}),
	rule(`\b(half an?|half|an?|per|each|every) `+unitPattern, func(r *amountReader, p phrase) string {
		a := loose(1)
		if strings.HasPrefix(p.group[1], "half") {
			a = loose(0.5)
		}
		a.unit = measureUnits[p.group[2]+p.group[3]]
		return r.mark(a)
	}),
	rule(mark+` ?[個位種年天次名本張家人歲分秒週項件隻條台部間場段塊元層頁題篇組顆輛支把杯步倍]`, countSmall),
	rule(mark+`[ -](?:[a-z]+ )?([a-z]{2,}[^s'\W]s|people|men|women|children|feet|teeth|mice)\b`, func(r *amountReader, p phrase) string {
		if p.group[2] == "words" || p.group[2] == "letters" { // may be four characters
			return p.group[0]
		}
		return countSmall(r, p)
	}),
	rule(`\b(?:couple|pair|both|twice|doubled?|tripled?|thrice)\b`, func(r *amountReader, _ phrase) string { return r.mark(approximate(2, 3)) }),
	rule(`\b(?:few|several)\b`, func(r *amountReader, _ phrase) string { return r.mark(approximate(2, 9)) }),
}

func countSmall(r *amountReader, p phrase) string {
	if a := r.at(p.group[1]); a.weight == looseAmount && a.hi == 0 && len(a.values) == 1 && a.values[0] >= 2 && smallWhole(a.values[0]) {
		a.weight = smallCount
	}
	return p.group[0]
}
