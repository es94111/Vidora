package captions

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The ASS exporter, ported from export_ass(), ass_style() and their helpers in
// vidora/captions.py. The file is ASS v4+ with WrapStyle: 2: every line break
// is chosen by wrapCaptionText, the player never re-flows the text. A cue
// longer than its style's line budget is shown as consecutive pages, exactly
// like the in-app player pages it.

// assPlayResX is the style canvas width; font sizes are ASS points on it.
const assPlayResX = 1920

// assStyleLineColumns is the fixed modern v4+ style column order.
var assStyleLineColumns = []string{
	"Name", "Fontname", "Fontsize", "PrimaryColour", "SecondaryColour", "OutlineColour",
	"BackColour", "Bold", "Italic", "Underline", "StrikeOut", "ScaleX", "ScaleY", "Spacing",
	"Angle", "BorderStyle", "Outline", "Shadow", "Alignment", "MarginL", "MarginR", "MarginV",
	"Encoding",
}

// assEventsFormat is the fixed v4+ events column order.
const assEventsFormat = "Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text"

// assBraceEscapes turns a stray brace into a literal one. libass renders the
// backslashed forms as plain text instead of opening an override block.
var assBraceEscapes = strings.NewReplacer("{", `\{`, "}", `\}`)

// assMinPageMS is the shortest page a paged cue may show; a cue too short to
// give every page this long stays one event with every line (no text is ever
// dropped).
const assMinPageMS = 1000

// assOverrideBlock matches one {...} override block; assFontSizeOverride one
// inline {\fs} size (or its bare reset) that a later page must inherit.
var (
	assOverrideBlock    = regexp.MustCompile(`\{[^}]*\}`)
	assFontSizeOverride = regexp.MustCompile(`\{\\fs(\d+(?:\.\d+)?)?\}`)
)

var styleColourPattern = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// assTime renders milliseconds as ASS h:mm:ss.cc. Centiseconds are the
// format's precision, so times are quantised with round-half-up to the
// nearest centisecond — one fixed policy for both start and end.
func assTime(milliseconds int64) string {
	if milliseconds < 0 {
		milliseconds = 0
	}
	centiseconds := (milliseconds + 5) / 10
	hours := centiseconds / 360000
	minutes := (centiseconds % 360000) / 6000
	seconds := (centiseconds % 6000) / 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", hours, minutes, seconds, centiseconds%100)
}

// parseHexColour reads #rgb or #rrggbb into its 8-bit channels.
func parseHexColour(text string) (red, green, blue int, ok bool) {
	if len(text) == 4 && strings.HasPrefix(text, "#") {
		text = "#" + string([]byte{text[1], text[1], text[2], text[2], text[3], text[3]})
	}
	if len(text) != 7 || !strings.HasPrefix(text, "#") {
		return 0, 0, 0, false
	}
	values := make([]int, 3)
	for index := range values {
		parsed, err := strconv.ParseInt(text[1+index*2:3+index*2], 16, 32)
		if err != nil {
			return 0, 0, 0, false
		}
		values[index] = int(parsed)
	}
	return values[0], values[1], values[2], true
}

// assColour converts #rrggbb to ASS &H00BBGGRR (fully opaque).
func assColour(value, fallback string) string {
	red, green, blue, ok := parseHexColour(strings.TrimSpace(value))
	if !ok {
		red, green, blue, _ = parseHexColour(fallback)
	}
	return fmt.Sprintf("&H00%02X%02X%02X", blue, green, red)
}

// assBackground renders the caption box as &HAABBGGRR. ASS alpha 00 is opaque
// and FF fully transparent, so the stored opacity percentage inverts into the
// alpha channel.
func assBackground(value string, transparency int) string {
	base := assColour(value, "#111827")
	percent := float64(transparency)
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	alpha := int(math.Round((100 - percent) / 100 * 255))
	return fmt.Sprintf("&H%02X%s", alpha, base[4:])
}

// assBorderStyleValue is 1 (outline and shadow) or 3 (opaque box); 3 is the
// default.
func assBorderStyleValue(value string) int {
	if strings.EqualFold(strings.TrimSpace(value), "outline") {
		return 1
	}
	return 3
}

// styleFloat converts the JSON-ish values a settings blob can hold.
func styleFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

// styleBoundedInt: floats are truncated, anything unusable becomes the
// default, and the result is always inside the bounds.
func styleBoundedInt(value any, fallback, low, high int) int {
	number, ok := styleFloat(value)
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) {
		return fallback
	}
	clamped := int(number)
	if clamped < low {
		clamped = low
	}
	if clamped > high {
		clamped = high
	}
	return clamped
}

// styleBoundedBool mirrors bounded_bool: an unrecognised string is false, not
// "truthy".
func styleBoundedBool(value any) bool {
	if text, ok := value.(string); ok {
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "1", "true", "yes", "on":
			return true
		default:
			return false
		}
	}
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	default:
		return true
	}
}

func styleBoundedColour(value any, fallback string) string {
	text := strings.TrimSpace(stringOf(value))
	if styleColourPattern.MatchString(text) {
		return strings.ToLower(text)
	}
	return fallback
}

// styleBoundedText collapses whitespace and truncates by rune count, because
// the stored value is a display string, not a byte buffer.
func styleBoundedText(value any, fallback string, limit int) string {
	text := strings.Join(strings.Fields(stringOf(value)), " ")
	if limit > 0 {
		runes := []rune(text)
		if len(runes) > limit {
			text = string(runes[:limit])
		}
	}
	if text == "" {
		return fallback
	}
	return text
}

// styleNameReplacer removes the characters that would break an ASS style
// line: a comma would add a column, braces and backslashes would open or
// escape inside an override block.
var styleNameReplacer = strings.NewReplacer(",", "", "{", "", "}", "", `\`, "")

func styleBoundedName(value any, fallback string, limit int) string {
	text := strings.TrimSpace(styleNameReplacer.Replace(styleBoundedText(value, fallback, limit)))
	if text == "" {
		return fallback
	}
	return text
}

// styleAlignment is alignment_from_settings: the stored nine-grid alignment,
// or the legacy top/middle/bottom position choice.
func styleAlignment(settings map[string]any) int {
	fallback := map[string]int{"bottom": 2, "middle": 5, "top": 8}[strings.ToLower(strings.TrimSpace(stringOf(settings["position"])))]
	if fallback == 0 {
		fallback = 2
	}
	if raw, present := settings["caption_alignment"]; present && raw != nil && stringOf(raw) != "" {
		return styleBoundedInt(raw, fallback, 1, 9)
	}
	return fallback
}

// cleanStyleValues validates every style field against StyleSchema, in schema
// order, so a value the server accepted is exactly the value the ASS file
// receives.
func cleanStyleValues(settings map[string]any) map[string]any {
	if settings == nil {
		settings = map[string]any{}
	}
	style := make(map[string]any, len(StyleSchema))
	for _, field := range StyleSchema {
		raw, present := settings[field.Key]
		switch field.Type {
		case "int":
			style[field.Key] = styleBoundedInt(raw, field.Default.(int), field.Min, field.Max)
		case "bool":
			if !present {
				raw = field.Default
			}
			style[field.Key] = styleBoundedBool(raw)
		case "colour":
			style[field.Key] = styleBoundedColour(raw, field.Default.(string))
		case "choice":
			chosen := strings.ToLower(strings.TrimSpace(stringOf(raw)))
			known := false
			for _, choice := range field.Choices {
				if chosen == choice.Value {
					known = true
					break
				}
			}
			if !known {
				chosen = field.Default.(string)
			}
			style[field.Key] = chosen
		default:
			limit := field.MaxLength
			if limit == 0 {
				limit = 64
			}
			if field.SafeName {
				style[field.Key] = styleBoundedName(raw, field.Default.(string), limit)
			} else {
				style[field.Key] = styleBoundedText(raw, field.Default.(string), limit)
			}
		}
	}
	style["caption_alignment"] = styleAlignment(settings)
	return style
}

// assStyleColumns maps the stored caption style onto the ASS style columns.
// Every StyleSchema field that names an ASS column is taken from the validated
// value, so the exported file, an embedded copy and the on-screen presentation
// all start from the same numbers.
func assStyleColumns(style map[string]any, secondary bool) map[string]any {
	columns := make(map[string]any, len(assStyleLineColumns))
	for _, field := range StyleSchema {
		isSecondary := strings.HasPrefix(field.Key, "secondary_")
		if field.Key == "secondary_color" {
			isSecondary = true
		}
		if field.ASS == "" || isSecondary != secondary {
			continue
		}
		value := style[field.Key]
		switch {
		case field.Type == "bool":
			// ASS uses -1 for "on" and 0 for "off".
			if value.(bool) {
				columns[field.ASS] = -1
			} else {
				columns[field.ASS] = 0
			}
		case field.Type == "colour":
			columns[field.ASS] = assColour(value.(string), field.Default.(string))
		case field.Key == "border_style" || field.Key == "secondary_border_style":
			columns[field.ASS] = assBorderStyleValue(value.(string))
		case field.Key == "background_color" || field.Key == "background_opacity" || field.Key == "secondary_background_color" || field.Key == "secondary_background_opacity":
			// The background box is the one column that needs two settings at
			// once; applied below.
		case field.HasScale:
			columns[field.ASS] = int(math.Round(float64(value.(int)) * field.Scale))
		default:
			columns[field.ASS] = value
		}
	}
	backgroundColor, backgroundOpacity := "background_color", "background_opacity"
	if secondary {
		backgroundColor, backgroundOpacity = "secondary_background_color", "secondary_background_opacity"
	}
	columns["BackColour"] = assBackground(style[backgroundColor].(string), style[backgroundOpacity].(int))
	if _, ok := columns["SecondaryColour"]; !ok {
		columns["SecondaryColour"] = columns["PrimaryColour"]
	}
	return columns
}

// assStyleLine renders the [V4+ Styles] row in the fixed column order.
func assStyleLine(columns map[string]any) string {
	parts := make([]string, 0, len(assStyleLineColumns))
	for _, column := range assStyleLineColumns {
		parts = append(parts, fmt.Sprint(columns[column]))
	}
	return strings.Join(parts, ",")
}

// exportAss renders independent Chinese (primary) and English (secondary)
// styles and events. The language selector retains its existing meaning:
// translated = Chinese, original = English, bilingual = both.
func exportAss(segments []map[string]any, language string, settings map[string]any,
	translationCues []map[string]any) string {
	style := cleanStyleValues(settings)
	primaryColumns := assStyleColumns(style, false)
	secondaryColumns := assStyleColumns(style, true)
	lines := []string{
		"[Script Info]",
		"ScriptType: v4.00+",
		"WrapStyle: 2",
		"ScaledBorderAndShadow: yes",
		fmt.Sprintf("PlayResX: %d", assPlayResX),
		"PlayResY: 1080",
		"",
		"[V4+ Styles]",
		"Format: " + strings.Join(assStyleLineColumns, ", "),
		"Style: " + assStyleLine(primaryColumns),
		"Style: " + assStyleLine(secondaryColumns),
		"",
		"[Events]",
		assEventsFormat,
	}
	type styledCue struct {
		cue   Cue
		name  string
		style map[string]any
		order int
	}
	var cues []styledCue
	if language != "original" {
		for _, cue := range buildCues(segments, "translated", translationCues) {
			cues = append(cues, styledCue{cue: cue, name: style["style_name"].(string), style: primaryColumns, order: 0})
		}
	}
	if language != "translated" {
		for _, cue := range buildCues(segments, "original", translationCues) {
			cues = append(cues, styledCue{cue: cue, name: style["secondary_style_name"].(string), style: secondaryColumns, order: 1})
		}
	}
	sort.SliceStable(cues, func(left, right int) bool {
		if cues[left].cue.StartMS != cues[right].cue.StartMS {
			return cues[left].cue.StartMS < cues[right].cue.StartMS
		}
		if cues[left].cue.EndMS != cues[right].cue.EndMS {
			return cues[left].cue.EndMS < cues[right].cue.EndMS
		}
		return cues[left].order < cues[right].order
	})
	for _, entry := range cues {
		cue := entry.cue
		wrapWidth := float64(assPlayResX - entry.style["MarginL"].(int) - entry.style["MarginR"].(int))
		if wrapWidth < 1 {
			wrapWidth = 1
		}
		wrapFontPx := math.Max(1, float64(entry.style["Fontsize"].(int))*float64(entry.style["ScaleX"].(int))/100)
		wrapSpacingPx := float64(entry.style["Spacing"].(int))
		inlineTags := style["inline_font_scale"].(bool)
		if entry.order == 1 {
			inlineTags = style["secondary_inline_font_scale"].(bool)
		}
		maxUnits, maxLines := assReadingBudget(style, entry.order == 1)
		wrapped := make([]string, 0, 2)
		for _, text := range strings.Split(cue.Text, "\n") {
			if text == "" {
				continue
			}
			for _, line := range strings.Split(wrapCaptionText(text, wrapWidth, wrapFontPx, wrapSpacingPx, maxUnits, inlineTags), "\n") {
				if entry.order == 0 {
					line = trimFinalMarks(line)
				}
				wrapped = append(wrapped, line)
			}
		}
		content := strings.Join(wrapped, "\n")
		if content == "" {
			continue
		}
		for _, page := range assPages(content, cue.StartMS, cue.EndMS, maxLines, inlineTags, language == "bilingual") {
			text := page.text
			if !inlineTags {
				// With inline sizes on, the author's {\\fs} tags stay live;
				// with them off every brace is escaped so stray text cannot
				// change the appearance. The stored segment text is never
				// modified either way.
				text = assBraceEscapes.Replace(text)
			}
			lines = append(lines, fmt.Sprintf("Dialogue: 0,%s,%s,%s,,0,0,0,,%s",
				assTime(page.start), assTime(page.end), entry.name, strings.ReplaceAll(text, "\n", `\N`)))
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// assReadingBudget is one style's line budget: the character units a line may
// hold and the lines one page shows. The primary (Chinese) style counts
// full-width characters, two units each; the secondary (English) style counts
// characters.
func assReadingBudget(style map[string]any, secondary bool) (int, int) {
	if secondary {
		return style["secondary_max_line_chars"].(int), style["secondary_max_lines"].(int)
	}
	return style["max_line_chars"].(int) * 2, style["max_lines"].(int)
}

// assPage is one timed page of a wrapped cue.
type assPage struct {
	start, end int64
	text       string
}

// assPages divides a wrapped cue into pages of at most maxLines lines, the
// line counts as even as possible, each shown for a share of the cue's time
// proportional to its text. For dense speech rebalance the wrapped lines
// across the available whole seconds instead of flashing a partial page.
func assPages(content string, start, end int64, maxLines int, inlineTags, bilingual bool) []assPage {
	whole := []assPage{{start: start, end: end, text: content}}
	all := strings.Split(content, "\n")
	if maxLines < 1 || len(all) <= maxLines {
		return whole
	}
	pageCount := min((len(all)+maxLines-1)/maxLines, int((end-start)/assMinPageMS))
	if pageCount < 2 {
		return whole
	}
	groups := groupEvenly(len(all), pageCount)
	texts := make([]string, 0, len(groups))
	weights := make([]int, 0, len(groups))
	total := 0
	for _, group := range groups {
		text := strings.Join(all[group[0]:group[len(group)-1]+1], "\n")
		weight := max(1, assTextUnits(text, inlineTags))
		if bilingual {
			weight = 1
		} // Match the player when both languages have the same page count.
		texts = append(texts, text)
		weights = append(weights, weight)
		total += weight
	}
	pages := make([]assPage, 0, len(texts))
	cursor := start
	cumulative := 0
	carried := ""
	for index, text := range texts {
		cumulative += weights[index]
		boundary := end
		if index < len(texts)-1 {
			boundary = start + int64(math.Round(float64(end-start)*float64(cumulative)/float64(total)))
			boundary = min(end-int64(len(texts)-index-1)*assMinPageMS, max(cursor+assMinPageMS, boundary))
		}
		if boundary-cursor < assMinPageMS {
			return whole
		}
		page := text
		if inlineTags {
			// A size set on an earlier page still applies to the text after
			// it, so the next page opens with the size in force.
			page = carried + text
			if found := assFontSizeOverride.FindAllStringSubmatch(text, -1); len(found) > 0 {
				last := found[len(found)-1]
				carried = ""
				if last[1] != "" {
					carried = last[0]
				}
			}
		}
		pages = append(pages, assPage{start: cursor, end: boundary, text: page})
		cursor = boundary
	}
	return pages
}

// assTextUnits counts a page's character units; live override blocks have
// no width.
func assTextUnits(text string, inlineTags bool) int {
	if inlineTags {
		text = assOverrideBlock.ReplaceAllString(text, "")
	}
	units := 0
	for _, char := range text {
		if char != '\n' {
			units += glyphUnits(char)
		}
	}
	return units
}

// groupEvenly splits count positions into groups contiguous groups whose sizes
// differ by at most one.
func groupEvenly(count, groups int) [][]int {
	result := make([][]int, 0, groups)
	if groups < 1 || count < groups {
		return result
	}
	base := count / groups
	extra := count % groups
	position := 0
	for group := 0; group < groups; group++ {
		size := base
		if group < extra {
			size++
		}
		members := make([]int, 0, size)
		for offset := 0; offset < size; offset++ {
			members = append(members, position)
			position++
		}
		result = append(result, members)
	}
	return result
}
