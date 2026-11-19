package segmentation

import (
	"strings"
	"testing"
)

// PairedWidth narrows the source cut exactly when its translation is
// relatively wider, so SplitCue's proportional translation pieces fit the
// translation width too.
func TestPairedWidth(t *testing.T) {
	cases := []struct {
		name       string
		source     string
		translated string
		want       int
	}{
		{"source only keeps the source width", "Save the file, then restart the app.", "", 35},
		{"translation only uses the translation width", "", "先儲存檔案，再重新啟動應用程式。", 32},
		{"wider translation narrows the source", strings.Repeat("a", 30), strings.Repeat("字", 20), 24},
		{"narrower translation keeps the source width", strings.Repeat("a", 100), "字", 35},
		{"never narrower than the floor", "ab", strings.Repeat("字", 50), MinPairedWidth},
		{"a blank source counts as translation only", "   ", "  ", 32},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := PairedWidth(35, 32, testCase.source, testCase.translated); got != testCase.want {
				t.Errorf("PairedWidth = %d, want %d", got, testCase.want)
			}
		})
	}
}
