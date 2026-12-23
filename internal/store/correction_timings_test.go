package store

import (
	"fmt"
	"strings"
	"testing"
)

func timedRow(source string, words ...string) map[string]any {
	items := []string{}
	for i, word := range words {
		items = append(items, fmt.Sprintf(`{"text":%q,"start_ms":%d,"end_ms":%d}`, word, i*1000, i*1000+800))
	}
	return map[string]any{"source_text": source, "start_ms": 0, "end_ms": len(words) * 1000,
		"word_timings_json": "[" + strings.Join(items, ",") + "]"}
}

func TestCorrectedTimingsKeepTheTimeOfEveryWordThatStayed(t *testing.T) {
	for name, c := range map[string]struct {
		row  map[string]any
		next string
		want string
	}{
		"only punctuation and case": {timedRow("hello world", "hello", "world"), "Hello, WORLD!", "Hello@0-800 WORLD@1000-1800"},
		"one misheard word":         {timedRow("the genai is the best", "the", "genai", "is", "the", "best"), "The genie is the best.", "The@0-800 genie@1000-1800 is@2000-2800 the@3000-3800 best@4000-4800"},
		"an added word has no time": {timedRow("hello world", "hello", "world"), "Hello, now world.", "Hello@0-800 world@1000-1800"},
		"a removed word":            {timedRow("the the notes", "the", "the", "notes"), "the notes", "the@1000-1800 notes@2000-2800"},
		"two words heard as one":    {timedRow("post gress is fast", "post", "gress", "is", "fast"), "PostgreSQL is fast", "PostgreSQL@0-1800 is@2000-2800 fast@3000-3800"},
		"one word heard as two":     {timedRow("overfitting is bad", "overfitting", "is", "bad"), "over fitting is bad", "over@0-400 fitting@400-800 is@1000-1800 bad@2000-2800"},
		"simplified to traditional": {timedRow("过度拟合", "过", "度", "拟", "合"), "過度擬合", "過@0-800 度@1000-1800 擬@2000-2800 合@3000-3800"},
		"a Chinese word unit":       {timedRow("我們談過渡擬合", "我們", "談", "過渡", "擬合"), "我們談過度擬合。", "我們@0-800 談@1000-1800 過度@2000-2800 擬合@3000-3800"},
		"symbols belong to a word":  {timedRow("C# and 50%", "C#", "and", "50%"), "C# or 50%", "C#@0-800 or@1000-1800 50%@2000-2800"},
		"no words were timed":       {map[string]any{"source_text": "hello", "start_ms": 0, "end_ms": 900, "word_timings_json": "[]"}, "Hello there", ""},
		"nothing is left":           {timedRow("uh", "uh"), "…", ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := []string{}
			for _, item := range jsonLoads(correctedTimings(c.row, c.next), []any{}).([]any) {
				word := item.(map[string]any)
				got = append(got, fmt.Sprintf("%s@%d-%d", word["text"], toInt(word["start_ms"]), toInt(word["end_ms"])))
			}
			if strings.Join(got, " ") != c.want {
				t.Errorf("got  %s\nwant %s", strings.Join(got, " "), c.want)
			}
		})
	}
}
