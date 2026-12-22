package store

import "testing"

func TestURLImportReviewDefault(t *testing.T) {
	if got := urlImportParams("https://example.test/v", "", ProcessingQuality{})["review_rounds"]; got != 2 {
		t.Fatal(got)
	}
	for _, n := range []int{0, 1, 2} {
		if got := urlImportParams("https://example.test/v", "", ProcessingQuality{ReviewRounds: &n})["review_rounds"]; got != n {
			t.Fatal(got)
		}
	}
}

func TestURLImportCorrectionPasses(t *testing.T) {
	if got, pinned := urlImportParams("https://example.test/v", "", ProcessingQuality{})["ai_correction"]; pinned {
		t.Fatalf("an import that chose nothing must follow the deployment default, got %v", got)
	}
	for _, n := range []int{0, 3, 7} {
		params := urlImportParams("https://example.test/v", "", ProcessingQuality{CorrectionPasses: &n})
		if got := params["ai_correction"].(map[string]any)["passes"]; got != n {
			t.Fatalf("passes = %v, want %d", got, n)
		}
	}
}

// Confirming a playlist twice returns the first outcome only when the second
// request asks for the same amount of review.
func TestProcessingQualityMatches(t *testing.T) {
	zero, two, seven := 0, 2, 7
	stored := map[string]any{"review_rounds": float64(2), "ai_correction": map[string]any{"passes": float64(7)}}
	bare := map[string]any{"review_rounds": float64(2)}
	for name, tc := range map[string]struct {
		quality ProcessingQuality
		params  map[string]any
		want    bool
	}{
		"nothing chosen":             {ProcessingQuality{}, stored, true},
		"same choices":               {ProcessingQuality{ReviewRounds: &two, CorrectionPasses: &seven}, stored, true},
		"other review":               {ProcessingQuality{ReviewRounds: &zero}, stored, false},
		"other limit":                {ProcessingQuality{CorrectionPasses: &two}, stored, false},
		"off is not the default":     {ProcessingQuality{CorrectionPasses: &zero}, bare, false},
		"limit added on the retry":   {ProcessingQuality{CorrectionPasses: &seven}, bare, false},
		"job from an older release":  {ProcessingQuality{}, bare, true},
		"no jobs were ever recorded": {ProcessingQuality{}, nil, true},
	} {
		if got := tc.quality.matches(tc.params); got != tc.want {
			t.Errorf("%s: matches = %v, want %v", name, got, tc.want)
		}
	}
}
