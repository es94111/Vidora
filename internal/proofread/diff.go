package proofread

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/textlayout"
)

type kind int

const (
	gap    kind = iota // punctuation and spacing: never carries meaning here
	han                // one Chinese character
	word               // a word in another script, or an identifier such as L2
	number             // a numeric value in either notation
)

// token is the smallest unit two versions of a cue are compared by.
type token struct {
	text string // as written
	key  string // what comparison sees: script, case and digit style removed
	kind kind
}

func tokenize(text string) []token {
	runes := []rune(text)
	tokens := []token{}
	for i := 0; i < len(runes); {
		end, item := nextToken(runes, i)
		item.text = string(runes[i:end])
		if last := len(tokens) - 1; item.kind == gap && last >= 0 && tokens[last].kind == gap {
			tokens[last].text += item.text
		} else {
			tokens = append(tokens, item)
		}
		i = end
	}
	return tokens
}

func nextToken(runes []rune, i int) (int, token) {
	r := textlayout.FoldRune(runes[i])
	switch {
	case r >= '0' && r <= '9':
		return arabicToken(runes, i)
	case isHan(r) || r == '〇':
		if string(runes[i:min(i+3, len(runes))]) == "百分之" {
			if end, item := nextToken(runes, min(i+3, len(runes)-1)); i+3 < len(runes) && item.key != "" && item.key[0] >= '0' && item.key[0] <= '9' {
				return end, token{key: strings.TrimSuffix(item.key, "%") + "%", kind: number}
			}
		}
		return hanToken(runes, i)
	case unicode.IsLetter(r):
		end := i
		for end < len(runes) && (isWordRune(runes[end]) || joinsWords(runes, end)) {
			end++
		}
		for end < len(runes) && (runes[end] == '+' || runes[end] == '#') {
			end++ // C++, C#
		}
		key := plainMarks.Replace(fold(string(runes[i:end])))
		if name, ok := greek[key]; ok {
			key = name
		}
		return end, token{key: key, kind: word}
	}
	return i + 1, token{kind: gap}
}

var plainMarks = strings.NewReplacer("’", "'", "-", "")

// greek spells the letters a lecture names, so α and alpha are the same word.
var greek = map[string]string{
	"α": "alpha", "β": "beta", "γ": "gamma", "δ": "delta", "ε": "epsilon", "θ": "theta", "λ": "lambda",
	"μ": "mu", "π": "pi", "ρ": "rho", "σ": "sigma", "τ": "tau", "φ": "phi", "χ": "chi", "ψ": "psi", "ω": "omega",
}

// joinsWords reports a mark inside a word: don't, auto-vacuum.
func joinsWords(runes []rune, i int) bool {
	if i+1 >= len(runes) || !strings.ContainsRune("'’-", runes[i]) {
		return false
	}
	next := runes[i+1]
	return isWordRune(next) && (runes[i] != '-' || unicode.IsLetter(next))
}

func isWordRune(r rune) bool {
	return r == '_' || (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)) && !isHan(r)
}

func arabicToken(runes []rune, i int) (int, token) {
	end, digits, decimals, pointed := i, "", "", false
	for end < len(runes) {
		r := textlayout.FoldRune(runes[end])
		next := end+1 < len(runes) && textlayout.FoldRune(runes[end+1]) >= '0' && textlayout.FoldRune(runes[end+1]) <= '9'
		switch {
		case r >= '0' && r <= '9':
			if pointed {
				decimals += string(r)
			} else {
				digits += string(r)
			}
		case r == '.' && next && !pointed:
			pointed = true
		case r == ',' && next && !pointed && len(digits) <= 3*(1+strings.Count(string(runes[i:end]), ",")):
		default:
			next = false
			if isWordRune(r) { // 3D, 4K: an identifier, not a quantity
				for end < len(runes) && isWordRune(runes[end]) {
					end++
				}
				return end, token{key: fold(string(runes[i:end])), kind: word}
			}
			return finishNumber(runes, end, plainNumber(digits, decimals))
		}
		end++
	}
	return finishNumber(runes, end, plainNumber(digits, decimals))
}

// finishNumber folds a trailing unit (萬, %) into the value.
func finishNumber(runes []rune, end int, key string) (int, token) {
	at := end
	for at < len(runes) && runes[at] == ' ' {
		at++
	}
	if at < len(runes) {
		if power, ok := hanPower[runes[at]]; ok && runes[at] != '十' && !(at+1 < len(runes) && strings.ContainsRune("克瓦米", runes[at+1])) {
			return at + 1, token{key: scaleNumber(key, power), kind: number}
		}
		if textlayout.FoldRune(runes[at]) == '%' {
			return at + 1, token{key: key + "%", kind: number}
		}
	}
	return end, token{key: key, kind: number}
}

func hanToken(runes []rune, i int) (int, token) {
	end := i
	for end < len(runes) {
		_, digit := hanDigit[runes[end]]
		_, unit := hanPower[runes[end]]
		point := (runes[end] == '點' || runes[end] == '点') && end > i && end+1 < len(runes) && hanDigit[runes[end+1]] != 0
		if !digit && !unit && !point {
			break
		}
		end++
	}
	if end > i+1 {
		if key, ok := hanNumber(string(runes[i:end])); ok {
			return end, token{key: key, kind: number}
		}
	}
	// A single numeral stays a character (一起, 十分) but compares equal to its
	// digit, so 五次 and 5 次 are the same words in another notation.
	if key, ok := hanNumber(string(runes[i])); ok {
		return i + 1, token{key: key, kind: han}
	}
	return i + 1, token{key: string(textlayout.FoldRune(runes[i])), kind: han}
}

// hunk is one place where the wording of two versions differs.
type hunk struct {
	from, to       string
	a0, a1, b0, b1 int // token ranges in the two versions
}

// comparison is the wording difference between two versions of one cue.
// Punctuation, spacing, hyphens, letter case, script and digit style are not
// wording.
type comparison struct {
	a, b  []token
	hunks []hunk
	// same pairs the tokens both versions agree on, b index to a index.
	same map[int]int
}

func compare(before, after string) comparison {
	c := comparison{a: tokenize(before), b: tokenize(after), same: map[int]int{}}
	left, right := content(c.a), content(c.b)
	pairs := commonPairs(c.a, c.b, left, right)
	i, j := 0, 0
	for _, pair := range append(pairs, [2]int{len(left), len(right)}) {
		if pair[0] > i || pair[1] > j {
			c.addHunk(left, right, i, pair[0], j, pair[1])
		}
		if pair[0] < len(left) {
			c.same[right[pair[1]]] = left[pair[0]]
		}
		i, j = pair[0]+1, pair[1]+1
	}
	whole := c.hunks
	c.hunks = nil
	for _, h := range whole {
		c.hunks = append(c.hunks, c.split(h)...)
	}
	return c
}

// facing lists what the second version has in the place of these words, wherever the
// first one has them and it is clear where they begin and end.
func (c comparison) facing(words []string) []string {
	left, at, found := content(c.a), map[int]int{}, []string{}
	for b, a := range c.same {
		at[a] = b
	}
	for i := 0; len(words) > 0 && i+len(words) <= len(left); i++ {
		span := left[i : i+len(words)]
		first, last := span[0], span[len(span)-1]
		start, end, clear := len(c.b), 0, true
		for k, position := range span {
			b, same := at[position]
			from, to := b, b+1
			if !same {
				h := slices.IndexFunc(c.hunks, func(h hunk) bool { return h.a0 <= position && position < h.a1 })
				if h < 0 || c.hunks[h].a0 < first || c.hunks[h].a1 > last+1 {
					clear = false
					break
				}
				from, to = c.hunks[h].b0, c.hunks[h].b1
			}
			clear = clear && c.a[position].key == words[k]
			start, end = min(start, from), max(end, to)
		}
		if clear && start < end {
			found = append(found, strings.TrimSpace(joinTokens(c.b[start:end])))
		}
	}
	return found
}

// split divides a change that is more than one, so that each is judged by itself:
// several words that were each misheard for their counterpart, or a foreign word
// repaired while Chinese slips in or out beside it.
func (c comparison) split(h hunk) []hunk {
	between := func(a0, a1, b0, b1 int) []hunk {
		if a0 == a1 && b0 == b1 {
			return nil
		}
		return []hunk{{joinTokens(c.a[a0:a1]), joinTokens(c.b[b0:b1]), a0, a1, b0, b1}}
	}
	a0, a1 := foreign(c.a, h.a0, h.a1)
	b0, b1 := foreign(c.b, h.b0, h.b1)
	if a0 == a1 || b0 == b1 || (a0 > h.a0 || a1 < h.a1) && (b0 > h.b0 || b1 < h.b1) || soundAlike(joinTokens(c.a[a0:a1]), joinTokens(c.b[b0:b1])) < alike {
		return []hunk{h}
	}
	parts := between(h.a0, a0, h.b0, b0)
	left, right := content(c.a[a0:a1]), content(c.b[b0:b1])
	each := len(left) == len(right)
	for i := 0; each && i < len(left); i++ {
		each = soundAlike(c.a[a0+left[i]].text, c.b[b0+right[i]].text) >= alike
	}
	if !each {
		parts = append(parts, between(a0, a1, b0, b1)...)
	} else {
		for i := range left {
			parts = append(parts, between(a0+left[i], a0+left[i]+1, b0+right[i], b0+right[i]+1)...)
		}
	}
	return append(parts, between(a1, h.a1, b1, h.b1)...)
}

// foreign finds the words in another script among tokens: from the first to the last,
// or nothing when Chinese stands between them.
func foreign(tokens []token, start, end int) (int, int) {
	first, last := end, end
	for i := start; i < end; i++ {
		if tokens[i].kind == word {
			if first == end {
				first = i
			}
			last = i + 1
		}
	}
	for i := first; i < last; i++ {
		if tokens[i].kind == han || tokens[i].kind == number {
			return end, end
		}
	}
	return first, last
}

func content(tokens []token) []int {
	at := []int{}
	for i, item := range tokens {
		if item.kind != gap {
			at = append(at, i)
		}
	}
	return at
}

// keysOf lists the words of a text as comparison sees them.
func keysOf(text string) []string {
	keys := []string{}
	for _, item := range tokenize(text) {
		if item.kind != gap {
			keys = append(keys, item.key)
		}
	}
	return keys
}

// commonPairs aligns two token lists on their longest common subsequence.
func commonPairs(a, b []token, left, right []int) [][2]int {
	if len(left)*len(right) > 4_000_000 {
		return nil
	}
	table := make([][]int32, len(left)+1)
	for i := range table {
		table[i] = make([]int32, len(right)+1)
	}
	for i := len(left) - 1; i >= 0; i-- {
		for j := len(right) - 1; j >= 0; j-- {
			if a[left[i]].key == b[right[j]].key {
				table[i][j] = table[i+1][j+1] + 1
			} else {
				table[i][j] = max(table[i+1][j], table[i][j+1])
			}
		}
	}
	pairs := [][2]int{}
	for i, j := 0, 0; i < len(left) && j < len(right); {
		switch {
		case a[left[i]].key == b[right[j]].key:
			pairs = append(pairs, [2]int{i, j})
			i, j = i+1, j+1
		case table[i+1][j] >= table[i][j+1]:
			i++
		default:
			j++
		}
	}
	return pairs
}

func (c *comparison) addHunk(left, right []int, i0, i1, j0, j1 int) {
	next := hunk{a0: edge(left, i0, len(c.a)), b0: edge(right, j0, len(c.b))}
	next.a1, next.b1 = next.a0, next.b0
	if i1 > i0 {
		next.a1 = left[i1-1] + 1
	}
	if j1 > j0 {
		next.b1 = right[j1-1] + 1
	}
	if last := len(c.hunks) - 1; last >= 0 && c.joins(c.hunks[last], next) {
		// One matching character between two misheard ones is a coincidence; the
		// reader has to judge the whole word. A word dropped after a repair is a
		// change of its own, though: it must not slip through with the repair.
		next.a0, next.b0 = c.hunks[last].a0, c.hunks[last].b0
		next.a1, next.b1 = max(next.a1, next.a0), max(next.b1, next.b0)
		c.hunks = c.hunks[:last]
	}
	next.from, next.to = joinTokens(c.a[next.a0:next.a1]), joinTokens(c.b[next.b0:next.b1])
	if squash(next.from) == squash(next.to) && slices.Equal(values(next.from), values(next.to)) {
		return // the same letters, divided differently: note book, notebook
	}
	c.hunks = append(c.hunks, next)
}

func edge(at []int, i, end int) int {
	if i < len(at) {
		return at[i]
	}
	return end
}

func (c *comparison) joins(last, next hunk) bool {
	if next.b0 == next.b1 && last.a0 < last.a1 && last.b0 < last.b1 {
		return false
	}
	between := content(c.a[last.a1:next.a0])
	return len(between) == 1 && c.a[last.a1+between[0]].kind == han &&
		!strings.ContainsFunc(joinTokens(c.a[last.a1:next.a0]), unicode.IsPunct)
}

// place is one side of a hunk: where its words stand, or would stand, and how
// far the marks around them reach.
type place struct{ start, first, last, end int }

// places locates a hunk in both versions. Words that only one version has take
// the marks around them along, so a comma never lands on the wrong side of them.
func (c comparison) places(h hunk) (old, proposal place) {
	marked := func(tokens []token, i int) bool { return i >= 0 && i < len(tokens) && tokens[i].kind == gap }
	locate := func(tokens []token, first, last int, behind bool) place {
		p := place{start: first, first: first, last: last, end: last}
		if marked(tokens, first-1) {
			p.start--
		}
		if marked(tokens, last) {
			p.end++
		}
		if first == last && !behind {
			p.first, p.last = p.start, p.start
		}
		return p
	}
	return locate(c.a, h.a0, h.a1, marked(c.b, h.b0-1)), locate(c.b, h.b0, h.b1, marked(c.a, h.a0-1))
}

// written returns tokens exactly as they stand in the text.
func written(tokens []token) string {
	var out strings.Builder
	for _, item := range tokens {
		out.WriteString(item.text)
	}
	return out.String()
}

func joinKeys(tokens []token) string {
	var out strings.Builder
	for _, item := range tokens {
		out.WriteString(item.key)
	}
	return out.String()
}

func joinTokens(tokens []token) string { return strings.TrimFunc(written(tokens), unicode.IsSpace) }

// apply writes the newer version, keeping only the wording changes keep admits.
// Formatting follows the newer version, except around words that it dropped or
// added in vain; a value both versions agree on keeps the notation the
// transcript already had, and a name its hyphens: MT-DNN is another spelling of
// MTDNN, not another layout.
func (c comparison) apply(keep func(index int) bool) string {
	convert := func(text string) string { return text }
	if newer := joinTokens(c.b); textlayout.LooksChinese(newer) && !textlayout.HasSimplified(newer) {
		convert = textlayout.Traditional
	}
	var out strings.Builder
	restored, last, space, joined := false, rune(0), "", false
	write := func(text string, back bool) {
		if strings.TrimSpace(text) == "" {
			space += text
			return
		}
		// Words that come back do so without the space that used to separate them, and
		// Chinese without the one a foreign word in its place would need.
		first, _ := utf8.DecodeRuneInString(text)
		switch {
		case !back && !restored:
		case space == "" && isWordRune(first) && isWordRune(last):
			space = " "
		case joined && isHan(first) && isHan(last):
			space = ""
		}
		out.WriteString(space + text)
		last, _ = utf8.DecodeLastRuneInString(text)
		restored, space = back, ""
	}
	at, behind := 0, false
	agreed := func(end int) {
		for ; at < end; at++ {
			item := c.b[at]
			// Behind words that stay or stay out, a sentence begins where it did.
			if i, ok := c.same[at]; ok && (item.kind == number || c.a[i].kind == number || behind && strings.EqualFold(item.text, c.a[i].text) ||
				strings.Count(item.text, "-") != strings.Count(c.a[i].text, "-") && innerCapital.MatchString(item.text+" "+c.a[i].text)) {
				item.text = c.a[i].text
			}
			behind = behind && item.kind == gap
			write(item.text, false)
		}
	}
	for i, h := range c.hunks {
		old, proposal := c.places(h)
		switch {
		case keep(i):
			agreed(h.b0)
			write(written(c.b[h.b0:h.b1]), false)
			at = h.b1
		case h.from == "" || h.to == "":
			agreed(proposal.start)
			write(convert(written(c.a[old.start:old.end])), false)
			at, behind = proposal.end, true
		default:
			agreed(h.b0)
			joined = old.start == old.first
			write(convert(h.from), true)
			joined, at = old.last == old.end, h.b1
		}
	}
	agreed(len(c.b))
	return strings.TrimSpace(out.String())
}

// graft writes the wording changes take admits into the older version and leaves
// everything else there as it was, punctuation included.
func (c comparison) graft(take func(h hunk) bool) string {
	text, at, taken := "", 0, false
	for _, h := range c.hunks {
		if !take(h) {
			continue
		}
		if last := len(c.a) - 1; h.from == "" && h.a0 > last && last >= 0 && c.a[last].kind == gap && h.b1 < len(c.b) {
			h.a0, h.a1 = last, last // before the full stop, not after it
		}
		text = attach(attach(text, written(c.a[at:h.a0])), h.to)
		at, taken = h.a1, true
	}
	if !taken {
		return written(c.a)
	}
	return attach(text, written(c.a[at:]))
}

// attach puts two pieces of a sentence together. Words that come back do so without
// the space that used to separate them, words that go leave one too many.
func attach(left, right string) string {
	last, _ := utf8.DecodeLastRuneInString(left)
	first, _ := utf8.DecodeRuneInString(right)
	switch {
	case left == "" || unicode.IsSpace(last):
		return left + strings.TrimLeftFunc(right, unicode.IsSpace)
	case isWordRune(last) && isWordRune(first):
		return left + " " + right
	}
	return left + right
}

var figureWithUnit = regexp.MustCompile(`^([0-9]+)([a-z]{1,2})$`)

// multiples stand behind a number and are part of it: 5K people are not five.
var multiples = regexp.MustCompile(`^(?:k|m|b|t|mn|bn|tn)$`)

// values lists the quantities a piece of text states, sorted for comparison.
func values(text string) []string {
	found, behind := []string{}, false
	for _, item := range tokenize(text) {
		if item.kind == number || item.kind == han && item.key != "" && item.key[0] >= '0' && item.key[0] <= '9' {
			found, behind = append(found, item.key), true
			continue
		}
		if amount := figureWithUnit.FindStringSubmatch(item.key); item.kind == word && amount != nil {
			found, behind = append(found, amount[1]), true // 6R states what 六 R does
			item.key = amount[2]
		}
		if behind && item.kind == word && multiples.MatchString(item.key) {
			found[len(found)-1] += item.key
		}
		behind = behind && item.kind == gap && strings.TrimSpace(item.text) == ""
	}
	slices.Sort(found)
	return found
}
