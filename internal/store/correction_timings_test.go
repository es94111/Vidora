package store

import "testing"

func TestCorrectionWordAnchors(t *testing.T) {
	row := map[string]any{"source_text": "hello world", "start_ms": 0, "end_ms": 1200, "word_timings_json": "[{\"text\":\"hello\",\"start_ms\":0,\"end_ms\":400},{\"text\":\"world\",\"start_ms\":560,\"end_ms\":1200}]"}
	for _, example := range []struct {
		text  string
		count int
	}{
		{"Hello, WORLD!", 2}, {"Hello, now world.", 2}, {"Hello, hello world!", 0}, {"New sentence.", 0}, {"Hello worldwide.", 0},
	} {
		words := jsonLoads(correctedTimings(row, example.text), []any{}).([]any)
		if len(words) != example.count {
			t.Fatalf("%q %v", example.text, words)
		}
		if len(words) > 0 && (toInt(words[1].(map[string]any)["start_ms"]) != 560 || words[0].(map[string]any)["text"] != "Hello") {
			t.Fatal(words)
		}
	}
}
