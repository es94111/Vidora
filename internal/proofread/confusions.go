package proofread

import (
	"cmp"
	_ "embed"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed confusions.txt
var confusionFile string

//go:embed confusions_zh.txt
var chineseConfusionFile string

// confusion is a term and a way recognisers write it.
type confusion struct {
	right, wrong string
	key          string // wrong, as squash sees it
	kind         string
	unless       []string // longer words that have the wrong ones in them and are right
	last         bool     // the words are only wrong at the end of a clause
	settled      bool     // the talk itself has shown that they are one word, see unite
	own          bool     // the owner's advice
}

// What the table says about the wrong words.
const (
	noWords = ""  // they mean nothing, so they are put right at once
	bothFit = "?" // they fit the same sentences, so the recording has to tell: genie, GenAI
	oneFits = "=" // the sentence tells, and often nothing else does: cash, cache
)

var confusions, chineseConfusions = readConfusions(confusionFile), readConfusions(chineseConfusionFile)

func readConfusions(file string) []confusion {
	list := []confusion{}
	for line := range strings.Lines(file) {
		fields := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(fields) < 2 || strings.HasPrefix(line, "#") {
			continue
		}
		for wrong := range strings.SplitSeq(fields[1], "|") {
			wrong, last := strings.CutSuffix(wrong, "。")
			c := taken(wrong, fields[0])
			c.last = last
			if len(fields) > 2 {
				c.kind = fields[2]
			}
			if len(fields) > 3 {
				for word := range strings.SplitSeq(fields[3], "|") {
					if strings.Contains(word, wrong) {
						c.unless = append(c.unless, word)
					}
				}
			}
			list = append(list, c)
		}
	}
	return list
}

// taken is a confusion of any two words.
func taken(wrong, right string) confusion {
	return confusion{right: right, wrong: wrong, key: squash(wrong)}
}

// same reports the same words in both tables.
func (c confusion) same(other confusion) bool { return c.key == other.key && c.right == other.right }

// table lists the confusions this recording can have. A word the owner uses is none, and
// in another language written in Latin letters the wrong words may be right: antropic is
// Romanian. What a Taiwanese speaker's English turns into is everyday English in other
// speech: tolerance for tube lens.
func (r *run) table() []confusion {
	own := []confusion{}
	for _, pair := range r.options.Advice {
		if c := taken(pair.From, pair.To); c.key != "" && c.key != squash(pair.To) {
			c.kind, c.own = oneFits, true
			own = append(own, c)
		}
	}
	if r.foreign() {
		return own
	}
	list := slices.Clone(confusions)
	if r.chinese {
		// What an English sentence leaves open, a Chinese one often tells: 打開 cloud 的桌面版.
		list = slices.DeleteFunc(list, func(c confusion) bool { return slices.ContainsFunc(chineseConfusions, c.same) })
		list = append(list, chineseConfusions...)
	}
	list = slices.DeleteFunc(list, func(c confusion) bool {
		return r.owned(c.wrong) || slices.ContainsFunc(own, func(o confusion) bool { return o.key == c.key })
	})
	for i, c := range list {
		for _, word := range r.guard {
			if strings.Contains(word.wrong, c.wrong) {
				list[i].unless = append(slices.Clone(list[i].unless), word.wrong)
			}
		}
	}
	return append(list, own...)
}

// advised reports a change the owner's dictionary for the proofreading names.
func (r *run) advised(from, to string) bool {
	return slices.ContainsFunc(r.confusions, func(c confusion) bool { return c.own && c.key == squash(from) && squash(c.right) == squash(to) })
}

// guarded reports a change that would take away a word the owner calls right.
func (r *run) guarded(c comparison, h hunk) bool {
	return slices.ContainsFunc(r.guard, func(word confusion) bool {
		return !strings.Contains(squash(h.to), word.key) && slices.ContainsFunc(word.find(c.a), func(at [2]int) bool {
			return h.a0 < at[1] && at[0] < h.a1 || h.a0 == h.a1 && at[0] < h.a0 && h.a0 < at[1]
		})
	})
}

// listed says what the table knows about two words, in either order.
func (r *run) listed(from, to string) string { return r.kinds[listKey(from, to)] }

func listKey(a, b string) string {
	a, b = squash(a), squash(b)
	return min(a, b) + "|" + max(a, b)
}

// words compares two versions like compare, but takes a listed change, or one back, for one
// of whole words. Comparison sees only the characters in which two Chinese words differ,
// 入 for 錄 in 轉入, and a name with a number falls into pieces.
func (r *run) words(before, after string) comparison {
	c := compare(before, after)
	letters, whole := joinKeys(c.a), []hunk{}
	merge := func(item confusion) {
		if !strings.Contains(letters, item.key) {
			return
		}
		for _, at := range item.find(c.a) {
			h := c.between(at[0], at[1])
			claimed := slices.ContainsFunc(whole, func(other hunk) bool {
				return h.a0 < other.a1 && other.a0 < h.a1 || h.b0 < other.b1 && other.b0 < h.b1
			})
			if squash(h.to) == squash(item.right) && !claimed {
				whole, c.hunks = append(whole, h), append(c.without(h), h)
			}
		}
	}
	for _, item := range r.confusions {
		// An English phrase that may be right is one question with the word in it that was
		// taken for another: cloud, cloud code.
		if item.kind == oneFits || item.kind == bothFit && strings.ContainsFunc(item.wrong, isHan) {
			merge(item)
			merge(taken(item.right, item.wrong))
		}
	}
	slices.SortFunc(c.hunks, func(a, b hunk) int { return cmp.Or(cmp.Compare(a.a0, b.a0), cmp.Compare(a.b0, b.b0)) })
	return c
}

// without lists the changes a listed one leaves over: the ones beside it, and what they had
// in common with it no longer.
func (c comparison) without(h hunk) []hunk {
	rest := []hunk{}
	for _, part := range c.hunks {
		if part.a1 <= h.a0 && part.b1 <= h.b0 || part.a0 >= h.a1 && part.b0 >= h.b1 {
			rest = append(rest, part)
			continue
		}
		left := hunk{a0: min(part.a0, h.a0), a1: min(part.a1, h.a0), b0: min(part.b0, h.b0), b1: min(part.b1, h.b0)}
		right := hunk{a0: max(part.a0, h.a1), a1: max(part.a1, h.a1), b0: max(part.b0, h.b1), b1: max(part.b1, h.b1)}
		for _, side := range []hunk{left, right} {
			from, to := c.a[side.a0:side.a1], c.b[side.b0:side.b1]
			if side.from, side.to = joinTokens(from), joinTokens(to); len(content(from))+len(content(to)) > 0 {
				rest = append(rest, side)
			}
		}
	}
	return rest
}

// between is what stands in the newer version where the older one has these tokens: all
// there is between the words around them.
func (c comparison) between(start, end int) hunk {
	h := hunk{a0: start, a1: end, b0: 0, b1: len(c.b)}
	for b, a := range c.same {
		if a < start {
			h.b0 = max(h.b0, b+1)
		} else if a >= end {
			h.b1 = min(h.b1, b)
		}
	}
	if at := content(c.b[h.b0:max(h.b0, h.b1)]); len(at) > 0 { // without the marks around them
		h.b0, h.b1 = h.b0+at[0], h.b0+at[len(at)-1]+1
	}
	h.from, h.to = joinTokens(c.a[start:end]), joinTokens(c.b[h.b0:max(h.b0, h.b1)])
	return h
}

// foreign reports speech in Latin letters without the words no English does without.
func (r *run) foreign() bool {
	latin, english, other := 0, 0, 0
	for _, cue := range r.cues {
		for _, item := range tokenize(cue.Text) {
			switch first, _ := utf8.DecodeRuneInString(item.text); {
			case item.kind == gap || item.kind == number:
			case !unicode.Is(unicode.Latin, first):
				other++
			case item.key == "the" || item.key == "and":
				english++
				latin++
			default:
				latin++
			}
		}
	}
	return latin > other && latin >= 50 && english*100 < latin
}

// known writes words that mean nothing, or that are settled, the way they were meant, and
// lists what it changed.
func known(table []confusion, text string) (string, []Pair) {
	changed, letters := []Pair{}, squash(text)
	for _, c := range table {
		if c.kind != noWords && !c.settled || !strings.Contains(letters, c.key) {
			continue
		}
		next, found := swap(text, c)
		for _, words := range found {
			changed = append(changed, Pair{From: words, To: c.right})
		}
		text = next
	}
	return text, changed
}

// surely reports a correction the table makes on its own.
func (r *run) surely(from, to string) bool {
	next, changed := known(r.confusions, from)
	return len(changed) > 0 && squash(next) == squash(to)
}

// find locates the wrong words among tokens, however they are capitalised or a phrase is
// divided.
func (c confusion) find(tokens []token) [][2]int {
	found, single := [][2]int{}, len(keysOf(c.wrong)) == 1
	for i := 0; i < len(tokens); i++ {
		end, joined := i, ""
		for end < len(tokens) && len(joined) < len(c.key) {
			item := tokens[end]
			if item.kind == gap && (end == i || strings.Trim(item.text, " -") != "") {
				break // words do not go on behind a comma
			}
			joined += bare(item.key)
			end++
			if single {
				break // o lama is no Ollama
			}
		}
		if joined != c.key || c.inside(tokens, i, end) || c.last && !strings.ContainsFunc(written(tokens[end:min(end+1, len(tokens))]), unicode.IsPunct) {
			continue
		}
		found = append(found, [2]int{i, end})
		i = end - 1
	}
	return found
}

// inside reports that the words found are a part of longer ones that are right: 馬當 in
// 一馬當先.
func (c confusion) inside(tokens []token, start, end int) bool {
	before, behind := written(tokens[:start]), written(tokens[end:])
	return slices.ContainsFunc(c.unless, func(word string) bool {
		first, last, _ := strings.Cut(word, c.wrong)
		return strings.HasSuffix(before, first) && strings.HasPrefix(behind, last)
	})
}

// swap writes the right words wherever a text has the wrong ones, and lists what stood
// there.
func swap(text string, c confusion) (string, []string) {
	tokens, at := tokenize(text), 0
	var out strings.Builder
	found := []string{}
	for _, place := range c.find(tokens) {
		start, end := place[0], place[1]
		out.WriteString(written(tokens[at:start]))
		old := written(tokens[start:end])
		words := bare(old)
		found = append(found, words)
		// A foreign word gets a space where Chinese stood before.
		if start > 0 && tokens[start-1].kind == han && tokens[start].kind == han && !startsHan(c.right) {
			out.WriteByte(' ')
		}
		out.WriteString(c.right + old[len(words):])
		if end < len(tokens) && tokens[end].kind == han && tokens[end-1].kind == han && !endsHan(c.right) {
			out.WriteByte(' ')
		}
		at = end
	}
	out.WriteString(written(tokens[at:]))
	return out.String(), found
}

func startsHan(text string) bool {
	first, _ := utf8.DecodeRuneInString(text)
	return isHan(first)
}

func endsHan(text string) bool {
	last, _ := utf8.DecodeLastRuneInString(text)
	return isHan(last)
}
