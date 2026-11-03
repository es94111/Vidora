package captions

import (
	"strings"
	"testing"
)

func TestWrapKeepsShortTextUntouched(t *testing.T) {
	if got := wrapCaptionText(" A:  literal ", 500, 20, 0, false); got != " A:  literal " {
		t.Errorf("short text = %q, want it untouched", got)
	}
	if got := wrapCaptionText("第一行\n第二行", 500, 20, 0, false); got != "第一行\n第二行" {
		t.Errorf("author breaks = %q, want them kept", got)
	}
}

func TestWrapBalancesLongText(t *testing.T) {
	text := strings.Repeat("字", 10)
	got := wrapCaptionText(text, 55, 10, 0, false)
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
	if got := wrapCaptionText(text, 25, 10, 0, true); got != text {
		t.Errorf("protected tags = %q, want one line with tags intact", got)
	}
}
