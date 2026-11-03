package textlayout

import (
	"sort"
	"strings"
)

// LayoutWarning is a non-fatal layout problem; text and timing are preserved.
type LayoutWarning struct {
	Code     string
	Message  string
	Severity string
	Language *string
	Details  map[string]any
}

// Warning builds a warning with the default severity.
func Warning(code, message string) LayoutWarning {
	return LayoutWarning{Code: code, Message: message, Severity: "warning", Details: map[string]any{}}
}

// AsDict renders the warning exactly like LayoutWarning.as_dict.
func (item LayoutWarning) AsDict() map[string]any {
	details := make(map[string]any, len(item.Details))
	for key, value := range item.Details {
		details[key] = value
	}
	var language any
	if item.Language != nil {
		language = *item.Language
	}
	return map[string]any{
		"code":     item.Code,
		"message":  item.Message,
		"severity": item.Severity,
		"language": language,
		"details":  details,
	}
}

func withLanguage(item LayoutWarning, language string) LayoutWarning {
	value := language
	item.Language = &value
	return item
}

// TextLayout is the content-preserving layout for one language field.
type TextLayout struct {
	Text             string
	Language         *string
	Lines            []string
	RawLines         []string
	GraphemeBreaks   []int
	Widths           []float64
	VisibleGraphemes int
	ReadingSpeed     *float64
	Warnings         []LayoutWarning
	MaxWidth         *float64
}

// DisplayText joins the display lines like TextLayout.display_text.
func (item TextLayout) DisplayText() string { return strings.Join(item.Lines, "\n") }

// LineCount is the number of display lines.
func (item TextLayout) LineCount() int { return len(item.Lines) }

// MaxLineWidth is the widest measured line.
func (item TextLayout) MaxLineWidth() float64 {
	widest := 0.0
	for _, value := range item.Widths {
		if value > widest {
			widest = value
		}
	}
	return widest
}

// ContentPreserved reports whether the raw slices rebuild the source text.
func (item TextLayout) ContentPreserved() bool {
	raw := strings.Join(item.RawLines, "")
	return raw == replaceNewlines(item.Text, "") || raw == replaceNewlines(item.Text, " ")
}

// HasNoLegalFit reports a no_legal_fit warning.
func (item TextLayout) HasNoLegalFit() bool {
	for _, warning := range item.Warnings {
		if warning.Code == "no_legal_fit" {
			return true
		}
	}
	return false
}

// AsDict renders the layout exactly like TextLayout.as_dict.
func (item TextLayout) AsDict() map[string]any {
	var language any
	if item.Language != nil {
		language = *item.Language
	}
	var speed any
	if item.ReadingSpeed != nil {
		speed = *item.ReadingSpeed
	}
	lines := make([]any, 0, len(item.Lines))
	for _, value := range item.Lines {
		lines = append(lines, value)
	}
	rawLines := make([]any, 0, len(item.RawLines))
	for _, value := range item.RawLines {
		rawLines = append(rawLines, value)
	}
	breaks := make([]any, 0, len(item.GraphemeBreaks))
	for _, value := range item.GraphemeBreaks {
		breaks = append(breaks, value)
	}
	widths := make([]any, 0, len(item.Widths))
	for _, value := range item.Widths {
		widths = append(widths, value)
	}
	offsets := make([]any, 0, 8)
	for _, value := range GraphemeBoundaries(item.Text, true) {
		offsets = append(offsets, value)
	}
	warnings := make([]any, 0, len(item.Warnings))
	for _, value := range item.Warnings {
		warnings = append(warnings, value.AsDict())
	}
	return map[string]any{
		"text":                item.Text,
		"language":            language,
		"lines":               lines,
		"raw_lines":           rawLines,
		"grapheme_breaks":     breaks,
		"grapheme_index_unit": GraphemeIndexUnit,
		"python_offsets":      offsets,
		"widths":              widths,
		"visible_graphemes":   item.VisibleGraphemes,
		"reading_speed":       speed,
		"warnings":            warnings,
		"content_preserved":   item.ContentPreserved(),
	}
}

// SubtitleLayoutResult is the content-preserving layout for one cue.
type SubtitleLayoutResult struct {
	SourceText     string
	TranslatedText string
	StartMS        any
	EndMS          any
	Source         TextLayout
	Translated     TextLayout
	TotalHeight    float64
	TotalLines     int
	Warnings       []LayoutWarning
	PolicyVersion  string
	CueID          any
	LanguageMode   string
	LayoutPolicy   map[string]any
	LayoutOptions  map[string][]string
	ManualBreaks   any
	LockedRanges   any
}

// DisplayLines lists the source lines followed by the translated lines.
func (item SubtitleLayoutResult) DisplayLines() []string {
	lines := make([]string, 0, len(item.Source.Lines)+len(item.Translated.Lines))
	lines = append(lines, item.Source.Lines...)
	lines = append(lines, item.Translated.Lines...)
	return lines
}

// TimingPreserved is always true; layout never edits cue timing.
func (item SubtitleLayoutResult) TimingPreserved() bool { return true }

// LegalFit reports whether the cue fits every configured limit.
func (item SubtitleLayoutResult) LegalFit() bool {
	for _, warning := range item.Warnings {
		switch warning.Code {
		case "no_legal_fit", "max_lines_exceeded", "max_total_lines_exceeded", "max_height_exceeded":
			return false
		}
	}
	return true
}

// ContentPreserved compares each enabled field with its laid-out text.
func (item SubtitleLayoutResult) ContentPreserved() bool {
	sourcePreserved := item.LanguageMode == "translated" || item.Source.Text == item.SourceText
	translatedPreserved := item.LanguageMode == "original" || item.Translated.Text == item.TranslatedText
	return sourcePreserved && translatedPreserved
}

// AsDict renders the result exactly like SubtitleLayoutResult.as_dict.
func (item SubtitleLayoutResult) AsDict() map[string]any {
	layoutPolicy := make(map[string]any, len(item.LayoutPolicy))
	for key, value := range item.LayoutPolicy {
		layoutPolicy[key] = value
	}
	layoutOptions := make(map[string]any, len(item.LayoutOptions))
	for key, value := range item.LayoutOptions {
		items := make([]any, 0, len(value))
		for _, entry := range value {
			items = append(items, entry)
		}
		layoutOptions[key] = items
	}
	manualBreaks := item.ManualBreaks
	if !truthy(manualBreaks) {
		manualBreaks = []any{}
	}
	lockedRanges := item.LockedRanges
	if !truthy(lockedRanges) {
		lockedRanges = []any{}
	}
	sourceLines := make([]any, 0, len(item.Source.Lines))
	for _, value := range item.Source.Lines {
		sourceLines = append(sourceLines, value)
	}
	translatedLines := make([]any, 0, len(item.Translated.Lines))
	for _, value := range item.Translated.Lines {
		translatedLines = append(translatedLines, value)
	}
	sourceBreaks := make([]any, 0, len(item.Source.GraphemeBreaks))
	for _, value := range item.Source.GraphemeBreaks {
		sourceBreaks = append(sourceBreaks, value)
	}
	translatedBreaks := make([]any, 0, len(item.Translated.GraphemeBreaks))
	for _, value := range item.Translated.GraphemeBreaks {
		translatedBreaks = append(translatedBreaks, value)
	}
	warnings := make([]any, 0, len(item.Warnings))
	for _, value := range item.Warnings {
		warnings = append(warnings, value.AsDict())
	}
	return map[string]any{
		"cue_id":              item.CueID,
		"layout_policy":       layoutPolicy,
		"layout_options":      layoutOptions,
		"manual_breaks":       manualBreaks,
		"locked_ranges":       lockedRanges,
		"source_text":         item.SourceText,
		"translated_text":     item.TranslatedText,
		"start_ms":            item.StartMS,
		"end_ms":              item.EndMS,
		"source":              item.Source.AsDict(),
		"translated":          item.Translated.AsDict(),
		"source_lines":        sourceLines,
		"translated_lines":    translatedLines,
		"source_breaks":       sourceBreaks,
		"translated_breaks":   translatedBreaks,
		"grapheme_index_unit": GraphemeIndexUnit,
		"total_height":        item.TotalHeight,
		"total_lines":         item.TotalLines,
		"warnings":            warnings,
		"policy_version":      item.PolicyVersion,
		"language_mode":       item.LanguageMode,
		"timing_preserved":    item.TimingPreserved(),
		"content_preserved":   item.ContentPreserved(),
	}
}

// LanguageMode is the normalized language selection of a cue.
type LanguageMode struct {
	Mode              string
	SourceEnabled     bool
	TranslatedEnabled bool
}

// AsDict renders the mode like normalize_language_mode.
func (item LanguageMode) AsDict() map[string]any {
	return map[string]any{
		"mode":               item.Mode,
		"source_enabled":     item.SourceEnabled,
		"translated_enabled": item.TranslatedEnabled,
	}
}

// NormalizeLanguageMode accepts a scalar or legacy mapping selection.
func NormalizeLanguageMode(value any) LanguageMode {
	var selected any = value
	if values, ok := value.(map[string]any); ok {
		if item, found := values["mode"]; found {
			selected = item
		} else if item, found := values["language_mode"]; found {
			selected = item
		} else {
			selected = "bilingual"
		}
	}
	if !truthy(selected) {
		selected = "bilingual"
	}
	mode := strings.ToLower(TrimSpace(itemText(selected)))
	switch mode {
	case "bilingual", "original", "translated":
	default:
		mode = "bilingual"
	}
	return LanguageMode{
		Mode:              mode,
		SourceEnabled:     mode == "bilingual" || mode == "original",
		TranslatedEnabled: mode == "bilingual" || mode == "translated",
	}
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case []string:
		return len(typed) > 0
	case []int:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	case map[string][]string:
		return len(typed) > 0
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	}
	return true
}

func firstTruthy(values ...any) any {
	for _, value := range values {
		if truthy(value) {
			return value
		}
	}
	return nil
}

func coerceText(value any) string {
	if value == nil {
		return ""
	}
	return itemText(value)
}

func replaceNewlines(text, replacement string) string {
	var builder strings.Builder
	builder.Grow(len(text))
	for index := 0; index < len(text); {
		if strings.HasPrefix(text[index:], "\r\n") {
			builder.WriteString(replacement)
			index += 2
			continue
		}
		if text[index] == '\r' || text[index] == '\n' {
			builder.WriteString(replacement)
			index++
			continue
		}
		builder.WriteByte(text[index])
		index++
	}
	return builder.String()
}

// LanguageName resolves an explicit language or infers one from the text.
func LanguageName(language, text string, protectFormatTags bool) string {
	if language != "" {
		return strings.ToLower(TrimSpace(language))
	}
	clusters := visibleClusters(text, protectFormatTags)
	if len(clusters) == 0 {
		return "unknown"
	}
	cjk := 0
	latin := 0
	for _, cluster := range clusters {
		if isCJKCluster(cluster) {
			cjk++
		}
		if isLatinOrDigit(cluster) {
			latin++
		}
	}
	if cjk > 0 && latin > 0 {
		return "mixed"
	}
	if cjk > 0 {
		return "zh"
	}
	if latin > 0 {
		return "en"
	}
	return "unknown"
}

type paragraph struct {
	text       string
	start      int
	end        int
	newline    int
	hasNewline bool
}

func paragraphs(text string, protectFormatTags bool) []paragraph {
	clusters := GraphemeClusters(text, protectFormatTags)
	result := make([]paragraph, 0, 4)
	start := 0
	for index, cluster := range clusters {
		if cluster == "\n" || cluster == "\r" || cluster == "\r\n" {
			result = append(result, paragraph{
				text:       strings.Join(clusters[start:index], ""),
				start:      start,
				end:        index,
				newline:    index,
				hasNewline: true,
			})
			start = index + 1
		}
	}
	result = append(result, paragraph{
		text:  strings.Join(clusters[start:], ""),
		start: start,
		end:   len(clusters),
	})
	return result
}

// TextLayoutOptions configures one layout_text call.
type TextLayoutOptions struct {
	Policy          *LayoutPolicy
	Language        *string
	ProtectedTerms  []string
	Terms           []string
	Phrases         []string
	Names           []string
	LockedRanges    any
	ManualBreaks    []int
	MeasureOverride func(string) float64
}

func emptyLayout(language *string, maxWidth *float64) TextLayout {
	return TextLayout{
		Text:           "",
		Language:       language,
		Lines:          []string{},
		RawLines:       []string{},
		GraphemeBreaks: []int{},
		Widths:         []float64{},
		Warnings:       []LayoutWarning{},
		MaxWidth:       maxWidth,
	}
}

// LayoutText lays out one text field without changing its source string.
func LayoutText(text any, options *TextLayoutOptions) (TextLayout, error) {
	if options == nil {
		options = &TextLayoutOptions{}
	}
	original := coerceText(text)
	chosen := DefaultPolicy()
	if options.Policy != nil {
		chosen = *options.Policy
	}
	explicitLanguage := options.Language != nil && *options.Language != ""
	languageArgument := ""
	if options.Language != nil {
		languageArgument = *options.Language
	}
	resolvedLanguage := LanguageName(languageArgument, original, chosen.ProtectFormatTags)
	if original == "" {
		var language *string
		if explicitLanguage {
			value := resolvedLanguage
			language = &value
		}
		maxWidth := chosen.MaxWidth
		return emptyLayout(language, maxWidth), nil
	}

	layoutValue := original
	if !chosen.KeepManualBreaks {
		layoutValue = replaceNewlines(original, " ")
	}
	fullClusters := GraphemeClusters(layoutValue, chosen.ProtectFormatTags)
	protected, err := buildProtectedRanges(
		layoutValue,
		fullClusters,
		chosen,
		options.ProtectedTerms,
		options.Names,
		options.Phrases,
		options.LockedRanges,
	)
	if err != nil {
		return TextLayout{}, err
	}
	explicitBreaks, err := NormaliseManualBreaks(options.ManualBreaks)
	if err != nil {
		return TextLayout{}, err
	}
	var sections []paragraph
	if chosen.KeepManualBreaks {
		sections = paragraphs(layoutValue, chosen.ProtectFormatTags)
	} else {
		sections = []paragraph{{text: layoutValue, start: 0, end: len(fullClusters)}}
	}
	measure := options.MeasureOverride
	if measure == nil {
		measure = chosen.MeasureWidth
	}
	if measure == nil {
		fontPx := chosen.EffectiveFontPx()
		spacingPx := chosen.EffectiveSpacingPx()
		scaleX := chosen.ScaleX
		protect := chosen.ProtectFormatTags
		measure = func(value string) float64 {
			return EstimateTextWidth(value, fontPx, spacingPx, scaleX, protect)
		}
	}

	lines := make([]string, 0, 8)
	rawLines := make([]string, 0, 8)
	breaks := make([]int, 0, 8)
	widths := make([]float64, 0, 8)
	warnings := make([]LayoutWarning, 0, 4)

	for _, section := range sections {
		globalStart := section.start
		globalEnd := section.end
		localClusters := GraphemeClusters(section.text, chosen.ProtectFormatTags)
		localProtected := make([]protectedRange, 0, len(protected))
		for _, item := range protected {
			if item.End <= globalStart || item.Start >= globalEnd {
				continue
			}
			start := item.Start
			if start < globalStart {
				start = globalStart
			}
			end := item.End
			if end > globalEnd {
				end = globalEnd
			}
			start -= globalStart
			end -= globalStart
			if end > start {
				localProtected = append(localProtected, protectedRange{Start: start, End: end, Labels: item.Labels})
			}
		}
		forced := []int{0, len(localClusters)}
		for _, manual := range explicitBreaks {
			if globalStart < manual && manual < globalEnd {
				forced = append(forced, manual-globalStart)
			}
		}
		sort.Ints(forced)
		forced = uniqueInts(forced)

		for _, boundary := range forced[1 : len(forced)-1] {
			if insideRange(boundary, localProtected) {
				warnings = append(warnings, withLanguage(LayoutWarning{
					Code:     "manual_break_conflict",
					Message:  "A manual line break crosses a locked or protected range; the manual break was retained and the conflict was reported.",
					Severity: "warning",
					Details:  map[string]any{"boundary": globalStart + boundary},
				}, resolvedLanguage))
			}
		}
		if section.hasNewline && insideRange(globalEnd, protected) {
			warnings = append(warnings, withLanguage(LayoutWarning{
				Code:     "manual_break_conflict",
				Message:  "An existing manual line break crosses a locked or protected range; the line break was retained and the conflict was reported.",
				Severity: "warning",
				Details:  map[string]any{"boundary": globalEnd},
			}, resolvedLanguage))
		}

		if len(localClusters) == 0 {
			rawLines = append(rawLines, "")
			lines = append(lines, "")
			widths = append(widths, 0.0)
			if section.hasNewline {
				breaks = append(breaks, globalEnd)
			}
			continue
		}

		paragraphLineStart := len(lines)
		for index := 0; index+1 < len(forced); index++ {
			sectionStart := forced[index]
			sectionEnd := forced[index+1]
			cuts, sectionWarnings := chooseIntervalCuts(
				localClusters, sectionStart, sectionEnd, chosen.MaxWidth, measure, localProtected)
			for _, item := range sectionWarnings {
				warnings = append(warnings, withLanguage(item, resolvedLanguage))
			}
			bounds := append([]int{sectionStart}, cuts...)
			for position := 0; position+1 < len(bounds); position++ {
				lineStart := bounds[position]
				lineEnd := bounds[position+1]
				raw := strings.Join(localClusters[lineStart:lineEnd], "")
				trimmed := TrimDisplay(raw)
				rawLines = append(rawLines, raw)
				lines = append(lines, trimmed)
				widths = append(widths, measure(trimmed))
				if lineEnd < sectionEnd || sectionEnd < len(localClusters) || section.hasNewline {
					breaks = append(breaks, globalStart+lineEnd)
				}
			}
		}

		if section.hasNewline {
			boundary := globalEnd
			if len(breaks) == 0 || breaks[len(breaks)-1] != boundary {
				breaks = append(breaks, boundary)
			}
		}

		for index := paragraphLineStart; index < len(rawLines); index++ {
			if chosen.MaxWidth != nil && widths[index] > *chosen.MaxWidth+1e-7 {
				warnings = append(warnings, withLanguage(LayoutWarning{
					Code:     "no_legal_fit",
					Message:  "The preserved manual/locked layout is wider than the available width; the complete line was retained.",
					Severity: "warning",
					Details: map[string]any{
						"reason":    "manual_break_or_locked_range",
						"width":     widths[index],
						"max_width": *chosen.MaxWidth,
					},
				}, resolvedLanguage))
			}
		}
	}

	visible := VisibleGraphemeCount(original, chosen.ProtectFormatTags)
	return TextLayout{
		Text:             original,
		Language:         &resolvedLanguage,
		Lines:            lines,
		RawLines:         rawLines,
		GraphemeBreaks:   sortedUniqueInts(breaks),
		Widths:           widths,
		VisibleGraphemes: visible,
		Warnings:         dedupeWarnings(warnings),
		MaxWidth:         chosen.MaxWidth,
	}, nil
}

func uniqueInts(values []int) []int {
	result := values[:0]
	for index, value := range values {
		if index == 0 || value != values[index-1] {
			result = append(result, value)
		}
	}
	return result
}

func sortedUniqueInts(values []int) []int {
	if len(values) == 0 {
		return []int{}
	}
	sorted := append([]int{}, values...)
	sort.Ints(sorted)
	return uniqueInts(sorted)
}

func warningKey(item LayoutWarning) string {
	var builder strings.Builder
	builder.WriteString(item.Code)
	builder.WriteString("\x00")
	if item.Language != nil {
		builder.WriteString(*item.Language)
	}
	builder.WriteString("\x00")
	builder.WriteString(item.Message)
	builder.WriteString("\x00")
	keys := make([]string, 0, len(item.Details))
	for key := range item.Details {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		builder.WriteString(key)
		builder.WriteString("=")
		builder.WriteString(itemText(item.Details[key]))
		builder.WriteString("\x01")
	}
	return builder.String()
}

func dedupeWarnings(warnings []LayoutWarning) []LayoutWarning {
	seen := make(map[string]bool, len(warnings))
	result := make([]LayoutWarning, 0, len(warnings))
	for _, item := range warnings {
		key := warningKey(item)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, item)
	}
	return result
}

type dpChoice struct {
	overflow   int
	lines      int
	negQuality float64
	deficit    float64
	boundary   int
}

func (item dpChoice) less(other dpChoice) bool {
	if item.overflow != other.overflow {
		return item.overflow < other.overflow
	}
	if item.lines != other.lines {
		return item.lines < other.lines
	}
	if item.negQuality != other.negQuality {
		return item.negQuality < other.negQuality
	}
	if item.deficit != other.deficit {
		return item.deficit < other.deficit
	}
	// The cut lists the old tie-break compared always started with their
	// distinct transition boundary, so the first element decided every tie.
	// Comparing boundaries directly is the same ordering without building the
	// lists.
	return item.boundary < other.boundary
}

func chooseIntervalCuts(clusters []string, start, end int, maxWidth *float64, measure func(string) float64, protected []protectedRange) ([]int, []LayoutWarning) {
	if end <= start {
		return []int{}, []LayoutWarning{}
	}
	legal := make([]int, 0, end-start)
	for boundary := start + 1; boundary < end; boundary++ {
		if lineBreakAllowed(clusters, boundary, protected, start, end) {
			legal = append(legal, boundary)
		}
	}
	legal = append(legal, end)
	positions := append([]int{start}, legal...)
	best := map[int]dpChoice{end: {}}
	overflowStarts := false

	for index := len(positions) - 2; index >= 0; index-- {
		position := positions[index]
		// legal is sorted and positions walks it backwards, so every boundary
		// past position is the tail slice legal[index:].
		candidates := legal[index:]
		widths := make(map[int]float64, len(candidates))
		fitting := candidates
		if maxWidth != nil {
			filtered := make([]int, 0, len(candidates))
			for _, boundary := range candidates {
				width := measure(displaySlice(clusters, position, boundary))
				widths[boundary] = width
				if width <= *maxWidth+1e-7 {
					filtered = append(filtered, boundary)
				}
			}
			fitting = filtered
		}
		if len(fitting) == 0 {
			if len(candidates) > 0 {
				fitting = candidates[:1]
			} else {
				fitting = []int{end}
			}
			overflowStarts = true
		}
		var chosen dpChoice
		hasChoice := false
		for _, boundary := range fitting {
			tail, found := best[boundary]
			if !found {
				continue
			}
			width, measured := widths[boundary]
			if !measured {
				width = measure(displaySlice(clusters, position, boundary))
			}
			overflow := 0
			if maxWidth != nil && width > *maxWidth+1e-7 {
				overflow = 1
			}
			quality := 0.0
			if boundary < end {
				quality = breakQuality(clusters, boundary, position, end)
			}
			quality -= linePenalty(clusters, position, boundary)
			deficit := 0.0
			if maxWidth != nil {
				deficit = *maxWidth - width
				if deficit < 0 {
					deficit = 0
				}
				deficit *= deficit
			}
			candidate := dpChoice{
				overflow:   overflow + tail.overflow,
				lines:      1 + tail.lines,
				negQuality: -quality + tail.negQuality,
				deficit:    deficit + tail.deficit,
				boundary:   boundary,
			}
			if !hasChoice || candidate.less(chosen) {
				chosen = candidate
				hasChoice = true
			}
		}
		if hasChoice {
			best[position] = chosen
		}
	}

	choice, found := best[start]
	if !found {
		return []int{end}, []LayoutWarning{{
			Code:     "no_legal_fit",
			Message:  "No legal line break can preserve the complete subtitle text; the overflowing text was retained.",
			Severity: "warning",
			Details:  map[string]any{"reason": "no_boundary"},
		}}
	}
	// Walk the chosen boundaries back into the cut list; the chain strictly
	// advances toward end, so it fits in one pass over the positions.
	cuts := make([]int, 0, 8)
	position := choice.boundary
	for range positions {
		cuts = append(cuts, position)
		if position == end {
			break
		}
		position = best[position].boundary
	}
	warnings := make([]LayoutWarning, 0, 1)
	if overflowStarts || choice.overflow != 0 {
		warnings = append(warnings, LayoutWarning{
			Code:     "no_legal_fit",
			Message:  "No legal width-constrained fit exists for at least one protected subtitle unit; no text was truncated.",
			Severity: "warning",
			Details:  map[string]any{"reason": "protected_or_unbreakable_content"},
		})
	}
	return cuts, warnings
}

func readingSpeed(layout TextLayout, durationSeconds *float64) *float64 {
	if durationSeconds == nil || *durationSeconds <= 0 {
		return nil
	}
	value := float64(layout.VisibleGraphemes) / *durationSeconds
	return &value
}

func limitForLanguage(policy LayoutPolicy, language *string) *float64 {
	if language == nil || *language == "" {
		return nil
	}
	limits, scalar := readSpeedLimits(policy.ReadSpeedLimits)
	if scalar != nil {
		return scalar
	}
	if limits == nil {
		return nil
	}
	resolved := strings.ToLower(*language)
	if value, found := limits[resolved]; found {
		return &value
	}
	base := resolved
	if index := strings.Index(resolved, "-"); index >= 0 {
		base = resolved[:index]
	}
	if value, found := limits[base]; found {
		return &value
	}
	return nil
}

// readSpeedLimits normalises the policy's read-speed configuration into either
// a lower-cased lookup table or a single universal limit.
func readSpeedLimits(configured any) (map[string]float64, *float64) {
	switch typed := configured.(type) {
	case nil:
		return nil, nil
	case map[string]float64:
		limits := make(map[string]float64, len(typed))
		for key, value := range typed {
			limits[strings.ToLower(itemText(key))] = value
		}
		return limits, nil
	case map[string]any:
		limits := make(map[string]float64, len(typed))
		for key, value := range typed {
			number, ok := toFloat(value)
			if !ok {
				continue
			}
			limits[strings.ToLower(itemText(key))] = number
		}
		return limits, nil
	}
	if number, ok := toFloat(configured); ok {
		return nil, &number
	}
	return nil, nil
}

func languageQualityWarnings(layout TextLayout, policy LayoutPolicy, durationSeconds *float64) []LayoutWarning {
	warnings := append([]LayoutWarning{}, layout.Warnings...)
	if layout.Text == "" {
		return dedupeWarnings(warnings)
	}
	subject := "subtitle"
	if layout.Language != nil && *layout.Language != "" {
		subject = *layout.Language
	}
	if policy.MaxLines != nil && layout.LineCount() > *policy.MaxLines {
		warnings = append(warnings, LayoutWarning{
			Code: "max_lines_exceeded",
			Message: "This " + subject + " field uses " + itoa(layout.LineCount()) +
				" lines; the configured maximum is " + itoa(*policy.MaxLines) + ".",
			Severity: "warning",
			Language: layout.Language,
			Details:  map[string]any{"actual": layout.LineCount(), "maximum": *policy.MaxLines},
		})
	}
	speed := readingSpeed(layout, durationSeconds)
	limit := limitForLanguage(policy, layout.Language)
	if speed != nil && limit != nil && *speed > *limit {
		warnings = append(warnings, LayoutWarning{
			Code: "reading_speed_exceeded",
			Message: "This " + subject + " field is approximately " + pythonFloat(*speed, 2) +
				" visible graphemes/second, above the configured limit of " + pythonFloat(*limit, 2) + ".",
			Severity: "warning",
			Language: layout.Language,
			Details: map[string]any{
				"speed":            *speed,
				"limit":            *limit,
				"duration_seconds": durationSeconds,
			},
		})
	}
	if policy.WarnDuration && durationSeconds != nil && *durationSeconds > 0 {
		if policy.MinDuration != 0 && *durationSeconds < policy.MinDuration {
			warnings = append(warnings, LayoutWarning{
				Code: "duration_too_short",
				Message: "The subtitle is displayed for " + pythonFloat(*durationSeconds, 2) +
					" seconds, shorter than the " + pythonFloat(policy.MinDuration, 2) +
					"-second quality-check threshold.",
				Severity: "warning",
				Language: layout.Language,
				Details: map[string]any{
					"duration_seconds": *durationSeconds,
					"minimum":          policy.MinDuration,
				},
			})
		} else if policy.MaxDuration != 0 && *durationSeconds > policy.MaxDuration {
			warnings = append(warnings, LayoutWarning{
				Code: "duration_too_long",
				Message: "The subtitle is displayed for " + pythonFloat(*durationSeconds, 2) +
					" seconds, longer than the " + pythonFloat(policy.MaxDuration, 2) +
					"-second quality-check threshold.",
				Severity: "warning",
				Language: layout.Language,
				Details: map[string]any{
					"duration_seconds": *durationSeconds,
					"maximum":          policy.MaxDuration,
				},
			})
		}
	}
	return dedupeWarnings(warnings)
}

// SubtitleOptions configures one layout_subtitle call.
type SubtitleOptions struct {
	StartMS                  any
	EndMS                    any
	Policy                   *LayoutPolicy
	SourceLanguage           *string
	TranslatedLanguage       *string
	ProtectedTerms           []string
	SourceProtectedTerms     []string
	TranslatedProtectedTerms []string
	Terms                    []string
	Phrases                  []string
	Names                    []string
	SourceNames              []string
	TranslatedNames          []string
	LockedRanges             any
	SourceLockedRanges       any
	TranslatedLockedRanges   any
	ManualBreaks             []int
	SourceManualBreaks       []int
	TranslatedManualBreaks   []int
	LanguageMode             any
}

func nestedGet(values map[string]any, fallback any, keys ...string) any {
	if len(keys) == 0 {
		return fallback
	}
	if len(keys) == 1 {
		if value, found := values[keys[0]]; found {
			return value
		}
		return fallback
	}
	inner := nestedGet(values, fallback, keys[1:]...)
	if value, found := values[keys[0]]; found {
		return value
	}
	return inner
}

// LayoutSubtitle lays out one bilingual cue while preserving content and timing.
func LayoutSubtitle(sourceText any, translatedText string, options *SubtitleOptions) (SubtitleLayoutResult, error) {
	if options == nil {
		options = &SubtitleOptions{}
	}
	var segment map[string]any
	var sourceValue, translatedValue string
	if values, ok := sourceText.(map[string]any); ok {
		segment = values
		sourceValue = coerceText(nestedGet(segment, "", "source_text", "original_text", "source", "text"))
		translatedValue = coerceText(nestedGet(segment, translatedText, "translated_text", "translation", "translated"))
	} else {
		sourceValue = coerceText(sourceText)
		translatedValue = coerceText(translatedText)
	}
	startMS := options.StartMS
	endMS := options.EndMS
	if segment != nil {
		if startMS == nil {
			startMS = nestedGet(segment, nil, "start_ms", "start")
		}
		if endMS == nil {
			endMS = nestedGet(segment, nil, "end_ms", "end")
		}
	}
	chosen := DefaultPolicy()
	if options.Policy != nil {
		chosen = *options.Policy
	}
	protectionOptions := map[string][]string{}
	addTerms := func(key string, value any) {
		if !truthy(value) {
			return
		}
		protectionOptions[key] = NormaliseTerms(stringList(value))
	}
	addTerms("source_protected_terms", firstTruthy(stringsToAny(options.SourceProtectedTerms), stringsToAny(options.ProtectedTerms)))
	addTerms("translated_protected_terms", firstTruthy(stringsToAny(options.TranslatedProtectedTerms), stringsToAny(options.ProtectedTerms)))
	addTerms("terms", stringsToAny(options.Terms))
	addTerms("phrases", stringsToAny(options.Phrases))
	addTerms("source_names", firstTruthy(stringsToAny(options.SourceNames), stringsToAny(options.Names)))
	addTerms("translated_names", firstTruthy(stringsToAny(options.TranslatedNames), stringsToAny(options.Names)))
	language := NormalizeLanguageMode(options.LanguageMode)
	var cueID any
	if segment != nil {
		cueID = nestedGet(segment, nil, "id", "cue_id")
	}

	translatedForLayout := ""
	if language.TranslatedEnabled {
		translatedForLayout = translatedValue
	}
	translatedLanguage := options.TranslatedLanguage
	if translatedLanguage == nil && translatedValue != "" {
		value := LanguageName("", translatedValue, chosen.ProtectFormatTags)
		translatedLanguage = &value
	}
	sourceForLayout := ""
	if language.SourceEnabled {
		sourceForLayout = sourceValue
	}
	sourceLayout, err := LayoutText(sourceForLayout, &TextLayoutOptions{
		Policy:         &chosen,
		Language:       options.SourceLanguage,
		ProtectedTerms: protectionOptions["source_protected_terms"],
		Terms:          protectionOptions["terms"],
		Phrases:        protectionOptions["phrases"],
		Names:          protectionOptions["source_names"],
		LockedRanges:   firstTruthy(options.SourceLockedRanges, options.LockedRanges),
		ManualBreaks:   firstInts(options.SourceManualBreaks, options.ManualBreaks),
	})
	if err != nil {
		return SubtitleLayoutResult{}, err
	}
	translatedLayout, err := LayoutText(translatedForLayout, &TextLayoutOptions{
		Policy:         &chosen,
		Language:       translatedLanguage,
		ProtectedTerms: protectionOptions["translated_protected_terms"],
		Terms:          protectionOptions["terms"],
		Phrases:        protectionOptions["phrases"],
		Names:          protectionOptions["translated_names"],
		LockedRanges:   options.TranslatedLockedRanges,
		ManualBreaks:   options.TranslatedManualBreaks,
	})
	if err != nil {
		return SubtitleLayoutResult{}, err
	}

	var durationSeconds *float64
	if startMS != nil && endMS != nil {
		startValue, startOK := toFloat(startMS)
		endValue, endOK := toFloat(endMS)
		if startOK && endOK {
			value := (endValue - startValue) / 1000.0
			durationSeconds = &value
		}
	}
	sourceLayout.ReadingSpeed = readingSpeed(sourceLayout, durationSeconds)
	translatedLayout.ReadingSpeed = readingSpeed(translatedLayout, durationSeconds)
	sourceLayout.Warnings = languageQualityWarnings(sourceLayout, chosen, durationSeconds)
	translatedLayout.Warnings = languageQualityWarnings(translatedLayout, chosen, durationSeconds)

	totalLines := sourceLayout.LineCount() + translatedLayout.LineCount()
	totalHeight := 0.0
	if totalLines > 0 {
		totalHeight = float64(totalLines) * chosen.EffectiveLineHeight()
		spacing := float64(maxInt(0, totalLines-1)) * chosen.LineSpacing
		totalHeight += spacing
		if sourceLayout.LineCount() > 0 && translatedLayout.LineCount() > 0 {
			totalHeight += chosen.EffectiveInterLanguageGap()
		}
	}
	warnings := append([]LayoutWarning{}, sourceLayout.Warnings...)
	warnings = append(warnings, translatedLayout.Warnings...)
	if chosen.MaxTotalLines != nil && totalLines > *chosen.MaxTotalLines {
		warnings = append(warnings, LayoutWarning{
			Code: "max_total_lines_exceeded",
			Message: "The bilingual cue uses " + itoa(totalLines) +
				" lines; the configured total maximum is " + itoa(*chosen.MaxTotalLines) + ".",
			Severity: "warning",
			Details:  map[string]any{"actual": totalLines, "maximum": *chosen.MaxTotalLines},
		})
	}
	maxHeight := chosen.EffectiveMaxHeight()
	if maxHeight != nil && totalHeight > *maxHeight+1e-7 {
		warnings = append(warnings, LayoutWarning{
			Code: "max_height_exceeded",
			Message: "The bilingual cue is approximately " + pythonFloat(totalHeight, 2) +
				" px high, above the configured maximum of " + pythonFloat(*maxHeight, 2) + " px.",
			Severity: "warning",
			Details:  map[string]any{"actual": totalHeight, "maximum": *maxHeight},
		})
	}
	if startMS != nil && endMS != nil && (durationSeconds == nil || *durationSeconds <= 0) {
		var durationValue any
		if durationSeconds != nil {
			durationValue = *durationSeconds
		}
		warnings = append(warnings, LayoutWarning{
			Code:     "invalid_timing",
			Message:  "Cue timing must have a positive duration for reading-speed checks; the original timing values were preserved.",
			Severity: "warning",
			Details: map[string]any{
				"start_ms":         startMS,
				"end_ms":           endMS,
				"duration_seconds": durationValue,
			},
		})
	}

	var manualBreaks any
	if truthy(options.SourceManualBreaks) || truthy(options.ManualBreaks) ||
		truthy(options.TranslatedManualBreaks) {
		sourceBreaks := firstInts(options.SourceManualBreaks, options.ManualBreaks)
		manualBreaks = map[string]any{
			"source":     intsToAny(sourceBreaks),
			"translated": intsToAny(options.TranslatedManualBreaks),
		}
	}
	var lockedRanges any
	if truthy(options.SourceLockedRanges) || truthy(options.LockedRanges) || truthy(options.TranslatedLockedRanges) {
		lockedRanges = map[string]any{
			"source":     firstTruthy(options.SourceLockedRanges, options.LockedRanges),
			"translated": options.TranslatedLockedRanges,
		}
	}
	return SubtitleLayoutResult{
		SourceText:     sourceValue,
		TranslatedText: translatedValue,
		StartMS:        startMS,
		EndMS:          endMS,
		Source:         sourceLayout,
		Translated:     translatedLayout,
		TotalHeight:    totalHeight,
		TotalLines:     totalLines,
		Warnings:       dedupeWarnings(warnings),
		PolicyVersion:  PolicyVersion,
		CueID:          cueID,
		LanguageMode:   language.Mode,
		LayoutPolicy:   chosen.ToMap(),
		LayoutOptions:  protectionOptions,
		ManualBreaks:   manualBreaks,
		LockedRanges:   lockedRanges,
	}, nil
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	digits := make([]byte, 0, 12)
	for value > 0 {
		digits = append(digits, byte('0'+value%10))
		value /= 10
	}
	if negative {
		digits = append(digits, '-')
	}
	for left, right := 0, len(digits)-1; left < right; left, right = left+1, right-1 {
		digits[left], digits[right] = digits[right], digits[left]
	}
	return string(digits)
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func stringsToAny(values []string) any {
	if len(values) == 0 {
		return nil
	}
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	return result
}

func intsToAny(values []int) []any {
	if values == nil {
		return nil
	}
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	return result
}

func firstInts(values ...[]int) []int {
	for _, value := range values {
		if len(value) > 0 {
			return value
		}
	}
	return nil
}

// LayoutSegment lays out an existing Vidora segment mapping.
func LayoutSegment(segment map[string]any, policy *LayoutPolicy, options *SubtitleOptions) (SubtitleLayoutResult, error) {
	merged := SubtitleOptions{}
	if options != nil {
		merged = *options
	}
	if policy != nil {
		merged.Policy = policy
	}
	return LayoutSubtitle(segment, "", &merged)
}

// LayoutSegments applies the same policy to each cue independently.
func LayoutSegments(segments []map[string]any, policy *LayoutPolicy, options *SubtitleOptions) ([]SubtitleLayoutResult, error) {
	chosen := DefaultPolicy()
	if policy != nil {
		chosen = *policy
	}
	result := make([]SubtitleLayoutResult, 0, len(segments))
	for _, segment := range segments {
		item, err := LayoutSegment(segment, &chosen, options)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, nil
}

// WrapOptions configures the WrapLines convenience wrappers.
type WrapOptions struct {
	FontPx            *float64
	SpacingPx         *float64
	ScaleX            *float64
	ProtectFormatTags *bool
	Language          *string
	ProtectedTerms    []string
	LockedRanges      any
	ManualBreaks      []int
}

// WrapLines returns the display lines for one language field.
func WrapLines(text string, maxWidth float64, options *WrapOptions) ([]string, error) {
	policy := DefaultPolicy()
	width := maxWidth
	policy.MaxWidth = &width
	policy.MaxLines = nil
	policy.MaxTotalLines = nil
	if options != nil {
		if options.FontPx != nil {
			policy.FontPx = options.FontPx
		}
		if options.SpacingPx != nil {
			policy.SpacingPx = options.SpacingPx
		}
		if options.ScaleX != nil {
			policy.ScaleX = *options.ScaleX
		}
		if options.ProtectFormatTags != nil {
			policy.ProtectFormatTags = *options.ProtectFormatTags
		}
	}
	layoutOptions := &TextLayoutOptions{Policy: &policy}
	if options != nil {
		layoutOptions.Language = options.Language
		layoutOptions.ProtectedTerms = options.ProtectedTerms
		layoutOptions.LockedRanges = options.LockedRanges
		layoutOptions.ManualBreaks = options.ManualBreaks
	}
	result, err := LayoutText(text, layoutOptions)
	if err != nil {
		return nil, err
	}
	return result.Lines, nil
}

// WrapText joins WrapLines output with newlines.
func WrapText(text string, maxWidth float64, options *WrapOptions) (string, error) {
	lines, err := WrapLines(text, maxWidth, options)
	if err != nil {
		return "", err
	}
	return strings.Join(lines, "\n"), nil
}
