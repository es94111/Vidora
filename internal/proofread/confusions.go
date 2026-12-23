package proofread

import (
	_ "embed"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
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

// table lists the confusions this recording can have. A word the owner uses is none, and
// in another language written in Latin letters the wrong words may be right: antropic is
// Romanian.
func (r *run) table() []confusion {
	if r.foreign() {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(confusions), func(c confusion) bool { return r.owned(c.wrong) })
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
	return latin > other && latin >= 100 && english*100 < latin
}

// known writes words that are no English the way they were meant, and lists what it
// changed.
func known(table []confusion, text string) (string, []Pair) {
	changed, letters := []Pair{}, squash(text)
	for _, c := range table {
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
func (r *run) surely(from, to string) bool {
	next, changed := known(r.confusions, from)
	return len(changed) > 0 && squash(next) == squash(to)
}

// swap writes the right words wherever a text has the wrong ones, however they are
// capitalised or a phrase is divided, and lists what stood there.
func swap(text, wrong, right string) (string, []string) {
	tokens, want, single := tokenize(text), squash(wrong), len(keysOf(wrong)) == 1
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
			if single {
				break // o lama is no Ollama
			}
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
