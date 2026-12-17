package segmentation

import "strings"

// WeakEnglishEnding marks a likely incomplete phrase at an STT boundary.
// Keep punctuation: "to." and "to" should not receive the same penalty.
func WeakEnglishEnding(text string) bool {
	text = strings.TrimSpace(text)
	last := text[strings.LastIndexAny(text, " \t\n")+1:]
	switch strings.ToLower(last) {
	case "the", "a", "an", "my", "your", "our", "its", "their", "this", "these", "those", "some", "different", "another", "each", "every", "any", "such", "very", "little", "more", "of", "in", "at", "on", "for", "from", "into", "to", "with", "and", "but", "or", "if", "because", "that", "is", "are", "was", "were", "can", "could", "would", "should", "will", "let", "let's":
		return true
	}
	return false
}
