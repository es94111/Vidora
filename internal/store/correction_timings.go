package store

import (
	"encoding/json"
	"strings"
	"unicode"
)

// timedUnit is a word of a Latin script, or one character of a script written
// without spaces.
type timedUnit struct {
	key        string
	from, to   int // runes in its text
	word       int // the timed word it belongs to, or -1
	start, end int64
}

func timedUnits(text []rune) []timedUnit {
	units := []timedUnit{}
	inWord := func(r rune) bool {
		return !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) &&
			(unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune("_%+#", r))
	}
	for i := 0; i < len(text); {
		from := i
		i++
		if inWord(text[from]) {
			for i < len(text) && (inWord(text[i]) || i+1 < len(text) && (text[i] == '\'' || text[i] == '’') && inWord(text[i+1])) {
				i++
			}
		} else if !unicode.IsLetter(text[from]) {
			continue
		}
		units = append(units, timedUnit{key: strings.ToLower(strings.ReplaceAll(string(text[from:i]), "’", "'")), from: from, to: i, word: -1})
	}
	return units
}

// correctedTimings carries word times over to a corrected text. A word that
// stayed keeps its time. A word that replaced another one was said at the same
// place, so it takes that time; one that was added has none.
func correctedTimings(row map[string]any, next string) string {
	raw := textOf(row["word_timings_json"])
	if raw == "" || raw == "[]" {
		return "[]"
	}
	if textOf(row["source_text"]) == next {
		return raw
	}
	old := []timedUnit{}
	units := map[int]int{}
	for index, item := range NormalizedWordTimings(jsonLoads(raw, []any{}), toInt(row["start_ms"]), toInt(row["end_ms"])) {
		word := item.(map[string]any)
		parts := timedUnits([]rune(textOf(word["text"])))
		start, length := toInt(word["start_ms"]), toInt(word["end_ms"])-toInt(word["start_ms"])
		for i, part := range parts {
			part.word = index
			part.start = start + length*int64(i)/int64(len(parts))
			part.end = start + length*int64(i+1)/int64(len(parts))
			old = append(old, part)
		}
		units[index] = len(parts)
	}
	text := []rune(next)
	fresh := timedUnits(text)
	if len(old) == 0 || len(old) > 2048 || len(fresh) > 2048 {
		return "[]"
	}
	i, j := 0, 0
	for _, pair := range append(commonUnits(old, fresh), [2]int{len(old), len(fresh)}) {
		replace(old[i:pair[0]], fresh[j:pair[1]])
		if pair[0] < len(old) {
			fresh[pair[1]].word, fresh[pair[1]].start, fresh[pair[1]].end = old[pair[0]].word, old[pair[0]].start, old[pair[0]].end
		}
		i, j = pair[0]+1, pair[1]+1
	}
	words := []any{}
	for at := 0; at < len(fresh); {
		first := fresh[at]
		last := at
		for last+1 < len(fresh) && first.word >= 0 && fresh[last+1].word == first.word && last+1-at < units[first.word] {
			last++
		}
		if first.end > first.start {
			words = append(words, map[string]any{"text": string(text[first.from:fresh[last].to]),
				"start_ms": first.start, "end_ms": fresh[last].end})
		}
		at = last + 1
	}
	data, err := json.Marshal(words)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// CorrectedWordTimings gives a listed segment the word times of its corrected text.
func CorrectedWordTimings(segment map[string]any, next string) []any {
	data, err := json.Marshal(segment["word_timings"])
	if err != nil {
		return []any{}
	}
	words, _ := jsonLoads(correctedTimings(map[string]any{"word_timings_json": string(data), "source_text": segment["source_text"],
		"start_ms": segment["start_ms"], "end_ms": segment["end_ms"]}, next), []any{}).([]any)
	return words
}

// replace times the words that took the place of others: one for one when the
// counts agree, otherwise spread over the time the old ones took.
func replace(old, fresh []timedUnit) {
	if len(old) == 0 {
		return
	}
	start, length := old[0].start, old[len(old)-1].end-old[0].start
	for i := range fresh {
		if len(old) == len(fresh) {
			fresh[i].word, fresh[i].start, fresh[i].end = old[i].word, old[i].start, old[i].end
			continue
		}
		fresh[i].start = start + length*int64(i)/int64(len(fresh))
		fresh[i].end = start + length*int64(i+1)/int64(len(fresh))
	}
}

// commonUnits pairs the longest common sequence of two texts. Of a word that
// was said twice and written once, the later one stays: a speaker who starts
// again finishes the second time.
func commonUnits(a, b []timedUnit) [][2]int {
	width := len(b) + 1
	longest := make([]int32, (len(a)+1)*width)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1].key == b[j-1].key {
				longest[i*width+j] = longest[(i-1)*width+j-1] + 1
			} else {
				longest[i*width+j] = max(longest[(i-1)*width+j], longest[i*width+j-1])
			}
		}
	}
	pairs := make([][2]int, longest[len(longest)-1])
	for i, j, at := len(a), len(b), len(pairs); at > 0; {
		switch {
		case a[i-1].key == b[j-1].key:
			i, j, at = i-1, j-1, at-1
			pairs[at] = [2]int{i, j}
		case longest[(i-1)*width+j] >= longest[i*width+j-1]:
			i--
		default:
			j--
		}
	}
	return pairs
}
