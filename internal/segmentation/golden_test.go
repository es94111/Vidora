package segmentation

import (
	"testing"
)

// TestSegmentationGolden compares the cue splitter against the frozen baseline
// in testdata/segmentation.json, captured from the reference during the port.
func TestSegmentationGolden(t *testing.T) {
	fixture := loadFixture(t)
	checks := map[string]func(t *testing.T, want any){
		"constants":      checkConstantsSection,
		"display_width":  checkDisplayWidth,
		"boundary_ranks": checkBoundaryRanks,
		"splits":         checkSplits,
		"cues":           checkCues,
		"segments":       checkSegmentList,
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

func checkConstantsSection(t *testing.T, want any) {
	t.Helper()
	compare(t, want, map[string]any{
		"default_max_seconds": DefaultMaxSeconds,
		"default_max_width":   DefaultMaxWidth,
		"min_piece_ms":        MinPieceMS,
		"max_pieces_per_cue":  MaxPiecesPerCue,
		"rank_penalty":        rankPenalty,
	})
}

func checkDisplayWidth(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		text, _ := fields["text"].(string)
		t.Run(text, func(t *testing.T) {
			compare(t, fields["width"], DisplayWidth(text))
		})
	}
}

func checkBoundaryRanks(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		text, _ := fields["text"].(string)
		t.Run(text, func(t *testing.T) {
			compare(t, fields["ranks"], boundaryRanks([]rune(text)))
		})
	}
}

func checkSplits(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		text, _ := fields["text"].(string)
		count := intOf(t, fields["count"])
		weights := intsOf(t, fields["weights"])
		t.Run(text, func(t *testing.T) {
			runValue(t, fields["result"], func() (any, error) {
				return SplitText(text, count, weights), nil
			})
		})
	}
}

func checkCues(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		cue := mustMap(t, fields["cue"])
		maxSeconds := floatOf(t, fields["max_seconds"])
		maxWidth := intOf(t, fields["max_width"])
		t.Run(string(mustJSON(t, cue)), func(t *testing.T) {
			runValue(t, fields["result"], func() (any, error) {
				pieces, err := SplitCue(cue, maxSeconds, maxWidth)
				if err != nil {
					return nil, err
				}
				return pieces, nil
			})
		})
	}
}

func checkSegmentList(t *testing.T, want any) {
	t.Helper()
	for _, entry := range mustSlice(t, want) {
		fields := mustMap(t, entry)
		segments := mappingsOf(t, fields["segments"])
		t.Run(string(mustJSON(t, segments)), func(t *testing.T) {
			runValue(t, fields["result"], func() (any, error) {
				pieces, err := SplitSegments(segments, DefaultMaxSeconds, DefaultMaxWidth)
				if err != nil {
					return nil, err
				}
				return pieces, nil
			})
		})
	}
}
