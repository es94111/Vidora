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

// seedChapterVideo is a two-second video with one transcript cue.
func seedChapterVideo(t *testing.T, h *jobHarness) string {
	t.Helper()
	ctx := context.Background()
	videoID := h.newVideo("小節發布影片")
	if _, err := h.store.DB().ExecContext(ctx,
		"UPDATE videos SET media_key = 'media-key', duration_ms = 2000 WHERE id = ?", videoID); err != nil {
		t.Fatalf("seed media: %v", err)
	}
	if _, err := h.store.DB().ExecContext(ctx,
		"INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text) "+
			"VALUES (?, 0, 0, 2000, '完整字幕')", videoID); err != nil {
		t.Fatalf("seed transcript: %v", err)
	}
	return videoID
}

func publishedChapters() []chapters.Chapter {
	return []chapters.Chapter{{ID: "chapter-1", Title: "全片", Points: []string{}, StartMs: 0, EndMs: 2000}}
}

// An automatic job (pipeline, transcribe) publishes its chapters without
// finishing: the summary still runs after them, so the job stays running under
// its lease with the result recorded in its checkpoint, and the worker
// finishes it the usual way afterwards.
func TestPublishChaptersKeepsAnAutomaticJobRunning(t *testing.T) {
	h := newJobHarness(t)
	ctx := context.Background()
	videoID := seedChapterVideo(t, h)
	job := h.createJob(videoID, store.JobOptions{Kind: "pipeline"})
	jobID := textValue(job["id"])
	h.claim(jobID, "worker-a", 60)
	params := map[string]any{"expected_revision": json.Number("0"), "overwrite_confirmed": true}
	source, err := h.store.ChapterGenerationSource(ctx, videoID, params, jobOwnerPointer())
	if err != nil || source == nil {
		t.Fatalf("source = %v, %v", source, err)
	}
	frozen := map[string]any{
		"expected_revision": json.Number("0"), "overwrite_confirmed": true,
		"source_revision": source.SourceRevision, "source_version": source.SourceVersion,
		"source_hash": source.SourceHash, "duration_ms": source.DurationMS,
	}
	if _, err := h.store.SaveJobCheckpoint(ctx, jobID, "worker-a", map[string]any{
		"transcribe": true, "automatic_chapters_source": frozen,
	}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}

	saved, written, err := h.store.PublishChapters(ctx, jobID, "worker-a", publishedChapters(), "test-model")
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if list, _ := saved["chapters"].([]any); len(list) != 1 {
		t.Fatalf("saved = %v", saved)
	}
	if textValue(written["status"]) != "running" || textValue(written["lease_owner"]) != "worker-a" {
		t.Fatalf("job = %v, want it still running under its lease", written)
	}
	checkpoint, _ := written["checkpoint"].(map[string]any)
	if checkpoint["automatic_chapters"] != true || checkpoint["transcribe"] != true ||
		checkpoint["chapters_revision"] == nil {
		t.Fatalf("checkpoint = %v, want the chapters recorded beside the earlier stages", checkpoint)
	}
	finished, err := h.store.FinishJob(ctx, jobID, "worker-a", "completed", "處理完成", "")
	if err != nil || finished == nil || textValue(finished["status"]) != "completed" {
		t.Fatalf("finish = %v, %v; want the worker to finish the job", finished, err)
	}
}

// A chapters job is still completed in the publishing transaction.
func TestPublishChaptersCompletesAChaptersJob(t *testing.T) {
	h := newJobHarness(t)
	ctx := context.Background()
	videoID := seedChapterVideo(t, h)
	job := h.createJob(videoID, store.JobOptions{
		Kind: "chapters",
		Params: map[string]any{
			"expected_revision": json.Number("0"), "overwrite_confirmed": true,
		},
	})
	jobID := textValue(job["id"])
	h.claim(jobID, "worker-a", 60)

	_, written, err := h.store.PublishChapters(ctx, jobID, "worker-a", publishedChapters(), "test-model")
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if textValue(written["status"]) != "completed" || textValue(written["step"]) != "小節已儲存" ||
		textValue(written["lease_owner"]) != "" {
		t.Fatalf("job = %v, want it completed in the same transaction", written)
	}
}
