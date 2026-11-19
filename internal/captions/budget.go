package captions

import "github.com/es94111/vidora/internal/segmentation"

// Bounds of one stored cue's width budget, in segmentation.DisplayWidth units.
const (
	MinSplitWidth = 20
	MaxSplitWidth = 200
)

// SplitBudget is how wide one stored cue may be, in segmentation.DisplayWidth
// units (a full-width character counts two, spaces count nothing). The source
// and the translation keep their own budget because each language has its own
// style. The zero value is the legacy budget: segmentation.DefaultMaxWidth for
// both languages, with no pairing between them.
type SplitBudget struct {
	SourceWidth      int
	TranslationWidth int
}

// BudgetFromSettings derives the budget from a video's caption style. The
// translation (primary, Chinese) may fill max_lines lines of max_line_chars
// full-width characters; the source (secondary, English) max_lines lines of
// max_line_chars Latin characters, of which five sixths are counted because
// DisplayWidth ignores the spaces between words.
func BudgetFromSettings(settings map[string]any) SplitBudget {
	style := cleanStyleValues(settings)
	translation := style["max_line_chars"].(int) * 2 * style["max_lines"].(int)
	source := style["secondary_max_line_chars"].(int) * style["secondary_max_lines"].(int) * 5 / 6
	return SplitBudget{SourceWidth: clampSplitWidth(source), TranslationWidth: clampSplitWidth(translation)}
}

func clampSplitWidth(width int) int {
	return min(MaxSplitWidth, max(MinSplitWidth, width))
}

func (b SplitBudget) legacy() bool {
	return b.SourceWidth <= 0 && b.TranslationWidth <= 0
}

func budgetWidth(width int) int {
	if width <= 0 {
		return segmentation.DefaultMaxWidth
	}
	return clampSplitWidth(width)
}

// translation is the width a translation-only text is cut at.
func (b SplitBudget) translation() int {
	return budgetWidth(b.TranslationWidth)
}

// cueWidth is the SplitCue width for one stored segment: the source is cut
// narrower when its translation is relatively wider, so the translation
// pieces SplitCue divides along with it fit the translation budget too.
func (b SplitBudget) cueWidth(segment map[string]any) int {
	if b.legacy() {
		return segmentation.DefaultMaxWidth
	}
	// SplitCue reads only string texts; anything else counts as empty there.
	source, _ := segment["source_text"].(string)
	translated, _ := segment["translated_text"].(string)
	return segmentation.PairedWidth(budgetWidth(b.SourceWidth), b.translation(), source, translated)
}
