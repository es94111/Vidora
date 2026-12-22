package ai_test

import (
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// TestCorrectionGolden replays the recorded limits of a usable correction and
// the way the dictionary is written into a prompt.
func TestCorrectionGolden(t *testing.T) {
	correction := mustMap(t, mustMap(t, loadJSONFixture(t, "provider.json")["provider"])["correction"])
	t.Run("usable", func(t *testing.T) {
		for _, item := range mustSlice(t, correction["usable"]) {
			fields := mustMap(t, item)
			text := textOfJSON(t, fields["text"])
			corrected := textOfJSON(t, fields["corrected"])
			expectOutcome(t, fields["outcome"], func() any {
				return ai.CorrectionUsable(text, corrected)
			}, func() error { return nil })
		}
	})
	t.Run("dictionary", func(t *testing.T) {
		for _, item := range mustSlice(t, correction["dictionary"]) {
			fields := mustMap(t, item)
			rules := ai.GlossaryTerms(fields["rules"])
			terms := ai.GlossaryTerms(fields["terms"])
			expectOutcome(t, fields["outcome"], func() any {
				block, extra := ai.CorrectionDictionary(rules, terms)
				return []any{block, extra}
			}, func() error { return nil })
		}
	})
}
