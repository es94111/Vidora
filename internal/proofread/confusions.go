package proofread

import (
	_ "embed"
	"strings"
)

//go:embed confusions.txt
var confusionFile string

// confusion is an English term and a way recognisers write it.
type confusion struct {
	right, wrong string
	key          string // wrong, as squash sees it
	kind         string
}

// What the table says about the wrong words.
const (
	noWords = ""  // no English, so they are put right at once
	bothFit = "?" // they fit the same sentences, so the recording has to tell: genie, GenAI
	oneFits = "=" // the sentence tells, and often nothing else does: cash, cache
)

// eithers are the pairs of words that both fit, twins those of which only one does.
var confusions, eithers, twins = readConfusions(confusionFile)

func readConfusions(file string) ([]confusion, map[string]bool, map[string]bool) {
	list, pairs := []confusion{}, map[string]map[string]bool{noWords: {}, bothFit: {}, oneFits: {}}
	for line := range strings.Lines(file) {
		fields := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(fields) < 2 || strings.HasPrefix(line, "#") {
			continue
		}
		for wrong := range strings.SplitSeq(fields[1], "|") {
			c := confusion{right: fields[0], wrong: wrong, key: squash(wrong)}
			if len(fields) > 2 {
				c.kind = fields[2]
			}
			list = append(list, c)
			pairs[c.kind][pairKey(c.wrong, c.right)] = true
		}
	}
	return list, pairs[bothFit], pairs[oneFits]
}

// known writes words that are no English the way they were meant, and lists what it
// changed.
func known(text string) (string, []Pair) {
	changed, letters := []Pair{}, squash(text)
	for _, c := range confusions {
		if c.kind != noWords || !strings.Contains(letters, c.key) {
			continue
		}
		next, found := swap(text, c.wrong, c.right)
		for _, words := range found {
			changed = append(changed, Pair{From: words, To: c.right})
		}
		text = next
	}
	return text, changed
}

// surely reports a correction the table makes on its own.
func surely(from, to string) bool {
	next, changed := known(from)
	return len(changed) > 0 && squash(next) == squash(to)
}

// swap writes the right words wherever a text has the wrong ones, however they are
// capitalised or divided, and lists what stood there.
func swap(text, wrong, right string) (string, []string) {
	tokens, want := tokenize(text), squash(wrong)
	var out strings.Builder
	found := []string{}
	for i := 0; i < len(tokens); {
		end, joined := i, ""
		for end < len(tokens) && len(joined) < len(want) {
			item := tokens[end]
			if item.kind == gap && (end == i || strings.Trim(item.text, " -") != "") {
				break // words do not go on behind a comma
			}
			joined += bare(item.key)
			end++
		}
		if joined != want {
			out.WriteString(tokens[i].text)
			i++
			continue
		}
		old := written(tokens[i:end])
		words := bare(old)
		found = append(found, words)
		out.WriteString(right + old[len(words):])
		i = end
	}
	return out.String(), found
}
