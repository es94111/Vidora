package web

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestTailOfTextCutsAtRuneBoundary guards the FFmpeg detail tail: a byte cut
// can split a multibyte character and garble the user-visible 422 message.
func TestTailOfTextCutsAtRuneBoundary(t *testing.T) {
	text := strings.Repeat("訊", 10) + "尾端"
	tail := tailOfText(text, 5)
	if !utf8.ValidString(tail) {
		t.Fatalf("tail %q is not valid UTF-8", tail)
	}
	if tail != "訊訊訊尾端" {
		t.Fatalf("tail = %q, want %q", tail, "訊訊訊尾端")
	}
	if got := tailOfText("短", 500); got != "短" {
		t.Fatalf("short text changed: %q", got)
	}
}

// TestMuxDetailScrubsServerPaths keeps viewer-facing FFmpeg errors free of
// the vidora-embed-* temp paths (parity with the audio export detail).
func TestMuxDetailScrubsServerPaths(t *testing.T) {
	detail := muxDetail(
		"fail: /tmp/vidora-embed-abc/source missing; /tmp/vidora-embed-abc/output",
		"/tmp/vidora-embed-abc/source", "/tmp/vidora-embed-abc/subtitle", "/tmp/vidora-embed-abc/output")
	if strings.Contains(detail, "vidora-embed") {
		t.Fatalf("detail leaks server paths: %q", detail)
	}
	if !strings.Contains(detail, "影片檔") || !strings.Contains(detail, "輸出檔") {
		t.Fatalf("detail lost the scrubbed labels: %q", detail)
	}
}
