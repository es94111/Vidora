package captions

import (
	"reflect"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/segmentation"
)

func TestBudgetFromSettings(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]any
		want     SplitBudget
	}{
		// 42 English characters on one line count 35 DisplayWidth units (the
		// spaces are not counted); 16 Chinese characters count 32.
		{"defaults show one line", nil, SplitBudget{SourceWidth: 35, TranslationWidth: 32}},
		{"lines and characters multiply", map[string]any{
			"max_line_chars": 20, "max_lines": 2, "secondary_max_line_chars": 60, "secondary_max_lines": 2,
		}, SplitBudget{SourceWidth: 100, TranslationWidth: 80}},
		{"large styles stop at the ceiling", map[string]any{
			"max_line_chars": 40, "max_lines": 3, "secondary_max_line_chars": 120, "secondary_max_lines": 3,
		}, SplitBudget{SourceWidth: MaxSplitWidth, TranslationWidth: MaxSplitWidth}},
		{"out-of-range values are bounded by the schema", map[string]any{
			"max_line_chars": 1, "max_lines": 0, "secondary_max_line_chars": "5", "secondary_max_lines": -3,
		}, SplitBudget{SourceWidth: 20, TranslationWidth: 20}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := BudgetFromSettings(testCase.settings); got != testCase.want {
				t.Errorf("BudgetFromSettings = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

// assertCutWidths checks one sentence's pieces against a cut width: every
// piece fits it except the sentence's last, which may keep the splitter's
// 1.35x tail grace instead of leaving a lone fragment.
func assertCutWidths(t *testing.T, label string, texts []string, limit int) {
	t.Helper()
	for index, text := range texts {
		width := segmentation.DisplayWidth(text)
		allowed := limit
		if index == len(texts)-1 {
			allowed = int(float64(limit) * 1.35)
		}
		if width > allowed {
			t.Errorf("%s piece %d %q is %d wide, want <= %d", label, index, text, width, allowed)
		}
	}
}

func fieldTexts(pieces []map[string]any, key string) []string {
	texts := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		if text := strings.TrimSpace(stringOf(piece[key])); text != "" {
			texts = append(texts, text)
		}
	}
	return texts
}

func TestSentenceSplitDefaultBudgetCutsToOneLine(t *testing.T) {
	budget := BudgetFromSettings(nil)
	// A run-on translation with no punctuation: 40 characters, 80 units.
	translationOnly := []map[string]any{{
		"id": 1, "start_ms": 0, "end_ms": 6000, "source_text": "",
		"translated_text": strings.Repeat("字", 40),
	}}
	pieces, _ := SentenceSplit(translationOnly, nil, budget)
	texts := fieldTexts(pieces, "translated_text")
	if len(texts) != 3 || strings.Join(texts, "") != strings.Repeat("字", 40) {
		t.Fatalf("translation pieces = %q, want 3 pieces holding every character", texts)
	}
	for index, text := range texts {
		if width := segmentation.DisplayWidth(text); width > budget.TranslationWidth {
			t.Errorf("translation piece %d is %d wide, want <= %d", index, width, budget.TranslationWidth)
		}
	}

	sourceOnly := []map[string]any{{
		"id": 2, "start_ms": 0, "end_ms": 8000,
		"source_text": "When you update the settings you should back up the original file " +
			"before you restart the application on every machine you manage",
		"translated_text": "",
	}}
	pieces, _ = SentenceSplit(sourceOnly, nil, budget)
	sources := fieldTexts(pieces, "source_text")
	if len(sources) < 3 {
		t.Fatalf("source pieces = %q, want the sentence cut into one-line pieces", sources)
	}
	assertCutWidths(t, "source", sources, budget.SourceWidth)
}

// The tail grace is not a budget leak: a sentence just over the width keeps
// its last few characters instead of showing them alone.
func TestSentenceSplitDefaultBudgetKeepsTailGrace(t *testing.T) {
	text := strings.Repeat("字", 18) + "。"
	pieces, _ := SentenceSplit([]map[string]any{{
		"id": 1, "start_ms": 0, "end_ms": 4000, "source_text": "", "translated_text": text,
	}}, nil, BudgetFromSettings(nil))
	if len(pieces) != 1 || stringOf(pieces[0]["translated_text"]) != text {
		t.Fatalf("pieces = %+v, want the graced sentence kept whole", pieces)
	}
	if width := segmentation.DisplayWidth(text); width <= 32 || float64(width) > 32*1.35 {
		t.Fatalf("fixture width %d must sit inside the grace band", width)
	}
}

// A wordy translation narrows its source cut, so the translation pieces that
// travel with the source pieces fit their own budget too.
func TestSentenceSplitPairsTheTranslationBudget(t *testing.T) {
	budget := BudgetFromSettings(nil)
	pieces, cues := SentenceSplit([]map[string]any{{
		"id": 1, "start_ms": 0, "end_ms": 9000,
		"source_text":     "Back up the original file and then restart the application",
		"translated_text": "請先把原始檔案完整備份到另一個安全的位置然後再重新啟動這個應用程式並確認所有設定都已經正確載入",
	}}, nil, budget)
	if len(pieces) < 3 {
		t.Fatalf("pieces = %d, want the source cut to pair with its wordy translation", len(pieces))
	}
	translations := fieldTexts(pieces, "translated_text")
	if cues != nil {
		translations = fieldTexts(cues, "text")
	}
	if strings.Join(translations, "") != "請先把原始檔案完整備份到另一個安全的位置然後再重新啟動這個應用程式並確認所有設定都已經正確載入" {
		t.Fatalf("translations = %q, want every character exactly once", translations)
	}
	for index, text := range translations {
		if width := segmentation.DisplayWidth(text); width > int(float64(budget.TranslationWidth)*1.35) {
			t.Errorf("translation %d %q is %d wide, want within the translation budget", index, text, width)
		}
	}
}

// The zero budget is the legacy 68-unit cut (still narrowed by the
// seven-second rule for long cues), with no pairing between the languages.
func TestSentenceSplitZeroBudgetKeepsLegacyWidth(t *testing.T) {
	segment := map[string]any{
		"id": 1, "start_ms": 0, "end_ms": 10000,
		"source_text":     "Back up the original file and then restart the application",
		"translated_text": strings.Repeat("字", 60),
	}
	legacy, err := segmentation.SplitCue(cloneMap(segment), segmentation.DefaultMaxSeconds, segmentation.DefaultMaxWidth)
	if err != nil {
		t.Fatalf("SplitCue: %v", err)
	}
	pieces, _ := SentenceSplit([]map[string]any{segment}, nil, SplitBudget{})
	if got, want := fieldTexts(pieces, "source_text"), fieldTexts(legacy, "source_text"); !reflect.DeepEqual(got, want) {
		t.Errorf("zero budget sources = %q, want legacy %q", got, want)
	}
	paired, _ := SentenceSplit([]map[string]any{segment}, nil, BudgetFromSettings(nil))
	if len(paired) <= len(pieces) {
		t.Errorf("default budget pieces = %d, want more than the legacy %d", len(paired), len(pieces))
	}
}

func TestSentenceSplitFollowsCaptionSettings(t *testing.T) {
	segments := []map[string]any{{
		"id": 1, "start_ms": 0, "end_ms": 9000, "source_text": "",
		"translated_text": strings.Repeat("字", 50),
	}}
	narrow, _ := SentenceSplit(segments, nil, BudgetFromSettings(nil))
	wide, _ := SentenceSplit(segments, nil, BudgetFromSettings(map[string]any{"max_line_chars": 30, "max_lines": 2}))
	if len(narrow) != 3 {
		t.Errorf("default budget pieces = %d, want 3", len(narrow))
	}
	assertCutWidths(t, "default", fieldTexts(narrow, "translated_text"), 32)
	if len(wide) != 1 {
		t.Errorf("60-character budget pieces = %d, want the 50 characters kept together", len(wide))
	}
}
