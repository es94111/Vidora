package captions

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestAssTime(t *testing.T) {
	cases := []struct {
		milliseconds int64
		want         string
	}{
		{0, "0:00:00.00"},
		{4, "0:00:00.00"},
		{5, "0:00:00.01"}, // round-half-up at the centisecond boundary
		{1504, "0:00:01.50"},
		{1505, "0:00:01.51"},
		{59999, "0:01:00.00"},
		{3600000, "1:00:00.00"},
		{3601230, "1:00:01.23"},
		{359999999, "100:00:00.00"}, // the hour field is not capped at two digits
		{-5, "0:00:00.00"},
	}
	for _, testCase := range cases {
		if got := assTime(testCase.milliseconds); got != testCase.want {
			t.Errorf("assTime(%d) = %q, want %q", testCase.milliseconds, got, testCase.want)
		}
	}
}

func TestAssColours(t *testing.T) {
	if got := assColour("#ffffff", "#000000"); got != "&H00FFFFFF" {
		t.Errorf("assColour white = %q", got)
	}
	if got := assColour("#0f0", "#000000"); got != "&H0000FF00" {
		t.Errorf("assColour short form = %q", got)
	}
	if got := assColour("nonsense", "#123456"); got != "&H00563412" {
		t.Errorf("assColour fallback = %q", got)
	}
	if got := assBackground("#111827", 78); got != "&H38271811" {
		t.Errorf("assBackground default = %q", got)
	}
	if got := assBackground("#111827", 100); got != "&H00271811" {
		t.Errorf("assBackground opaque = %q", got)
	}
	if got := assBackground("#111827", 0); got != "&HFF271811" {
		t.Errorf("assBackground transparent = %q", got)
	}
	if assBorderStyleValue("outline") != 1 || assBorderStyleValue("box") != 3 || assBorderStyleValue("other") != 3 {
		t.Error("border style mapping is wrong")
	}
}

func TestAssStyleColumns(t *testing.T) {
	// The default line cross-checks the parity fixture's style row.
	cleaned := cleanStyleValues(nil)
	defaults := assStyleColumns(cleaned, false)
	want := "Default,Arial,42,&H00FFFFFF,&H00FFFFFF,&H00000000,&H38271811," +
		"0,0,0,0,100,100,0,0,3,1,0,2,60,60,55,1"
	if got := assStyleLine(defaults); got != want {
		t.Errorf("default primary style line\n got %q\nwant %q", got, want)
	}
	secondary := assStyleColumns(cleaned, true)
	if secondary["Name"] != "English" || secondary["Fontsize"] != 30 || secondary["PrimaryColour"] != "&H00FF0000" {
		t.Errorf("default English style = %#v", secondary)
	}

	custom := assStyleColumns(cleanStyleValues(map[string]any{
		"font_size": 15, "bold": true, "border_style": "outline",
		"font_family": "Noto Sans TC, Bold{", "style_name": "標題,名{",
		"background_opacity": 0,
	}), false)
	if got := custom["Fontsize"]; got != 29 {
		t.Errorf("Fontsize = %v, want 29 (round half up from 28.5)", got)
	}
	if got := custom["Bold"]; got != -1 {
		t.Errorf("Bold = %v, want -1", got)
	}
	if got := custom["BorderStyle"]; got != 1 {
		t.Errorf("BorderStyle = %v, want 1", got)
	}
	if got := custom["Fontname"]; got != "Noto Sans TC Bold" {
		t.Errorf("Fontname = %v, want the comma and brace stripped", got)
	}
	if got := custom["Name"]; got != "標題名" {
		t.Errorf("Name = %v, want the comma and brace stripped", got)
	}
	if got := custom["BackColour"]; got != "&HFF271811" {
		t.Errorf("BackColour = %v, want a fully transparent box", got)
	}
}

func TestLegacySettingsBlobs(t *testing.T) {
	// A settings blob from before the nine-grid and before later fields
	// existed: the position choice maps onto its alignment, missing fields
	// fall back to the schema defaults, and stored strings are coerced the way
	// the Python validators did.
	style := cleanStyleValues(map[string]any{
		"position": "top", "font_size": "30", "bold": "yes",
		"font_family": "Noto Sans TC, Sans",
	})
	if got := style["caption_alignment"]; got != 8 {
		t.Errorf("caption_alignment = %v, want 8 from the legacy top position", got)
	}
	if got := style["font_size"]; got != 30 {
		t.Errorf("font_size = %v, want the stored string coerced to 30", got)
	}
	if got := style["bold"]; got != true {
		t.Errorf("bold = %v, want true", got)
	}
	if got := style["margin_v"]; got != 55 {
		t.Errorf("margin_v = %v, want the schema default", got)
	}
	columns := assStyleColumns(style, false)
	if got := columns["Alignment"]; got != 8 {
		t.Errorf("Alignment = %v, want 8", got)
	}
	if got := columns["Fontsize"]; got != 57 {
		t.Errorf("Fontsize = %v, want 57 (30 x 1.9)", got)
	}
	if got := columns["Fontname"]; got != "Noto Sans TC Sans" {
		t.Errorf("Fontname = %v, want the comma stripped", got)
	}
}

func TestExportAssBraces(t *testing.T) {
	segments := []map[string]any{
		{"start_ms": 0, "end_ms": 1000, "source_text": "字{級}測試", "translated_text": ""},
	}
	escaped := Export(segments, "ass", "original", nil, nil)
	if !strings.Contains(escaped, `字\{級\}測試`) {
		t.Errorf("default export must escape braces:\n%s", escaped)
	}

	segments[0]["source_text"] = "normal{\\fs40}large"
	live := Export(segments, "ass", "original", nil, map[string]any{"secondary_inline_font_scale": true})
	if !strings.Contains(live, `normal{\fs40}large`) {
		t.Errorf("inline font sizes must stay live:\n%s", live)
	}
}

var assTimestamp = regexp.MustCompile(`^\d+:\d{2}:\d{2}\.\d{2}$`)

// TestExportAssRoundTrip re-parses a generated document the way a consumer
// splits it: fixed header, 23 columns per language style, and events split on
// their first nine commas only, so commas inside text survive.
func TestExportAssRoundTrip(t *testing.T) {
	segments := []map[string]any{
		{"start_ms": 1000, "end_ms": 2500, "source_text": "甲,乙,丙", "translated_text": "上\n下"},
	}
	rendered := Export(segments, "ass", "bilingual", nil,
		map[string]any{"style_name": "MyStyle", "outline_width": 99, "secondary_font_size": 20, "max_lines": 2})
	for _, header := range []string{
		"[Script Info]", "ScriptType: v4.00+", "WrapStyle: 2", "ScaledBorderAndShadow: yes",
		"PlayResX: 1920", "PlayResY: 1080", "[V4+ Styles]", "[Events]", assEventsFormat,
	} {
		if !strings.Contains(rendered, header) {
			t.Errorf("missing %q in\n%s", header, rendered)
		}
	}
	styleLines := []string{}
	dialogues := []string{}
	for _, line := range strings.Split(rendered, "\n") {
		if strings.HasPrefix(line, "Style: ") {
			styleLines = append(styleLines, line)
		}
		if strings.HasPrefix(line, "Dialogue: ") {
			dialogues = append(dialogues, line)
		}
	}
	if len(styleLines) != 2 {
		t.Fatalf("got %d style lines, want Chinese and English styles:\n%s", len(styleLines), rendered)
	}
	for _, styleLine := range styleLines {
		if got := len(strings.Split(strings.TrimPrefix(styleLine, "Style: "), ",")); got != 23 {
			t.Errorf("style line has %d columns, want 23: %q", got, styleLine)
		}
	}
	if !strings.Contains(styleLines[0], "Style: MyStyle,") || !strings.Contains(styleLines[0], ",3,6,0,2,") {
		t.Errorf("Chinese style name or outline is wrong: %q", styleLines[0])
	}
	if !strings.Contains(styleLines[1], "Style: English,Arial,38,") {
		t.Errorf("English style should use independent size and name: %q", styleLines[1])
	}
	if len(dialogues) != 2 {
		t.Fatalf("got %d dialogue lines, want separate Chinese and English cues:\n%s", len(dialogues), rendered)
	}
	wantStyles := []string{"MyStyle", "English"}
	wantText := []string{`上\N下`, `甲,乙,丙`}
	for index, dialogue := range dialogues {
		fields := strings.SplitN(strings.TrimPrefix(dialogue, "Dialogue: "), ",", 10)
		if len(fields) != 10 {
			t.Fatalf("dialogue splits into %d fields, want 10: %q", len(fields), dialogue)
		}
		if !assTimestamp.MatchString(fields[1]) || !assTimestamp.MatchString(fields[2]) {
			t.Errorf("dialogue times %q / %q are not h:mm:ss.cc", fields[1], fields[2])
		}
		if fields[3] != wantStyles[index] || fields[8] != "" {
			t.Errorf("dialogue style/effect columns wrong: %q", dialogue)
		}
		if fields[9] != wantText[index] {
			t.Errorf("text field = %q, want %q", fields[9], wantText[index])
		}
		if rebuilt := "Dialogue: " + strings.Join(fields, ","); rebuilt != dialogue {
			t.Errorf("round trip changed the line:\n got %q\nwant %q", rebuilt, dialogue)
		}
	}
}

// assDialogues returns the time span and text of every Dialogue line.
func assDialogues(rendered string) [][3]string {
	var dialogues [][3]string
	for _, line := range strings.Split(rendered, "\n") {
		if !strings.HasPrefix(line, "Dialogue: ") {
			continue
		}
		fields := strings.SplitN(strings.TrimPrefix(line, "Dialogue: "), ",", 10)
		dialogues = append(dialogues, [3]string{fields[1], fields[2], fields[9]})
	}
	return dialogues
}

// The default style shows one 16-character line per page; a longer cue is
// balanced over pages that share its time by their text.
func TestExportAssPagesOneLineCues(t *testing.T) {
	segments := []map[string]any{
		{"start_ms": 0, "end_ms": 4000, "source_text": "", "translated_text": strings.Repeat("字", 40)},
	}
	got := assDialogues(Export(segments, "ass", "translated", nil, nil))
	want := [][3]string{
		{"0:00:00.00", "0:00:01.40", strings.Repeat("字", 14)},
		{"0:00:01.40", "0:00:02.80", strings.Repeat("字", 14)},
		{"0:00:02.80", "0:00:04.00", strings.Repeat("字", 12)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dialogues = %q, want %q", got, want)
	}
}

// An approved four-line cue has the same text and time span in all
// exports, even when ASS needs two pages to display it.
func TestDisplayPagesPreserveExportedCue(t *testing.T) {
	const source = "One\nTwo\nThree\nFour"
	segments := []map[string]any{{"start_ms": 1000, "end_ms": 6000, "source_text": source}}
	render := func(format string) string {
		return Export(segments, format, "original", nil, map[string]any{"secondary_max_lines": 2})
	}
	for _, format := range []string{"srt", "vtt"} {
		want := FormatTimestamp(1000, format == "srt") + " --> " + FormatTimestamp(6000, format == "srt") + "\n" + source
		if text := render(format); strings.Count(text, " --> ") != 1 || !strings.Contains(text, want) {
			t.Errorf("%s lost the source cue: %q", format, text)
		}
	}
	pages := assDialogues(render("ass"))
	if len(pages) != 2 || pages[0][0] != "0:00:01.00" || pages[0][1] != pages[1][0] || pages[1][1] != "0:00:06.00" ||
		strings.ReplaceAll(pages[0][2]+"\n"+pages[1][2], `\N`, "\n") != source {
		t.Fatalf("display pages changed the cue: %v", pages)
	}
}

func TestExportAssPagesUpToMaxLines(t *testing.T) {
	segments := []map[string]any{
		{"start_ms": 0, "end_ms": 4000, "source_text": "", "translated_text": strings.Repeat("字", 40)},
	}
	got := assDialogues(Export(segments, "ass", "translated", nil, map[string]any{"max_lines": 2}))
	want := [][3]string{
		{"0:00:00.00", "0:00:02.80", strings.Repeat("字", 14) + `\N` + strings.Repeat("字", 14)},
		{"0:00:02.80", "0:00:04.00", strings.Repeat("字", 12)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dialogues = %q, want %q", got, want)
	}
	english := []map[string]any{{
		"start_ms": 0, "end_ms": 6000, "translated_text": "",
		"source_text": "Please do not close the application during export because the file may be lost",
	}}
	for _, dialogue := range assDialogues(Export(english, "ass", "original", nil, nil)) {
		if length := len([]rune(dialogue[2])); length > 42 || strings.Contains(dialogue[2], `\N`) {
			t.Errorf("English page %q must be one line of at most 42 characters", dialogue[2])
		}
	}
}

// A cue too short to give every page one second stays one event: nothing is cut.
func TestExportAssKeepsShortCueWhole(t *testing.T) {
	segments := []map[string]any{
		{"start_ms": 0, "end_ms": 250, "source_text": "", "translated_text": strings.Repeat("字", 40)},
	}
	got := assDialogues(Export(segments, "ass", "translated", nil, nil))
	want := [][3]string{{"0:00:00.00", "0:00:00.25",
		strings.Repeat("字", 14) + `\N` + strings.Repeat("字", 14) + `\N` + strings.Repeat("字", 12)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dialogues = %q, want %q", got, want)
	}
}

// Live {\fs} blocks have no width, are never split, and a size set on one page
// still applies when the next page opens.
func TestExportAssPagesKeepInlineSizes(t *testing.T) {
	text := `{\fs60}` + strings.Repeat("大", 20) + `{\fs}` + strings.Repeat("小", 10)
	segments := []map[string]any{{"start_ms": 0, "end_ms": 3000, "source_text": "", "translated_text": text}}
	got := assDialogues(Export(segments, "ass", "translated", nil, map[string]any{"inline_font_scale": true}))
	want := [][3]string{
		{"0:00:00.00", "0:00:01.50", `{\fs60}` + strings.Repeat("大", 15)},
		{"0:00:01.50", "0:00:03.00", `{\fs60}` + strings.Repeat("大", 5) + `{\fs}` + strings.Repeat("小", 10)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dialogues = %q, want %q", got, want)
	}
}
