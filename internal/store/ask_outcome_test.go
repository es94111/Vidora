package store_test

import (
	"context"
	"testing"

	"github.com/es94111/vidora/internal/store"
)

// The Ask outcome records are bookkeeping for work that already happened, so
// they must land even when the asking request's context is already cancelled.
// A viewer who closes the page must not leave an activity or generation stuck
// in running: the resend would be refused for ever.

func TestAskActivityOutcomeSurvivesCancellation(t *testing.T) {
	handle, reads := openStore(t)
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()

	finished := reads.BeginAskActivity(ctx, "owner", "video-1", "問題一？", 0, "request-1", "")
	if finished.ID == "" || !finished.Created {
		t.Fatalf("unexpected activity: %+v", finished)
	}
	finished.Finish(canceled, "error")
	var status string
	if err := handle.QueryRowContext(ctx,
		"SELECT status FROM ai_activity WHERE id = ?", finished.ID).Scan(&status); err != nil {
		t.Fatalf("read activity: %v", err)
	}
	if status != "error" {
		t.Fatalf("status = %q, want error (finish did not land)", status)
	}

	discarded := reads.BeginAskActivity(ctx, "owner", "video-1", "問題二？", 0, "request-2", "")
	if discarded.ID == "" || !discarded.Created {
		t.Fatalf("unexpected activity: %+v", discarded)
	}
	discarded.Discard(canceled)
	var remaining int
	if err := handle.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM ai_activity WHERE id = ?", discarded.ID).Scan(&remaining); err != nil {
		t.Fatalf("count activity: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("discarded activity still has %d row(s)", remaining)
	}
}

func TestFinishChatGenerationSurvivesCancellation(t *testing.T) {
	handle, reads := openStore(t)
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	ctx := context.Background()
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO videos(id, title, settings_json, created_at) "+
			"VALUES ('video-1', '標題', '{}', '2026-01-01T00:00:00Z')"); err != nil {
		t.Fatalf("seed video: %v", err)
	}
	generation, err := reads.StartChatGeneration(ctx, "", "video-1", "問題？", nil, nil, false)
	if err != nil || generation == nil {
		t.Fatalf("start generation: %v %+v", err, generation)
	}
	id := requireText(t, generation["id"])
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := reads.FinishChatGeneration(canceled, id, "failed", "中斷", nil, nil); err != nil {
		t.Fatalf("finish generation: %v", err)
	}
	row, err := reads.GetChatGeneration(ctx, id, nil, nil)
	if err != nil || row == nil {
		t.Fatalf("read generation: %v %+v", err, row)
	}
	if requireText(t, row["status"]) != "failed" {
		t.Fatalf("status = %v, want failed (finish did not land)", row["status"])
	}
}

func TestCompleteChatGenerationRollsBackAnIncompleteTurn(t *testing.T) {
	handle, reads := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	owner := "owner"
	video, err := reads.CreateVideo(ctx, "影片", nil, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	videoID := requireText(t, video["id"])
	generation, err := reads.StartChatGeneration(ctx, "", videoID, "問題？", &owner, nil, false)
	if err != nil || generation == nil {
		t.Fatalf("start generation: %v %+v", err, generation)
	}
	id := requireText(t, generation["id"])
	turn := &store.ChatTurn{Question: "問題？", Answer: " "}
	if _, err := reads.CompleteChatGeneration(ctx, id, videoID, owner, turn); err == nil {
		t.Fatal("expected the blank answer to be refused")
	}
	if messages, err := reads.ListChatMessages(ctx, videoID, &owner, 0); err != nil || len(messages) != 0 {
		t.Fatalf("failed turn left messages: %v %+v", err, messages)
	}
	turn.Answer = "完整回答。"
	saved, err := reads.CompleteChatGeneration(ctx, id, videoID, owner, turn)
	if err != nil || len(saved) != 2 {
		t.Fatalf("save complete turn: %v %+v", err, saved)
	}
	completed, err := reads.GetChatGeneration(ctx, id, &owner, &videoID)
	if err != nil || completed["status"] != "completed" || completed["answer_message_id"] != saved[1]["id"] {
		t.Fatalf("complete generation: %v %+v", err, completed)
	}
}
