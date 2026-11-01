// Package textlayout is the Go port of vidora/subtitle_layout.py: a
// deterministic, content-preserving subtitle line-layout engine.
//
// Every public index is a grapheme-cluster index, never a UTF-16 index and
// never a byte offset.  The grapheme segmenter is a standard-library-only
// approximation of Unicode extended grapheme clusters covering combining
// marks, variation selectors, emoji modifiers, regional-indicator flags,
// keycaps, Hangul jamo composition and ZWJ emoji sequences.
package textlayout

import (
	"sort"
	"unicode"
	"unicode/utf8"
)

type runeRange struct {
	lo rune
	hi rune
}

const (
	// PolicyVersion identifies the layout contract of a result.
	PolicyVersion = "subtitle-layout-v1"
	// GraphemeIndexUnit names the index unit used by every break position.
	GraphemeIndexUnit = "grapheme-cluster"

	zwj = '\u200d'
)

var (
	variationSelectorRanges = []runeRange{{0xFE00, 0xFE0F}, {0xE0100, 0xE01EF}}
	emojiModifierRanges     = []runeRange{{0x1F3FB, 0x1F3FF}}
	regionalIndicatorRanges = []runeRange{{0x1F1E6, 0x1F1FF}}
	emojiTagRanges          = []runeRange{{0xE0020, 0xE007F}}
	prependRanges           = []runeRange{
		{0x0600, 0x0605},
		{0x06DD, 0x06DD},
		{0x070F, 0x070F},
		{0x0890, 0x0891},
		{0x08E2, 0x08E2},
		{0x110BD, 0x110BD},
		{0x110CD, 0x110CD},
	}
)

func inRanges(value rune, ranges []runeRange) bool {
	low, high := 0, len(ranges)-1
	for low <= high {
		middle := (low + high) / 2
		switch {
		case value < ranges[middle].lo:
			high = middle - 1
		case value > ranges[middle].hi:
			low = middle + 1
		default:
			return true
		}
	}
	return false
}

// EastAsianWide reports whether a code point has East_Asian_Width W or F.
func EastAsianWide(value rune) bool {
	return inRanges(value, eastAsianWideRanges)
}

// Combining reports whether a code point has a non-zero canonical combining
// class; the subtitle splitter counts those as zero-width extensions.
func Combining(value rune) bool {
	return inRanges(value, combiningRanges)
}

// IsSpace mirrors Python's str.isspace(), which accepts a few separators that
// Go's unicode.IsSpace does not.
func IsSpace(value rune) bool {
	switch value {
	case 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x1C, 0x1D, 0x1E, 0x1F, 0x20,
		0x85, 0xA0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004, 0x2005,
		0x2006, 0x2007, 0x2008, 0x2009, 0x200A, 0x2028, 0x2029, 0x202F,
		0x205F, 0x3000:
		return true
	}
	return false
}

// SpaceFree reports whether every code point is whitespace, mirroring the
// str.isspace() behaviour used on a whole cluster.
func SpaceFree(text string) bool {
	if text == "" {
		return false
	}
	for _, value := range text {
		if !IsSpace(value) {
			return false
		}
	}
	return true
}

// TrimSpace mirrors str.strip() without arguments.
func TrimSpace(text string) string {
	runes := []rune(text)
	start := 0
	for start < len(runes) && IsSpace(runes[start]) {
		start++
	}
	end := len(runes)
	for end > start && IsSpace(runes[end-1]) {
		end--
	}
	return string(runes[start:end])
}

func isVariationSelector(value rune) bool {
	return inRanges(value, variationSelectorRanges)
}

func isEmojiModifier(value rune) bool {
	return inRanges(value, emojiModifierRanges)
}

func isRegionalIndicator(value rune) bool {
	return inRanges(value, regionalIndicatorRanges)
}

func isEmojiTag(value rune) bool {
	return inRanges(value, emojiTagRanges)
}

func isPrepend(value rune) bool {
	return inRanges(value, prependRanges)
}

// isLayoutExtend is the subtitle_layout.py extension test: any mark category
// plus the emoji/variation machinery and the keycap combiner.
func isLayoutExtend(value rune) bool {
	return unicode.In(value, unicode.Mn, unicode.Mc, unicode.Me) ||
		isVariationSelector(value) ||
		isEmojiModifier(value) ||
		isEmojiTag(value) ||
		value == 0x20E3
}

// isSplitterExtend is the segmentation.py extension test: a non-zero combining
// class or an Mn/Me/Cf category.
func IsSplitterExtend(value rune) bool {
	return Combining(value) || unicode.In(value, unicode.Mn, unicode.Me, unicode.Cf)
}

func isHangulL(value rune) bool {
	return (value >= 0x1100 && value <= 0x115F) || (value >= 0xA960 && value <= 0xA97C)
}

func isHangulV(value rune) bool {
	return (value >= 0x1160 && value <= 0x11A7) || (value >= 0xD7B0 && value <= 0xD7C6)
}

func isHangulT(value rune) bool {
	return (value >= 0x11A8 && value <= 0x11FF) || (value >= 0xD7CB && value <= 0xD7FB)
}

func isHangulSyllable(value rune) bool {
	return value >= 0xAC00 && value <= 0xD7A3
}

func hangulCanJoin(previous, next rune) bool {
	if isHangulL(previous) && isHangulV(next) {
		return true
	}
	if (isHangulL(previous) || isHangulSyllable(previous)) && isHangulT(next) {
		return true
	}
	return isHangulV(previous) && isHangulT(next)
}

// assTagEnd returns the end of an ASS override block starting at index, or -1.
func assTagEnd(runes []rune, index int) int {
	if index >= len(runes) || runes[index] != '{' {
		return -1
	}
	for position := index + 1; position < len(runes); position++ {
		switch runes[position] {
		case '}':
			return position + 1
		case '{', '\r', '\n':
			return -1
		}
	}
	return -1
}

// IsFormatTag reports whether a whole cluster is a single ASS override block.
func IsFormatTag(cluster string) bool {
	runes := []rune(cluster)
	if len(runes) < 2 || assTagEnd(runes, 0) != len(runes) {
		return false
	}
	return true
}

// GraphemeClusters returns the grapheme clusters of text.  When
// protectFormatTags is false, literal {...} text is clustered as ordinary
// Unicode instead of as an atomic ASS override block.
func GraphemeClusters(text string, protectFormatTags bool) []string {
	runes := []rune(text)
	clusters := make([]string, 0, len(runes))
	current := make([]rune, 0, 8)
	regionalCount := 0
	index := 0
	flush := func() {
		if len(current) > 0 {
			clusters = append(clusters, string(current))
			current = current[:0]
		}
	}
	for index < len(runes) {
		if protectFormatTags {
			if end := assTagEnd(runes, index); end >= 0 {
				flush()
				clusters = append(clusters, string(runes[index:end]))
				regionalCount = 0
				index = end
				continue
			}
		}
		char := runes[index]
		if len(current) == 0 {
			current = append(current, char)
			if isRegionalIndicator(char) {
				regionalCount = 1
			} else {
				regionalCount = 0
			}
			index++
			continue
		}
		previous := current[len(current)-1]
		join := false
		switch {
		case previous == '\r' && char == '\n':
			join = true
		case char == zwj || previous == zwj:
			join = true
		case isLayoutExtend(char) || isPrepend(char) || isPrepend(previous):
			join = true
		case hangulCanJoin(previous, char):
			join = true
		case isRegionalIndicator(char) && regionalCount == 1:
			join = true
		}
		if join {
			current = append(current, char)
			if isRegionalIndicator(char) {
				regionalCount++
			}
		} else {
			flush()
			current = append(current, char)
			if isRegionalIndicator(char) {
				regionalCount = 1
			} else {
				regionalCount = 0
			}
		}
		index++
	}
	flush()
	return clusters
}

// GraphemeBoundaries returns the code-point offsets of every grapheme
// boundary; the first and last offsets are always included.
func GraphemeBoundaries(text string, protectFormatTags bool) []int {
	boundaries := make([]int, 1, 16)
	position := 0
	for _, cluster := range GraphemeClusters(text, protectFormatTags) {
		position += utf8.RuneCountInString(cluster)
		boundaries = append(boundaries, position)
	}
	return boundaries
}

func isLineBreakCluster(cluster string) bool {
	return cluster == "\n" || cluster == "\r" || cluster == "\r\n"
}

func visibleClusters(text string, protectFormatTags bool) []string {
	result := make([]string, 0, 16)
	for _, cluster := range GraphemeClusters(text, protectFormatTags) {
		if isLineBreakCluster(cluster) || SpaceFree(cluster) {
			continue
		}
		if protectFormatTags && IsFormatTag(cluster) {
			continue
		}
		result = append(result, cluster)
	}
	return result
}

// VisibleGraphemeCount counts visible graphemes, excluding whitespace and
// ASS-style override blocks.
func VisibleGraphemeCount(text string, protectFormatTags bool) int {
	return len(visibleClusters(text, protectFormatTags))
}

func baseRune(cluster string, first bool) rune {
	runes := []rune(cluster)
	if len(runes) == 0 {
		return 0
	}
	kept := make([]rune, 0, len(runes))
	for _, value := range runes {
		if isLayoutExtend(value) || value == zwj {
			continue
		}
		kept = append(kept, value)
	}
	if len(kept) == 0 {
		return runes[0]
	}
	if first {
		return kept[0]
	}
	return kept[len(kept)-1]
}

func inPairRanges(value rune, ranges [][2]rune) bool {
	for _, pair := range ranges {
		if value >= pair[0] && value <= pair[1] {
			return true
		}
	}
	return false
}

// ClusterWidthEM reports the em width of a single grapheme cluster.
func ClusterWidthEM(cluster string) float64 {
	return clusterWidthEm(cluster, true)
}

func clusterWidthEm(cluster string, protectFormatTags bool) float64 {
	if cluster == "" || isLineBreakCluster(cluster) {
		return 0.0
	}
	if protectFormatTags && IsFormatTag(cluster) {
		return 0.0
	}
	if SpaceFree(cluster) {
		count := utf8.RuneCountInString(cluster)
		if count < 1 {
			count = 1
		}
		return 0.30 * float64(count)
	}
	base := baseRune(cluster, true)
	if inPairRanges(base, [][2]rune{{0x1F000, 0x1FAFF}, {0x2600, 0x27BF}}) {
		return 1.0
	}
	if EastAsianWide(base) {
		return 1.0
	}
	if base == '.' || base == ',' || base == ':' || base == ';' || base == '!' ||
		base == '?' || base == '\'' || base == '`' || base == '|' ||
		unicode.Is(unicode.P, base) {
		return 0.35
	}
	return 0.55
}

// EstimateTextWidth estimates display width using the same style concepts as
// the ASS output.
func EstimateTextWidth(text string, fontPx, spacingPx, scaleX float64, protectFormatTags bool) float64 {
	clusters := GraphemeClusters(text, protectFormatTags)
	scale := scaleX
	if scale < 0 {
		scale = 0
	}
	scale = scale / 100.0
	terms := make([]float64, 0, len(clusters))
	for _, cluster := range clusters {
		if isLineBreakCluster(cluster) {
			continue
		}
		if protectFormatTags && IsFormatTag(cluster) {
			continue
		}
		terms = append(terms, clusterWidthEm(cluster, protectFormatTags)*fontPx*scale)
	}
	width := pySum(terms)
	if len(terms) > 0 {
		width += float64(len(terms)-1) * spacingPx
	}
	return width
}

// SortedRunes renders a rune set as the sorted character list a fixture uses.
func SortedRunes(values map[rune]bool) string {
	runes := make([]rune, 0, len(values))
	for value := range values {
		runes = append(runes, value)
	}
	sort.Slice(runes, func(left, right int) bool { return runes[left] < runes[right] })
	return string(runes)
}
