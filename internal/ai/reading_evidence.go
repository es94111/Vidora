package ai

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ReadingStats struct {
	Completed, Flagged, Repaired int
	Reason                       string
	reasons                      []string
}

// Keep fixed diagnostics from earlier parts and rounds. Never include raw replies.
func (stats *ReadingStats) note(reasons ...string) {
	for _, reason := range reasons {
		if reason != "" && !slices.Contains(stats.reasons, reason) {
			stats.reasons = append(stats.reasons, reason)
		}
	}
	stats.Reason = strings.Join(stats.reasons, "。")
}

var (
	timeCandidate = regexp.MustCompile(`(?i)\[\s*(?:[0-9]+|xx|hh|mm):[^\]\n]*\]?`)
	// Structured quotes from earlier versions render as "- 00:01：text".
	quoteTime    = regexp.MustCompile(`(?m)^[ \t]*(?:[-*+] +)?((?:[0-9]{1,3}:)?[0-9]{1,3}:[0-9]{2})(?:：|:[ \t]+)`)
	assetTime    = regexp.MustCompile(`\[(?:[0-9]{1,3}:)?[0-9]{1,3}:[0-9]{2}\]`)
	chapterStart = regexp.MustCompile("(?m)^\\[([0-9]{2,3}:[0-9]{2}:[0-9]{2})\\](.*)$")
	listOrdinal  = regexp.MustCompile("(?m)^[ \\t]*(?:#+[ \\t]*)?[0-9]{1,9}[.)、][ \\t]+")
)

func clockSeconds(mark string) int {
	fields := strings.Split(mark, ":")
	total := 0
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || i > 0 && n >= 60 {
			return -1
		}
		total = total*60 + n
	}
	return total
}

type readingProof struct {
	end                 int
	timed               bool
	chapters            []int
	titles              map[string]bool // of the chapters, as speechKey sees them
	numbers             map[string]bool
	amounts             *amountReader // the same numbers by value, spelled out or not
	byName              map[string]string
	measurements        map[string]bool
	months              map[string]int
	spoken, translated  *spokenText // the same rows in both languages
	lastMonth, monthly  bool
	previous, recurring map[string]bool
	excerpts            string
	keys                []string // the fields a summary of this talk consists of
}

// Keep the source, rather than chapter titles, translations or intermediate
// model summaries, as the authority for all six fields.
func indexReadingProof(rows []map[string]any, chapters string) readingProof {
	p := readingProof{keys: readingAssetKeys, amounts: &amountReader{}, byName: map[string]string{}, measurements: map[string]bool{}, months: map[string]int{}, numbers: map[string]bool{}, previous: map[string]bool{}, recurring: map[string]bool{}, titles: map[string]bool{}}
	type evidence struct {
		sec, endMS int
		source     string
		numeric    bool
	}
	var lines []evidence
	var spoken, translated []spokenRow
	for _, row := range rows {
		start, _ := transcriptStart(row)
		end := max(start, intOf(row["end_ms"]))
		p.end = max(p.end, end/1000)
		source := strings.TrimSpace(textOf(row["source_text"]))
		if source == "" {
			continue
		}
		p.timed = p.timed || end > start
		speaker := textOf(row["speaker"])
		spoken = append(spoken, spokenRow{text: source, speaker: speaker, sec: start / 1000})
		translated = append(translated, spokenRow{text: strings.TrimSpace(textOf(row["translated_text"])), speaker: speaker, sec: start / 1000})
		month := monthIn(source)
		once, recurring := previousMonth.MatchString(source), monthlyPattern.MatchString(source)
		p.lastMonth = p.lastMonth || once
		p.monthly = p.monthly || recurring
		amounts := readAmounts(source)
		p.amounts.found = append(p.amounts.found, amounts.found...)
		p.amounts.excused = append(p.amounts.excused, amounts.excused...)
		counts := normalizeReadingCounts(source)
		for _, m := range measurementKeys(counts) {
			p.measurements[m] = true
		}
		nums := quantities(counts)
		if len(nums) > 0 {
			indexNamedFigures(p.byName, counts)
		}
		for n := range nums {
			if month != 0 {
				if prior, ok := p.months[n]; ok && prior != month {
					p.months[n] = -1
				} else {
					p.months[n] = month
				}
			}
			p.numbers[n] = true
			if once {
				p.previous[n] = true
			}
			if recurring {
				p.recurring[n] = true
			}
		}
		lines = append(lines, evidence{start / 1000, end, source, len(nums) > 0 || once || recurring})
	}
	p.spoken, p.translated = newSpokenText(spoken), newSpokenText(translated)
	for _, m := range chapterStart.FindAllStringSubmatch(chapters, -1) {
		sec := clockSeconds(m[1])
		if sec < 0 || sec > p.end || len(p.chapters) > 0 && sec <= p.chapters[len(p.chapters)-1] {
			continue
		}
		p.chapters = append(p.chapters, sec)
		p.titles[speechKey(m[2])] = true
	}
	// Sample the beginning of each chapter and its facts under a single
	// bounded budget. Allocate space across chapters, including the ending.
	groups := make([][]evidence, max(1, len(p.chapters)))
	pos := 0
	for _, line := range lines {
		// An introduction before the chapter index must not turn a silent
		// first chapter into required coverage. Keep a cue spanning its start.
		if len(p.chapters) > 0 && line.sec < p.chapters[0] && line.endMS <= p.chapters[0]*1000 {
			continue
		}
		for pos+1 < len(p.chapters) && line.sec >= p.chapters[pos+1] {
			pos++
		}
		for i := pos; i < len(groups); i++ {
			if i > pos && line.endMS <= p.chapters[i]*1000 {
				break
			}
			if line.numeric || len(groups[i]) == 0 {
				groups[i] = append(groups[i], line)
			}
		}
	}
	var extracts strings.Builder
	var covered []int
	for i, group := range groups {
		if len(group) == 0 {
			continue
		}
		if len(p.chapters) > 0 {
			covered = append(covered, p.chapters[i])
		}
		if len(p.chapters) == 0 && len(group) == 1 && !group[0].numeric {
			continue
		}
		remaining := 6000 / len(groups)
		for _, line := range group {
			if remaining < 24 {
				break
			}
			excerpt := headRunes(line.source, min(280, remaining-13))
			fmt.Fprintf(&extracts, "[%02d:%02d:%02d] %s\n", line.sec/3600, line.sec/60%60, line.sec%60, excerpt)
			remaining -= len([]rune(excerpt)) + 13
		}
	}
	p.chapters = covered
	if extracts.Len() > 0 {
		p.excerpts = "逐章原文證據節錄（核對主張、做法、案例、數量、期間與限制，不能將片段當成全文）\n" + extracts.String() + "\n"
	}
	return p
}

// cutTitles removes the lines that only repeat the title of a chapter. The summary was
// told to, and the title may count what the speaker never counted: 四步驟總結.
func (p readingProof) cutTitles(body string) string {
	return strings.Join(slices.DeleteFunc(strings.Split(body, "\n"), func(line string) bool {
		title := speechKey(assetTime.ReplaceAllString(line, ""))
		return title != "" && p.titles[title]
	}), "\n")
}

// A formula is written the way nobody speaks, so its digits cannot be looked up in
// the transcript. A dollar sign before a digit ends no formula: $45-$60.
var (
	formula  = regexp.MustCompile(`(?s)\$\$.+?\$\$|\\\(.+?\\\)|\\\[.+?\\\]|\$[^\s$](?:[^$\n]*[^\s$])?\$([^0-9]|$)`)
	exponent = regexp.MustCompile(`\^(?:\{[^}]*\}|\([^)]*\)|[-+−]?\w+)|[⁰¹²³⁴⁵⁶⁷⁸⁹⁺⁻]+|[₀-₉]+`)
)

// Headings, list ordinals and seek points are structure, not claims.
// A literal single-digit count in the prose is still a fact to check.
func readingProse(body string) string {
	body = quoteTime.ReplaceAllString(body, "")
	body = listOrdinal.ReplaceAllString(assetTime.ReplaceAllString(body, ""), "")
	return exponent.ReplaceAllString(formula.ReplaceAllString(body, "$1"), "")
}

// A source and a summary can contain the same numbers with the subjects
// exchanged. Compare only unambiguous proper names and literal quantities.
// Multiple quantities for one name are left to the contextual review.
var (
	factBoundary = regexp.MustCompile(`[。；;！？!?\n]|[.,，]\s+|，|(?i:\band\b)`)
	properName   = regexp.MustCompile(`\b[A-Z][a-z]{2,}\b`)
)

func indexNamedFigures(index map[string]string, text string) {
	for _, clause := range factBoundary.Split(text, -1) {
		names := properName.FindAllString(clause, 2)
		if len(names) != 1 || monthIn(names[0]) != 0 {
			continue
		}
		name := names[0]
		// Sentence-initial articles, pronouns and time words are not names.
		switch name {
		case "The", "This", "That", "These", "Those", "They", "Our", "You", "There", "Last", "Next", "After", "Before", "During", "With", "From", "For", "And", "But", "Then", "Now", "First", "Second", "Only", "About", "Over", "She", "His", "Her", "Their", "Each":
			continue
		}
		figures := quantities(clause)
		if len(figures) != 1 {
			continue
		}
		for figure := range figures {
			if figure == "1" { // 把 Facebook 做一個起來: an article, no figure of Facebook
				continue
			}
			if old, ok := index[name]; ok && old != figure {
				index[name] = ""
			} else {
				index[name] = figure
			}
		}
	}
}

func (p readingProof) changedNamedFigure(text string) bool {
	if len(p.byName) == 0 {
		return false
	}
	claims := map[string]string{}
	indexNamedFigures(claims, text)
	for name, figure := range claims {
		if original := p.byName[name]; original != "" && figure != "" && original != figure {
			return true
		}
	}
	return false
}

// A chapter is covered only when its anchor has content, in order, in
// the highlights. Quotes and a list of timestamps alone are not coverage.
// The second result lists the anchors the text has to follow.
func (p readingProof) chapterIssue(body string) (string, string) {
	required := p.chapters
	if !p.timed && len(required) < 2 {
		return "", ""
	}
	starts := highlightStarts(body)
	if len(required) == 0 {
		if len(starts) == 0 {
			return "完整總結缺少時間碼", ""
		}
		return "", ""
	}
	next := 0
	for _, sec := range starts {
		if next < len(required) && sec == required[next] {
			next++
		}
	}
	if next == len(required) {
		return "", ""
	}
	anchors := make([]string, len(required))
	for i, sec := range required {
		anchors[i] = p.stamp(sec)
	}
	return "章節起點覆蓋不完整", "依序需要 " + strings.Join(anchors, "、")
}

// covered counts the chapters a summary describes.
func (p readingProof) covered(body string) int {
	starts, total := highlightStarts(body), 0
	for _, sec := range p.chapters {
		if slices.Contains(starts, sec) {
			total++
		}
	}
	return total
}

// highlightStarts lists the times of the chapter highlights that say something.
func highlightStarts(body string) []int {
	starts := []int{}
	seen := map[string]bool{}
	for _, section := range scanSummaryHeadings(body) {
		if section.section != "chapters" {
			continue
		}
		for _, line := range strings.Split(body[section.start:section.end], "\n") {
			stamps := assetTime.FindAllString(line, -1)
			if len(stamps) != 1 {
				continue
			}
			label := speechKey(assetTime.ReplaceAllString(line, ""))
			letters := 0
			for _, r := range label {
				if unicode.IsLetter(r) {
					letters++
				}
			}
			switch strings.ToLower(label) {
			case "待補", "待補充", "稍後", "待定", "未完成", "待整理", "略", "todo", "tbd", "placeholder", "pending":
				continue
			}
			if letters < 2 || seen[label] {
				continue
			}
			seen[label] = true
			starts = append(starts, clockSeconds(strings.Trim(stamps[0], "[]")))
		}
	}
	return starts
}

// readingFault is one reason to have a field repaired. The detail can hold model
// text: it belongs in the repair request and never in a log or an error. A gap
// leaves something out. Nothing in the field is wrong, so it can still be published.
type readingFault struct {
	field, reason, detail string
	gap                   bool
}

// Enough to find a statement without repeating the field in full.
const faultDetailRunes = 200

var claimBoundary = regexp.MustCompile(`[。！？!?；;\n]+|\.\s+`)

// claimWith returns the first statement of a text the test is true for.
func claimWith(text string, test func(string) bool) string {
	for _, claim := range claimBoundary.Split(text, -1) {
		if test(claim) {
			return strings.TrimSpace(claim)
		}
	}
	return ""
}

// cutQuotes removes the verified quotes, which are the transcript's own words,
// from the text whose claims are checked. With whole it removes the section.
func cutQuotes(body string, whole bool) string {
	var out strings.Builder
	last := 0
	for _, heading := range scanSummaryHeadings(body) {
		if heading.section != "quotes" {
			continue
		}
		out.WriteString(body[last:heading.start])
		last = heading.end
		if whole {
			continue
		}
		for _, line := range strings.SplitAfter(body[heading.start:heading.end], "\n") {
			at := 0
			for _, phrase := range markedPhrases(line) {
				out.WriteString(line[at:phrase.start])
				at = phrase.end
			}
			out.WriteString(line[at:])
		}
	}
	return out.String() + body[last:]
}

// scriptOf tells a text written in Chinese or Japanese characters (1) from one
// written in words (-1). Mixed and very short texts are undecided (0).
func scriptOf(tokens []quoteToken) int {
	characters, words := 0, 0
	for _, token := range tokens {
		r, _ := utf8.DecodeRuneInString(token.key)
		switch {
		case isCJK(r):
			characters++
		case unicode.IsLetter(r):
			words++
		}
	}
	switch total := characters + words; {
	case total < 20:
		return 0
	case characters*4 < total:
		return -1
	case characters*2 > total:
		return 1
	}
	return 0
}

// The headings and quotes of a full summary say nothing about its language.
func (p readingProof) wrongLanguage(key, body string) bool {
	script := scriptOf(quoteTokens(summaryHeadingRe.ReplaceAllString(cutQuotes(body, true), "")))
	if strings.HasSuffix(key, "_zh") {
		return script < 0
	}
	return script*scriptOf(p.spoken.tokens) < 0
}

// said finds a number above ten that was spelled out in the transcript, a round one too:
// 五千多. Smaller ones have to be counted, see normalizeReadingCounts.
func (p readingProof) said(value float64) bool {
	return !smallWhole(value) && slices.ContainsFunc(p.amounts.found, func(a amount) bool {
		return slices.ContainsFunc(a.values, func(v float64) bool { return sameValue(v, value) })
	})
}

// The units of measurementKeys by their names.
var keyUnits = map[string]string{"kg": "公斤", "L": "公升", "h": "小時", "min": "分鐘", "s": "秒", "ms": "毫秒", "km": "公里", "m": "公尺"}

// spelledOut finds a measurement that measurementKeys cannot read in the transcript,
// because somebody said 五十小時 or 四個小時.
func (p readingProof) spelledOut(key string) bool {
	number := strings.TrimRight(key, "kgLhmins")
	value, err := strconv.ParseFloat(number, 64)
	unit := measureUnits[keyUnits[key[len(number):]]]
	return err == nil && slices.ContainsFunc(p.amounts.found, func(a amount) bool { return a.unit == unit && a.allows(value) })
}

func (p readingProof) fieldFaults(key, body string) []readingFault {
	if strings.TrimSpace(body) == "" {
		detail := ""
		if isFullSummaryKey(key) {
			detail = strings.TrimSpace(summaryFormatRule(key))
		}
		return []readingFault{{field: key, reason: "欄位不完整", detail: detail}}
	}
	var faults []readingFault
	add := func(reason, detail string) {
		fault := readingFault{field: key, reason: reason, detail: headRunes(detail, faultDetailRunes)}
		if !slices.Contains(faults, fault) {
			faults = append(faults, fault)
		}
	}
	for _, mark := range timeCandidate.FindAllString(body, -1) {
		if !assetTime.MatchString(mark) {
			add("時間碼格式無效", mark)
		} else if sec := clockSeconds(strings.Trim(mark, "[]")); sec < 0 || sec > p.end {
			add("時間碼超出逐字稿", mark)
		}
	}
	for _, match := range quoteTime.FindAllStringSubmatch(body, -1) {
		if sec := clockSeconds(match[1]); sec < 0 || sec > p.end {
			add("引述時間碼超出逐字稿", match[1])
		}
	}
	if p.wrongLanguage(key, body) {
		language := "逐字稿的主要語言"
		if strings.HasSuffix(key, "_zh") {
			language = "台灣繁體中文"
		}
		add("語言不符", "這一欄要用"+language+"寫")
	}
	if isFullSummaryKey(key) {
		body = cutQuotes(body, false)
	}
	text := readingProse(p.cutTitles(body))
	if p.lastMonth && !p.monthly && monthlyPattern.MatchString(text) {
		add("把單次成果改成每月常態", claimWith(text, monthlyPattern.MatchString))
	}
	counts := normalizeReadingCounts(text)
	nums := p.readingFigures(text, counts)
	if len(nums) > 0 && p.changedNamedFigure(counts) {
		add("數字與原文對象不符", claimWith(text, func(claim string) bool { return p.changedNamedFigure(normalizeReadingCounts(claim)) }))
	}
	for _, v := range measurementKeys(counts) {
		if !p.measurements[v] && !p.spelledOut(v) {
			add("計量單位沒有原文依據", v+"，"+claimWith(text, func(claim string) bool {
				return slices.Contains(measurementKeys(normalizeReadingCounts(claim)), v)
			}))
		}
	}
	explained := func(a amount) bool {
		for n := range p.numbers {
			if slices.Contains(a.values, figureValue(n)) {
				return true
			}
		}
		return p.amounts.explains(a, func(a, b amount) bool { return tolerated(b, a) })
	}
	for _, claim := range claimBoundary.Split(text, -1) {
		// Numbers above ten count by their value: "fifteen percent" is 15%.
		amounts := slices.DeleteFunc(readAmounts(claim).found, func(a amount) bool {
			return a.weight != firmAmount || !a.percent && smallWhole(a.values[0])
		})
		unsupported := slices.ContainsFunc(amounts, func(a amount) bool { return !explained(a) })
		for n := range p.readingFigures(claim, normalizeReadingCounts(claim)) {
			known := slices.ContainsFunc(amounts, func(a amount) bool { return a.allows(figureValue(n)) && explained(a) })
			unsupported = unsupported || !p.numbers[n] && !known && !p.said(figureValue(n))
		}
		if unsupported {
			add("重要數字或單位沒有原文依據", strings.TrimSpace(claim))
		}
	}
	if len(p.months) > 0 || p.monthly && p.lastMonth {
		for _, clause := range strings.FieldsFunc(counts, func(r rune) bool { return strings.ContainsRune("\n。；!?！？;", r) }) {
			figures := quantities(clause)
			if m := monthIn(clause); m != 0 && len(calendarMonth.FindAllString(clause, 2)) == 1 {
				for n := range figures {
					if p.months[n] > 0 && m != p.months[n] {
						add("重要數字的月份不符", clause)
					}
				}
			}
			if monthlyPattern.MatchString(clause) && !previousMonth.MatchString(clause) {
				for n := range figures {
					if p.previous[n] && !p.recurring[n] {
						add("數字的時間範圍有誤", clause)
					}
				}
			}
		}
	}
	if isFullSummaryKey(key) {
		if reason, detail := p.chapterIssue(body); reason != "" {
			faults = append(faults, readingFault{field: key, reason: reason, detail: detail, gap: true})
		}
	}
	return faults
}

// figureValue is the value of a quantity key such as "15%" or "2500000".
func figureValue(key string) float64 {
	digits, percent := strings.CutSuffix(key, "%")
	v, err := strconv.ParseFloat(digits, 64)
	if err != nil {
		return -1
	}
	if percent {
		v /= 100
	}
	return v
}

const numberHyphens = "-‐‑"

// Normalize simple counts with a unit or classifier. Recognize English
// tens plus a digit before the single-digit check so "twenty-three" cannot
// supply evidence for "three". Keep source and quotes verbatim.
var (
	// A hyphen connects a number, but a clause dash or newline separates claims.
	tensDigit  = map[string]string{"twenty": "2", "thirty": "3", "forty": "4", "fifty": "5", "sixty": "6", "seventy": "7", "eighty": "8", "ninety": "9"}
	tensPrefix = regexp.MustCompile(`(?i)\b(` + strings.Join(slices.Sorted(maps.Keys(tensDigit)), "|") + `)(?:[\t\p{Zs}]+|[\t\p{Zs}]*[` + numberHyphens + `][\t\p{Zs}]*)$`)
	// Conservative evidence of a new statement after the counted noun:
	// a predicate or a relative time followed by another clause. A comparison
	// such as "later than planned" does not establish a new statement.
	possibleBreakAfterCount = regexp.MustCompile(`(?i)^[ \t]+(?:(?:passed|elapsed|arrived|joined|remained|started|ended|were|have|had|are|did|will|can)\b|(?:later|earlier|afterwards?|ago)(?:[ \t]*[,，]|[ \t]+(?:i|you|we|he|she|it|they|the|there)\b))`)
	// A count of things left can mean remaining inventory. Limit the
	// departure heuristic to recognizable groups of people and require
	// independent support for the preceding endpoint. A comma alone may
	// introduce a relative clause ("of whom ..."), not another statement.
	departureCue       = regexp.MustCompile(`(?i)^[ \t]+(?:people|persons|children|men|women|adults|students|employees|workers|members|visitors|attendees|guests|passengers|participants|customers|residents|volunteers|players|patients|users)[ \t]+left(?:[ \t]*(?:[.!?;。！？；]|$|[,，][ \t]*(?:and|but|so|yet|then|leaving)\b)|[ \t]+(?:because|when|early|late|immediately|quietly|suddenly|together|the|a|an)\b)`)
	countEndpoint      = regexp.MustCompile(`(?i)\b(?:reached|hit|totalled|totaled|(?:rose|fell|grew|climbed|dropped|increased|decreased|went|returned|jumped|shrank|doubled|expanded|slipped|surged|amounted)[ \t]+to|(?:peaked|stood|settled|stopped|remained)[ \t]+at)[ \t]+(?:(?:about|roughly|approximately|almost|over|nearly|exactly)[ \t]+)?(?:a|one|two|three|four|five|six|seven|eight|nine|[0-9]+)[ \t]+$`)
	largerNumberPrefix = regexp.MustCompile(`(?i)\b(?:point|(?:hundred|thousand|million|billion)(?:[\s\p{Zs}]+and)?)[\s\p{Zs}]+$`)
	twiceWord          = regexp.MustCompile(`(?i)\btwice\b`)
	oneBeforeWord      = regexp.MustCompile(`(?i)\b(one)\b[ \t]+[a-z]+\b`)
	countWord          = regexp.MustCompile(`(?i)\b(zero|one|two|three|four|five|six|seven|eight|nine)\b[ \t]+(?:(?:other|more|different|separate|new|main|key|major|big|small|simple|important|basic)[ \t]+)?(?:[a-z]{2,}s|people|children|men|women|feet|percent|hour|minute|second|millisecond|kilogram|litre|liter|kilometre|kilometer|metre|meter|kg|km|ms)\b`)
	countHan           = regexp.MustCompile(`([零〇一二兩三四五六七八九])[ \t]*(?:分鐘|小時|毫秒|公斤|公升|公里|公尺|[本個項位人次件台名瓶家套部張隻支種組天秒年歲筆箱份批堂場條頁顆架座杯步倍例款])`)
	countDigit         = map[string]string{
		"zero": "0", "one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9",
		"零": "0", "〇": "0", "一": "1", "二": "2", "兩": "2", "三": "3", "四": "4", "五": "5", "六": "6", "七": "7", "八": "8", "九": "9",
	}
)

func likelyDeparture(beforeScale, afterNumber string) bool {
	if !departureCue.MatchString(afterNumber) {
		return false
	}
	clause := beforeScale[strings.LastIndexAny(beforeScale, "\r\n.!?;。！？；")+1:]
	return countEndpoint.MatchString(clause)
}

func normalizeReadingCounts(text string) string {
	text = twiceWord.ReplaceAllString(text, "2 times")
	for _, pattern := range []*regexp.Regexp{countWord, oneBeforeWord, countHan} {
		var out strings.Builder
		last := 0
		for _, m := range pattern.FindAllStringSubmatchIndex(text, -1) {
			start := m[2]
			word := strings.ToLower(text[start:m[3]])
			value := countDigit[word]
			if pattern != countHan {
				offset := max(last, start-40)
				if tens := tensPrefix.FindStringSubmatchIndex(text[offset:start]); tens != nil {
					start = offset + tens[0]
					prefix := strings.ToLower(text[offset+tens[2] : offset+tens[3]])
					digit, ok := tensDigit[prefix]
					if !ok {
						continue
					}
					value = digit + value
				}
				if prior := largerNumberPrefix.FindString(text[max(0, start-40):start]); prior != "" {
					// A wrapped number may be capitalized, too. Check the
					// words following the quantity before inferring a break.
					prefix := strings.Fields(strings.ToLower(prior))
					first, _ := utf8.DecodeRuneInString(text[start:])
					afterCountedNoun := text[m[1]:]
					afterNumber := text[m[3]:]
					likelySentenceBreak := strings.ContainsAny(prior, "\r\n") && unicode.IsUpper(first) &&
						prefix[len(prefix)-1] != "and" && prefix[0] != "point" &&
						(possibleBreakAfterCount.MatchString(afterCountedNoun) || likelyDeparture(text[:start-len(prior)], afterNumber))
					if !likelySentenceBreak {
						continue
					}
				}
			}
			before, _ := utf8.DecodeLastRuneInString(text[:start])
			if strings.ContainsRune(numberHyphens, before) || unicode.IsDigit(before) || strings.ContainsRune("零〇一二兩三四五六七八九十百千萬億點第", before) {
				continue
			}
			if word == "一" && strings.ContainsRune("另同每唯某", before) {
				continue
			}
			unit := strings.ToLower(strings.TrimSpace(text[m[3]:m[1]]))
			switch unit {
			case "another", "of", "and", "or", "in", "on", "to", "for", "at", "can", "could", "should", "would", "will", "must", "may", "hundred", "thousand", "million", "billion", "point", "is", "was", "has", "does", "his", "as", "this", "those", "times", "ones", "thousands", "millions", "billions", "hundreds":
				continue
			}
			out.WriteString(text[last:start])
			out.WriteString(value)
			last = m[3]
		}
		if last > 0 {
			out.WriteString(text[last:])
			text = out.String()
		}
	}
	return text
}

// 一種 and "one thing" are articles, not counts.
var article = regexp.MustCompile(`(?i)\bone\b|一([個本項位人次件台名瓶家套部張隻支種組筆箱份批堂場條頁顆架座杯步例款])`)

func (p readingProof) readingFigures(text, counts string) map[string]int {
	numbers := quantities(counts)
	if numbers["1"] > 0 && quantities(normalizeReadingCounts(article.ReplaceAllString(text, "$1")))["1"] == 0 {
		delete(numbers, "1")
	}
	return numbers
}

// summaryNumbers are the numbers of a full summary outside its quotes: counts up
// to ten as they are written, everything else by value.
type summaryNumbers struct {
	small map[string]bool
	all   *amountReader
}

func (p readingProof) summaryNumbers(body string) summaryNumbers {
	text := readingProse(cutQuotes(body, true))
	numbers := summaryNumbers{map[string]bool{}, readAmounts(text)}
	for n := range p.readingFigures(text, normalizeReadingCounts(text)) {
		if !strings.HasSuffix(n, "%") && smallWhole(figureValue(n)) {
			numbers.small[n] = true
		}
	}
	return numbers
}

// missingFrom lists the numbers that another version of the summary lacks.
func (s summaryNumbers) missingFrom(other summaryNumbers) (small, large []string) {
	for n := range s.small {
		if !other.small[n] {
			small = append(small, n)
		}
	}
	slices.Sort(small)
	for _, a := range s.all.found {
		if a.weight != firmAmount || !a.percent && smallWhole(a.values[0]) || other.all.explains(a, func(a, b amount) bool { return tolerated(a, b) || tolerated(b, a) }) {
			continue
		}
		large = append(large, strconv.FormatFloat(a.values[0], 'f', -1, 64))
	}
	return small, large
}

// Field failures take priority over the pair check so an invalid field
// cannot cause its already validated partner to be overwritten.
func (p readingProof) faults(assets map[string]string) []readingFault {
	var faults []readingFault
	var invalidFull bool
	for _, key := range p.keys {
		found := p.fieldFaults(key, assets[key])
		faults = append(faults, found...)
		invalidFull = invalidFull || isFullSummaryKey(key) && slices.ContainsFunc(found, func(fault readingFault) bool { return !fault.gap })
	}
	if invalidFull || !slices.Contains(p.keys, "summary_full_original") {
		return faults
	}
	original, zh := p.summaryNumbers(assets["summary_full_original"]), p.summaryNumbers(assets["summary_full_zh"])
	smallHere, largeHere := original.missingFrom(zh)
	smallThere, largeThere := zh.missingFrom(original)
	// "Both" and 兩者 say the same. A small count missing on one side is a
	// paraphrase, one missing on either side is a changed number.
	if len(largeHere)+len(largeThere) == 0 && (len(smallHere) == 0 || len(smallThere) == 0) {
		return faults
	}
	detail := func(small, large []string) string {
		return "另一種語言缺少的數字為 " + strings.Join(append(small, large...), "、")
	}
	return append(faults,
		readingFault{field: "summary_full_original", reason: "雙語重要數字不一致", detail: detail(smallHere, largeHere)},
		readingFault{field: "summary_full_zh", reason: "雙語重要數字不一致", detail: detail(smallThere, largeThere)})
}

// faultReasons names each failed field once with its own fixed reasons.
func faultReasons(faults []readingFault) (fields, reasons []string) {
	for _, fault := range faults {
		if len(fields) == 0 || fields[len(fields)-1] != fault.field {
			fields = append(fields, fault.field)
			reasons = append(reasons, fault.field+"："+fault.reason)
		} else if last := &reasons[len(reasons)-1]; !strings.Contains(*last, fault.reason) {
			*last += "、" + fault.reason
		}
	}
	return fields, reasons
}

func faultError(reasons []string) error {
	return fmt.Errorf("閱讀內容未通過原文核對（%s）。", strings.Join(reasons, "；"))
}

func repairRequest(fields []string, faults []readingFault) string {
	var b strings.Builder
	b.WriteString("核對未通過。逐項回查原文，只修正下列問題，其餘文字照舊：\n")
	for _, fault := range faults {
		b.WriteString("- " + fault.field + "：" + fault.reason)
		if fault.detail != "" {
			b.WriteString("。問題所在：" + fault.detail)
		}
		b.WriteByte('\n')
	}
	b.WriteString("只回傳待修欄位的 JSON 物件，每欄都要完整。待修欄位為 " + strings.Join(fields, ", ") + "。")
	return b.String()
}

// supported ignores what is absent: a missing field or chapter is not a false one.
func (p readingProof) supported(assets map[string]string) bool {
	for _, fault := range p.faults(assets) {
		if assets[fault.field] != "" && !fault.gap {
			return false
		}
	}
	return true
}

// Retain good fields from a mixed response. Recheck the assembled fields,
// since independently valid full summaries can disagree as a pair. A field
// that neither version has right is left out. Without any summary there is
// nothing worth publishing, and the result is nil.
func (p readingProof) retainVerified(previous, candidate map[string]string) map[string]string {
	mixed := maps.Clone(candidate)
	for _, fault := range p.faults(mixed) {
		older := previous[fault.field]
		if fault.gap && p.covered(older) > p.covered(mixed[fault.field]) ||
			!fault.gap && (!isFullSummaryKey(fault.field) || mixed[fault.field] == "") {
			mixed[fault.field] = older
		}
	}
	// A pair can disagree even if each field is individually supported.
	// Prefer a compatible single-field fallback before replacing both.
	if !p.supported(mixed) {
		for _, keys := range [][]string{{"summary_full_zh"}, {"summary_full_original"}, {"summary_full_zh", "summary_full_original"}} {
			trial := maps.Clone(mixed)
			for _, key := range keys {
				trial[key] = previous[key]
			}
			if p.supported(trial) || len(keys) == 2 {
				mixed = trial
				break
			}
		}
	}
	maps.DeleteFunc(mixed, func(_, body string) bool { return body == "" })
	if mixed["summary_original"]+mixed["summary_zh"]+mixed["summary_full_original"]+mixed["summary_full_zh"] == "" {
		return nil
	}
	// The two full summaries may now come from different versions.
	mixed, _ = p.settleQuotes(mixed)
	return mixed
}

// settle applies the quotation rules and records how many quotes were left out.
func (p readingProof) settle(assets map[string]string, stats *ReadingStats) map[string]string {
	settled, dropped := p.settleQuotes(assets)
	for _, key := range readingAssetKeys {
		if dropped[key] > 0 {
			stats.note(fmt.Sprintf("%s：略去 %d 則無法核對的引述", key, dropped[key]))
		}
	}
	return settled
}

// A faulty draft gets one repair. What still fails afterwards falls back to
// the previous version of that field, or is left out if there is none. A call
// that fails before anything was verified returns no assets, so the caller can
// repeat the whole step.
func (p readingProof) verify(complete CompleteFunc, messages []Message, assets, previous map[string]string, stats *ReadingStats) (map[string]string, error) {
	assets = p.settle(assets, stats)
	faults := p.faults(assets)
	if len(faults) == 0 {
		return assets, nil
	}
	fields, reasons := faultReasons(faults)
	stats.Flagged += len(fields)
	stats.note(reasons...)
	draft, err := json.Marshal(assets)
	if err != nil {
		return p.retainVerified(previous, assets), err
	}
	retry := append([]Message(nil), messages[:2]...)
	retry = append(retry, Message{Role: "assistant", Content: string(draft)}, Message{Role: "user", Content: repairRequest(fields, faults)})
	raw, err := complete(retry, true)
	if err != nil {
		stats.note("補修模型呼叫失敗")
		if previous == nil {
			return nil, err
		}
		return p.retainVerified(previous, assets), err
	}
	payload, _, err := readingObject(raw)
	if err != nil || payload == nil {
		stats.note("補修回覆格式無效")
		return p.retainVerified(previous, assets), fmt.Errorf("閱讀內容補修回覆格式無效。")
	}
	revised := maps.Clone(assets)
	for _, key := range fields {
		value, ok := NormalizeReadingAsset(key, payload[key], false)
		if ok {
			revised[key] = value
		}
	}
	revised = p.settle(revised, stats)
	faults = p.faults(revised)
	if len(faults) == 0 {
		stats.Repaired += len(fields)
		return revised, nil
	}
	_, reasons = faultReasons(faults)
	stats.note(reasons...)
	kept := p.retainVerified(previous, revised)
	for _, key := range fields {
		// Count only changed values which survived the final pair check.
		if kept[key] != "" && kept[key] == revised[key] && revised[key] != assets[key] {
			stats.Repaired++
		}
	}
	return kept, faultError(reasons)
}
