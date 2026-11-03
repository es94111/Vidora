package captions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// parityCase is one row of ass_parity.json: an input of the retired
// vidora/captions.py exporters together with the exact bytes they produced.
type parityCase struct {
	Name            string           `json:"name"`
	Language        string           `json:"language"`
	Style           map[string]any   `json:"style"`
	Segments        []map[string]any `json:"segments"`
	TranslationCues []map[string]any `json:"translation_cues"`
	ExpectedAss     string           `json:"expected_ass"`
	ExpectedVtt     string           `json:"expected_vtt"`
	ExpectedSrt     string           `json:"expected_srt"`
}

// TestExportParity keeps the exporters byte-identical to the retired Python
// outputs. The fixture times are multiples of 10 ms so Python's truncated
// centiseconds and the documented round-half-up quantisation agree exactly;
// rounding itself is covered by TestAssTime, and the WebVTT escape rules by
// TestExportVttEscapes.
func TestExportParity(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "ass_parity.json"))
	if err != nil {
		t.Fatalf("read parity fixture: %v", err)
	}
	var cases []parityCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("decode parity fixture: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("parity fixture has no cases")
	}
	for _, testCase := range cases {
		t.Run(testCase.Name, func(t *testing.T) {
			if got := Export(testCase.Segments, "ass", testCase.Language,
				testCase.TranslationCues, testCase.Style); got != testCase.ExpectedAss {
				t.Errorf("ass mismatch\n--- got ---\n%s\n--- want ---\n%s", got, testCase.ExpectedAss)
			}
			if got := Export(testCase.Segments, "vtt", testCase.Language,
				testCase.TranslationCues, testCase.Style); got != testCase.ExpectedVtt {
				t.Errorf("vtt mismatch\n--- got ---\n%s\n--- want ---\n%s", got, testCase.ExpectedVtt)
			}
			if got := Export(testCase.Segments, "srt", testCase.Language,
				testCase.TranslationCues, testCase.Style); got != testCase.ExpectedSrt {
				t.Errorf("srt mismatch\n--- got ---\n%s\n--- want ---\n%s", got, testCase.ExpectedSrt)
			}
		})
	}
}
