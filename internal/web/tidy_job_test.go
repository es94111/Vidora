package web

import (
	"slices"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/store"
)

func TestTidyMakesSubtitlesOfTheTranscript(t *testing.T) {
	rows := plainSegments("好，呃，我們目目前有十五分鐘。", "嗯。", "這樣可以嗎？", "嗯。", "請國漢說明 secure learn。")
	rows[2]["speaker"], rows[3]["speaker"] = "A", "B"
	rows[0]["word_timings"] = []any{
		map[string]any{"text": "好", "start_ms": 0, "end_ms": 100}, map[string]any{"text": "呃", "start_ms": 100, "end_ms": 200},
		map[string]any{"text": "我們", "start_ms": 200, "end_ms": 400}, map[string]any{"text": "目", "start_ms": 400, "end_ms": 500},
		map[string]any{"text": "目前", "start_ms": 500, "end_ms": 700}, map[string]any{"text": "有", "start_ms": 700, "end_ms": 800},
		map[string]any{"text": "十五分鐘", "start_ms": 800, "end_ms": 1000},
	}
	f := newTranslateJobFixture(t, rows)
	segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	cues := correctionCues(segments)
	report := proofread.NewReport(cues, proofread.Options{Rounds: 7}, true, nil, &proofread.Result{
		Doubts: []proofread.Doubt{
			{Cue: cues[0].ID, Quote: "十五", Before: cues[0].Text, Suggestion: "好，呃，我們目目前有五十分鐘。"},
			{Cue: cues[4].ID, Quote: "secure learn", Before: cues[4].Text, Suggestion: "請國漢說明 scikit-learn。"},
		},
		Names: []proofread.Name{{Text: "國漢", Cues: []int64{cues[4].ID}}},
	})
	if err := f.server.store.SaveProofreading(t.Context(), f.videoID, 3, report); err != nil {
		t.Fatal(err)
	}

	job, messages := f.run("transcribe", nil, f.server.jobStepTidy)
	if textOf(job["status"]) != "completed" || !containsMessage(messages, "改寫 1 句，拿掉 1 句只有語助詞的字幕") {
		t.Fatalf("job %v: %s\n%q", job["status"], textOf(job["error"]), messages)
	}
	if segments, err = f.server.store.ListSegments(t.Context(), f.videoID, nil); err != nil {
		t.Fatal(err)
	}
	said, words := []string{}, []string{}
	for i, segment := range segments {
		said = append(said, textOf(segment["source_text"]))
		if numberOf(segment["ordinal"]) != int64(i) {
			t.Errorf("cue %d is number %v", i, segment["ordinal"])
		}
	}
	if want := []string{"好，我們目前有 15 分鐘。", "這樣可以嗎？", "嗯。", "請國漢說明 secure learn。"}; !slices.Equal(said, want) {
		t.Errorf("subtitles %q, want %q", said, want)
	}
	timings, _ := segments[0]["word_timings"].([]any)
	for _, word := range mapsOf(timings) {
		words = append(words, textOf(word["text"]))
	}
	if !slices.Contains(words, "目前") || slices.Contains(words, "呃") {
		t.Errorf("the timed words are %q", words)
	}

	state, err := f.server.proofreadingState(t.Context(), f.videoID, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	payload := state.payload()
	if payload["open"] != 3 {
		t.Errorf("%v places wait for a person, want 3", payload["open"])
	}
	if decided := state.report.Decided(state.texts); len(decided) > 0 {
		t.Errorf("the next proofreading would skip %v as edited by a person", decided)
	}
	suggested := []string{}
	for _, item := range payload["items"].([]proofreadingItem) {
		suggested = append(suggested, item.Suggestion)
	}
	if !slices.Contains(suggested, "好，我們目前有 50 分鐘。") {
		t.Errorf("suggestions %q", suggested)
	}

	history, err := f.server.store.ListTranscriptVersions(t.Context(), f.videoID, nil)
	if err != nil || len(history) == 0 || textOf(history[0]["reason"]) != store.ArchiveTidy {
		t.Fatalf("history %v, %v", history, err)
	}
	revision := subtitleRevision(t, f)
	if _, messages = f.run("transcribe", nil, f.server.jobStepTidy); containsMessage(messages, "字幕整理") || subtitleRevision(t, f) != revision {
		t.Errorf("tidying again changed something: %q", messages)
	}
}

func subtitleRevision(t *testing.T, f *translateJobFixture) int64 {
	t.Helper()
	revision, err := f.server.store.SubtitleRevision(t.Context(), f.videoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func TestTidyKeepsARecordingOfNothingButSounds(t *testing.T) {
	f := newTranslateJobFixture(t, plainSegments("嗯。", "呃。"))
	if job, messages := f.run("transcribe", nil, f.server.jobStepTidy); textOf(job["status"]) != "completed" || containsMessage(messages, "字幕整理") {
		t.Fatalf("job %v: %q", job["status"], messages)
	}
	if segments, err := f.server.store.ListSegments(t.Context(), f.videoID, nil); err != nil || len(segments) != 2 {
		t.Errorf("%d cues are left, %v", len(segments), err)
	}
}

func TestTidyComesBetweenProofreadingAndTranslation(t *testing.T) {
	for _, kind := range []string{"pipeline", "transcribe"} {
		steps, _ := jobStepSequence(kind)
		if !strings.Contains(strings.Join(steps, " "), "ai_correct tidy translate") {
			t.Errorf("%s runs %v", kind, steps)
		}
	}
	// What was corrected by hand is not rewritten behind somebody's back.
	if steps, _ := jobStepSequence("ai_correct"); slices.Contains(steps, "tidy") {
		t.Errorf("a correction of its own runs %v", steps)
	}
}
