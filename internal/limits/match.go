package limits

import "strings"

// matchPattern reports whether a service's model name matches one catalog
// pattern: case-insensitive, with "*" standing for any run of characters.
func matchPattern(pattern, name string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	name = strings.ToLower(strings.TrimSpace(name))
	if pattern == "" {
		return false
	}
	if pattern == "*" {
		return true
	}
	parts := strings.Split(pattern, "*")
	// The pattern must start and end with its first/last literal parts when
	// those parts are not adjacent to a wildcard edge.
	index := 0
	for position, part := range parts {
		if part == "" {
			continue
		}
		at := strings.Index(name[index:], part)
		if at < 0 {
			return false
		}
		if position == 0 && at != 0 && !strings.HasPrefix(pattern, "*") {
			return false
		}
		index += at + len(part)
		if position == len(parts)-1 && !strings.HasSuffix(pattern, "*") && index != len(name) {
			return false
		}
	}
	return true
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
