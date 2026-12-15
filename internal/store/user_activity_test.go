package store_test

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/store"
)

func TestAskActivityStoresCappedAnswer(t *testing.T) {
	handle, reads := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	activity := reads.BeginAskActivity(ctx, "owner@example.test", "video-1", "問題？", 0, "request-1", "")
	activity.Answer = strings.Repeat("答", store.AskAnswerLimit+50)
	activity.Finish(ctx, "success")
	var answer string
	if err := handle.QueryRowContext(ctx,
		"SELECT answer FROM ai_activity_questions WHERE activity_id = ?", activity.ID).Scan(&answer); err != nil {
		t.Fatalf("read answer: %v", err)
	}
	if utf8.RuneCountInString(answer) != store.AskAnswerLimit {
		t.Fatalf("answer length = %d, want %d", utf8.RuneCountInString(answer), store.AskAnswerLimit)
	}

	silent := reads.BeginAskActivity(ctx, "owner@example.test", "video-1", "沒有回答？", 0, "request-2", "")
	silent.Finish(ctx, "error")
	if err := handle.QueryRowContext(ctx,
		"SELECT answer FROM ai_activity_questions WHERE activity_id = ?", silent.ID).Scan(&answer); err != nil || answer != "" {
		t.Fatalf("failed question answer = %q (%v), want empty", answer, err)
	}
}

func TestRecordUserActivityBoundsFields(t *testing.T) {
	handle, reads := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	reads.RecordUserActivity(ctx, store.UserActivity{Owner: "", Source: store.UserActivityWeb, Action: "POST /api/x"})
	reads.RecordUserActivity(ctx, store.UserActivity{
		Owner: "Member@Example.Test", Source: store.UserActivityAPI,
		Action: "GET " + strings.Repeat("a", 2000), Target: "/api/v1/videos", StatusCode: 200,
	})
	var owner, action string
	var count int
	if err := handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_activity_log").Scan(&count); err != nil || count != 1 {
		t.Fatalf("rows = %d (%v), want only the owned entry", count, err)
	}
	if err := handle.QueryRowContext(ctx, "SELECT owner, action FROM user_activity_log").Scan(&owner, &action); err != nil {
		t.Fatalf("read: %v", err)
	}
	if owner != "member@example.test" || len(action) != 512 {
		t.Fatalf("owner = %q, action length = %d", owner, len(action))
	}
}
