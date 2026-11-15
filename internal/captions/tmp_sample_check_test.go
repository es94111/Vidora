package captions

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"github.com/es94111/vidora/internal/segmentation"
)

var sentenceBreak = regexp.MustCompile(`[。！？!?…；;][\s]*\S`)

func TestTmpSampleCheck(t *testing.T) {
	raw, err := os.ReadFile("/tmp/sub-reading/captions/transcript.json")
	if err != nil {
		t.Skip(err)
	}
	var data struct {
		Segments        []map[string]any `json:"segments"`
		TranslationCues []map[string]any `json:"translation_cues"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	segments := data.Segments[:4]
	ids := map[string]bool{}
	for _, s := range segments {
		ids[stringOf(s["id"])] = true
	}
	var cues []map[string]any
	for _, c := range data.TranslationCues {
		list, _ := c["source_segment_ids"].([]any)
		for _, rawID := range list {
			if ids[stringOf(rawID)] {
				cues = append(cues, c)
				break
			}
		}
	}
	pieces, outCues := SentenceSplit(segments, cues)
	t.Logf("input: %d segments, %d cues → output: %d pieces, %d cues",
		len(segments), len(cues), len(pieces), len(outCues))
	for i, p := range pieces {
		if sentenceBreak.MatchString(stringOf(p["source_text"])) {
			t.Errorf("piece %d still multi-sentence: %q", i, p["source_text"])
		}
		if w := segmentation.DisplayWidth(stringOf(p["source_text"])); w > 92 {
			t.Errorf("piece %d overwide %d", i, w)
		}
	}
	seen := map[string]int{}
	for i, c := range outCues {
		text := stringOf(c["text"])
		if sentenceBreak.MatchString(text) {
			t.Errorf("cue %d still multi-sentence: %q", i, text)
		}
		if w := segmentation.DisplayWidth(text); w > 92 {
			t.Errorf("cue %d overwide %d: %q", i, w, text)
		}
		seen[text]++
	}
	for text, count := range seen {
		if count > 1 {
			t.Errorf("text shown %d times: %q", count, text)
		}
	}
}
