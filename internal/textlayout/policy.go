package textlayout

import (
	"fmt"
	"math"
)

// ValueError mirrors the Python exception of the same name; the message is
// part of the ported contract.
type ValueError struct {
	Message string
}

func (e *ValueError) Error() string { return e.Message }

// TypeError mirrors the Python exception of the same name.
type TypeError struct {
	Message string
}

func (e *TypeError) Error() string { return e.Message }

func valueErrorf(format string, args ...any) error {
	return &ValueError{Message: fmt.Sprintf(format, args...)}
}

func typeErrorf(format string, args ...any) error {
	return &TypeError{Message: fmt.Sprintf(format, args...)}
}

// ErrorKind reports the Python exception name a Go error stands for.
func ErrorKind(err error) string {
	switch err.(type) {
	case *ValueError:
		return "ValueError"
	case *TypeError:
		return "TypeError"
	case nil:
		return ""
	}
	return "error"
}

// LayoutPolicy holds the width, style and quality limits for one deterministic
// layout pass.
type LayoutPolicy struct {
	// MaxWidth is in the same abstract pixel/em space as the ASS style maths.
	MaxWidth           *float64
	FontSize           float64
	FontPx             *float64
	Spacing            float64
	SpacingPx          *float64
	ScaleX             float64
	LineHeight         *float64
	LineHeightPx       *float64
	LineSpacing        float64
	InterLanguageGap   float64
	InterLanguageGapPx *float64
	MaxLines           *int
	MaxTotalLines      *int
	MaxHeight          *float64
	MaxHeightPx        *float64
	MaxHeightRatio     *float64
	VideoHeight        *float64
	VideoHeightPx      *float64
	ProtectFormatTags  bool
	KeepManualBreaks   bool
	Terms              []string
	Phrases            []string
	Names              []string
	// ReadSpeedLimits is either nil, a scalar limit, or a per-language map.
	ReadSpeedLimits any
	WarnDuration    bool
	MinDuration     float64
	MaxDuration     float64
	// MeasureWidth overrides the built-in East-Asian-width estimator.
	MeasureWidth func(string) float64
}

func floatPtr(value float64) *float64 { return &value }

func intPtr(value int) *int { return &value }

// DefaultReadSpeedLimits is the built-in visible-graphemes-per-second map.
func DefaultReadSpeedLimits() map[string]float64 {
	return map[string]float64{"zh": 12.0, "zh-hant": 12.0, "en": 20.0}
}

// DefaultPolicy returns the policy a fresh layout pass uses.
func DefaultPolicy() LayoutPolicy {
	return LayoutPolicy{
		MaxWidth:          floatPtr(640.0),
		FontSize:          22.0,
		Spacing:           0.0,
		ScaleX:            100.0,
		LineSpacing:       0.0,
		InterLanguageGap:  0.0,
		MaxLines:          intPtr(2),
		MaxTotalLines:     intPtr(4),
		MaxHeightRatio:    floatPtr(0.30),
		ProtectFormatTags: true,
		KeepManualBreaks:  true,
		ReadSpeedLimits:   DefaultReadSpeedLimits(),
		WarnDuration:      true,
		MinDuration:       1.0,
		MaxDuration:       7.0,
	}
}

// EffectiveFontPx is the resolved font size.
func (p LayoutPolicy) EffectiveFontPx() float64 {
	value := p.FontSize
	if p.FontPx != nil {
		value = *p.FontPx
	}
	return math.Max(0.1, value)
}

// EffectiveSpacingPx is the resolved letter spacing.
func (p LayoutPolicy) EffectiveSpacingPx() float64 {
	if p.SpacingPx != nil {
		return *p.SpacingPx
	}
	return p.Spacing
}

// EffectiveLineHeight is the resolved line height.
func (p LayoutPolicy) EffectiveLineHeight() float64 {
	var value float64
	if p.LineHeightPx != nil {
		value = *p.LineHeightPx
	} else if p.LineHeight != nil {
		value = *p.LineHeight
	} else {
		return math.Max(0.1, p.EffectiveFontPx()*1.2)
	}
	return math.Max(0.1, value)
}

// EffectiveInterLanguageGap is the resolved gap between the two languages.
func (p LayoutPolicy) EffectiveInterLanguageGap() float64 {
	if p.InterLanguageGapPx != nil {
		return *p.InterLanguageGapPx
	}
	return p.InterLanguageGap
}

// EffectiveVideoHeight is the resolved video height, if any.
func (p LayoutPolicy) EffectiveVideoHeight() *float64 {
	if p.VideoHeightPx != nil {
		return p.VideoHeightPx
	}
	return p.VideoHeight
}

// EffectiveMaxHeight is the resolved height budget, if any.
func (p LayoutPolicy) EffectiveMaxHeight() *float64 {
	explicit := p.MaxHeight
	if p.MaxHeightPx != nil {
		explicit = p.MaxHeightPx
	}
	if explicit != nil {
		return explicit
	}
	height := p.EffectiveVideoHeight()
	if height != nil && p.MaxHeightRatio != nil {
		return floatPtr(*height * *p.MaxHeightRatio)
	}
	return nil
}

func (p LayoutPolicy) validate() error {
	if p.MaxWidth != nil && *p.MaxWidth <= 0 {
		return valueErrorf("max_width must be positive or None")
	}
	if p.MaxLines != nil && *p.MaxLines <= 0 {
		return valueErrorf("max_lines must be positive or None")
	}
	if p.MaxTotalLines != nil && *p.MaxTotalLines <= 0 {
		return valueErrorf("max_total_lines must be positive or None")
	}
	if p.MaxHeightRatio != nil && *p.MaxHeightRatio <= 0 {
		return valueErrorf("max_height_ratio must be positive or None")
	}
	if p.MinDuration < 0 || p.MaxDuration < 0 {
		return valueErrorf("duration limits must not be negative")
	}
	return nil
}

var policyAliases = []struct{ old, next string }{
	{"width", "max_width"},
	{"available_width", "max_width"},
	{"font", "font_size"},
	{"height", "max_height"},
	{"height_ratio", "max_height_ratio"},
	{"total_max_lines", "max_total_lines"},
	{"read_speed", "read_speed_limits"},
	{"measure", "measure_width"},
}

func policyNumber(values map[string]any, key string, current *float64) error {
	raw, found := values[key]
	if !found || raw == nil {
		return nil
	}
	number, ok := toFloat(raw)
	if !ok {
		return typeErrorf("%s must be a number", key)
	}
	*current = number
	return nil
}

func policyOptionalNumber(values map[string]any, key string) (*float64, error) {
	raw, found := values[key]
	if !found || raw == nil {
		return nil, nil
	}
	number, ok := toFloat(raw)
	if !ok {
		return nil, typeErrorf("%s must be a number", key)
	}
	return &number, nil
}

func policyOptionalInt(values map[string]any, key string) (*int, error) {
	raw, found := values[key]
	if !found || raw == nil {
		return nil, nil
	}
	number, ok := toFloat(raw)
	if !ok {
		return nil, typeErrorf("%s must be a number", key)
	}
	value := int(number)
	return &value, nil
}

func policyBool(values map[string]any, key string, current *bool) error {
	raw, found := values[key]
	if !found || raw == nil {
		return nil
	}
	flag, ok := raw.(bool)
	if !ok {
		return typeErrorf("%s must be a boolean", key)
	}
	*current = flag
	return nil
}

func policyStrings(values map[string]any, key string) ([]string, error) {
	raw, found := values[key]
	if !found || raw == nil {
		return nil, nil
	}
	switch typed := raw.(type) {
	case string:
		return []string{typed}, nil
	case []string:
		return append([]string(nil), typed...), nil
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			out = append(out, itemText(item))
		}
		return out, nil
	}
	return nil, typeErrorf("%s must be a string or a list", key)
}

// PolicyFromMapping builds a policy from a style-like mapping without
// mutating it.  Unknown keys are ignored, aliases are honoured.
func PolicyFromMapping(value map[string]any) (LayoutPolicy, error) {
	policy := DefaultPolicy()
	values := make(map[string]any, len(value)+8)
	for key, item := range value {
		values[key] = item
	}
	for _, alias := range policyAliases {
		if _, present := values[alias.next]; present {
			continue
		}
		if item, found := values[alias.old]; found {
			values[alias.next] = item
		}
	}
	if err := policyNumber(values, "font_size", &policy.FontSize); err != nil {
		return policy, err
	}
	if err := policyNumber(values, "spacing", &policy.Spacing); err != nil {
		return policy, err
	}
	if err := policyNumber(values, "scale_x", &policy.ScaleX); err != nil {
		return policy, err
	}
	if err := policyNumber(values, "line_spacing", &policy.LineSpacing); err != nil {
		return policy, err
	}
	if err := policyNumber(values, "inter_language_gap", &policy.InterLanguageGap); err != nil {
		return policy, err
	}
	if err := policyNumber(values, "min_duration", &policy.MinDuration); err != nil {
		return policy, err
	}
	if err := policyNumber(values, "max_duration", &policy.MaxDuration); err != nil {
		return policy, err
	}
	optionals := []struct {
		key    string
		target **float64
	}{
		{"max_width", &policy.MaxWidth},
		{"font_px", &policy.FontPx},
		{"spacing_px", &policy.SpacingPx},
		{"line_height", &policy.LineHeight},
		{"line_height_px", &policy.LineHeightPx},
		{"inter_language_gap_px", &policy.InterLanguageGapPx},
		{"max_height", &policy.MaxHeight},
		{"max_height_px", &policy.MaxHeightPx},
		{"max_height_ratio", &policy.MaxHeightRatio},
		{"video_height", &policy.VideoHeight},
		{"video_height_px", &policy.VideoHeightPx},
	}
	for _, item := range optionals {
		if _, present := values[item.key]; !present {
			continue
		}
		parsed, err := policyOptionalNumber(values, item.key)
		if err != nil {
			return policy, err
		}
		*item.target = parsed
	}
	for _, item := range []struct {
		key    string
		target **int
	}{{"max_lines", &policy.MaxLines}, {"max_total_lines", &policy.MaxTotalLines}} {
		if _, present := values[item.key]; !present {
			continue
		}
		parsed, err := policyOptionalInt(values, item.key)
		if err != nil {
			return policy, err
		}
		*item.target = parsed
	}
	if err := policyBool(values, "protect_format_tags", &policy.ProtectFormatTags); err != nil {
		return policy, err
	}
	if err := policyBool(values, "keep_manual_breaks", &policy.KeepManualBreaks); err != nil {
		return policy, err
	}
	if err := policyBool(values, "warn_duration", &policy.WarnDuration); err != nil {
		return policy, err
	}
	for _, item := range []struct {
		key    string
		target *[]string
	}{{"terms", &policy.Terms}, {"phrases", &policy.Phrases}, {"names", &policy.Names}} {
		parsed, err := policyStrings(values, item.key)
		if err != nil {
			return policy, err
		}
		if parsed != nil {
			*item.target = parsed
		}
	}
	if raw, found := values["read_speed_limits"]; found && raw != nil {
		switch typed := raw.(type) {
		case map[string]any:
			limits := make(map[string]float64, len(typed))
			for key, item := range typed {
				number, ok := toFloat(item)
				if !ok {
					return policy, typeErrorf("read_speed_limits values must be numbers")
				}
				limits[key] = number
			}
			policy.ReadSpeedLimits = limits
		case map[string]float64:
			policy.ReadSpeedLimits = typed
		default:
			number, ok := toFloat(raw)
			if !ok {
				return policy, typeErrorf("read_speed_limits must be a mapping or a number")
			}
			policy.ReadSpeedLimits = number
		}
	}
	if err := policy.validate(); err != nil {
		return policy, err
	}
	return policy, nil
}

// ToMap renders the policy as the layout_policy contract dictionary.
func (p LayoutPolicy) ToMap() map[string]any {
	return map[string]any{
		"max_width":             optionalFloat(p.MaxWidth),
		"font_size":             p.FontSize,
		"font_px":               optionalFloat(p.FontPx),
		"spacing":               p.Spacing,
		"spacing_px":            optionalFloat(p.SpacingPx),
		"scale_x":               p.ScaleX,
		"line_height":           optionalFloat(p.LineHeight),
		"line_height_px":        optionalFloat(p.LineHeightPx),
		"line_spacing":          p.LineSpacing,
		"inter_language_gap":    p.InterLanguageGap,
		"inter_language_gap_px": optionalFloat(p.InterLanguageGapPx),
		"max_lines":             optionalInt(p.MaxLines),
		"max_total_lines":       optionalInt(p.MaxTotalLines),
		"max_height":            optionalFloat(p.MaxHeight),
		"max_height_px":         optionalFloat(p.MaxHeightPx),
		"max_height_ratio":      optionalFloat(p.MaxHeightRatio),
		"video_height":          optionalFloat(p.VideoHeight),
		"video_height_px":       optionalFloat(p.VideoHeightPx),
		"protect_format_tags":   p.ProtectFormatTags,
		"keep_manual_breaks":    p.KeepManualBreaks,
		"terms":                 stringsValue(p.Terms),
		"phrases":               stringsValue(p.Phrases),
		"names":                 stringsValue(p.Names),
		"read_speed_limits":     readSpeedValue(p.ReadSpeedLimits),
		"warn_duration":         p.WarnDuration,
		"min_duration":          p.MinDuration,
		"max_duration":          p.MaxDuration,
	}
}

func optionalFloat(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func optionalInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func stringsValue(values []string) []any {
	out := make([]any, 0, len(values))
	for _, item := range values {
		out = append(out, item)
	}
	return out
}

func readSpeedValue(value any) any {
	switch typed := value.(type) {
	case nil:
		return nil
	case map[string]float64:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = item
		}
		return out
	case map[string]any:
		return typed
	}
	return value
}
