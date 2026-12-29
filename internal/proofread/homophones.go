package proofread

import (
	_ "embed"
	"slices"
	"strings"
)

// Two and too, prose and pros: what both recognisers heard cannot tell such words apart, only
// the sentence can. Letters are a poor guide to how English sounds, so they are listed.
//
//go:embed homophones.txt
var homophoneFile string

var homophones = readHomophones()

func readHomophones() map[string][]int {
	groups, at := map[string][]int{}, 0
	for line := range strings.Lines(homophoneFile) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		at++
		for word := range strings.FieldsSeq(line) {
			groups[word] = append(groups[word], at)
		}
	}
	return groups
}

// sameSound reports two English words that sound the same: listed ones, and agents beside
// agent's or agents'.
func sameSound(a, b string) bool {
	a, b = fold(a), fold(b)
	if plain := strings.NewReplacer("'", "", "’", ""); strings.HasSuffix(plain.Replace(a), "s") && plain.Replace(a) == plain.Replace(b) {
		return true
	}
	return slices.ContainsFunc(homophones[a], func(group int) bool { return slices.Contains(homophones[b], group) })
}
