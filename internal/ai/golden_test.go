package ai_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// TestAIGolden compares the Ask AI text helpers against the frozen baseline in
// testdata/ai.json, captured from the reference implementation during the port.
func TestAIGolden(t *testing.T) {
	fixture := loadFixture(t)
	checks := map[string]func(t *testing.T, want any){
		"budget":      checkBudget,
		"rag":         checkRAG,
		"suggestions": checkSuggestions,
	}
	// internal/corrections reads its own section of the same fixture.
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

func checkBudget(t *testing.T, want any) {
	t.Helper()
	section := mustMap(t, want)

	constants := mustMap(t, section["constants"])
	t.Run("constants", func(t *testing.T) {
		compare(t, constants, map[string]any{
			"chars_per_token":        ai.CharsPerToken,
			"fallback_budget_tokens": ai.FallbackBudgetTokens,
			"reserved_output_tokens": ai.ReservedOutputTokens,
			"min_useful_tokens":      ai.MinUsefulTokens,
			"keep_order":             ai.KeepOrder,
			"part_order":             ai.PartOrder,
			"part_labels":            ai.PartLabels,
		})
	})

	t.Run("estimates", func(t *testing.T) {
		cases := mustSlice(t, section["estimates"])
		got := make([]map[string]any, 0, len(cases))
		for _, entry := range cases {
			fields := mustMap(t, entry)
			text := ""
			if fields["text"] != nil {
				text = fields["text"].(string)
			}
			got = append(got, map[string]any{"text": fields["text"], "tokens": ai.EstimateTokens(text)})
		}
		compare(t, section["estimates"], got)
	})

	t.Run("cases", func(t *testing.T) {
		cases := mustSlice(t, section["cases"])
		got := make([]map[string]any, 0, len(cases))
		for _, entry := range cases {
			fields := mustMap(t, entry)
			env := optionalString(fields["env"])
			if env != nil {
				t.Setenv(ai.BudgetEnv, *env)
			} else {
				t.Setenv(ai.BudgetEnv, "")
			}
			allowance := ai.NewBudget(optionalInt(fields["total"]))
			parts := mustSlice(t, fields["parts"])
			for _, item := range parts {
				part := mustMap(t, item)
				allowance.Add(part["name"].(string), part["text"].(string), part["required"].(bool))
			}
			kept := allowance.Allocate()
			got = append(got, map[string]any{
				"total":         fields["total"],
				"env":           fields["env"],
				"parts":         fields["parts"],
				"budget_tokens": allowance.Total,
				"context_limit": allowance.ContextLimit,
				"kept":          kept,
				"dropped":       allowance.Dropped,
				"report":        allowance.Report(),
				"used_tokens":   allowance.UsedTokens(),
			})
		}
		compare(t, section["cases"], got)
	})
}

func checkRAG(t *testing.T, want any) {
	t.Helper()
	section := mustMap(t, want)
	segments := ragSegments()

	t.Run("stop_words", func(t *testing.T) {
		words := make([]string, 0, len(ai.StopWords))
		for word := range ai.StopWords {
			words = append(words, word)
		}
		sort.Strings(words)
		compare(t, section["stop_words"], words)
	})

	t.Run("segments", func(t *testing.T) {
		compare(t, section["segments"], segments)
	})

	t.Run("retrieved", func(t *testing.T) {
		cases := mustSlice(t, section["retrieved"])
		got := make([]map[string]any, 0, len(cases))
		for _, entry := range cases {
			fields := mustMap(t, entry)
			question := fields["question"].(string)
			limit := numberInt(t, fields["limit"])
			got = append(got, map[string]any{
				"question": question,
				"limit":    limit,
				"matches":  idsOf(ai.Retrieve(question, segments, limit)),
			})
		}
		compare(t, section["retrieved"], got)
	})

	t.Run("nearby", func(t *testing.T) {
		cases := mustSlice(t, section["nearby"])
		got := make([]map[string]any, 0, len(cases))
		for _, entry := range cases {
			fields := mustMap(t, entry)
			radius := numberInt(t, fields["radius_ms"])
			got = append(got, map[string]any{
				"time_ms":   fields["time_ms"],
				"radius_ms": radius,
				"matches":   idsOf(ai.Nearby(segments, fields["time_ms"], 3, radius)),
			})
		}
		compare(t, section["nearby"], got)
	})

	t.Run("merged", func(t *testing.T) {
		merged := ai.MergeContext(ai.Retrieve("GPU", segments, 2), ai.Nearby(segments, 9000, 2, 20000))
		compare(t, section["merged"], idsOf(merged))
	})

	t.Run("timestamps", func(t *testing.T) {
		values := []any{0, 999, 1000, 61000, 3661000, -5}
		got := make([]string, 0, len(values))
		for _, value := range values {
			got = append(got, ai.Timestamp(value))
		}
		compare(t, section["timestamps"], got)
	})

	t.Run("answers", func(t *testing.T) {
		matches := ai.Retrieve("GPU", segments, 6)
		got := map[string]any{
			"empty":   ai.AnswerFromContext("q", nil, nil),
			"matches": ai.AnswerFromContext("q", matches, nil),
			"generated": ai.AnswerFromContext("q", matches, func(question, context string) string {
				return question + "|" + context
			}),
		}
		compare(t, section["answers"], got)
	})
}

func checkSuggestions(t *testing.T, want any) {
	t.Helper()
	section := mustMap(t, want)
	question := section["question"].(string)

	t.Run("instructions", func(t *testing.T) {
		compare(t, section["instructions"], ai.ResponseInstructions)
	})

	t.Run("keys_collapse", func(t *testing.T) {
		compare(t, section["keys_collapse"], ai.QuestionKey("ＧＰＵ 是什麼？! "))
	})

	t.Run("normalized", func(t *testing.T) {
		cases := mustSlice(t, section["normalized"])
		got := make([]map[string]any, 0, len(cases))
		for _, entry := range cases {
			fields := mustMap(t, entry)
			got = append(got, map[string]any{
				"payload": fields["payload"],
				"result":  groupsMap(ai.NormalizeSuggestions(fields["payload"], question)),
			})
		}
		compare(t, section["normalized"], got)
	})

	t.Run("parsed", func(t *testing.T) {
		cases := mustSlice(t, section["parsed"])
		got := make([]map[string]any, 0, len(cases))
		for _, entry := range cases {
			fields := mustMap(t, entry)
			response := map[string]any{"choices": []any{map[string]any{
				"message": map[string]any{"content": fields["reply"]},
			}}}
			answer, groups, err := ai.ParseAskReply(response, question, true)
			if err == ai.ErrIncompleteAskReply {
				answer, groups = "預設回答", ai.NormalizeSuggestions(nil, question)
			} else if err != nil {
				t.Fatal(err)
			}
			got = append(got, map[string]any{
				"reply":  fields["reply"],
				"result": []any{answer, groupsMap(groups)},
			})
		}
		compare(t, section["parsed"], got)
	})
}

func groupsMap(groups ai.SuggestionGroups) map[string]any {
	return map[string]any{"similar": groups.Similar, "related": groups.Related}
}

// ragSegments is the cue list the frozen baseline was captured from.
func ragSegments() []map[string]any {
	return []map[string]any{
		{"id": "s1", "start_ms": 0, "end_ms": 4000, "source_text": "Welcome to the show",
			"translated_text": "歡迎收看這個節目"},
		{"id": "s2", "start_ms": 4000, "end_ms": 9000, "source_text": "Today we discuss GPUs and tensor cores",
			"translated_text": "今天我們討論 GPU 與張量核心"},
		{"id": "s3", "start_ms": 9000, "end_ms": 15000, "source_text": "The memory bandwidth matters",
			"translated_text": "記憶體頻寬很重要"},
		{"id": "s4", "start_ms": 40000, "end_ms": 45000, "source_text": "Thanks for watching",
			"translated_text": "感謝觀看"},
		{"id": "s5", "start_ms": 50000, "end_ms": 51000, "source_text": "GPU GPU GPU",
			"translated_text": "顯示卡"},
	}
}

func idsOf(segments []map[string]any) []string {
	out := make([]string, 0, len(segments))
	for _, segment := range segments {
		out = append(out, segment["id"].(string))
	}
	return out
}

func numberInt(t *testing.T, value any) int {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		t.Fatalf("want a number, got %T", value)
	}
	parsed, err := number.Int64()
	if err != nil {
		t.Fatalf("want an integer, got %v: %v", number, err)
	}
	return int(parsed)
}

func optionalInt(value any) *int {
	number, ok := value.(json.Number)
	if !ok {
		return nil
	}
	parsed, err := number.Int64()
	if err != nil {
		return nil
	}
	out := int(parsed)
	return &out
}

func optionalString(value any) *string {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	return &text
}

func loadFixture(t *testing.T) map[string]any {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "ai.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document map[string]any
	decodeJSON(t, string(body), &document)
	return document
}

func compare(t *testing.T, want, got any) {
	t.Helper()
	wantJSON := mustJSON(t, want)
	gotJSON := mustJSON(t, got)
	var left, right any
	decodeJSON(t, wantJSON, &left)
	decodeJSON(t, gotJSON, &right)
	if reflect.DeepEqual(left, right) {
		return
	}
	t.Fatalf("value differs from the Python baseline\nwant: %s\n got: %s", wantJSON, gotJSON)
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(body)
}

func decodeJSON(t *testing.T, body string, target any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader([]byte(body)))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func mustMap(t *testing.T, value any) map[string]any {
	t.Helper()
	fields, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("want an object, got %T", value)
	}
	return fields
}

func mustSlice(t *testing.T, value any) []any {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("want an array, got %T", value)
	}
	return items
}

func sortedKeys[T any](fields map[string]T) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
