package textlayout

import (
	"sort"
	"strings"
	"unicode"
)

// lockedRange is one no-break interval expressed as grapheme indexes.
type lockedRange struct {
	Start int
	End   int
	Label string
}

// NewLockedRange validates a no-break interval; it mirrors LockedRange's
// __post_init__ contract.
func NewLockedRange(start, end int, label string) (lockedRange, error) {
	if start < 0 || end <= start {
		return lockedRange{}, valueErrorf("locked range must satisfy 0 <= start < end")
	}
	return lockedRange{Start: start, End: end, Label: label}, nil
}

// protectedRange is a merged no-break interval with its labels.
type protectedRange struct {
	Start  int
	End    int
	Labels []string
}

// DefaultCJKPhrases are high-frequency CJK phrases a subtitle should not split.
var DefaultCJKPhrases = []string{
	"不能",
	"不要",
	"沒有",
	"没有",
	"無法",
	"不会",
	"不會",
	"如果",
	"因為",
	"因为",
	"所以",
	"不但",
	"而且",
	"自然語言處理",
	"資料庫交易",
	"台灣大學",
}

func runeSet(text string) map[rune]bool {
	set := make(map[rune]bool, len(text))
	for _, value := range text {
		set[value] = true
	}
	return set
}

// Character sets from the Traditional Chinese line-head/line-tail rules.
var (
	LineStartForbidden = runeSet("，。、．；：？！、）》」』】〕〉》〙〗〞’”’…‥・ーゝゞ々,.;:?!)]}%›»")
	LineEndForbidden   = runeSet("（［｛〔〈《「『【〘〖‘“([{‹«")
	SentenceEnd        = runeSet("。！？!?．…")
	ClauseEnd          = runeSet("，、；：,;:")
	DanglingEnd        = runeSet("的地得了著過過嗎吗呢吧啊哦就而和或與与但及在是能會会要應应可")
)

const (
	numberUnits       = "萬亿億千百十"
	currencyChars     = "$€£¥₤₩元NT$"
	trailingPunct     = ".,!?;:，。！？；：、)]}」』】"
	numberUnitSuffix  = "%％"
	numberUnitLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz°℃℉µμ"
	latinWordExtra    = "À-ÖØ-öø-ÿ"
)

func isWordRune(value rune) bool {
	return unicode.IsLetter(value) || unicode.IsNumber(value) || value == '_'
}

func isDigitRune(value rune) bool {
	return unicode.IsDigit(value)
}

func isCJKRune(value rune) bool {
	return (value >= 0x3400 && value <= 0x4DBF) ||
		(value >= 0x4E00 && value <= 0x9FFF) ||
		(value >= 0xF900 && value <= 0xFAFF) ||
		(value >= 0x3040 && value <= 0x30FF) ||
		(value >= 0xAC00 && value <= 0xD7A3) ||
		EastAsianWide(value)
}

func isCJKCluster(cluster string) bool {
	if cluster == "" {
		return false
	}
	return isCJKRune(baseRune(cluster, true))
}

func isLatinOrDigit(cluster string) bool {
	base := baseRune(cluster, true)
	if base == 0 {
		return false
	}
	alpha := unicode.IsLetter(base) || unicode.IsNumber(base) || (base >= 'A' && base <= 'z')
	return alpha && !isCJKCluster(cluster)
}

// TrimDisplay hides the layout whitespace a rendered line does not show.
func TrimDisplay(value string) string {
	return strings.TrimFunc(value, func(value rune) bool {
		return value == ' ' || value == '\t' || value == 0xA0
	})
}

func displaySlice(clusters []string, start, end int) string {
	if start >= end {
		return ""
	}
	return TrimDisplay(strings.Join(clusters[start:end], ""))
}

func firstNonSpace(clusters []string, start, end int) (string, bool) {
	for index := start; index < end; index++ {
		if !SpaceFree(clusters[index]) {
			return clusters[index], true
		}
	}
	return "", false
}

func lastNonSpace(clusters []string, start, end int) (string, bool) {
	for index := end - 1; index >= start; index-- {
		if !SpaceFree(clusters[index]) {
			return clusters[index], true
		}
	}
	return "", false
}

func insideRange(boundary int, ranges []protectedRange) bool {
	for _, item := range ranges {
		if item.Start < boundary && boundary < item.End {
			return true
		}
	}
	return false
}

func lineBreakAllowed(clusters []string, boundary int, protected []protectedRange, start, end int) bool {
	if boundary <= start || boundary >= end || insideRange(boundary, protected) {
		return false
	}
	left, leftOK := lastNonSpace(clusters, start, boundary)
	right, rightOK := firstNonSpace(clusters, boundary, end)
	if !leftOK || !rightOK {
		return leftOK && SpaceFree(clusters[boundary-1])
	}
	leftChar := baseRune(left, false)
	rightChar := baseRune(right, true)
	if LineStartForbidden[rightChar] || LineEndForbidden[leftChar] {
		return false
	}
	if SpaceFree(clusters[boundary-1]) {
		return true
	}
	if SpaceFree(clusters[boundary]) {
		return false
	}
	if isLatinOrDigit(left) && isLatinOrDigit(right) {
		return false
	}
	leftFrom := boundary - 3
	if leftFrom < start {
		leftFrom = start
	}
	rightTo := boundary + 3
	if rightTo > end {
		rightTo = end
	}
	leftText := strings.Join(clusters[leftFrom:boundary], "")
	rightText := strings.Join(clusters[boundary:rightTo], "")
	for _, phrase := range DefaultCJKPhrases {
		if strings.HasSuffix(leftText, phrase) && rightText != "" {
			return false
		}
	}
	if DanglingEnd[leftChar] && isCJKCluster(right) {
		return false
	}
	return true
}

func breakQuality(clusters []string, boundary, start, end int) float64 {
	left, leftOK := lastNonSpace(clusters, start, boundary)
	right, rightOK := firstNonSpace(clusters, boundary, end)
	if !leftOK || !rightOK {
		return 0.0
	}
	leftChar := baseRune(left, false)
	rightChar := baseRune(right, true)
	score := 100.0
	if SentenceEnd[leftChar] {
		score += 900.0
	} else if ClauseEnd[leftChar] {
		score += 520.0
	}
	if SpaceFree(clusters[boundary-1]) {
		score += 300.0
	}
	if isCJKCluster(left) != isCJKCluster(right) {
		score += 80.0
	}
	if DanglingEnd[leftChar] {
		score -= 450.0
	}
	if LineStartForbidden[rightChar] || LineEndForbidden[leftChar] {
		score -= 1000.0
	}
	return score
}

func linePenalty(clusters []string, start, end int) float64 {
	penalty := 0.0
	visible := make([]string, 0, end-start)
	for index := start; index < end; index++ {
		cluster := clusters[index]
		if SpaceFree(cluster) || IsFormatTag(cluster) {
			continue
		}
		visible = append(visible, cluster)
	}
	if len(visible) == 1 && !SentenceEnd[baseRune(visible[0], true)] {
		penalty += 250.0
	}
	if len(visible) > 0 && DanglingEnd[baseRune(visible[len(visible)-1], false)] {
		penalty += 220.0
	}
	return penalty
}

// clusterSpans pairs every cluster with its code-point range.
type clusterSpan struct {
	Cluster string
	Start   int
	End     int
}

func clusterSpans(text string, protectFormatTags bool) []clusterSpan {
	clusters := GraphemeClusters(text, protectFormatTags)
	spans := make([]clusterSpan, 0, len(clusters))
	position := 0
	for _, cluster := range clusters {
		end := position + len([]rune(cluster))
		spans = append(spans, clusterSpan{Cluster: cluster, Start: position, End: end})
		position = end
	}
	return spans
}

func codepointToClusterIndex(spans []clusterSpan, offset int, right bool) int {
	if offset <= 0 || len(spans) == 0 {
		return 0
	}
	if right {
		for index, item := range spans {
			if offset <= item.End {
				return index + 1
			}
		}
		return len(spans)
	}
	for index, item := range spans {
		if offset < item.End {
			return index
		}
		if offset == item.Start {
			return index
		}
	}
	return len(spans)
}

func matchToRange(spans []clusterSpan, start, end int) (int, int, bool) {
	if end <= start || len(spans) == 0 {
		return 0, 0, false
	}
	left := codepointToClusterIndex(spans, start, false)
	right := codepointToClusterIndex(spans, end, true)
	if right <= left {
		right = left + 1
		if right > len(spans) {
			right = len(spans)
		}
	}
	return left, right, true
}

func findLiteralRanges(text string, terms []string, spans []clusterSpan) [][3]any {
	found := make([][3]any, 0, len(terms))
	for _, term := range terms {
		runes := []rune(text)
		needle := []rune(term)
		if len(needle) == 0 {
			continue
		}
		for start := 0; start+len(needle) <= len(runes); {
			if !runesEqual(runes[start:start+len(needle)], needle) {
				start++
				continue
			}
			if left, right, ok := matchToRange(spans, start, start+len(needle)); ok {
				found = append(found, [3]any{left, right, term})
			}
			start += len(needle)
			if len(needle) == 0 {
				start++
			}
		}
	}
	return found
}

func runesEqual(left, right []rune) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func findRegexRanges(text string, matches [][2]int, spans []clusterSpan) [][3]any {
	result := make([][3]any, 0, len(matches))
	runes := []rune(text)
	for _, match := range matches {
		cleaned := stripTrailingPunct(string(runes[match[0]:match[1]]))
		if cleaned == "" {
			continue
		}
		end := match[0] + len([]rune(cleaned))
		if left, right, ok := matchToRange(spans, match[0], end); ok {
			result = append(result, [3]any{left, right, cleaned})
		}
	}
	return result
}

func stripTrailingPunct(value string) string {
	runes := []rune(value)
	for len(runes) > 0 && strings.ContainsRune(trailingPunct, runes[len(runes)-1]) {
		runes = runes[:len(runes)-1]
	}
	return string(runes)
}

// --------------------------------------------------------------- scanners

func scanRunes(text []rune, from int, accept func(rune) bool) int {
	position := from
	for position < len(text) && accept(text[position]) {
		position++
	}
	return position
}

func scanMatches(text []rune, next func(text []rune, from int) (int, int, bool)) [][2]int {
	matches := make([][2]int, 0, 8)
	position := 0
	for position <= len(text) {
		start, end, ok := next(text, position)
		if !ok {
			break
		}
		matches = append(matches, [2]int{start, end})
		if end > position {
			position = end
		} else {
			position++
		}
	}
	return matches
}

func guardEnd(text []rune, minEnd, runEnd int) int {
	for candidate := runEnd; candidate >= minEnd; candidate-- {
		if candidate >= len(text) || !isWordRune(text[candidate]) {
			return candidate
		}
	}
	return -1
}

// urlAt returns the end of a URL starting at index, or -1.
func urlAt(text []rune, index int) int {
	prefixes := []string{"https://", "http://", "ftp://", "www."}
	body := -1
	for _, prefix := range prefixes {
		length := len(prefix)
		if index+length > len(text) {
			continue
		}
		if strings.EqualFold(string(text[index:index+length]), prefix) {
			body = index + length
			break
		}
	}
	if body < 0 {
		return -1
	}
	position := body
	for position < len(text) && !urlExcluded(text[position]) {
		position++
	}
	if position == body {
		return -1
	}
	return position
}

func urlExcluded(value rune) bool {
	switch value {
	case '<', '>', '[', ']', '{', '}', '「', '」', '『', '』', '，', '。', '！', '？', '；', '：', '、':
		return true
	}
	return IsSpace(value)
}

func nextURL(text []rune, from int) (int, int, bool) {
	for index := from; index < len(text); index++ {
		end := urlAt(text, index)
		if end < 0 {
			continue
		}
		if index > 0 && (isWordRune(text[index-1]) || text[index-1] == '@') {
			continue
		}
		return index, end, true
	}
	return 0, 0, false
}

func isEmailLocal(value rune) bool {
	return isWordRune(value) || value == '.' || value == '+' || value == '-'
}

func isDomainChar(value rune) bool {
	return isWordRune(value) || value == '-'
}

func emailAt(text []rune, index int) int {
	if !isEmailLocal(text[index]) {
		return -1
	}
	if index > 0 && isEmailLocal(text[index-1]) {
		return -1
	}
	runEnd := scanRunes(text, index, isEmailLocal)
	if runEnd >= len(text) || text[runEnd] != '@' {
		return -1
	}
	position := runEnd + 1
	domainEnd := scanRunes(text, position, isDomainChar)
	if domainEnd == position {
		return -1
	}
	parts := 0
	position = domainEnd
	for position < len(text) && text[position] == '.' &&
		position+1 < len(text) && isDomainChar(text[position+1]) {
		position = scanRunes(text, position+1, isDomainChar)
		parts++
	}
	if parts == 0 {
		return -1
	}
	if position < len(text) && (isDomainChar(text[position]) || text[position] == '.') {
		return -1
	}
	return position
}

func nextEmail(text []rune, from int) (int, int, bool) {
	for index := from; index < len(text); index++ {
		if end := emailAt(text, index); end >= 0 {
			return index, end, true
		}
	}
	return 0, 0, false
}

// numberUnitAt returns the end of a number/unit match starting at index, or -1.
func numberUnitAt(text []rune, index int) int {
	if index > 0 && isWordRune(text[index-1]) {
		return -1
	}
	for currency := 2; currency >= 0; currency-- {
		if index+currency > len(text) {
			continue
		}
		ok := true
		for offset := 0; offset < currency; offset++ {
			if !strings.ContainsRune(currencyChars, text[index+offset]) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		position := index + currency
		for position < len(text) && IsSpace(text[position]) {
			position++
		}
		if end := numberRest(text, position); end >= 0 {
			return end
		}
	}
	return numberRest(text, index)
}

func numberRest(text []rune, position int) int {
	candidates := make([]int, 0, 8)
	digits := scanRunes(text, position, isDigitRune)
	if digits == position {
		return -1
	}
	// Alternative 1: \d{1,3}(?:,\d{3})+
	for width := 3; width >= 1; width-- {
		start := position + width
		if start > digits {
			continue
		}
		groups := 0
		cursor := start
		for cursor < len(text) && text[cursor] == ',' && cursor+3 < len(text) &&
			isDigitRune(text[cursor+1]) && isDigitRune(text[cursor+2]) && isDigitRune(text[cursor+3]) {
			cursor += 4
			groups++
		}
		for count := groups; count >= 1; count-- {
			candidates = append(candidates, start+count*4)
		}
	}
	// Alternative 2: \d+
	candidates = append(candidates, digits)
	for _, candidate := range candidates {
		if end := numberTail(text, candidate); end >= 0 {
			return end
		}
	}
	return -1
}

func numberTail(text []rune, position int) int {
	ends := []int{position}
	if position+1 < len(text) && text[position] == '.' && isDigitRune(text[position+1]) {
		ends = []int{scanRunes(text, position+1, isDigitRune), position}
	}
	for _, base := range ends {
		for _, unitEnd := range unitEnds(text, base) {
			if unitEnd >= len(text) || !isWordRune(text[unitEnd]) {
				return unitEnd
			}
		}
	}
	return -1
}

func unitEnds(text []rune, position int) []int {
	ends := make([]int, 0, 4)
	cursor := position
	for cursor < len(text) && IsSpace(text[cursor]) {
		cursor++
	}
	if cursor >= len(text) && cursor == position {
		return []int{position}
	}
	if cursor < len(text) {
		switch {
		case text[cursor] == '%':
			ends = append(ends, cursor+1)
		case text[cursor] == '％':
			ends = append(ends, cursor+1)
		case strings.ContainsRune(numberUnitLetters, text[cursor]):
			runEnd := scanRunes(text, cursor, func(value rune) bool {
				return strings.ContainsRune(numberUnitLetters, value)
			})
			if runEnd+1 < len(text) && text[runEnd] == '/' && isASCIILetter(text[runEnd+1]) {
				ends = append(ends, scanRunes(text, runEnd+1, isASCIILetter))
			}
			ends = append(ends, runEnd)
		case strings.ContainsRune(numberUnits, text[cursor]):
			ends = append(ends, cursor+1)
		}
	}
	ends = append(ends, position)
	return ends
}

func isASCIILetter(value rune) bool {
	return (value >= 'A' && value <= 'Z') || (value >= 'a' && value <= 'z')
}

func versionAt(text []rune, index int) int {
	starts := make([]int, 0, 2)
	if index < len(text) && text[index] == 'v' {
		starts = append(starts, index+1)
	}
	starts = append(starts, index)
	for _, start := range starts {
		if start >= len(text) || !isDigitRune(text[start]) {
			continue
		}
		digitsEnd := scanRunes(text, start, isDigitRune)
		groupEnds := make([]int, 0, 4)
		position := digitsEnd
		for position+1 < len(text) && text[position] == '.' && isDigitRune(text[position+1]) {
			position = scanRunes(text, position+1, isDigitRune)
			groupEnds = append(groupEnds, position)
		}
		for count := len(groupEnds); count >= 1; count-- {
			base := groupEnds[count-1]
			// Optional build suffix: [-+][0-9A-Za-z.-]+
			if base+1 < len(text) && (text[base] == '-' || text[base] == '+') &&
				isVersionSuffix(text[base+1]) {
				runEnd := scanRunes(text, base+1, isVersionSuffix)
				if end := guardEnd(text, base+2, runEnd); end >= 0 {
					return end
				}
			}
			if base >= len(text) || !isWordRune(text[base]) {
				return base
			}
		}
	}
	return -1
}

func isVersionSuffix(value rune) bool {
	return isASCIILetter(value) || isDigitRune(value) || value == '.' || value == '-'
}

func nextVersion(text []rune, from int) (int, int, bool) {
	for index := from; index < len(text); index++ {
		if index > 0 && isWordRune(text[index-1]) {
			continue
		}
		if end := versionAt(text, index); end >= 0 {
			return index, end, true
		}
	}
	return 0, 0, false
}

func isIdentStart(value rune) bool {
	return (value >= 'A' && value <= 'Z') || (value >= 'a' && value <= 'z') || value == '_'
}

func isIdentChar(value rune) bool {
	return isIdentStart(value) || (value >= '0' && value <= '9')
}

func isIdentSeparator(value rune) bool {
	return value == '/' || value == '\\' || value == ':'
}

func isIdentTail(value rune) bool {
	return isIdentChar(value) || value == '.' || value == '-'
}

func identAt(text []rune, index int) int {
	// [A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)+
	if isIdentStart(text[index]) {
		runEnd := scanRunes(text, index, isIdentChar)
		groupEnds := make([]int, 0, 4)
		position := runEnd
		for position+1 < len(text) && text[position] == '.' && isIdentStart(text[position+1]) {
			position = scanRunes(text, position+1, isIdentChar)
			groupEnds = append(groupEnds, position)
		}
		if len(groupEnds) > 0 {
			base := groupEnds[len(groupEnds)-1]
			if base >= len(text) || !isWordRune(text[base]) {
				return base
			}
			if len(groupEnds) == 1 {
				return runEnd
			}
			return base - 1
		}
	}
	// [A-Za-z0-9_]+(?:[/\\:][A-Za-z0-9_.-]+)+
	if isIdentChar(text[index]) {
		runEnd := scanRunes(text, index, isIdentChar)
		type group struct {
			start int
			end   int
		}
		groups := make([]group, 0, 4)
		position := runEnd
		for position+1 < len(text) && isIdentSeparator(text[position]) &&
			isIdentTail(text[position+1]) {
			end := scanRunes(text, position+1, isIdentTail)
			groups = append(groups, group{start: position + 1, end: end})
			position = end
		}
		if len(groups) > 0 {
			last := groups[len(groups)-1]
			if end := guardEnd(text, last.start+1, last.end); end >= 0 {
				return end
			}
			if len(groups) == 1 {
				return runEnd
			}
			return last.start - 1
		}
	}
	// [A-Za-z_][A-Za-z0-9_]*_[A-Za-z0-9_]*
	if isIdentStart(text[index]) {
		runEnd := scanRunes(text, index, isIdentChar)
		found := -1
		for position := runEnd - 1; position > index; position-- {
			if text[position] == '_' {
				found = position
				break
			}
		}
		if found >= 0 && (runEnd >= len(text) || !isWordRune(text[runEnd])) {
			return runEnd
		}
	}
	return -1
}

func nextIdent(text []rune, from int) (int, int, bool) {
	for index := from; index < len(text); index++ {
		if index > 0 && isWordRune(text[index-1]) {
			continue
		}
		if !isIdentChar(text[index]) {
			continue
		}
		if end := identAt(text, index); end >= 0 {
			return index, end, true
		}
	}
	return 0, 0, false
}

func isLatinWordChar(value rune) bool {
	if (value >= 'A' && value <= 'Z') || (value >= 'a' && value <= 'z') {
		return true
	}
	return (value >= 0xC0 && value <= 0xD6) || (value >= 0xD8 && value <= 0xF6) ||
		(value >= 0xF8 && value <= 0xFF)
}

func latinWordAt(text []rune, index int) int {
	if !isLatinWordChar(text[index]) {
		return -1
	}
	ends := []int{scanRunes(text, index, isLatinWordChar)}
	position := ends[0]
	for position+1 < len(text) && (text[position] == '\'' || text[position] == '’') &&
		isLatinWordChar(text[position+1]) {
		position = scanRunes(text, position+1, isLatinWordChar)
		ends = append(ends, position)
	}
	for position+1 < len(text) && text[position] == '-' && isLatinWordChar(text[position+1]) {
		position = scanRunes(text, position+1, isLatinWordChar)
		ends = append(ends, position)
	}
	for offset := len(ends) - 1; offset >= 0; offset-- {
		candidate := ends[offset]
		if candidate >= len(text) || !isWordRune(text[candidate]) {
			return candidate
		}
	}
	return -1
}

func nextLatinWord(text []rune, from int) (int, int, bool) {
	for index := from; index < len(text); index++ {
		if index > 0 && isWordRune(text[index-1]) {
			continue
		}
		if end := latinWordAt(text, index); end >= 0 {
			return index, end, true
		}
	}
	return 0, 0, false
}

// ------------------------------------------------------- range coercion

// LockedRangesFromAny coerces caller-supplied locked ranges into validated
// (start, end, label) triples clamped to length.
func LockedRangesFromAny(value any, length int) ([]lockedRange, error) {
	result := make([]lockedRange, 0, 4)
	var items []any
	switch typed := value.(type) {
	case nil:
		items = nil
	case lockedRange:
		items = []any{typed}
	case map[string]any:
		items = []any{typed}
	case []any:
		scalar := len(typed) == 2 || len(typed) == 3
		for _, item := range typed {
			switch item.(type) {
			case lockedRange, map[string]any, []any:
				scalar = false
			}
		}
		if scalar {
			items = []any{typed}
		} else {
			items = typed
		}
	default:
		return nil, typeErrorf("locked ranges must be (start, end) pairs or LockedRange values")
	}
	for _, item := range items {
		var start, end int
		label := ""
		switch typed := item.(type) {
		case lockedRange:
			start, end, label = typed.Start, typed.End, typed.Label
		case map[string]any:
			start = firstInt(typed, "start", "from")
			end = firstInt(typed, "end", "to")
			label = firstText(typed, "label", "term")
		case []any:
			if len(typed) < 2 {
				return nil, typeErrorf("locked ranges must be (start, end) pairs or LockedRange values")
			}
			startValue, startOK := toInt(typed[0])
			endValue, endOK := toInt(typed[1])
			if !startOK || !endOK {
				return nil, typeErrorf("locked range indexes must be integers")
			}
			start, end = startValue, endValue
			if len(typed) > 2 {
				label = itemText(typed[2])
			}
		default:
			return nil, typeErrorf("locked ranges must be (start, end) pairs or LockedRange values")
		}
		if start < 0 || end <= start {
			return nil, valueErrorf("locked range must satisfy 0 <= start < end")
		}
		clampedStart := clamp(start, 0, length)
		clampedEnd := clamp(end, 0, length)
		result = append(result, lockedRange{Start: clampedStart, End: clampedEnd, Label: label})
	}
	filtered := result[:0]
	for _, item := range result {
		if item.End > item.Start {
			filtered = append(filtered, item)
		}
	}
	return filtered, nil
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func firstInt(values map[string]any, keys ...string) int {
	for _, key := range keys {
		if item, found := values[key]; found && item != nil {
			if number, ok := toInt(item); ok {
				return number
			}
			return 0
		}
	}
	return 0
}

func firstText(values map[string]any, keys ...string) string {
	for _, key := range keys {
		if item, found := values[key]; found && item != nil {
			text := itemText(item)
			if text != "None" {
				return text
			}
		}
	}
	return ""
}

// NormaliseTerms merges term groups into the canonical search order.
func NormaliseTerms(groups ...[]string) []string {
	seen := map[string]bool{}
	values := make([]string, 0, 16)
	for _, group := range groups {
		for _, value := range group {
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			values = append(values, value)
		}
	}
	sort.Slice(values, func(left, right int) bool {
		if len([]rune(values[left])) != len([]rune(values[right])) {
			return len([]rune(values[left])) > len([]rune(values[right]))
		}
		return values[left] < values[right]
	})
	return values
}

// NormaliseManualBreaks validates and sorts manual break indexes.
func NormaliseManualBreaks(value []int) ([]int, error) {
	result := make([]int, 0, len(value))
	seen := map[int]bool{}
	for _, item := range value {
		if item < 0 || seen[item] {
			continue
		}
		seen[item] = true
		result = append(result, item)
	}
	sort.Ints(result)
	return result, nil
}

func mergeIntervals(ranges [][3]any) []protectedRange {
	type entry struct {
		start int
		end   int
		label string
	}
	entries := make([]entry, 0, len(ranges))
	for _, item := range ranges {
		start := item[0].(int)
		end := item[1].(int)
		if end <= start {
			continue
		}
		label, _ := item[2].(string)
		entries = append(entries, entry{start: start, end: end, label: label})
	}
	sort.SliceStable(entries, func(left, right int) bool {
		if entries[left].start != entries[right].start {
			return entries[left].start < entries[right].start
		}
		if entries[left].end != entries[right].end {
			return entries[left].end < entries[right].end
		}
		return entries[left].label < entries[right].label
	})
	merged := make([]protectedRange, 0, len(entries))
	for _, item := range entries {
		if len(merged) == 0 || item.start > merged[len(merged)-1].End {
			labels := []string{}
			if item.label != "" {
				labels = append(labels, item.label)
			}
			merged = append(merged, protectedRange{Start: item.start, End: item.end, Labels: labels})
			continue
		}
		last := &merged[len(merged)-1]
		if item.end > last.End {
			last.End = item.end
		}
		if item.label != "" {
			last.Labels = appendUnique(last.Labels, item.label)
		}
	}
	return merged
}

func appendUnique(values []string, value string) []string {
	for _, item := range values {
		if item == value {
			return values
		}
	}
	values = append(values, value)
	sort.Strings(values)
	return values
}

func buildProtectedRanges(text string, clusters []string, policy LayoutPolicy,
	protectedTerms, names, phrases []string, locked any) ([]protectedRange, error) {
	spans := clusterSpans(text, policy.ProtectFormatTags)
	found := make([][3]any, 0, 16)
	terms := NormaliseTerms(DefaultCJKPhrases, policy.Terms, policy.Phrases, policy.Names,
		protectedTerms, names, phrases)
	found = append(found, findLiteralRanges(text, terms, spans)...)
	if policy.ProtectFormatTags {
		runes := []rune(text)
		for position := 0; position < len(runes); {
			end := assTagEnd(runes, position)
			if end < 0 {
				position++
				continue
			}
			if left, right, ok := matchToRange(spans, position, end); ok {
				found = append(found, [3]any{left, right, "format-tag"})
			}
			position = end
		}
	}
	runes := []rune(text)
	scanners := []func([]rune, int) (int, int, bool){
		nextURL, nextEmail, nextNumberUnit, nextVersion, nextIdent, nextLatinWord,
	}
	for _, scanner := range scanners {
		matches := scanMatches(runes, scanner)
		found = append(found, findRegexRanges(text, matches, spans)...)
	}
	lockedItems, err := LockedRangesFromAny(locked, len(clusters))
	if err != nil {
		return nil, err
	}
	for _, item := range lockedItems {
		label := item.Label
		if label == "" {
			label = "locked-range"
		}
		found = append(found, [3]any{item.Start, item.End, label})
	}
	return mergeIntervals(found), nil
}

func nextNumberUnit(text []rune, from int) (int, int, bool) {
	for index := from; index < len(text); index++ {
		if end := numberUnitAt(text, index); end >= 0 {
			return index, end, true
		}
	}
	return 0, 0, false
}
