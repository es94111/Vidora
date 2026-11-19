package captions

import (
	"strings"
	"testing"
)

func TestParseAssTranscript(t *testing.T) {
	text := strings.Join([]string{
		"[Script Info]",
		"ScriptType: v4.00+",
		"; 這行註解會被忽略",
		"",
		"[V4+ Styles]",
		"Format: Name, Fontname, Fontsize",
		"Style: Default,Arial,42",
		"",
		"[Events]",
		"Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text",
		"Comment: 0,0:00:00.00,0:00:01.00,Default,,0,0,0,,忽略我",
		`Dialogue: 0,0:00:01.25,0:00:02.50,Default,,0,0,0,,第一行\N第二行\h尾巴`,
		`Dialogue: 2,0:00:03.00,0:00:04.00,Default,,0,0,0,,{\an8\pos(1,2)}標題\{後面\}`,
		`Dialogue: 1,0:00:05.00,0:00:06.00,Default,,0,0,0,,甲,乙,丙\{保留\}`,
		`Dialogue: 0,0:00:07.00,0:00:08.00,Default,,0,0,0,,normal{\fs40}large`,
	}, "\n")
	segments, err := ParseTranscript(text, "subs.ass", 10000)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := []struct {
		start, end int64
		text       string
	}{
		{1250, 2500, "第一行\n第二行 尾巴"},
		{3000, 4000, "標題{後面}"},
		{5000, 6000, "甲,乙,丙{保留}"},
		{7000, 8000, "normal{\\fs40}large"},
	}
	if len(segments) != len(want) {
		t.Fatalf("segments = %d, want %d: %+v", len(segments), len(want), segments)
	}
	for index, expected := range want {
		segment := segments[index]
		if toInt64Value(segment["start_ms"]) != expected.start || toInt64Value(segment["end_ms"]) != expected.end {
			t.Errorf("segment %d times = %v..%v, want %d..%d",
				index, segment["start_ms"], segment["end_ms"], expected.start, expected.end)
		}
		if got := segment["source_text"]; got != expected.text {
			t.Errorf("segment %d text = %q, want %q", index, got, expected.text)
		}
	}
}

func TestParseAssCustomColumns(t *testing.T) {
	text := strings.Join([]string{
		"[Events]",
		"Format: Start, End, Text",
		"Dialogue: 0:00:01.5,0:00:02.00,你好,世界",
	}, "\n")
	segments, err := ParseTranscript(text, "subs.ssa", 10000)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(segments) != 1 || segments[0]["source_text"] != "你好,世界" {
		t.Fatalf("segments = %+v", segments)
	}
	if toInt64Value(segments[0]["start_ms"]) != 1500 || toInt64Value(segments[0]["end_ms"]) != 2000 {
		t.Fatalf("times = %v..%v", segments[0]["start_ms"], segments[0]["end_ms"])
	}
}

func TestParseDetectsAssWithoutTheName(t *testing.T) {
	text := "[Script Info]\n\n[Events]\nDialogue: 0,0:00:00.00,0:00:01.00,Default,,0,0,0,,你好"
	segments, err := ParseTranscript(text, "notes.txt", 10000)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(segments) != 1 || segments[0]["source_text"] != "你好" {
		t.Fatalf("segments = %+v", segments)
	}
	// A JSON array must still import as JSON, not trip the ASS sniff.
	json, err := ParseTranscript(`[{"start_ms": 0, "end_ms": 1000, "text": "嗨"}]`, "x.txt", 10000)
	if err != nil || len(json) != 1 || json[0]["source_text"] != "嗨" {
		t.Fatalf("json import = %+v (%v)", json, err)
	}
}

func TestParseVttDecodesEntities(t *testing.T) {
	text := "WEBVTT\n\n00:00.000 --> 00:01.000\nA &lt;b&gt; &amp; y &nbsp;&#x3042;&unknown;\n\n00:01.000 --> 00:02.000\n上\n\u200b\n下"
	segments, err := ParseTranscript(text, "subs.vtt", 10000)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(segments) != 2 {
		t.Fatalf("segments = %+v", segments)
	}
	if got := segments[0]["source_text"]; got != "A <b> & y \u00a0あ&unknown;" {
		t.Errorf("first cue = %q", got)
	}
	if got := segments[1]["source_text"]; got != "上\n\n下" {
		t.Errorf("second cue = %q, want the blank line restored", got)
	}
}

func TestParseSrtKeepsEntities(t *testing.T) {
	text := "1\n00:00:00,000 --> 00:00:01,000\nA &lt;b&gt;"
	segments, err := ParseTranscript(text, "subs.srt", 10000)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := segments[0]["source_text"]; got != "A &lt;b&gt;" {
		t.Errorf("srt text = %q, want it untouched", got)
	}
}

// The exporters and the importer must round-trip author text exactly; the
// times stay exact because they land on whole centiseconds. Two lines fit
// one page here, so the cue is not paged into separate events.
func TestExportImportRoundTrip(t *testing.T) {
	assSegments := []map[string]any{
		{"start_ms": 1000, "end_ms": 2500, "source_text": "甲,乙\n字{級} 與 normal{\\fs40}large", "translated_text": ""},
	}
	assOut := Export(assSegments, "ass", "original", nil, map[string]any{"secondary_max_lines": 2})
	assBack, err := ParseTranscript(assOut, "out.ass", 10000)
	if err != nil {
		t.Fatalf("ass round trip: %v", err)
	}
	if len(assBack) != 1 || assBack[0]["source_text"] != assSegments[0]["source_text"] {
		t.Fatalf("ass round trip = %+v\n--- file ---\n%s", assBack, assOut)
	}
	if toInt64Value(assBack[0]["start_ms"]) != 1000 || toInt64Value(assBack[0]["end_ms"]) != 2500 {
		t.Fatalf("ass round trip times = %v..%v", assBack[0]["start_ms"], assBack[0]["end_ms"])
	}

	vttSegments := []map[string]any{
		{"start_ms": 1000, "end_ms": 2500, "source_text": "x <b> & y\n\nz", "translated_text": ""},
	}
	vttOut := Export(vttSegments, "vtt", "original", nil, nil)
	vttBack, err := ParseTranscript(vttOut, "out.vtt", 10000)
	if err != nil {
		t.Fatalf("vtt round trip: %v", err)
	}
	if len(vttBack) != 1 || vttBack[0]["source_text"] != vttSegments[0]["source_text"] {
		t.Fatalf("vtt round trip = %+v\n--- file ---\n%q", vttBack, vttOut)
	}
}
