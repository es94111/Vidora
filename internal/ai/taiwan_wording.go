package ai

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"

	"github.com/es94111/vidora/internal/textlayout"
)

//go:embed taiwan_wording.txt
var taiwanWordingFile string

type wordingRule struct {
	word, taiwan string
	source       *regexp.Regexp // nil for a word that needs no evidence
}

var taiwanWording = readTaiwanWording(taiwanWordingFile)

func readTaiwanWording(file string) []wordingRule {
	rules := []wordingRule{}
	for _, line := range strings.Split(file, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		rule := wordingRule{word: fields[0], taiwan: fields[0]}
		if len(fields) > 1 {
			rule.taiwan = fields[1]
		}
		if len(fields) > 2 {
			rule.source = regexp.MustCompile(`(?i)\b(?:` + fields[2] + `)`)
		}
		rules = append(rules, rule)
	}
	slices.SortStableFunc(rules, func(a, b wordingRule) int { return len(b.word) - len(a.word) })
	return rules
}

// Taiwanese writes the words of a translation the way Taiwan does. Models fall
// back to the words of the mainland however they are asked. A word the owner put
// in the glossary stays, and so do the words of a Chinese speaker, which the
// viewer hears.
func Taiwanese(source, text string, glossary []GlossaryTerm) string {
	if textlayout.LooksChinese(source) {
		return text
	}
	var table []string
	found := false
	for _, rule := range taiwanWording {
		if strings.Contains(text, rule.word) && (rule.source == nil || rule.source.MatchString(source)) {
			table = append(table, rule.word, rule.taiwan)
			found = found || rule.word != rule.taiwan
		}
	}
	if !found {
		return text
	}
	var kept []string
	for _, term := range glossary {
		if term.Kind == "" && term.Target != "" {
			kept = append(kept, term.Target, term.Target)
		}
	}
	return strings.NewReplacer(append(kept, table...)...).Replace(text)
}
