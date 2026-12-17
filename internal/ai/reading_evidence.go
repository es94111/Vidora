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
func (stats *ReadingStats) note(reason string) {
	if reason == "" || slices.Contains(stats.reasons, reason) {
		return
	}
	stats.reasons = append(stats.reasons, reason)
	stats.Reason = strings.Join(stats.reasons, "。")
}

var (
	timeCandidate = regexp.MustCompile(`(?i)\[\s*(?:[0-9]+|xx|hh|mm):[^\]\n]*\]?`)
	// Structured quotes from earlier versions render as "- 00:01：text".
	quoteTime    = regexp.MustCompile(`(?m)^[ \t]*(?:[-*+] +)?((?:[0-9]{1,3}:)?[0-9]{1,3}:[0-9]{2})(?:：|:[ \t]+)`)
	assetTime    = regexp.MustCompile(`\[(?:[0-9]{1,3}:)?[0-9]{1,3}:[0-9]{2}\]`)
	chapterStart = regexp.MustCompile("(?m)^\\[([0-9]{2,3}:[0-9]{2}:[0-9]{2})\\]")
	sourceQuote  = regexp.MustCompile("[“「\"]([^”」\"\\n]{12,600})[”」\"]")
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
	numbers             map[string]bool
	byName              map[string]string
	measurements        map[string]bool
	months              map[string]int
	original            string
	lastMonth, monthly  bool
	previous, recurring map[string]bool
	excerpts            string
}

// Keep the source, rather than chapter titles, translations or intermediate
// model summaries, as the authority for all six fields.
func indexReadingProof(rows []map[string]any, chapters string) readingProof {
	var original strings.Builder
	p := readingProof{byName: map[string]string{}, measurements: map[string]bool{}, months: map[string]int{}, numbers: map[string]bool{}, previous: map[string]bool{}, recurring: map[string]bool{}}
	type evidence struct {
		sec, endMS int
		source     string
		numeric    bool
	}
	var lines []evidence
	for _, row := range rows {
		start, _ := transcriptStart(row)
		end := max(start, intOf(row["end_ms"]))
		p.end = max(p.end, end/1000)
		source := strings.TrimSpace(textOf(row["source_text"]))
		if source == "" {
			continue
		}
		p.timed = p.timed || end > start
		original.WriteString(source)
		original.WriteByte(' ')
		month := monthIn(source)
		once, recurring := previousMonth.MatchString(source), monthlyPattern.MatchString(source)
		p.lastMonth = p.lastMonth || once
		p.monthly = p.monthly || recurring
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
	p.original = quoteKey(original.String())
	for _, m := range chapterStart.FindAllStringSubmatch(chapters, -1) {
		sec := clockSeconds(m[1])
		if sec < 0 || sec > p.end || len(p.chapters) > 0 && sec <= p.chapters[len(p.chapters)-1] {
			continue
		}
		p.chapters = append(p.chapters, sec)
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

// Headings, list ordinals and seek points are structure, not claims.
// A literal single-digit count in the prose is still a fact to check.
func readingProse(body string) string {
	body = quoteTime.ReplaceAllString(body, "")
	return listOrdinal.ReplaceAllString(assetTime.ReplaceAllString(body, ""), "")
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
func (p readingProof) chapterIssue(body string) string {
	required := p.chapters
	if !p.timed && len(required) < 2 {
		return ""
	}
	next := 0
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
			sec := clockSeconds(strings.Trim(stamps[0], "[]"))
			if len(required) == 0 {
				return ""
			}
			if next < len(required) && sec == required[next] {
				next++
			}
		}
	}
	if len(required) == 0 {
		return "完整總結缺少時間碼"
	}
	if next != len(required) {
		return "章節起點覆蓋不完整"
	}
	return ""
}

// Surround words with delimiters so "go" cannot match the end of "ago".
// Keep individual CJK characters searchable without requiring whitespace.
func quoteKey(text string) string {
	var key strings.Builder
	inWord := false
	for _, r := range text {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			inWord = false
			continue
		}
		cjk := unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana)
		if !inWord || cjk {
			key.WriteByte(' ')
		}
		key.WriteRune(unicode.ToLower(r))
		inWord = !cjk
	}
	if key.Len() > 0 {
		key.WriteByte(' ')
	}
	return key.String()
}

func (p readingProof) unsupportedQuote(text string) bool {
	quote := quoteKey(text)
	return quote != "" && quote != quoteKey(missingQuoteEN) && !strings.Contains(p.original, quote)
}

func (p readingProof) fieldIssue(key, body string) string {
	if strings.TrimSpace(body) == "" {
		return "六欄不完整"
	}
	for _, mark := range timeCandidate.FindAllString(body, -1) {
		if !assetTime.MatchString(mark) {
			return "時間碼格式無效"
		}
		if sec := clockSeconds(strings.Trim(mark, "[]")); sec < 0 || sec > p.end {
			return "時間碼超出逐字稿"
		}
	}
	for _, match := range quoteTime.FindAllStringSubmatch(body, -1) {
		if sec := clockSeconds(match[1]); sec < 0 || sec > p.end {
			return "引述時間碼超出逐字稿"
		}
	}
	text := readingProse(body)
	if p.lastMonth && !p.monthly && monthlyPattern.MatchString(text) {
		return "把單次成果改成每月常態"
	}
	counts := normalizeReadingCounts(text)
	nums := p.readingFigures(text, counts)
	if len(nums) > 0 && p.changedNamedFigure(counts) {
		return "數字與原文對象不符"
	}
	for _, v := range measurementKeys(counts) {
		if !p.measurements[v] {
			return "計量單位沒有原文依據"
		}
	}
	for n := range nums {
		if !p.numbers[n] {
			return "重要數字或單位沒有原文依據"
		}
	}
	if key == "summary_full_original" {
		// Structured quotes are rendered as a list, often without quote marks.
		for _, section := range scanSummaryHeadings(text) {
			if section.section == "quotes" {
				for _, line := range strings.Split(text[section.start:section.end], "\n") {
					if p.unsupportedQuote(line) {
						return "原文引述無法核對"
					}
				}
			}
		}
		for _, q := range sourceQuote.FindAllStringSubmatch(text, -1) {
			if utf8.RuneCountInString(speechKey(q[1])) >= 12 && p.unsupportedQuote(q[1]) {
				return "原文引述無法核對"
			}
		}
	}
	if len(p.months) > 0 || p.monthly && p.lastMonth {
		for _, clause := range strings.FieldsFunc(counts, func(r rune) bool { return strings.ContainsRune("\n。；!?！？;", r) }) {
			figures := quantities(clause)
			if m := monthIn(clause); m != 0 && len(calendarMonth.FindAllString(clause, 2)) == 1 {
				for n := range figures {
					if p.months[n] > 0 && m != p.months[n] {
						return "重要數字的月份不符"
					}
				}
			}
			if monthlyPattern.MatchString(clause) && !previousMonth.MatchString(clause) {
				for n := range figures {
					if p.previous[n] && !p.recurring[n] {
						return "數字的時間範圍有誤"
					}
				}
			}
		}
	}

	if isFullSummaryKey(key) {
		return p.chapterIssue(body)
	}
	return ""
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
	oneBeforeWord      = regexp.MustCompile(`(?i)\b(one)\b[ \t]+[a-z]+\b`)
	countWord          = regexp.MustCompile(`(?i)\b(zero|one|two|three|four|five|six|seven|eight|nine)\b[ \t]+(?:[a-z]{2,}s|people|children|men|women|feet|percent|hour|minute|second|millisecond|kilogram|litre|liter|kilometre|kilometer|metre|meter|kg|km|ms)\b`)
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

func (p readingProof) readingFigures(text, counts string) map[string]int {
	numbers := quantities(counts)
	// 一個 often translates an indefinite article. Keep explicit digits and
	// measured values strict even if the source never said the word "one".
	if numbers["1"] > 0 && !p.numbers["1"] && strings.Contains(text, "一個") {
		numbers = quantities(normalizeReadingCounts(strings.ReplaceAll(text, "一個", "個")))
	}
	return numbers
}

func (p readingProof) summaryFigures(body string) map[string]bool {
	values := map[string]bool{}
	text := readingProse(body)
	for n := range p.readingFigures(text, normalizeReadingCounts(text)) {
		values[n] = true
	}
	return values
}

// Field failures take priority over the pair check so an invalid field
// cannot cause its already validated partner to be overwritten.
func (p readingProof) issues(assets map[string]string) ([]string, string) {
	var fields []string
	var first string
	var invalidFull bool
	for _, key := range readingAssetKeys {
		if reason := p.fieldIssue(key, assets[key]); reason != "" {
			if first == "" {
				first = reason
			}
			fields = append(fields, key)
			invalidFull = invalidFull || isFullSummaryKey(key)
		}
	}
	if !invalidFull {
		if !maps.Equal(p.summaryFigures(assets["summary_full_original"]), p.summaryFigures(assets["summary_full_zh"])) {
			fields = append(fields, "summary_full_original", "summary_full_zh")
			if first == "" {
				first = "雙語重要數字不一致"
			}
		}
	}
	return fields, first
}

// Retain good fields from a mixed response. Recheck the assembled six
// fields, since independently valid full summaries can disagree as a pair.
func (p readingProof) retainVerified(previous, candidate map[string]string) map[string]string {
	mixed := maps.Clone(candidate)
	fields, _ := p.issues(mixed)
	for _, key := range fields {
		if !isFullSummaryKey(key) {
			mixed[key] = previous[key]
		}
	}
	// A pair can disagree even if each field is individually supported.
	// Prefer a compatible single-field fallback before restoring both.
	if _, reason := p.issues(mixed); reason == "" {
		return mixed
	}
	for _, key := range []string{"summary_full_zh", "summary_full_original"} {
		mixed[key] = previous[key]
		if _, reason := p.issues(mixed); reason == "" {
			return mixed
		}
		mixed[key] = candidate[key]
	}
	mixed["summary_full_zh"] = previous["summary_full_zh"]
	mixed["summary_full_original"] = previous["summary_full_original"]
	return mixed
}

// A faulty draft gets one repair. On failure the caller may retain the
// verified subset, but only if it has a complete earlier version to use.
func (p readingProof) verify(complete CompleteFunc, messages []Message, assets, previous map[string]string, stats *ReadingStats) (map[string]string, error) {
	fields, reason := p.issues(assets)
	if reason == "" {
		return assets, nil
	}
	stats.Flagged += len(fields)
	stats.note(reason)
	fallback := func(candidate map[string]string) map[string]string {
		if previous == nil {
			return nil
		}
		return p.retainVerified(previous, candidate)
	}
	draft, err := json.Marshal(assets)
	if err != nil {
		return fallback(assets), err
	}
	retry := append([]Message(nil), messages[:2]...)
	retry = append(retry, Message{Role: "assistant", Content: string(draft)}, Message{Role: "user", Content: "核對未通過，原因為「" + reason + "」。逐項回查原文，只回傳待修欄位的 JSON 物件。待修欄位為 " + strings.Join(fields, ", ") + "。"})
	raw, err := complete(retry, true)
	if err != nil {
		stats.note("補修模型呼叫失敗")
		return fallback(assets), err
	}
	payload, _, err := readingObject(raw)
	if err != nil || payload == nil {
		stats.note("補修回覆格式無效")
		return fallback(assets), fmt.Errorf("閱讀內容補修回覆格式無效。")
	}
	revised := maps.Clone(assets)
	for _, key := range fields {
		value, ok := NormalizeReadingAsset(key, payload[key], false)
		if ok {
			revised[key] = value
		}
	}
	_, reason = p.issues(revised)
	if reason == "" {
		stats.Repaired += len(fields)
		return revised, nil
	}
	stats.note(reason)
	kept := fallback(revised)
	for _, key := range fields {
		// Count only changed values which survived the final pair check.
		if kept != nil && kept[key] == revised[key] && revised[key] != assets[key] {
			stats.Repaired++
		}
	}
	return kept, fmt.Errorf("閱讀內容未通過原文核對（%s）。", reason)
}
