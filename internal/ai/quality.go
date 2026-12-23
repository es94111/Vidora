package ai

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const QualityPromptVersion = "bilingual-v3"

// The reading evidence compares numeric literals. Translations are compared by
// value in numbers.go. Keep percentages distinct from absolute quantities.
var (
	quantityPattern   = regexp.MustCompile("(?i)[−-]?[0-9]+(?:[,，][0-9]{3})*(?:\\.[0-9]+)?(?:[ \\t]*(?:[%％]|percent\\b|million\\b|thousand\\b|billion\\b|[千萬万億亿]))?")
	monthlyPattern    = regexp.MustCompile("(?i)\\b(?:each month|every month|per month|monthly|a month)\\b|每(?:個|个)?月|逐月|月均")
	previousMonth     = regexp.MustCompile("(?i)\\b(?:last|previous) month\\b|上(?:個|个)?月|前一個月")
	quantityCleanup   = strings.NewReplacer(",", "", "，", "", "−", "-", "％", "%", "percent", "%", " ", "", "\t", "")
	identifierPattern = regexp.MustCompile("[A-Za-z][A-Za-z0-9_]*")
)

func quantityKey(raw string) string {
	s := quantityCleanup.Replace(strings.ToLower(raw))
	for suffix, power := range map[string]int{"千": 3, "萬": 4, "万": 4, "億": 8, "亿": 8, "million": 6, "thousand": 3, "billion": 9} {
		if strings.HasSuffix(s, suffix) {
			whole, dec, _ := strings.Cut(strings.TrimSuffix(s, suffix), ".")
			if len(dec) <= power {
				s = whole + dec + strings.Repeat("0", power-len(dec))
			}
			break
		}
	}
	suffix := ""
	if strings.HasSuffix(s, "%") {
		s = strings.TrimSuffix(s, "%")
		suffix = "%"
	}
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		s = strconv.FormatInt(n, 10)
	}
	return s + suffix
}

// Treat "October", "十月" and "10 月" as the same calendar
// anchor. A duration such as "10 個月" remains a quantity.
var calendarMonth = regexp.MustCompile("(?i)\\b(?:January|February|March|April|May|June|July|August|September|October|November|December)\\b|(?:1[012]|0?[1-9]|十一|十二|[一二三四五六七八九十]) *月")
var monthNames = []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december"}
var chineseMonths = []string{"一", "二", "三", "四", "五", "六", "七", "八", "九", "十", "十一", "十二"}

func monthIn(text string) int {
	raw := calendarMonth.FindString(text)
	if raw == "" {
		return 0
	}
	for i, name := range monthNames {
		if strings.EqualFold(raw, name) || raw == chineseMonths[i]+"月" {
			// Lowercase "may" and "march" are usually a modal and a verb.
			if raw == "may" || raw == "march" {
				return 0
			}
			return i + 1
		}
	}
	month, _ := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(raw, "月")))
	return month
}

func quantities(text string) map[string]int {
	// In 千克, 千 is part of the unit, not a multiplier.
	text = strings.ReplaceAll(text, "千克", "公斤")
	if strings.Contains(text, "月") {
		text = calendarMonth.ReplaceAllString(text, " ")
	}
	m := map[string]int{}
	for _, v := range quantityPattern.FindAllString(text, -1) {
		m[quantityKey(v)]++
	}
	return m
}

// For common measurements compare the value and the unit as a pair.
// Do not guess conversions or interpret a bare number as a measured quantity.
var measuredValue = regexp.MustCompile(`(?i)([−-]?[0-9]+(?:[,，][0-9]{3})*(?:\.[0-9]+)?)[ \t]*(ms\b|secs?\b|mins?\b|hrs?\b|kg\b|kilograms?\b|公斤|千克|lit(?:er|re)s?\b|公升|升|hours?\b|小時|minutes?\b|分鐘|seconds?\b|秒|milliseconds?\b|毫秒|km\b|kilomet(?:er|re)s?\b|公里|公尺|met(?:er|re)s?\b)`)

func measurementKeys(text string) []string {
	var keys []string
	for _, m := range measuredValue.FindAllStringSubmatch(text, -1) {
		unit := strings.ToLower(m[2])
		switch unit {
		case "kg", "kilogram", "kilograms", "公斤", "千克":
			unit = "kg"
		case "litre", "litres", "liter", "liters", "公升", "升":
			unit = "L"
		case "hr", "hrs", "hour", "hours", "小時":
			unit = "h"
		case "min", "mins", "minute", "minutes", "分鐘":
			unit = "min"
		case "sec", "secs", "second", "seconds", "秒":
			unit = "s"
		case "millisecond", "milliseconds", "毫秒":
			unit = "ms"
		case "km", "kilometer", "kilometers", "kilometre", "kilometres", "公里":
			unit = "km"
		case "meter", "meters", "metre", "metres", "公尺":
			unit = "m"
		}
		keys = append(keys, quantityKey(m[1])+unit)
	}
	return keys
}

func changedFrequency(source, next string) bool {
	return previousMonth.MatchString(source) && !monthlyPattern.MatchString(source) && monthlyPattern.MatchString(next)
}

func isIdentifier(token string) bool {
	if len(token) < 4 {
		return false
	}
	// English plural acronyms (APIs, GPUs) normally lose the plural
	// marker in Chinese. They are not case-sensitive code identifiers.
	if base, plural := strings.CutSuffix(token, "s"); plural && strings.ToUpper(base) == base {
		return false
	}
	return strings.ContainsRune(token, '_') || (strings.ContainsAny(token, "abcdefghijklmnopqrstuvwxyz") && strings.ContainsAny(token[1:], "ABCDEFGHIJKLMNOPQRSTUVWXYZ"))
}

const (
	issueNegation       = "否定語意"
	issueMonth          = "月份變動"
	issueFrequency      = "時間範圍"
	issueIdentifier     = "識別字"
	issueIdentifierLost = "識別字缺漏"
)

// MeaningChanged tells an issue that shows a changed fact from a mere doubt,
// such as a number that is missing or a line that looks long.
func MeaningChanged(issue string) bool {
	switch issue {
	case issueNegation, issueMonth, issueFrequency, issueQuantity, issueMeasure, issueIdentifier:
		return true
	}
	return false
}

// TranslationIssue returns only a fixed reason suitable for job logs.
func TranslationIssue(source, prior, next string, glossary []GlossaryTerm) string {
	if possibleNegationChange(source, prior, next) {
		return issueNegation
	}
	if a, b := monthIn(source), monthIn(next); a != 0 && b != 0 && a != b {
		return issueMonth
	}
	if changedFrequency(source, next) {
		return issueFrequency
	}
	tokens := identifierPattern.FindAllString(source, -1)
	identifiers := map[string]bool{}
	onlyCode := len(tokens) > 0
	for _, id := range tokens {
		if isIdentifier(id) {
			identifiers[id] = true
		} else if id != "and" && id != "or" {
			onlyCode = false
		}
	}
	for _, term := range glossary {
		if term.Source != term.Target && term.Target != "" && strings.Contains(next, term.Target) {
			delete(identifiers, term.Source)
		}
	}
	issue := amountIssue(source, next)
	if name := identifierIssue(source, next, identifiers); issue == "" || MeaningChanged(name) && !MeaningChanged(issue) {
		issue = name
	}
	if issue != "" {
		return issue
	}
	if !strings.ContainsFunc(source, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		han := 0
		for _, r := range next {
			if unicode.Is(unicode.Han, r) {
				han++
			}
		}
		if onlyCode && len(identifiers) > 0 && han > 4 {
			return "程式清單多譯"
		}
		if len(tokens) > 0 && len(tokens) <= 6 && han >= 10 && han > len(tokens)*4 && han > len([]rune(source)) {
			return "短句疑似錯位"
		}
	}

	return ""
}

// modelName is a name with a version: GPT-4, H100. The number is the part that
// must not change.
var (
	modelName       = regexp.MustCompile(`\b([A-Z][A-Za-z]*)-?([0-9]+(?:\.[0-9]+)*)`)
	translatedModel = regexp.MustCompile(`([A-Za-z]+)[- ]?([0-9]+(?:\.[0-9]+)*)`)
	codeName        = regexp.MustCompile(`_|^[a-z]{2,}[A-Z]`)
)

// identifierIssue looks for names that were damaged on the way. A brand may
// have a Chinese name (McDonald's, 麥當勞), so only code has to be present.
func identifierIssue(source, next string, identifiers map[string]bool) string {
	versions := map[string][]string{}
	for _, m := range translatedModel.FindAllStringSubmatch(next, -1) {
		name := strings.ToLower(m[1])
		versions[name] = append(versions[name], m[2])
	}
	for _, m := range modelName.FindAllStringSubmatch(source, -1) {
		if found := versions[strings.ToLower(m[1])]; len(found) > 0 && !slices.Contains(found, m[2]) {
			return issueIdentifier
		}
	}
	actual := identifierPattern.FindAllString(next, -1)
	joined := strings.ToLower(strings.Join(strings.Fields(next), ""))
	lost := ""
	for id := range identifiers {
		code := codeName.MatchString(id)
		if slices.ContainsFunc(actual, func(token string) bool { return sameName(id, token, code) }) {
			continue
		}
		split := strings.Contains(joined, strings.ToLower(id))
		if split && code || !split && slices.ContainsFunc(actual, func(token string) bool {
			return oneEditApart(strings.ToLower(id), strings.ToLower(token))
		}) {
			return issueIdentifier
		}
		if code {
			lost = issueIdentifierLost
		}
	}
	return lost
}

// Chinese has no plural, so GenAIs and iPhones lose their s. Code never does.
func sameName(id, token string, code bool) bool {
	if code {
		return id == token
	}
	return strings.EqualFold(strings.TrimSuffix(id, "s"), strings.TrimSuffix(token, "s"))
}

func oneEditApart(a, b string) bool {
	for a != "" && b != "" && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for a != "" && b != "" && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return len(a) <= 1 && len(b) <= 1
}

func speechKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// VideoTerms picks repeated code identifiers once in transcript order.
// Custom spellings take precedence, including case variants.
func VideoTerms(rows []map[string]any, custom []GlossaryTerm) []GlossaryTerm {
	counts := map[string]int{}
	for _, term := range custom {
		counts[termKey(term.Source)] = -1
	}
	result := append([]GlossaryTerm(nil), custom...)
	for _, row := range rows {
		for _, token := range identifierPattern.FindAllString(textOf(row["source_text"]), -1) {
			if !isIdentifier(token) || len(token) > 80 {
				continue
			}
			k := termKey(token)
			if counts[k] < 0 {
				continue
			}
			counts[k]++
			if counts[k] == 2 {
				result = append(result, GlossaryTerm{Source: token, Target: token})
				if len(result)-len(custom) >= 24 {
					return result
				}
			}
		}
	}
	return result
}
