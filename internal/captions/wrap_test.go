package captions

import (
	"strings"
	"testing"
)

func TestWrapKeepsShortTextUntouched(t *testing.T) {
	if got := wrapCaptionText(" A:  literal ", 500, 20, 0, 0, false); got != " A:  literal " {
		t.Errorf("short text = %q, want it untouched", got)
	}
	if got := wrapCaptionText("第一行\n第二行", 500, 20, 0, 0, false); got != "第一行\n第二行" {
		t.Errorf("author breaks = %q, want them kept", got)
	}
}

func TestWrapBalancesLongText(t *testing.T) {
	text := strings.Repeat("字", 10)
	got := wrapCaptionText(text, 55, 10, 0, 0, false)
	lines := strings.Split(got, "\n")
	if len(lines) != 2 || strings.Join(lines, "") != text {
		t.Errorf("balanced wrap = %q, want two even lines", got)
	}
	if lines[0] != strings.Repeat("字", 5) {
		t.Errorf("first line = %q, want five characters", lines[0])
	}
}

func TestWrapProtectsOverrideTags(t *testing.T) {
	text := "{\\fs30}字字"
	if got := wrapCaptionText(text, 25, 10, 0, 0, true); got != text {
		t.Errorf("protected tags = %q, want one line with tags intact", got)
	}
}

func TestWrapHonoursCharacterLimit(t *testing.T) {
	text := strings.Repeat("字", 20)
	if got := wrapCaptionText(text, 5000, 10, 0, 32, false); got != strings.Repeat("字", 10)+"\n"+strings.Repeat("字", 10) {
		t.Errorf("16-character lines = %q, want two balanced lines of ten", got)
	}
	english := "Please do not close the application during export because the file may be lost"
	got := wrapCaptionText(english, 5000, 10, 0, 42, false)
	if strings.ReplaceAll(got, "\n", " ") != english {
		t.Fatalf("wrapped %q lost or moved text", got)
	}
	for _, line := range strings.Split(got, "\n") {
		if len([]rune(line)) > 42 {
			t.Errorf("line %q is longer than 42 characters", line)
		}
	}
	if got := wrapCaptionText(strings.Repeat("a", 50), 5000, 10, 0, 42, false); len(strings.Split(got, "\n")) != 2 {
		t.Errorf("a word longer than the line limit = %q, want it cut", got)
	}
}
