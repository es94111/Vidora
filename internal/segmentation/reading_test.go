package segmentation

import (
	"strings"
	"testing"
)

func TestReadingCutGuards(t *testing.T) {
	for _, term := range []string{"scheduleNextAnimationFrame", "12,345", "0.75%", "57 kg", "驚人", "程式碼", "v3.12.4"} {
		text := "測試資料" + term + "然後繼續看下一行"
		layout := newTextLayout(text)
		for width := 10; width <= 22; width++ {
			var parts []string
			for _, span := range splitSpan(layout, [2]int{0, len(layout.runes)}, width) {
				parts = append(parts, layout.slice(span[0], span[1]))
			}
			if !strings.Contains(strings.Join(parts, "|"), term) {
				t.Fatalf("%s split at %d: %q", term, width, parts)
			}
		}
		if parts := SplitText(text, 2, []int{1, 1}); !strings.Contains(strings.Join(parts, "|"), term) {
			t.Fatal(parts)
		}
	}
}
