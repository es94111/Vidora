package store

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// captionNormalisationCases mirror the hostile inputs the Node caption harness
// must normalise the same way the server does.
var captionNormalisationCases = []map[string]any{
	{},
	{"position": "top"},
	{"position": "middle", "caption_alignment": ""},
	{"caption_alignment": "7.9", "font_size": "25.9", "spacing": "-2.9"},
	{"font_size": "invalid", "background_opacity": float64(-1), "rotation": float64(900), "scale_x": float64(9999)},
	{"bold": "yes", "italic": "false", "underline": "ON", "strikeout": float64(0),
		"inline_font_scale": "true", "border_style": " OUTLINE "},
	{"font_color": " #AbC ", "outline_color": "#ABCDEF", "secondary_color": "invalid",
		"background_color": "red;}@import url(https://invalid)"},
	{"font_family": "  Noto\nSans ,{TC}\\ ", "style_name": " A,{B}\\ ", "encoding": "134"},
	{"font_family": strings.Repeat("中文字型", 30), "style_name": strings.Repeat("a", 100),
		"margin_l": "1e2", "margin_r": float64(-900), "margin_v": "200.5"},
}

// TestCaptionNormalisationFixture keeps the harness parity cases in step with
// CleanCaptionStyle; `position` is excluded because the client derives it.
func TestCaptionNormalisationFixture(t *testing.T) {
	cases := make([]map[string]any, 0, len(captionNormalisationCases))
	for _, settings := range captionNormalisationCases {
		expected := CleanCaptionStyle(settings)
		delete(expected, "position")
		cases = append(cases, map[string]any{"settings": settings, "expected": expected})
	}
	want, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		t.Fatalf("marshal cases: %v", err)
	}
	want = append(want, '\n')
	path := filepath.Join("..", "..", "tests", "frontend", "fixtures", "captions-normalisation.json")
	if os.Getenv("UPDATE_FIXTURES") != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create fixture directory: %v", err)
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatalf("write fixture: %v", err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; rerun with UPDATE_FIXTURES=1", path)
	}
}
