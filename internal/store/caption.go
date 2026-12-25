package store

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Caption style schema and validation, mirrored from vidora/captions.py.
//
// The bounds live here rather than in the interface so the value the server
// accepts is exactly the value written into the settings blob and handed to the
// subtitle exporters.

// Caption style limits and defaults.
const (
	ASSFontScale   = 1.9
	MaxOutline     = 6
	MaxShadow      = 6
	DefaultOutline = 1
	DefaultShadow  = 0
)

// captionField is one entry of the style schema.
type captionField struct {
	Key       string
	Type      string // int, bool, colour, choice, text
	Int       int
	Boolean   bool
	Text      string
	Low, High int
	MaxLength int
	Choices   []string
	SafeName  bool
}

func intField(key string, value, low, high int) captionField {
	return captionField{Key: key, Type: "int", Int: value, Low: low, High: high}
}

func boolField(key string, value bool) captionField {
	return captionField{Key: key, Type: "bool", Boolean: value}
}

func textField(key, value string, limit int, safe bool) captionField {
	return captionField{Key: key, Type: "text", Text: value, MaxLength: limit, SafeName: safe}
}

func colourField(key, value string) captionField {
	return captionField{Key: key, Type: "colour", Text: value}
}

// baseCaptionStyleSchema lists the Chinese style fields; the exported schema
// also carries an independent English style for the secondary subtitle.
var baseCaptionStyleSchema = []captionField{
	textField("font_family", "Arial", 64, true),
	intField("font_size", 22, 12, 48),
	boolField("bold", false),
	boolField("italic", false),
	boolField("underline", false),
	boolField("strikeout", false),
	intField("max_line_chars", 16, 10, 40),
	intField("max_lines", 1, 1, 3),
	colourField("font_color", "#ffffff"),
	colourField("secondary_color", "#0000ff"),
	colourField("outline_color", "#000000"),
	colourField("background_color", "#111827"),
	intField("background_opacity", 78, 0, 100),
	{Key: "border_style", Type: "choice", Text: "box", Choices: []string{"box", "outline"}},
	intField("outline_width", DefaultOutline, 0, MaxOutline),
	intField("shadow_depth", DefaultShadow, 0, MaxShadow),
	intField("caption_alignment", 2, 1, 9),
	intField("margin_l", 60, 0, 400),
	intField("margin_r", 60, 0, 400),
	intField("margin_v", 55, 0, 400),
	intField("scale_x", 100, 10, 200),
	intField("scale_y", 100, 10, 200),
	intField("spacing", 0, -20, 40),
	intField("rotation", 0, -180, 180),
	textField("style_name", "Default", 32, true),
	intField("encoding", 1, 0, 255),
	boolField("inline_font_scale", false),
}

// CaptionStyleSchema defines every style field in the persisted settings blob.
var CaptionStyleSchema = buildCaptionStyleSchema()

func buildCaptionStyleSchema() []captionField {
	fields := make([]captionField, 0, len(baseCaptionStyleSchema)*2-2)
	for _, field := range baseCaptionStyleSchema {
		if field.Key == "secondary_color" {
			continue
		}
		fields = append(fields, field)
	}
	for _, field := range baseCaptionStyleSchema {
		if field.Key == "font_color" || field.Key == "secondary_color" {
			continue
		}
		field.Key = "secondary_" + field.Key
		if field.Key == "secondary_font_size" {
			field.Int = 16
		}
		if field.Key == "secondary_max_line_chars" {
			field.Int, field.Low, field.High = 42, 24, 120
		}
		if field.Key == "secondary_margin_v" {
			field.Int = 85
		}
		if field.Key == "secondary_style_name" {
			field.Text = "English"
		}
		fields = append(fields, field)
	}
	fields = append(fields, colourField("secondary_color", "#0000ff"))
	return fields
}

// positionAlignmentDefault maps the pre-nine-grid “position“ choice onto an
// alignment, so a video saved before the nine-grid existed keeps its place.
var positionAlignmentDefault = map[string]int{"bottom": 2, "middle": 5, "top": 8}

// captionAlignmentPosition maps an ASS alignment back onto a named position.
var captionAlignmentPosition = map[int]string{
	1: "bottom", 2: "bottom", 3: "bottom",
	4: "middle", 5: "middle", 6: "middle",
	7: "top", 8: "top", 9: "top",
}

// boundedInt mirrors captions.bounded_int: floats are truncated, anything
// unusable becomes the default, and the result is always inside the bounds.
func boundedInt(value any, fallback, low, high int) int {
	number, ok := toFloat(value)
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

// toFloat converts the JSON-ish values a settings blob can hold.
func toFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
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
	case nil:
		return 0, false
	default:
		return 0, false
	}
}

// boundedBool mirrors captions.bounded_bool, including its string handling:
// an unrecognised string is false, not "truthy".
func boundedBool(value any) bool {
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

var colourPattern = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

func boundedColour(value any, fallback string) string {
	text := strings.TrimSpace(stringOf(value))
	if colourPattern.MatchString(text) {
		return strings.ToLower(text)
	}
	return fallback
}

// boundedText collapses whitespace and truncates by rune count, because the
// stored value is a display string, not a byte buffer.
func boundedText(value any, fallback string, limit int) string {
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

// assNameForbidden removes the characters that would break an ASS style line.
var assNameForbidden = strings.NewReplacer(",", "", "{", "", "}", "", `\`, "")

func boundedName(value any, fallback string, limit int) string {
	text := assNameForbidden.Replace(boundedText(value, fallback, limit))
	if strings.TrimSpace(text) == "" {
		return fallback
	}
	return strings.TrimSpace(text)
}

// stringOf renders a JSON value the way Python's “str()“ does for the types a
// settings blob actually contains.
func stringOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return ""
	}
}

// AlignmentFromSettings returns the stored nine-grid alignment, falling back to
// the legacy position choice.
func AlignmentFromSettings(settings map[string]any) int {
	fallback := 2
	if settings != nil {
		if named, ok := positionAlignmentDefault[strings.ToLower(strings.TrimSpace(stringOf(settings["position"])))]; ok {
			fallback = named
		}
		if raw, present := settings["caption_alignment"]; present && raw != nil && stringOf(raw) != "" {
			return boundedInt(raw, fallback, 1, 9)
		}
	}
	return fallback
}

// AlignmentPosition names the band an alignment sits in.
func AlignmentPosition(alignment int) string {
	if name, ok := captionAlignmentPosition[boundedInt(alignment, 2, 1, 9)]; ok {
		return name
	}
	return "bottom"
}

// CleanCaptionStyle validates every style field, in schema order.
func CleanCaptionStyle(settings map[string]any) map[string]any {
	style := make(map[string]any, len(CaptionStyleSchema))
	for _, field := range CaptionStyleSchema {
		raw, present := settings[field.Key]
		switch field.Type {
		case "int":
			style[field.Key] = boundedInt(raw, field.Int, field.Low, field.High)
		case "bool":
			if !present {
				raw = field.Boolean
			}
			style[field.Key] = boundedBool(raw)
		case "colour":
			style[field.Key] = boundedColour(raw, field.Text)
		case "choice":
			chosen := strings.ToLower(strings.TrimSpace(stringOf(raw)))
			known := false
			for _, choice := range field.Choices {
				if chosen == choice {
					known = true
					break
				}
			}
			if known {
				style[field.Key] = chosen
			} else {
				style[field.Key] = field.Text
			}
		default:
			if field.SafeName {
				style[field.Key] = boundedName(raw, field.Text, field.MaxLength)
			} else {
				style[field.Key] = boundedText(raw, field.Text, field.MaxLength)
			}
		}
	}
	style["caption_alignment"] = AlignmentFromSettings(settings)
	style["position"] = AlignmentPosition(style["caption_alignment"].(int))
	return style
}

// DefaultSettings is the settings blob a video without saved settings decodes
// to. The caption style comes from one schema, so a new field is added in one
// place and is validated, stored, exported and edited consistently.
func DefaultSettings() map[string]any {
	settings := CleanCaptionStyle(nil)
	settings["caption_mode"] = "bilingual"
	settings["caption_format"] = "vtt"
	settings["glossary"] = []any{}
	return settings
}
