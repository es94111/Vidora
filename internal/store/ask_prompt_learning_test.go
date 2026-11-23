package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAskPromptLearningDoesNotReplayExpiredLease(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, LatestVersion())
	s := New(handle)
	queued := AskPromptRound{ID: NewUUID(), Actor: "admin@example.test", Model: "test-model", Dataset: "synthetic"}
	if err := s.QueueAskPromptRound(ctx, queued); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimAskPromptRound(ctx)
	if err != nil || claimed.ID != queued.ID {
		t.Fatalf("claimed %+v: %v", claimed, err)
	}
	if err := s.ReserveAskPromptRequest(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	claimed.Development = []AskPromptPair{{CaseID: "d01", Baseline: AskPromptEvaluation{Answer: "已保存"}}}
	if err := s.CheckpointAskPromptRound(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.ExecContext(ctx, "UPDATE ask_prompt_rounds SET lease_until=? WHERE id=?",
		FormatTimestamp(time.Now().Add(-time.Minute)), claimed.ID); err != nil {
		t.Fatal(err)
	}
	if next, err := s.ClaimAskPromptRound(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired stage was reclaimed: %v, %v", next.ID, err)
	}
	result, err := s.AskPromptRound(ctx, queued.ID)
	if err != nil || result.Status != "failed" || result.Requests != 1 || len(result.Development) != 1 ||
		result.Development[0].Baseline.Answer != "已保存" {
		t.Fatalf("failed stage lost its progress: %+v, %v", result, err)
	}
	if err := s.ReserveAskPromptRequest(ctx, claimed); !errors.Is(err, ErrAskPromptConflict) {
		t.Fatalf("stale lease reserved another model call: %v", err)
	}
}

func TestAskPromptLearningDoesNotRepeatBilledHoldout(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, LatestVersion())
	s := New(handle)
	round := AskPromptRound{ID: NewUUID(), Actor: "admin@example.test", Model: "test", Dataset: "dataset", ProviderFingerprint: "provider"}
	if err := s.QueueAskPromptRound(ctx, round); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Exec("UPDATE ask_prompt_rounds SET status = 'ready', candidate = 'test' WHERE id = ?", round.ID); err != nil {
		t.Fatal(err)
	}
	start := func() {
		t.Helper()
		if err := s.QueueAskPromptHoldout(ctx, round.ID, round.Actor, round.ProviderFingerprint, round.Dataset); err != nil {
			t.Fatal(err)
		}
	}
	start()
	if err := s.CancelAskPromptRound(ctx, round.ID); err != nil {
		t.Fatal(err)
	}
	start() // A queued run with zero requests can still be started.
	claimed, err := s.ClaimAskPromptRound(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveAskPromptRequest(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishAskPromptRound(ctx, claimed, "failed", "model stopped"); err != nil {
		t.Fatal(err)
	}
	if err := s.QueueAskPromptHoldout(ctx, round.ID, round.Actor, round.ProviderFingerprint, round.Dataset); !errors.Is(err, ErrAskPromptConflict) {
		t.Fatalf("holdout restarted after sending a request: %v", err)
	}
	current, err := s.AskPromptRound(ctx, round.ID)
	if err != nil || current.Requests != 1 || current.Status != "failed" {
		t.Fatalf("prior holdout changed: %+v (%v)", current, err)
	}
}
