package captions

import (
	"regexp"
	"strings"

	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/textlayout"
)

// ASS line wrapping, ported from wrap_caption_text() and its helpers in
// vidora/captions.py. The ASS file is written with WrapStyle: 2, so the player
// never wraps for us: every break in the file is chosen here. Text that
// already fits, and any line break the author typed, is left untouched. CJK
// text breaks between characters but never before closing punctuation or
// after opening brackets, Latin text breaks at spaces, and the lines of a long
// caption are evened out. With protectTags the {...} override blocks count as
// zero width and are never split. Besides the picture width, a line may hold
// at most maxUnits character units — a full-width character counts two, any
// other character or space one — which is how the caption style's "characters
// per line" reaches the file; maxUnits <= 0 means no character limit.

// Characters that may not start or end a wrapped line (kinsoku rules).
const (
	lineStartForbidden = "，。、．；：？！）］｝〕〉》」』】〙〗〞’”…‥・ーゝゞ々" +
		"ぁぃぅぇぉっゃゅょゎァィゥェォッャュョヮ,.;:?!)]}%›»"
	lineEndForbidden = "（［｛〔〈《「『【〘〖‘“([{‹«"
)

// assTagPattern matches one {...} override block anchored at the start of the
// remaining text.
var assTagPattern = regexp.MustCompile(`^\{[^}]*\}`)

// wrapToken is an unbreakable run: one CJK character, or a word with its
// trailing space.
type wrapToken struct {
	text       string
	width      float64
	units      int
	wide       bool
	space      string
	spaceWidth float64
	spaceUnits int
	first      string
	last       string
	split      bool
}

// breaksByCharacter reports whether runs end at this character. Hangul is
// full width but, like Latin text, is wrapped between words.
func breaksByCharacter(value rune) bool {
	return textlayout.EastAsianWide(value) && !(value >= 0xAC00 && value <= 0xD7A3)
}

// glyphEm is the em width of one code point.
func glyphEm(value rune) float64 {
	if textlayout.Combining(value) {
		return 0
	}
	if textlayout.EastAsianWide(value) {
		return 1
	}
	if textlayout.IsSpace(value) || strings.ContainsRune(".,:;!|'`", value) {
		return 0.3
	}
	return 0.55
}

// glyphUnits is the character units of one code point: two for a full-width
// character, nothing for a combining mark and one for anything else.
func glyphUnits(value rune) int {
	if textlayout.Combining(value) {
		return 0
	}
	if textlayout.EastAsianWide(value) {
		return 2
	}
	return 1
}

// tokenizeWrap splits text into wrap tokens, folding protected {...} override
// blocks into the surrounding word so they are never split or measured.
func tokenizeWrap(text string, fontPx, spacingPx, maxWidth float64, maxUnits int, protectTags bool) []wrapToken {
	var tokens []wrapToken
	pending := ""
	runes := []rune(text)
	index := 0
	for index < len(runes) {
		char := runes[index]
		if protectTags && char == '{' {
			if matched := assTagPattern.FindString(string(runes[index:])); matched != "" {
				index += len([]rune(matched))
				if len(tokens) > 0 && !tokens[len(tokens)-1].wide && tokens[len(tokens)-1].space == "" {
					tokens[len(tokens)-1].text += matched
				} else {
					pending += matched
				}
				continue
			}
		}
		index++
		advance := glyphEm(char)*fontPx + spacingPx
		if textlayout.IsSpace(char) {
			if len(tokens) == 0 {
				tokens = append(tokens, wrapToken{})
				tokens[0].text, pending = pending, ""
			}
			last := &tokens[len(tokens)-1]
			last.space += string(char)
			last.spaceWidth += advance
			last.spaceUnits++
			continue
		}
		wide := breaksByCharacter(char)
		units := glyphUnits(char)
		joins := len(tokens) > 0 && !wide && !tokens[len(tokens)-1].wide && tokens[len(tokens)-1].space == ""
		if joins && (tokens[len(tokens)-1].width+advance > maxWidth ||
			(maxUnits > 0 && tokens[len(tokens)-1].units+units > maxUnits)) {
			// A single word wider than a line has to be cut somewhere.
			tokens[len(tokens)-1].split = true
			joins = false
		}
		if !joins {
			tokens = append(tokens, wrapToken{wide: wide})
			tokens[len(tokens)-1].text, pending = pending, ""
		}
		token := &tokens[len(tokens)-1]
		token.text += string(char)
		token.width += advance
		token.units += units
		if token.first == "" {
			token.first = string(char)
		}
		token.last = string(char)
	}
	if pending != "" {
		if len(tokens) > 0 {
			tokens[len(tokens)-1].text += pending
		} else {
			tokens = append(tokens, wrapToken{text: pending})
		}
	}
	return tokens
}

// wrapLineWidth is the rendered width of a token line; the last token's
// trailing space sits past the right edge and is not counted.
func wrapLineWidth(tokens []wrapToken) float64 {
	width := 0.0
	for index, token := range tokens {
		width += token.width
		if index < len(tokens)-1 {
			width += token.spaceWidth
		}
	}
	return width
}

// wrapLineUnits is the character units of a token line, counted like
// wrapLineWidth.
func wrapLineUnits(tokens []wrapToken) int {
	units := 0
	for index, token := range tokens {
		units += token.units
		if index < len(tokens)-1 {
			units += token.spaceUnits
		}
	}
	return units
}

// wrapFits reports whether a token line fits both limits.
func wrapFits(tokens []wrapToken, maxWidth float64, maxUnits int) bool {
	return wrapLineWidth(tokens) <= maxWidth && (maxUnits <= 0 || wrapLineUnits(tokens) <= maxUnits)
}

// wrapBreakAllowed applies the kinsoku rules to one candidate break.
func wrapBreakAllowed(left, right wrapToken) bool {
	if left.split {
		return true
	}
	if right.first != "" && strings.ContainsRune(lineStartForbidden, []rune(right.first)[0]) {
		return false
	}
	if left.last != "" && strings.ContainsRune(lineEndForbidden, []rune(left.last)[0]) {
		return false
	}
	return left.space != "" || left.wide || right.wide
}

// wrapFill is greedy fill; it returns the token indexes at which a new line
// starts.
func wrapFill(tokens []wrapToken, limit float64, unitLimit int) []int {
	var cuts []int
	start := 0
	for start < len(tokens) {
		width := tokens[start].width
		units := tokens[start].units
		end := start + 1
		for end < len(tokens) {
			extended := width + tokens[end-1].spaceWidth + tokens[end].width
			extendedUnits := units + tokens[end-1].spaceUnits + tokens[end].units
			if extended > limit || (unitLimit > 0 && extendedUnits > unitLimit) {
				break
			}
			width = extended
			units = extendedUnits
			end++
		}
		if end >= len(tokens) {
			break
		}
		cut := end
		for candidate := end; candidate > start; candidate-- {
			if wrapBreakAllowed(tokens[candidate-1], tokens[candidate]) {
				cut = candidate
				break
			}
		}
		cuts = append(cuts, cut)
		start = cut
	}
	return cuts
}

// wrapBalancedCuts picks the fewest lines first, then the narrowest width that
// still gives that many; the character limit stays fixed while the width
// narrows, so balanced lines never exceed it.
func wrapBalancedCuts(tokens []wrapToken, maxWidth float64, maxUnits int) []int {
	best := wrapFill(tokens, maxWidth, maxUnits)
	if len(best) == 0 {
		return best
	}
	low := 0.0
	for _, token := range tokens {
		if token.width > low {
			low = token.width
		}
	}
	high := maxWidth
	for iteration := 0; iteration < 20; iteration++ {
		if high-low < 1 {
			break
		}
		middle := (low + high) / 2
		trial := wrapFill(tokens, middle, maxUnits)
		legal := true
		for _, cut := range trial {
			if !wrapBreakAllowed(tokens[cut-1], tokens[cut]) {
				legal = false
				break
			}
		}
		if len(trial) <= len(best) && legal {
			best, high = trial, middle
		} else {
			low = middle
		}
	}
	return best
}

// wrapJoinTokens renders tokens back to text, dropping the final trailing
// space.
func wrapJoinTokens(tokens []wrapToken) string {
	if len(tokens) == 0 {
		return ""
	}
	var builder strings.Builder
	for _, token := range tokens[:len(tokens)-1] {
		builder.WriteString(token.text)
		builder.WriteString(token.space)
	}
	builder.WriteString(tokens[len(tokens)-1].text)
	return builder.String()
}

// Prefer a punctuation break or a complete phrase near the midpoint.
// Only move a two-line cut if both lines still fit the measured style.
func chineseLineCut(tokens []wrapToken, mid int, maxWidth float64, maxUnits int) int {
	best, bestScore := mid, -1
	for i := 1; i < len(tokens); i++ {
		punctuation := strings.ContainsAny(tokens[i-1].last, "，：；。！？")
		distance := max(i-mid, mid-i)
		if !punctuation && distance > 5 {
			continue
		}
		if !wrapBreakAllowed(tokens[i-1], tokens[i]) || !wrapFits(tokens[:i], maxWidth, maxUnits) || !wrapFits(tokens[i:], maxWidth, maxUnits) {
			continue
		}
		if punctuation {
			score := 20 + len(tokens) - distance
			if score > bestScore {
				best, bestScore = i, score
			}
			continue
		}
		left, right := wrapJoinTokens(tokens[:i]), wrapJoinTokens(tokens[i:])
		score := 10 - distance
		if clauseStart(right) || tokens[i-1].space != "" {
			score += 3
		}
		if strings.HasPrefix(right, "的") || strings.HasSuffix(left, "很") {
			score -= 5
		}
		if splitChineseTerm(left, right) {
			score -= 12
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	return best
}

func splitChineseTerm(left, right string) bool {
	for _, terms := range [][]string{textlayout.DefaultCJKPhrases, {
		"終端機", "工作階段", "中繼資料", "命令列", "垂直分頁", "水平分頁", "工作流程", "代理人", "代理程式", "人工智慧", "語言模型", "強化學習", "機器學習", "深度學習", "神經網路",
		"海馬迴", "演算法", "資料庫", "作業系統", "程式設計", "解決方案", "感興趣", "所有", "工具", "明顯", "暫時",
	}} {
		for _, term := range terms {
			for offset := range term {
				if offset > 0 && strings.HasSuffix(left, term[:offset]) && strings.HasPrefix(right, term[offset:]) {
					return true
				}
			}
		}
	}
	return false
}

// wrapParagraph wraps one author line, or returns it untouched when it fits.
func wrapParagraph(paragraph string, maxWidth, fontPx, spacingPx float64, maxUnits int, protectTags bool) []string {
	tokens := tokenizeWrap(textlayout.TrimSpace(paragraph), fontPx, spacingPx, maxWidth, maxUnits, protectTags)
	if len(tokens) == 0 || wrapFits(tokens, maxWidth, maxUnits) {
		return []string{paragraph}
	}
	bounds := append([]int{0}, wrapBalancedCuts(tokens, maxWidth, maxUnits)...)
	bounds = append(bounds, len(tokens))
	if textlayout.LooksChinese(paragraph) && !strings.Contains(paragraph, "{") {
		for i := 1; i+1 < len(bounds); i++ {
			start, end := bounds[i-1], bounds[i+1]
			bounds[i] = start + chineseLineCut(tokens[start:end], bounds[i]-start, maxWidth, maxUnits)
		}
	}
	if !strings.Contains(paragraph, "{") && !textlayout.LooksChinese(paragraph) {
		for i := 1; i+1 < len(bounds); i++ {
			mid := bounds[i]
			if !segmentation.WeakEnglishEnding(tokens[mid-1].text) {
				continue
			}
			for _, cut := range []int{mid - 1, mid + 1, mid - 2} {
				if cut > bounds[i-1] && cut < bounds[i+1] && tokens[cut-1].space != "" && !segmentation.WeakEnglishEnding(tokens[cut-1].text) && wrapBreakAllowed(tokens[cut-1], tokens[cut]) &&
					wrapFits(tokens[bounds[i-1]:cut], maxWidth, maxUnits) && wrapFits(tokens[cut:bounds[i+1]], maxWidth, maxUnits) {
					bounds[i] = cut
					break
				}
			}
		}
	}
	lines := make([]string, 0, len(bounds)-1)
	for index := 0; index+1 < len(bounds); index++ {
		lines = append(lines, wrapJoinTokens(tokens[bounds[index]:bounds[index+1]]))
	}
	return lines
}

// wrapCaptionText breaks text into lines no wider than maxWidth pixels and,
// when maxUnits > 0, no longer than maxUnits character units.
func wrapCaptionText(text string, maxWidth, fontPx, spacingPx float64, maxUnits int, protectTags bool) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var lines []string
	for _, paragraph := range strings.Split(text, "\n") {
		lines = append(lines, wrapParagraph(paragraph, maxWidth, fontPx, spacingPx, maxUnits, protectTags)...)
	}
	return strings.Join(lines, "\n")
}
