package web

import (
	"slices"
	"testing"
)

// A new transcript gets the account's corrections before anything reads it, and the job
// says how many.
func TestANewTranscriptFollowsTheCorrectionRules(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("歡迎王小名老師。", "小名是他的綽號。"))
	first := int64(0)
	if _, err := f.server.store.SaveCorrectionLexicon(t.Context(), f.owner,
		[]any{map[string]any{"source": "王小名老師", "target": "王曉明老師"}}, &first); err != nil {
		t.Fatal(err)
	}
	snapshot, err := f.server.store.CorrectionSnapshot(t.Context(), f.owner)
	if err != nil {
		t.Fatal(err)
	}
	finished, messages := f.run("transcribe", map[string]any{"corrections": snapshot}, f.server.applyJobCorrections)
	if finished["status"] != "completed" {
		t.Fatalf("job = %v", finished)
	}
	segments, err := f.server.store.ListSegments(t.Context(), f.videoID, &f.owner)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, segment := range segments {
		got = append(got, textOf(segment["source_text"]))
	}
	if want := []string{"歡迎王曉明老師。", "小名是他的綽號。"}; !slices.Equal(got, want) {
		t.Errorf("transcript = %v, want %v", got, want)
	}
	if !containsMessage(messages, "校正 1 段、共 1 處") {
		t.Errorf("the job does not report the correction: %v", messages)
	}
}
