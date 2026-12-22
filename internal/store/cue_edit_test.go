package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// A translation covers a whole sentence, which is often several rows. Moving the
// edge of one row says nothing about its words, so the translation stays.
func TestMovingARowKeepsTheTranslationOfItsSentence(t *testing.T) {
	ctx := context.Background()
	data := New(buildAtVersion(t, LatestVersion()))
	video, err := data.CreateVideo(ctx, "影片", nil, nil, "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	id, owner := textOf(video["id"]), "owner"
	at := func(ms int64) *int64 { return &ms }
	seed := func() []int64 {
		t.Helper()
		rows, err := data.ReplaceSegments(ctx, id, []map[string]any{
			{"id": 1, "start_ms": 0, "end_ms": 4000, "source_text": "So what we found was"},
			{"id": 2, "start_ms": 4000, "end_ms": 9000, "source_text": "that nobody read it."},
			{"id": 3, "start_ms": 9500, "end_ms": 12000, "source_text": "And that was new."},
		}, &owner, []TranslationCueInput{
			{StartMs: at(0), EndMs: at(9000), Text: "我們發現根本沒有人看。", SourceSegmentIDs: []string{"1", "2"}},
			{StartMs: at(9500), EndMs: at(12000), Text: "這倒是新鮮事。", SourceSegmentIDs: []string{"3"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return []int64{toInt(rows[0]["id"]), toInt(rows[1]["id"]), toInt(rows[2]["id"])}
	}
	cues := func() string {
		t.Helper()
		list, err := data.ListTranslationCues(ctx, id, &owner)
		if err != nil {
			t.Fatal(err)
		}
		lines := []string{}
		for _, cue := range list {
			lines = append(lines, fmt.Sprintf("%d-%d %s", toInt(cue["start_ms"]), toInt(cue["end_ms"]), textOf(cue["text"])))
		}
		return strings.Join(lines, " | ")
	}
	for name, c := range map[string]struct {
		row    int
		values map[string]any
		want   string
	}{
		"the end of the sentence":   {1, map[string]any{"end_ms": 9100}, "0-9100 我們發現根本沒有人看。 | 9500-12000 這倒是新鮮事。"},
		"the start of the sentence": {0, map[string]any{"start_ms": 300}, "300-9000 我們發現根本沒有人看。 | 9500-12000 這倒是新鮮事。"},
		"inside the sentence":       {0, map[string]any{"end_ms": 3900}, "0-9000 我們發現根本沒有人看。 | 9500-12000 這倒是新鮮事。"},
		"a sentence of one row":     {2, map[string]any{"end_ms": 12500}, "0-9000 我們發現根本沒有人看。 | 9500-12500 這倒是新鮮事。"},
		"other words":               {1, map[string]any{"source_text": "that everybody read it."}, "9500-12000 這倒是新鮮事。"},
	} {
		ids := seed()
		if _, err := data.UpdateSegment(ctx, id, ids[c.row], c.values, &owner); err != nil {
			t.Fatal(err)
		}
		if got := cues(); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}

	// A cue that was given its own times by hand keeps them where they still fit.
	ids := seed()
	list, _ := data.ListTranslationCues(ctx, id, &owner)
	if _, err := data.UpdateTranslationCue(ctx, id, toInt(list[0]["id"]), map[string]any{"start_ms": 500, "end_ms": 8000}, &owner); err != nil {
		t.Fatal(err)
	}
	if _, err := data.UpdateSegment(ctx, id, ids[1], map[string]any{"end_ms": 7000}, &owner); err != nil {
		t.Fatal(err)
	}
	if got := cues(); !strings.HasPrefix(got, "500-7000 我們發現") {
		t.Errorf("a cue with its own times became %s", got)
	}
}

// A corrected word takes the time of the one it replaces, as in AI proofreading.
func TestCorrectingAWordKeepsTheTimeOfTheOthers(t *testing.T) {
	ctx := context.Background()
	data := New(buildAtVersion(t, LatestVersion()))
	video, err := data.CreateVideo(ctx, "影片", nil, nil, "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	id, owner := textOf(video["id"]), "owner"
	word := func(text string, start, end int) map[string]any {
		return map[string]any{"text": text, "start_ms": start, "end_ms": end}
	}
	rows, err := data.ReplaceSegments(ctx, id, []map[string]any{{"start_ms": 0, "end_ms": 3000, "source_text": "the genai knows",
		"word_timings": []any{word("the", 0, 400), word("genai", 500, 1500), word("knows", 1600, 3000)}}}, &owner, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := data.UpdateSegment(ctx, id, toInt(rows[0]["id"]), map[string]any{"source_text": "The genie knows"}, &owner)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, item := range saved["word_timings"].([]any) {
		w := item.(map[string]any)
		got = append(got, fmt.Sprintf("%s@%d", w["text"], toInt(w["start_ms"])))
	}
	if strings.Join(got, " ") != "The@0 genie@500 knows@1600" {
		t.Errorf("word times = %v", got)
	}
	// New edges set by hand are meant exactly, so the old word times go.
	saved, err = data.UpdateSegment(ctx, id, toInt(rows[0]["id"]), map[string]any{"end_ms": 2800}, &owner)
	if err != nil || len(saved["word_timings"].([]any)) != 0 {
		t.Errorf("word times after moving the row = %v, %v", saved["word_timings"], err)
	}
}
