package captions

import (
	"strings"
	"testing"
)

func TestExportVttEscapes(t *testing.T) {
	segments := []map[string]any{
		{"start_ms": 0, "end_ms": 1000,
			"source_text":     "A <b>x</b> & y\r\n\r\nnext\x00",
			"translated_text": ""},
	}
	rendered := Export(segments, "vtt", "original", nil, nil)
	want := "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nA &lt;b&gt;x&lt;/b&gt; &amp; y\n\u200b\nnext\n"
	if rendered != want {
		t.Errorf("vtt\n--- got ---\n%q\n--- want ---\n%q", rendered, want)
	}
}

func TestExportSrtKeepsPlainText(t *testing.T) {
	segments := []map[string]any{
		{"start_ms": 0, "end_ms": 1000, "source_text": "A <b> & y", "translated_text": ""},
	}
	rendered := Export(segments, "srt", "original", nil, nil)
	if !strings.Contains(rendered, "A <b> & y") {
		t.Errorf("srt must stay plain text:\n%q", rendered)
	}
}
