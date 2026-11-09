package limits

import "strings"

// matchPattern reports whether a service's model name matches one catalog
// pattern: case-insensitive, with "*" standing for any run of characters. The
// classic linear wildcard walk (star plus backtrack mark) matches the whole
// name, so a trailing literal that also occurs earlier still anchors at the
// end ("*3" matches "llama-3.3").
func matchPattern(pattern, name string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	name = strings.ToLower(strings.TrimSpace(name))
	if pattern == "" {
		return false
	}
	star, mark := -1, 0
	i, j := 0, 0
	for j < len(name) {
		switch {
		case i < len(pattern) && pattern[i] == name[j]:
			i++
			j++
		case i < len(pattern) && pattern[i] == '*':
			star, mark = i, j
			i++
		case star >= 0:
			mark++
			i, j = star+1, mark
		default:
			return false
		}
	}
	for i < len(pattern) && pattern[i] == '*' {
		i++
	}
	return i == len(pattern)
}

// patternScore ranks matching patterns by specificity: the count of literal
// characters, so "gpt-5.5-pro*" beats "gpt-5*" and an exact ID beats both.
func patternScore(pattern string) int {
	score := 0
	for _, r := range pattern {
		if r != '*' {
			score++
		}
	}
	return score
}

// findModel picks the entry a service's model name refers to. An exact
// (case-insensitive) ID match always wins; otherwise the most specific matching
// pattern wins, with list order breaking ties. Kind "" matches every service
// kind, so a kind-narrowed entry never shadows a general one by accident: an
// equal-pattern kind match is preferred.
func findModel(models []Model, name, kind string) (*Model, bool) {
	var best *Model
	bestScore, bestKindMatch := -1, false
	for index := range models {
		model := &models[index]
		if model.Kind != "" && kind != "" && model.Kind != kind {
			continue
		}
		if strings.EqualFold(model.ID, name) {
			return model, true
		}
		for _, pattern := range model.Match {
			if !matchPattern(pattern, name) {
				continue
			}
			score := patternScore(pattern)
			kindMatch := model.Kind != "" && model.Kind == kind
			if score > bestScore ||
				(score == bestScore && kindMatch && !bestKindMatch) {
				best, bestScore, bestKindMatch = model, score, kindMatch
			}
		}
	}
	return best, best != nil
}
