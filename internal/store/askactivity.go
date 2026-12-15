package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"strings"
)

// Ask activity statuses mirror ai_activity's accepted values.
const (
	AskStatusRetrieval = "retrieval"
)

// AskActivity is an accepted Ask AI question, saved before inference so the
// question is recorded even when the provider then fails.
//
// It is deliberately independent of personal chat memory: a share viewer's
// question is attributed to the link's owner and never enters a chat history.
type AskActivity struct {
	// ID is the activity row; empty when recording failed, in which case the
	// question still proceeds and only the record is lost.
	ID string
	// Created reports that this call inserted the row, so only it may discard
	// or finish it. A duplicate resend reuses the original row untouched.
	Created    bool
	RequestKey string
	// Kind is the activity kind, raised from retrieval to inference once a
	// model actually runs for this question.
	Kind string
	// Status is the outcome written when Finish is given no explicit status.
	Status string
	// Answer is the reply shown to the viewer, stored (capped at
	// AskAnswerLimit characters) when Finish runs. Empty keeps no answer.
	Answer string

	store *Store
	done  bool
}

// BeginAskActivity records an accepted question. Every failure is swallowed:
// telemetry must never refuse a question the viewer already asked.
func (s *Store) BeginAskActivity(ctx context.Context, owner, videoID, question string, snapshotTimeMS int64, requestID, shareID string) *AskActivity {
	activity := &AskActivity{
		Kind:   AskStatusRetrieval,
		Status: AskStatusRetrieval,
		store:  s,
	}
	unique := strings.TrimSpace(requestID)
	if unique == "" {
		unique = NewUUID()
	}
	activity.RequestKey = askRequestKey(shareID, videoID, owner, unique)
	viewerType := "anonymous"
	storedOwner := "anonymous"
	if strings.TrimSpace(owner) != "" {
		viewerType, storedOwner = "account", owner
	}
	operation := "ask"
	if shareID != "" {
		operation = "分享連結提問"
	}
	err := s.tx(ctx, func(transaction *sql.Tx) error {
		var previous string
		err := transaction.QueryRowContext(ctx,
			"SELECT activity_id FROM ai_activity_questions WHERE request_key = ?",
			activity.RequestKey).Scan(&previous)
		if err == nil {
			activity.ID = previous
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id := NewUUID()
		var title sql.NullString
		if err := transaction.QueryRowContext(ctx, "SELECT title FROM videos WHERE id = ?", videoID).Scan(&title); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := s.timestamp()
		if _, err := transaction.ExecContext(ctx,
			"INSERT INTO ai_activity(id, owner, viewer_type, created_at, updated_at, status, "+
				"video_id, video_title, share_id, operation, kind, service_name, model) "+
				"VALUES (?, ?, ?, ?, ?, 'running', ?, ?, ?, ?, 'retrieval', '', '')",
			id, storedOwner, viewerType, now, now,
			videoID, title.String, shareID, operation); err != nil {
			return err
		}
		if _, err := transaction.ExecContext(ctx,
			"INSERT INTO ai_activity_questions(activity_id, request_key, question, snapshot_time_ms) VALUES (?, ?, ?, ?)",
			id, activity.RequestKey, question, snapshotTimeMS); err != nil {
			return err
		}
		activity.ID, activity.Created = id, true
		return nil
	})
	if err != nil {
		// Never retry or charge an already completed inference because its
		// activity update failed.
		log.Printf("Unable to record Ask AI question.")
		activity.ID, activity.Created = "", false
	}
	return activity
}

// Bind hands the accepted question to the usage ledger so the inference merges
// into this row instead of writing a second activity event.
func (a *AskActivity) Bind(activityID *string) {
	if a == nil || !a.Created || activityID == nil {
		return
	}
	*activityID = a.ID
}

// Discard removes a duplicate question's row. The usage ledger calls it when a
// reservation was refused before any inference ran. Like Finish, it must land
// even when the asking request is already gone.
func (a *AskActivity) Discard(ctx context.Context) {
	if a == nil || a.done {
		return
	}
	a.done = true
	if !a.Created {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if _, err := a.store.DB().ExecContext(ctx, "DELETE FROM ai_activity WHERE id = ?", a.ID); err != nil {
		log.Printf("Unable to discard duplicate Ask AI activity.")
	}
}

// Finish writes the outcome. A refused reservation stays blocked even when Ask
// AI falls back to retrieval, so a blocked question never looks answered.
//
// The outcome is bookkeeping for work that already happened, so it lands even
// when the asking request's context is cancelled (the viewer closed the page):
// a row left running would block the question's resend for ever.
func (a *AskActivity) Finish(ctx context.Context, status string) {
	if a == nil || a.done {
		return
	}
	a.done = true
	if !a.Created {
		return
	}
	ctx = context.WithoutCancel(ctx)
	final := strings.TrimSpace(status)
	if final == "" {
		final = a.Status
	}
	if _, err := a.store.DB().ExecContext(ctx,
		"UPDATE ai_activity SET status = CASE WHEN status = 'blocked' AND ? = 'error' "+
			"THEN status ELSE ? END, kind = ?, updated_at = ? WHERE id = "+
			"(SELECT activity_id FROM ai_activity_questions WHERE request_key = ?)",
		final, final, a.Kind, a.store.timestamp(), a.RequestKey); err != nil {
		log.Printf("Unable to finalize Ask AI activity.")
	}
	if answer := strings.TrimSpace(a.Answer); answer != "" {
		if _, err := a.store.DB().ExecContext(ctx,
			"UPDATE ai_activity_questions SET answer = ? WHERE request_key = ?",
			clip(answer, AskAnswerLimit), a.RequestKey); err != nil {
			log.Printf("Unable to store Ask AI answer.")
		}
	}
}

// askRequestKey is activity._hash("ask", share_id, video_id, owner, question id).
func askRequestKey(shareID, videoID, owner, requestID string) string {
	joined := strings.Join([]string{"ask", shareID, videoID, owner, requestID}, "\x00")
	sum := sha256.Sum256([]byte(joined))
	return hex.EncodeToString(sum[:])
}
