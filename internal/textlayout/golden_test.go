package textlayout_test

import (
	"testing"

	"github.com/es94111/vidora/internal/textlayout"
)

// TestTextLayoutGolden compares the subtitle layout helpers against the frozen
// baseline in testdata/layout.json, captured from the reference during the port.
func TestTextLayoutGolden(t *testing.T) {
	fixture := loadFixture(t)
	checks := map[string]func(t *testing.T, want any){
		"constants":     checkConstants,
		"policy":        checkPolicy,
		"graphemes":     checkGraphemes,
		"widths":        checkWidths,
		"text":          checkText,
		"subtitle":      checkSubtitle,
		"segments":      checkSegments,
		"wrap":          checkWrap,
		"language_mode": checkLanguageMode,
	}
	for _, name := range sortedKeys(checks) {
		want, present := fixture[name]
		if !present {
			t.Fatalf("fixture has no %s section", name)
		}
		t.Run(name, func(t *testing.T) {
			checks[name](t, want)
		})
	}
}

func checkConstants(t *testing.T, want any) {
	t.Helper()
	section := mustMap(t, want)
	compare(t, section, map[string]any{
		"policy_version":       textlayout.PolicyVersion,
		"grapheme_index_unit":  textlayout.GraphemeIndexUnit,
		"line_start_forbidden": runeList(textlayout.SortedRunes(textlayout.LineStartForbidden)),
		"line_end_forbidden":   runeList(textlayout.SortedRunes(textlayout.LineEndForbidden)),
		"sentence_end":         runeList(textlayout.SortedRunes(textlayout.SentenceEnd)),
		"clause_end":           runeList(textlayout.SortedRunes(textlayout.ClauseEnd)),
		"dangling_end":         runeList(textlayout.SortedRunes(textlayout.DanglingEnd)),
		"cjk_phrases":          textlayout.DefaultCJKPhrases,
		"default_policy":       textlayout.DefaultPolicy().ToMap(),
	})
}

func checkPolicy(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		mapping := mustMap(t, fields["mapping"])
		t.Run(mustJSON(t, mapping), func(t *testing.T) {
			runOutcome(t, fields["result"], func() (any, error) {
				policy, err := textlayout.PolicyFromMapping(mapping)
				if err != nil {
					return nil, err
				}
				return policy.ToMap(), nil
			})
		})
	}
}

func checkGraphemes(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		text, _ := fields["text"].(string)
		protect, _ := fields["protect_format_tags"].(bool)
		t.Run(mustJSON(t, text), func(t *testing.T) {
			clusters := textlayout.GraphemeClusters(text, protect)
			widths := make([]float64, 0, len(clusters))
			clusterList := make([]any, 0, len(clusters))
			for _, cluster := range clusters {
				widths = append(widths, textlayout.ClusterWidthEM(cluster))
				clusterList = append(clusterList, cluster)
			}
			boundaries := textlayout.GraphemeBoundaries(text, protect)
			boundaryList := make([]any, 0, len(boundaries))
			for _, value := range boundaries {
				boundaryList = append(boundaryList, value)
			}
			widthList := make([]any, 0, len(widths))
			for _, value := range widths {
				widthList = append(widthList, value)
			}
			compare(t, fields, map[string]any{
				"text":                text,
				"protect_format_tags": protect,
				"clusters":            clusterList,
				"boundaries":          boundaryList,
				"width_em":            widthList,
				"visible":             textlayout.VisibleGraphemeCount(text, protect),
			})
		})
	}
}

func checkWidths(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		text, _ := fields["text"].(string)
		t.Run(mustJSON(t, text), func(t *testing.T) {
			got := textlayout.EstimateTextWidth(
				text,
				mustFloat(t, fields["font_px"]),
				mustFloat(t, fields["spacing_px"]),
				mustFloat(t, fields["scale_x"]),
				fields["protect_format_tags"].(bool),
			)
			compare(t, fields["width"], got)
		})
	}
}

func checkText(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		text := fields["text"]
		options := textOptionsOf(t, fields["kwargs"])
		t.Run(mustJSON(t, fields["kwargs"]), func(t *testing.T) {
			runOutcome(t, fields["result"], func() (any, error) {
				layout, err := textlayout.LayoutText(text, options)
				if err != nil {
					return nil, err
				}
				return layout.AsDict(), nil
			})
		})
	}
}

func checkSubtitle(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		source := fields["source"]
		translated, _ := fields["translated"].(string)
		options := subtitleOptionsOf(t, fields["kwargs"])
		t.Run(mustJSON(t, source), func(t *testing.T) {
			runOutcome(t, fields["result"], func() (any, error) {
				layout, err := textlayout.LayoutSubtitle(source, translated, options)
				if err != nil {
					return nil, err
				}
				return layout.AsDict(), nil
			})
		})
	}
}

func checkSegments(t *testing.T, want any) {
	t.Helper()
	policy := mustPolicy(t, map[string]any{"max_width": 200})
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		segment := mustMap(t, fields["segment"])
		t.Run(mustJSON(t, segment), func(t *testing.T) {
			runOutcome(t, fields["result"], func() (any, error) {
				layout, err := textlayout.LayoutSegment(segment, &policy, nil)
				if err != nil {
					return nil, err
				}
				return layout.AsDict(), nil
			})
		})
	}
}

func checkWrap(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		text, _ := fields["text"].(string)
		maxWidth := mustFloat(t, fields["max_width"])
		options := wrapOptionsOf(t, fields["kwargs"])
		t.Run(mustJSON(t, fields["kwargs"]), func(t *testing.T) {
			runOutcome(t, fields["result"], func() (any, error) {
				lines, err := textlayout.WrapLines(text, maxWidth, options)
				if err != nil {
					return nil, err
				}
				wrapped, err := textlayout.WrapText(text, maxWidth, options)
				if err != nil {
					return nil, err
				}
				items := make([]any, 0, len(lines))
				for _, line := range lines {
					items = append(items, line)
				}
				return map[string]any{"lines": items, "text": wrapped}, nil
			})
		})
	}
}

func checkLanguageMode(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		value := fields["mode"]
		t.Run(mustJSON(t, value), func(t *testing.T) {
			runOutcome(t, fields["result"], func() (any, error) {
				return textlayout.NormalizeLanguageMode(value).AsDict(), nil
			})
		})
	}
}

func mustFloat(t *testing.T, value any) float64 {
	t.Helper()
	number, ok := value.(interface{ Float64() (float64, error) })
	if !ok {
		t.Fatalf("want a number, got %T", value)
	}
	parsed, err := number.Float64()
	if err != nil {
		t.Fatalf("bad number: %v", err)
	}
	return parsed
}

func mustPolicy(t *testing.T, mapping map[string]any) textlayout.LayoutPolicy {
	t.Helper()
	policy, err := textlayout.PolicyFromMapping(mapping)
	if err != nil {
		t.Fatalf("policy %v: %v", mapping, err)
	}
	return policy
}
