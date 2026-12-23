package ai_test

import (
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// chunksOf reads recorded transcript chunks.
func chunksOf(t *testing.T, value any) [][]string {
	t.Helper()
	result := [][]string{}
	for _, chunk := range mustSlice(t, value) {
		result = append(result, textsOf(t, chunk))
	}
	return result
}

// summariesToAny renders chunk summaries in the fixture's shape.
func summariesToAny(values []ai.ChunkSummary) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		quotes := make([]any, 0, len(value.Quotes))
		for _, quote := range value.Quotes {
			quotes = append(quotes, map[string]any{"time": quote.Time, "text": quote.Text})
		}
		points := make([]any, 0, len(value.Points))
		for _, point := range value.Points {
			points = append(points, point)
		}
		result = append(result, map[string]any{
			"index": value.Index, "points": points, "quotes": quotes,
		})
	}
	return result
}

// progressToAny renders a recorded progress trail.
func progressToAny(steps [][2]int) []any {
	result := make([]any, 0, len(steps))
	for _, step := range steps {
		result = append(result, []any{step[0], step[1]})
	}
	return result
}

// callsToAny keeps an unused script comparable with the recorded empty list.
func callsToAny(calls []any) any {
	if calls == nil {
		return []any{}
	}
	return calls
}

// assetOrNil flattens the “(text, ok)“ result so a rejected asset compares
// as null, the way the Python baseline records “None“.
func assetOrNil(text string, ok bool) any {
	if !ok {
		return nil
	}
	return text
}

// TestSummaryGolden replays the transcript, chunk and reading-asset baseline.
func TestSummaryGolden(t *testing.T) {
	summary := mustMap(t, mustMap(t, loadJSONFixture(t, "provider.json")["provider"])["summary"])
	t.Run("transcript_lines", func(t *testing.T) {
		for _, item := range mustSlice(t, summary["transcript_lines"]) {
			fields := mustMap(t, item)
			segments := mapsOf(t, fields["segments"])
			lines, err := ai.TranscriptLines(segments)
			expectOutcome(t, fields["outcome"],
				func() any { return textsToAny(lines) }, func() error { return err })
		}
	})
	t.Run("split", func(t *testing.T) {
		for _, item := range mustSlice(t, summary["split"]) {
			fields := mustMap(t, item)
			budget := int(numberOf(t, fields["budget"]))
			lines := textsOf(t, fields["lines"])
			chunks := ai.SplitTranscript(lines, budget)
			expectOutcome(t, fields["outcome"], func() any {
				result := make([]any, 0, len(chunks))
				for _, chunk := range chunks {
					result = append(result, textsToAny(chunk))
				}
				return result
			}, func() error { return nil })
		}
	})
	t.Run("render_chunks", func(t *testing.T) {
		summaries := []ai.ChunkSummary{
			{Index: 1, Points: []string{"一", "二"}, Quotes: []ai.SummaryQuote{{Time: "00:01", Text: "原話"}}},
			{Index: 2, Points: []string{}, Quotes: []ai.SummaryQuote{}},
			{Index: 3, Points: []string{"三"}, Quotes: []ai.SummaryQuote{}},
		}
		expectOutcome(t, summary["render_chunks"],
			func() any { return ai.RenderChunkSummaries(summaries) }, func() error { return nil })
	})
	t.Run("structured", func(t *testing.T) {
		for _, item := range mustSlice(t, summary["structured"]) {
			fields := mustMap(t, item)
			payload := mustMap(t, fields["payload"])
			kind := stringField(t, fields, "kind")
			text, err := ai.RenderStructuredSummary(payload, kind)
			expectOutcome(t, fields["outcome"], func() any { return text }, func() error { return err })
		}
	})
	t.Run("complete_summary", func(t *testing.T) {
		for _, item := range mustSlice(t, summary["complete_summary"]) {
			fields := mustMap(t, item)
			value := fields["value"]
			kind := stringField(t, fields, "kind")
			allowLegacy := boolField(t, fields, "allow_legacy")
			text, err := ai.CompleteSummaryMarkdown(value, kind, allowLegacy)
			expectOutcome(t, fields["outcome"], func() any { return text }, func() error { return err })
		}
	})
	t.Run("assets", func(t *testing.T) {
		for _, item := range mustSlice(t, summary["assets"]) {
			fields := mustMap(t, item)
			kind := stringField(t, fields, "kind")
			value := fields["value"]
			expectOutcome(t, fields["outcome"], func() any {
				return assetOrNil(ai.NormalizeReadingAsset(kind, value, false))
			}, func() error { return nil })
		}
	})
	t.Run("generate", func(t *testing.T) {
		for _, item := range mustSlice(t, summary["generate"]) {
			fields := mustMap(t, item)
			t.Run(stringField(t, fields, "label"), func(t *testing.T) {
				segments := mapsOf(t, fields["segments"])
				script := newReplyScript(t, fields)
				var assets map[string]string
				// This Python baseline predates evidence checks and includes
				// an unsupported direct quote. Replay the saved-job contract.
				assets, err := ai.GenerateLegacyReading(script.complete, segments, nil, "", &ai.ReadingStats{})
				expectOutcome(t, fields["outcome"],
					func() any { return assets }, func() error { return err })
				compareJSON(t, fields["calls"], callsToAny(script.calls))
			})
		}
	})
	t.Run("summarise", func(t *testing.T) {
		for _, item := range mustSlice(t, summary["summarise"]) {
			fields := mustMap(t, item)
			t.Run(stringField(t, fields, "label"), func(t *testing.T) {
				chunks := chunksOf(t, fields["chunks"])
				script := newReplyScript(t, fields)
				steps := [][2]int{}
				summaries, err := ai.SummariseChunks(script.complete, chunks,
					func(done, total int) { steps = append(steps, [2]int{done, total}) })
				expectOutcome(t, fields["outcome"],
					func() any { return summariesToAny(summaries) }, func() error { return err })
				compareJSON(t, fields["calls"], callsToAny(script.calls))
				compareJSON(t, fields["progress"], progressToAny(steps))
			})
		}
	})
	t.Run("keywords", func(t *testing.T) {
		provider := ai.Provider{APIKey: "test-key"}
		for _, item := range mustSlice(t, summary["keywords"]) {
			fields := mustMap(t, item)
			question := stringField(t, fields, "question")
			cues := stringField(t, fields, "cues")
			currentTime := stringField(t, fields, "current_time")
			frame := stringField(t, fields, "frame")
			script := newReplyScript(t, fields)
			query := ai.SearchKeywords(script.complete, provider, question, cues, currentTime, frame)
			expectOutcome(t, fields["outcome"], func() any { return query }, func() error { return nil })
			compareJSON(t, fields["calls"], callsToAny(script.calls))
		}
	})
	t.Run("keywords_without_key", func(t *testing.T) {
		query := ai.SearchKeywords(nil, ai.Provider{}, "q", "", "", "")
		expectOutcome(t, summary["keywords_without_key"],
			func() any { return query }, func() error { return nil })
	})
}

// Some models escape a line break twice, which JSON reads as the characters \n.
func TestReadingBreaksLinesEscapedTwice(t *testing.T) {
	full := "## Core conclusion\nIt works.\\n\\n## Chapter highlights\n### [00:00:00] Start\n" +
		"- **Goal**: Say $a \\neq b$.\\n- **Code**: Print `\\n` or \"a\\n\", or end with \\n\n- **Sum**: Add $x$.\\n\n" +
		"## Key quotes\nNo verifiable direct quote was provided.\\n\n## Action items\n- None.\\n"
	want := "## Core conclusion\nIt works.\n\n## Chapter highlights\n### [00:00:00] Start\n" +
		"- **Goal**: Say $a \\neq b$.\n- **Code**: Print `\\n` or \"a\\n\", or end with \\n\n- **Sum**: Add $x$.\n\n" +
		"## Key quotes\nNo verifiable direct quote was provided.\n\n## Action items\n- None."
	if got, ok := ai.NormalizeReadingAsset("summary_full_original", full, false); !ok || got != want {
		t.Errorf("complete summary, usable %v:\n%q\nwant\n%q", ok, got, want)
	}
	// Rows from before Markdown hold a Python dict, in which \n is an ordinary escape.
	old := `{'core_conclusion': 'It works.\n- Twice.', 'chapter_highlights': ['Start'], 'key_quotes': [], 'action_items': ['None']}`
	if got, ok := ai.NormalizeReadingAsset("summary_full_original", old, true); !ok || !strings.Contains(got, "It works.\n- Twice.") {
		t.Errorf("a row from before Markdown: usable %v, got %q", ok, got)
	}
	for text, want := range map[string]string{
		"第一點。\\n- 第二點。\\n":                            "第一點。\n- 第二點。",
		"One.\\n\\n**Two**":                           "One.\n\n**Two**",
		"Steps:\\n1. Read.\\n2. Write.":               "Steps:\n1. Read.\n2. Write.",
		"$\\nabla f \\ne 0$, $\\nu$ and $a\\\\n - 1$": "$\\nabla f \\ne 0$, $\\nu$ and $a\\\\n - 1$",
	} {
		if got, ok := ai.NormalizeReadingAsset("summary_original", text, false); !ok || got != want {
			t.Errorf("%q: usable %v, got %q, want %q", text, ok, got, want)
		}
	}
}
