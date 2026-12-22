package proofread

import (
	_ "embed"
	"strings"
	"unicode"
	"unicode/utf8"
)

// script.txt is condensed from the OpenCC dictionaries (ver.1.4.2, Apache-2.0,
// https://github.com/BYVoid/OpenCC) with the spellings usual in Taiwan.
//
// Line one groups the forms of a character: Simplified, the usual Traditional
// form, then any others. Line two lists words whose form depends on context,
// Simplified half first (头发頭髮), and common words that keep a neighbour from
// being read as one of them.
//
//go:embed script.txt
var scriptTable string

var script = loadScript()

type scriptIndex struct {
	base    map[rune]rune // any other form to its Simplified representative
	usual   map[rune]rune // Simplified to the usual Taiwan form
	shared  map[rune]bool // Simplified forms that are Traditional characters too
	words   map[string]string
	longest int // runes in the longest word
}

func loadScript() scriptIndex {
	index := scriptIndex{base: map[rune]rune{}, usual: map[rune]rune{}, shared: map[rune]bool{}, words: map[string]string{}}
	groups, words, _ := strings.Cut(scriptTable, "\n")
	for _, group := range strings.Fields(groups) {
		forms := []rune(group)
		key := index.root(forms[0])
		index.usual[forms[0]] = forms[1]
		for _, form := range forms[1:] {
			if form == forms[0] {
				index.shared[form] = true
			} else if index.base[form] == 0 && index.root(form) != key {
				index.base[form] = key
			}
		}
	}
	for _, pair := range strings.Fields(words) {
		runes := []rune(pair)
		size := len(runes) / 2
		index.words[string(runes[:size])] = string(runes[size:])
		index.longest = max(index.longest, size)
	}
	return index
}

func (index scriptIndex) root(r rune) rune {
	for range 4 {
		next, ok := index.base[r]
		if !ok {
			break
		}
		r = next
	}
	return r
}

// foldRune maps width, case and Chinese script variants to one representative,
// so 訓, 训 compare equal and so do Ａ, a.
func foldRune(r rune) rune {
	if r >= '！' && r <= '～' {
		r -= '！' - '!'
	}
	if r < utf8.RuneSelf {
		return unicode.ToLower(r)
	}
	return unicode.ToLower(script.root(r))
}

func fold(text string) string { return strings.Map(foldRune, text) }

// FoldRune is the common form of a character's traditional, simplified and
// variant shapes, for comparing texts.
func FoldRune(r rune) rune { return foldRune(r) }

func isHan(r rune) bool { return unicode.Is(unicode.Han, r) }

// hasSimplified reports a character that only Simplified Chinese uses.
func hasSimplified(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		_, known := script.usual[r]
		return known && !script.shared[r]
	})
}

// fullWidth gives the marks recognisers leave in Chinese their usual form.
var fullWidth = map[rune]rune{',': '，', '?': '？', '!': '！', ':': '：', ';': '；', '.': '。'}

// Punctuate writes the marks of a Chinese sentence full-width. Those inside
// numbers, times, addresses and foreign phrases stay as they are.
func Punctuate(text string) string {
	if !strings.ContainsAny(text, ",?!:;.") || !strings.ContainsFunc(text, isHan) {
		return text
	}
	runes := []rune(text)
	out := make([]rune, 0, len(runes))
	for i := 0; i < len(runes); i++ {
		next := i + 1
		for next < len(runes) && runes[next] == ' ' {
			next++
		}
		mark, known := fullWidth[runes[i]]
		if known {
			afterHan := len(out) > 0 && (isHan(out[len(out)-1]) || out[len(out)-1] > unicode.MaxLatin1 && unicode.IsPunct(out[len(out)-1]))
			closing := next == len(runes) || isHan(runes[next])
			if runes[i] == '.' {
				known = afterHan && closing // not 2.0, a.m. or an ellipsis
			} else {
				known = afterHan || closing
			}
		}
		if !known {
			out = append(out, runes[i])
			continue
		}
		out = append(out, mark)
		i = next - 1 // the full-width form brings its own space
	}
	return string(out)
}

// Traditional writes Simplified Chinese the way Taiwan does. Text without a
// Simplified-only character is returned as it is, so 皇后 and 公里 survive.
func Traditional(text string) string {
	if !hasSimplified(text) {
		return text
	}
	// In text that mixes both scripts, 干 or 后 may already be what was meant.
	mixed := strings.ContainsFunc(text, func(r rune) bool { return script.base[r] != 0 })
	runes := []rune(text)
	var out strings.Builder
	for i := 0; i < len(runes); {
		size := min(script.longest, len(runes)-i)
		word := ""
		for ; size > 1 && word == ""; size-- {
			word = script.words[string(runes[i:i+size])]
		}
		if word != "" {
			out.WriteString(word)
			i += utf8.RuneCountInString(word)
			continue
		}
		r := runes[i]
		if usual, ok := script.usual[r]; ok && !(mixed && script.shared[r]) {
			r = usual
		}
		out.WriteRune(r)
		i++
	}
	return out.String()
}
