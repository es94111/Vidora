// Package captions ports vidora/captions.py. Only the style schema lives here
// so far: /api/config publishes it, and the interface builds its controls from
// the same bounds the server enforces.
package captions

// ASSFontScale converts the stored (browser-friendly) font size to ASS points.
const ASSFontScale = 1.9

// Outline and shadow bounds shared by validation and the schema.
const (
	MaxOutline     = 6
	MaxShadow      = 6
	DefaultOutline = 1
	DefaultShadow  = 0
)

// StyleGroups lists the Chinese primary and English secondary sections in display order.
var StyleGroups = []string{
	"primary_text", "primary_lines", "primary_colour", "primary_outline", "primary_placement", "primary_scale",
	"primary_advanced",
	"secondary_text", "secondary_lines", "secondary_colour", "secondary_outline", "secondary_placement",
	"secondary_scale", "secondary_advanced",
}

// Per-language reading budget: how much text one caption page shows. The
// Chinese primary style counts characters (full width, two display units
// each); the English secondary style counts Latin characters.
const (
	DefaultMaxLineChars          = 16
	DefaultSecondaryMaxLineChars = 42
	DefaultMaxLines              = 1
)

// StyleField is one control in the caption-style editor. The zero value of each
// optional field means "absent", so the Has* flags decide which keys the payload
// carries; that keeps a stored 0 distinct from a missing bound.
type StyleField struct {
	Group    string
	Key      string
	Type     string
	Default  any
	Label    string
	ASS      string
	SafeName bool

	// HasMin / HasMax mark bounded integer fields.
	HasMin bool
	HasMax bool
	Min    int
	Max    int

	// MaxLength applies to text fields; Suffix labels a unit such as "px".
	MaxLength int
	HasSuffix bool
	Suffix    string

	// Choices applies to choice fields, ordered as the interface renders them.
	Choices []StyleChoice

	// HasScale marks the one field that carries the ASS font multiplier.
	HasScale bool
	Scale    float64
}

// StyleChoice is one option of a choice field.
type StyleChoice struct {
	Value string
	Label string
}

// primaryStyleSchema is the Chinese style definition; the exported schema also
// contains independent English fields generated from this source.
var primaryStyleSchema = []StyleField{
	{Group: "text", Key: "font_family", Type: "text", Default: "Arial", MaxLength: 64,
		ASS: "Fontname", SafeName: true, Label: "字型"},
	{Group: "text", Key: "font_size", Type: "int", Default: 22, HasMin: true, Min: 12,
		HasMax: true, Max: 48, ASS: "Fontsize", Label: "字級",
		HasScale: true, Scale: ASSFontScale},
	{Group: "text", Key: "bold", Type: "bool", Default: false, ASS: "Bold", Label: "粗體"},
	{Group: "text", Key: "italic", Type: "bool", Default: false, ASS: "Italic", Label: "斜體"},
	{Group: "text", Key: "underline", Type: "bool", Default: false, ASS: "Underline", Label: "底線"},
	{Group: "text", Key: "strikeout", Type: "bool", Default: false, ASS: "StrikeOut", Label: "刪除線"},
	{Group: "lines", Key: "max_line_chars", Type: "int", Default: DefaultMaxLineChars, HasMin: true, Min: 10,
		HasMax: true, Max: 40, ASS: "", Label: "每行字數", HasSuffix: true, Suffix: "字"},
	{Group: "lines", Key: "max_lines", Type: "int", Default: DefaultMaxLines, HasMin: true, Min: 1,
		HasMax: true, Max: 3, ASS: "", Label: "最多行數", HasSuffix: true, Suffix: "行"},
	{Group: "colour", Key: "font_color", Type: "colour", Default: "#ffffff",
		ASS: "PrimaryColour", Label: "主要顏色"},
	{Group: "colour", Key: "secondary_color", Type: "colour", Default: "#0000ff",
		ASS: "SecondaryColour", Label: "次要顏色"},
	{Group: "colour", Key: "outline_color", Type: "colour", Default: "#000000",
		ASS: "OutlineColour", Label: "描邊顏色"},
	{Group: "colour", Key: "background_color", Type: "colour", Default: "#111827",
		ASS: "BackColour", Label: "背景顏色"},
	{Group: "colour", Key: "background_opacity", Type: "int", Default: 78, HasMin: true, Min: 0,
		HasMax: true, Max: 100, ASS: "BackColour", Label: "背景透明度", HasSuffix: true, Suffix: "%"},
	{Group: "outline", Key: "border_style", Type: "choice", Default: "box",
		Choices: []StyleChoice{{"box", "背景方框"}, {"outline", "文字描邊"}},
		ASS:     "BorderStyle", Label: "邊框樣式"},
	{Group: "outline", Key: "outline_width", Type: "int", Default: DefaultOutline, HasMin: true,
		Min: 0, HasMax: true, Max: MaxOutline, ASS: "Outline", Label: "描邊寬度"},
	{Group: "outline", Key: "shadow_depth", Type: "int", Default: DefaultShadow, HasMin: true,
		Min: 0, HasMax: true, Max: MaxShadow, ASS: "Shadow", Label: "陰影深度"},
	{Group: "placement", Key: "caption_alignment", Type: "int", Default: 2, HasMin: true,
		Min: 1, HasMax: true, Max: 9, ASS: "Alignment", Label: "九宮格位置"},
	{Group: "placement", Key: "margin_l", Type: "int", Default: 60, HasMin: true, Min: 0,
		HasMax: true, Max: 400, ASS: "MarginL", Label: "左邊距"},
	{Group: "placement", Key: "margin_r", Type: "int", Default: 60, HasMin: true, Min: 0,
		HasMax: true, Max: 400, ASS: "MarginR", Label: "右邊距"},
	{Group: "placement", Key: "margin_v", Type: "int", Default: 55, HasMin: true, Min: 0,
		HasMax: true, Max: 400, ASS: "MarginV", Label: "垂直邊距"},
	{Group: "scale", Key: "scale_x", Type: "int", Default: 100, HasMin: true, Min: 10,
		HasMax: true, Max: 200, ASS: "ScaleX", Label: "水平縮放", HasSuffix: true, Suffix: "%"},
	{Group: "scale", Key: "scale_y", Type: "int", Default: 100, HasMin: true, Min: 10,
		HasMax: true, Max: 200, ASS: "ScaleY", Label: "垂直縮放", HasSuffix: true, Suffix: "%"},
	{Group: "scale", Key: "spacing", Type: "int", Default: 0, HasMin: true, Min: -20,
		HasMax: true, Max: 40, ASS: "Spacing", Label: "字元間距"},
	{Group: "scale", Key: "rotation", Type: "int", Default: 0, HasMin: true, Min: -180,
		HasMax: true, Max: 180, ASS: "Angle", Label: "旋轉"},
	{Group: "advanced", Key: "style_name", Type: "text", Default: "Default", MaxLength: 32,
		ASS: "Name", SafeName: true, Label: "樣式名稱"},
	{Group: "advanced", Key: "encoding", Type: "int", Default: 1, HasMin: true, Min: 0,
		HasMax: true, Max: 255, ASS: "Encoding", Label: "編碼"},
	{Group: "advanced", Key: "inline_font_scale", Type: "bool", Default: false, ASS: "",
		Label: "允許文字內的 {\\fs} 覆寫字級"},
}

// StyleSchema contains the complete, independent Chinese and English styles.
var StyleSchema = buildStyleSchema()

func buildStyleSchema() []StyleField {
	fields := make([]StyleField, 0, len(primaryStyleSchema)*2-2)
	for _, field := range primaryStyleSchema {
		if field.Key == "secondary_color" {
			continue
		}
		field.Group = "primary_" + field.Group
		if field.Key == "font_color" {
			field.Label = "中文字顏色"
		}
		fields = append(fields, field)
	}
	for _, field := range primaryStyleSchema {
		if field.Key == "font_color" || field.Key == "secondary_color" {
			continue
		}
		field.Group = "secondary_" + field.Group
		field.Key = "secondary_" + field.Key
		field.Label = "英文" + field.Label
		if field.Key == "secondary_font_size" {
			field.Default = 16
		}
		if field.Key == "secondary_max_line_chars" {
			field.Default = DefaultSecondaryMaxLineChars
			field.Min, field.Max = 24, 120
			field.Label = "英文每行字元數"
			field.Suffix = "字元"
		}
		if field.Key == "secondary_margin_v" {
			field.Default = 85
		}
		if field.Key == "secondary_style_name" {
			field.Default = "English"
		}
		fields = append(fields, field)
	}
	// The legacy secondary_color is the English text colour; keep the key so
	// existing saved blue values become visible as the secondary language.
	fields = append(fields, StyleField{
		Group: "secondary_colour", Key: "secondary_color", Type: "colour", Default: "#0000ff",
		ASS: "PrimaryColour", Label: "英文字幕顏色",
	})
	return fields
}

// StyleSchemaPayload renders captions.style_schema(): the groups plus every
// field except its internal "scale" multiplier.
func StyleSchemaPayload() map[string]any {
	groups := make([]any, len(StyleGroups))
	for index, group := range StyleGroups {
		groups[index] = group
	}
	fields := make([]any, 0, len(StyleSchema))
	for _, field := range StyleSchema {
		fields = append(fields, field.payload())
	}
	return map[string]any{"groups": groups, "fields": fields}
}

func (f StyleField) payload() map[string]any {
	out := map[string]any{
		"group":   f.Group,
		"key":     f.Key,
		"type":    f.Type,
		"default": f.Default,
		"ass":     f.ASS,
		"label":   f.Label,
	}
	if f.SafeName {
		out["safe_name"] = true
	}
	if f.HasMin {
		out["min"] = f.Min
	}
	if f.HasMax {
		out["max"] = f.Max
	}
	if f.MaxLength > 0 {
		out["max_length"] = f.MaxLength
	}
	if len(f.Choices) > 0 {
		choices := make([]any, 0, len(f.Choices))
		for _, choice := range f.Choices {
			choices = append(choices, []any{choice.Value, choice.Label})
		}
		out["choices"] = choices
	}
	if f.HasSuffix {
		out["suffix"] = f.Suffix
	}
	return out
}
