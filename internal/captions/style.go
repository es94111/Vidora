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

// StyleGroups lists the interface sections in display order.
var StyleGroups = []string{"text", "colour", "outline", "placement", "scale", "advanced"}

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

// StyleSchema is a copy of CAPTION_STYLE_SCHEMA in vidora/captions.py.
var StyleSchema = []StyleField{
	{Group: "text", Key: "font_family", Type: "text", Default: "Arial", MaxLength: 64,
		ASS: "Fontname", SafeName: true, Label: "字型"},
	{Group: "text", Key: "font_size", Type: "int", Default: 22, HasMin: true, Min: 12,
		HasMax: true, Max: 48, ASS: "Fontsize", Label: "字級",
		HasScale: true, Scale: ASSFontScale},
	{Group: "text", Key: "bold", Type: "bool", Default: false, ASS: "Bold", Label: "粗體"},
	{Group: "text", Key: "italic", Type: "bool", Default: false, ASS: "Italic", Label: "斜體"},
	{Group: "text", Key: "underline", Type: "bool", Default: false, ASS: "Underline", Label: "底線"},
	{Group: "text", Key: "strikeout", Type: "bool", Default: false, ASS: "StrikeOut", Label: "刪除線"},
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
