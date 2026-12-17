package ai

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type ReadingStats struct {
	Completed, Flagged, Repaired int
	Reason                       string
}

var (
	assetTime    = regexp.MustCompile("\\b(?:[0-9]{1,3}:)?[0-9]{1,3}:[0-9]{2}\\b")
	chapterStart = regexp.MustCompile("(?m)^\\[([0-9]{2,3}:[0-9]{2}:[0-9]{2})\\]")
	sourceQuote  = regexp.MustCompile("[“「\"]([^”」\"\\n]{12,600})[”」\"]")
	listOrdinal  = regexp.MustCompile("(?m)^[ \\t]*(?:#+[ \\t]*)?[0-9]{1,2}[.)、][ \\t]+")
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
	p := readingProof{months: map[string]int{}, numbers: map[string]bool{}, previous: map[string]bool{}, recurring: map[string]bool{}}
	type evidence struct {
		sec     int
		source  string
		numeric bool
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
		original.WriteString(speechKey(source))
		month := monthIn(source)
		once, recurring := previousMonth.MatchString(source), monthlyPattern.MatchString(source)
		p.lastMonth = p.lastMonth || once
		p.monthly = p.monthly || recurring
		nums := quantities(source)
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
		lines = append(lines, evidence{start / 1000, source, len(nums) > 0 || once || recurring})
	}
	p.original = original.String()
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
		for pos+1 < len(p.chapters) && line.sec >= p.chapters[pos+1] {
			pos++
		}
		if line.numeric || len(groups[pos]) == 0 {
			groups[pos] = append(groups[pos], line)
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

func importantFigure(k string) bool {
	return len(strings.TrimPrefix(k, "-")) >= 3 || strings.ContainsAny(k, ".%")
}

func (p readingProof) check(assets map[string]string) string {
	full := map[string]map[string]bool{}
	for _, key := range readingAssetKeys {
		body := assets[key]
		if strings.TrimSpace(body) == "" {
			return "六欄不完整"
		}
		times := map[int]bool{}
		for _, mark := range assetTime.FindAllString(body, -1) {
			sec := clockSeconds(mark)
			if sec < 0 || sec > p.end {
				return "時間碼超出逐字稿"
			}
			times[sec] = true
		}
		text := listOrdinal.ReplaceAllString(assetTime.ReplaceAllString(body, ""), "")
		if p.lastMonth && !p.monthly && monthlyPattern.MatchString(text) {
			return "把單次成果改成每月常態"
		}
		nums := quantities(text)
		for n := range nums {
			if importantFigure(n) && !p.numbers[n] {
				return "重要數字或單位沒有原文依據"
			}
		}
		if key == "summary_full_original" {
			for _, q := range sourceQuote.FindAllStringSubmatch(text, 32) {
				if quote := speechKey(q[1]); len([]rune(quote)) >= 12 && !strings.Contains(p.original, quote) {
					return "原文引述無法核對"
				}
			}
		}
		if len(p.months) > 0 || p.monthly && p.lastMonth {
			for _, clause := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("\n。；!?！？;", r) }) {
				if m := monthIn(clause); m != 0 && len(calendarMonth.FindAllString(clause, 2)) == 1 {
					for n := range quantities(clause) {
						if importantFigure(n) && p.months[n] > 0 && m != p.months[n] {
							return "重要數字的月份不符"
						}
					}
				}
				if monthlyPattern.MatchString(clause) && !previousMonth.MatchString(clause) {
					for n := range quantities(clause) {
						if p.previous[n] && !p.recurring[n] {
							return "數字的時間範圍有誤"
						}
					}
				}
			}
		}
		if isFullSummaryKey(key) {
			// Legacy text-only transcripts may lack a time axis. For timed
			// input, even a single chapter must provide a usable seek point.
			if p.timed && len(times) == 0 {
				return "完整總結缺少時間碼"
			}
			if p.timed || len(p.chapters) > 1 {
				for _, sec := range p.chapters {
					if !times[sec] {
						return "章節起點覆蓋不完整"
					}
				}
			}
			full[key] = map[string]bool{}
			for n := range nums {
				if importantFigure(n) {
					full[key][n] = true
				}
			}
		}
	}
	for _, values := range full {
		for n := range values {
			if !full["summary_full_original"][n] || !full["summary_full_zh"][n] {
				return "雙語重要數字不一致"
			}
		}
	}
	return ""
}

// A factual fault gets a single repair. Formatting and provider errors
// propagate to the caller, which retains the last verified draft.
func (p readingProof) verify(complete CompleteFunc, messages []Message, assets map[string]string, stats *ReadingStats) (map[string]string, error) {
	reason := p.check(assets)
	if reason == "" {
		return assets, nil
	}
	stats.Flagged++
	stats.Reason = reason
	draft, err := json.Marshal(assets)
	if err != nil {
		return nil, err
	}
	retry := append([]Message(nil), messages[:2]...)
	retry = append(retry, Message{Role: "assistant", Content: string(draft)}, Message{Role: "user", Content: "核對未通過，原因為「" + reason + "」。只修正有問題的欄位，逐項回查原文，沿用其他內容，回傳完整六欄 JSON。"})
	raw, err := complete(retry, true)
	if err != nil {
		return nil, err
	}
	payload, _, err := readReadingAssets(raw)
	if err != nil {
		return nil, err
	}
	revised, invalid := normalizeDraft(payload)
	if len(invalid) > 0 {
		return nil, readingAssetError(invalid[0], "局部補修後格式不完整")
	}
	if reason = p.check(revised); reason != "" {
		stats.Reason = reason
		return nil, fmt.Errorf("閱讀內容未通過原文核對（%s）。", reason)
	}
	stats.Repaired++
	return revised, nil
}
