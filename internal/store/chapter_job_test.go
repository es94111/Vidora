package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/es94111/vidora/internal/chapters"
	"github.com/es94111/vidora/internal/store"
)

// TestChapterJobParamsSurviveTheRowRoundTrip replays the production failure: a
// chapters job freezes expected_revision as a JSON integer, the row round-trips
// through params_json, and the worker re-validates the decoded parameters
// before generating. The lost-update guard must still see a JSON integer
// there, or every chapters job dies at start with
// "expected_revision 必須是非負整數。".
func TestChapterJobParamsSurviveTheRowRoundTrip(t *testing.T) {
	h := newJobHarness(t)
	ctx := context.Background()
	videoID := h.newVideo("小節產生影片")
	if _, err := h.store.DB().ExecContext(ctx,
		"UPDATE videos SET media_key = 'media-key', duration_ms = 2000 WHERE id = ?", videoID); err != nil {
		t.Fatalf("seed media: %v", err)
	}
	if _, err := h.store.DB().ExecContext(ctx,
		"INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text) "+
			"VALUES (?, 0, 0, 2000, '完整字幕')", videoID); err != nil {
		t.Fatalf("seed transcript: %v", err)
	}

	// The create-time body keeps numbers as json.Number; those parameters are
	// what the job row freezes and what the worker decodes again.
	job := h.createJob(videoID, store.JobOptions{
		Kind: "chapters",
		Params: map[string]any{
			"expected_revision": json.Number("0"), "overwrite_confirmed": true,
		},
	})
	claimed := h.claim(textValue(job["id"]), jobOwner, 60)
	params, ok := claimed["params"].(map[string]any)
	if !ok {
		t.Fatalf("claimed params = %v", claimed["params"])
	}
	revision, err := chapters.Revision(params["expected_revision"])
	if err != nil {
		t.Fatalf("claimed params lost the JSON integer: %v", err)
	}
	if revision != 0 {
		t.Fatalf("revision = %d, want 0", revision)
	}
	// chaptersJob re-checks the frozen parameters through this exact call.
	source, err := h.store.ChapterGenerationSource(ctx, videoID, params, jobOwnerPointer())
	if err != nil {
		t.Fatalf("worker re-validation: %v", err)
	}
	if source == nil {
		t.Fatal("source = nil")
	}

	// The guard keeps refusing everything that is not a JSON integer; the
	// round-trip fix must not weaken it.
	for _, bad := range []any{float64(0), "0", true, json.Number("0.0"), json.Number("0e0")} {
		if _, err := chapters.Revision(bad); err == nil {
			t.Fatalf("chapters.Revision(%v) accepted a non-integer", bad)
		}
	}
}
