package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/es94111/vidora/internal/db"
)

// Chat memory and chat generations.
//
// A video's conversation is personal memory the viewer can clear; a generation
// is the bookkeeping row that makes one question cancellable and findable after
// the connection that asked it is gone. They are separate on purpose: stopping
// an answer never erases the question.

const (
	// MaxChatMessages bounds how much conversation one video keeps.
	MaxChatMessages = 500
	// MaxChatMessageChars bounds one stored question or answer.
	MaxChatMessageChars = 8000
	// MaxChatGenerations bounds the generation rows kept per video.
	MaxChatGenerations = 200
)

// ErrChatGenerationCancelled means the viewer stopped the request before its
// turn was saved.
var ErrChatGenerationCancelled = errors.New("使用者停止生成。")

// ChatGenerationStatuses are the states a generation may end in.
var ChatGenerationStatuses = []string{"running", "completed", "cancelled", "failed"}

// validationText is validationf for a message that carries no formatting.
func validationText(message string) error { return &ValidationError{Reason: message} }

// decodeChat renders one stored message.
func decodeChat(row map[string]any) map[string]any {
	return map[string]any{
		"id":          row["id"],
		"role":        row["role"],
		"content":     row["content"],
		"sources":     jsonLoads(row["sources_json"], []any{}),
		"web_sources": jsonLoads(row["web_sources_json"], []any{}),
		// The context of the turn and the model that wrote it. Old rows carry
		// empty objects, so the interface can say "not recorded" instead of
		// inventing a picture or a timestamp.
		"context":    jsonLoads(row["context_json"], map[string]any{}),
		"metadata":   jsonLoads(row["metadata_json"], map[string]any{}),
		"created_at": row["created_at"],
	}
}

// ListChatMessages returns the saved conversation of one video, oldest first.
func (s *Store) ListChatMessages(ctx context.Context, videoID string, owner *string, limit int) ([]map[string]any, error) {
	owned, err := s.owns(ctx, videoID, owner)
	if err != nil || !owned {
		return []map[string]any{}, err
	}
	if limit <= 0 {
		limit = MaxChatMessages
	}
	if limit > MaxChatMessages {
		limit = MaxChatMessages
	}
	rows, err := s.getRows(ctx,
		"SELECT * FROM chat_messages WHERE video_id = ? ORDER BY created_at DESC, "+db.Ordinal(s.db)+" DESC LIMIT ?",
		videoID, limit)
	if err != nil {
		return nil, err
	}
	messages := make([]map[string]any, 0, len(rows))
	for index := len(rows) - 1; index >= 0; index-- {
		messages = append(messages, decodeChat(rows[index]))
	}
	return messages, nil
}

// ChatTurn contains the two messages and their context for one generation.
type ChatTurn struct {
	Question, Answer               string
	QuestionContext, AnswerContext map[string]any
	Sources, WebSources            []any
	Metadata                       map[string]any
}

// CompleteChatGeneration saves the turn and completes the generation together.
// A nil turn completes a request that opted out of chat memory.
func (s *Store) CompleteChatGeneration(ctx context.Context, generationID, videoID, owner string, turn *ChatTurn) ([]map[string]any, error) {
	now := s.timestamp()
	saved := []map[string]any{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRowContext(ctx,
			"SELECT g.status FROM chat_generations g JOIN videos v ON v.id = g.video_id "+
				"WHERE g.id = ? AND g.video_id = ? AND g.owner = ? AND v.owner = ?",
			generationID, videoID, owner, owner).Scan(&status); err != nil {
			return wrapNotFound(err)
		}
		switch status {
		case "cancelled":
			return ErrChatGenerationCancelled
		case "running":
		default:
			return &ConflictError{Reason: "這個問題已處理，請使用新的生成識別碼重新提問。"}
		}
		var answerID *string
		if turn != nil {
			question, err := insertChatMessage(ctx, tx, videoID, owner, "user", turn.Question,
				nil, nil, turn.QuestionContext, nil, now)
			if err != nil {
				return err
			}
			answer, err := insertChatMessage(ctx, tx, videoID, owner, "assistant", turn.Answer,
				turn.Sources, turn.WebSources, turn.AnswerContext, turn.Metadata, now)
			if err != nil {
				return err
			}
			id := textOf(answer["id"])
			answerID = &id
			saved = append(saved, question, answer)
		}
		_, err := tx.ExecContext(ctx,
			"UPDATE chat_generations SET status = 'completed', error = '', answer_message_id = ?, "+
				"updated_at = ?, finished_at = ? WHERE id = ?", answerID, now, now, generationID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

func insertChatMessage(ctx context.Context, tx *sql.Tx, videoID, owner, role, content string,
	sources, webSources []any, turnContext, metadata map[string]any, now string) (map[string]any, error) {
	text := chatMessageText(content)
	if text == "" {
		return nil, validationText("對話內容不能空白。")
	}
	if sources == nil {
		sources = []any{}
	}
	if webSources == nil {
		webSources = []any{}
	}
	if turnContext == nil {
		turnContext = map[string]any{}
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	messageID := NewUUID()
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO chat_messages(id, video_id, owner, role, content, sources_json, "+
			"web_sources_json, context_json, metadata_json, created_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		messageID, videoID, owner, role, text, canonicalJSON(sources), canonicalJSON(webSources),
		canonicalJSON(turnContext), canonicalJSON(metadata), now); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":          messageID,
		"role":        role,
		"content":     text,
		"sources":     sources,
		"web_sources": webSources,
		"context":     turnContext,
		"metadata":    metadata,
		"created_at":  now,
	}, nil
}

func chatMessageText(value string) string {
	return truncateRunes(strings.TrimSpace(value), MaxChatMessageChars)
}

// ClearChatMessages drops a video's conversation and reports how many messages
// went away. A video outside the caller's scope answers nil, not an error.
func (s *Store) ClearChatMessages(ctx context.Context, videoID string, owner *string) (*int64, error) {
	var removed int64
	found := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		owned, err := ownsTx(ctx, tx, videoID, owner)
		if err != nil || !owned {
			return err
		}
		found = true
		result, err := tx.ExecContext(ctx, "DELETE FROM chat_messages WHERE video_id = ?", videoID)
		if err != nil {
			return err
		}
		removed, err = result.RowsAffected()
		return err
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	return &removed, nil
}

// decodeChatGeneration renders one stored generation row.
func decodeChatGeneration(row map[string]any) map[string]any {
	return map[string]any{
		"id":                row["id"],
		"video_id":          row["video_id"],
		"question":          row["question"],
		"status":            row["status"],
		"error":             row["error"],
		"answer_message_id": row["answer_message_id"],
		"context":           jsonLoads(row["context_json"], map[string]any{}),
		"created_at":        row["created_at"],
		"updated_at":        row["updated_at"],
		"finished_at":       row["finished_at"],
	}
}

// StartChatGeneration registers one question so it can be cancelled and looked
// up afterwards. It answers nil when the video is missing or foreign.
func (s *Store) StartChatGeneration(ctx context.Context, generationID, videoID, question string, owner *string, turnContext map[string]any, restartExisting bool) (map[string]any, error) {
	generationID = strings.TrimSpace(generationID)
	if generationID == "" {
		generationID = NewUUID()
	}
	text := strings.TrimSpace(question)
	if runes := []rune(text); len(runes) > 1000 {
		text = string(runes[:1000])
	}
	if text == "" {
		return nil, validationText("請輸入問題。")
	}
	if turnContext == nil {
		turnContext = map[string]any{}
	}
	now := s.timestamp()
	var generationOwner string
	found := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := queryVideoContextRow(ctx, tx, videoID)
		if err != nil {
			return err
		}
		if state == nil || (owner != nil && textOf(state["owner"]) != *owner) {
			return nil
		}
		found = true
		generationOwner = textOf(state["owner"])
		// A stopped generation stays stopped, and a foreign identifier is never
		// taken over: the update only applies to this owner's video.
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO chat_generations(id, video_id, owner, question, status, context_json, "+
				"created_at, updated_at) VALUES (?, ?, ?, ?, 'running', ?, ?, ?) "+
				"ON CONFLICT(id) DO UPDATE SET status = 'running', error = '', updated_at = excluded.updated_at "+
				"WHERE chat_generations.status != 'cancelled' "+
				"AND chat_generations.owner = excluded.owner "+
				"AND chat_generations.video_id = excluded.video_id AND ?",
			generationID, videoID, generationOwner, text, canonicalJSON(turnContext),
			now, now, restartExisting); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			"DELETE FROM chat_generations WHERE video_id = ? AND id NOT IN "+
				"(SELECT id FROM chat_generations WHERE video_id = ? ORDER BY created_at DESC, "+db.Ordinal(s.db)+" DESC LIMIT ?)",
			videoID, videoID, MaxChatGenerations)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	// A conflicting identifier that belongs to someone else leaves the row
	// alone, so this call must confirm the row it reads back is the one asked for.
	return s.GetChatGeneration(ctx, generationID, &generationOwner, &videoID)
}

// GetChatGeneration reads one generation, optionally scoped to an owner and a
// video. A missing or foreign row answers nil.
func (s *Store) GetChatGeneration(ctx context.Context, generationID string, owner *string, videoID *string) (map[string]any, error) {
	clauses := []string{}
	args := []any{generationID}
	if owner != nil {
		clauses = append(clauses, "owner = ?")
		args = append(args, *owner)
	}
	if videoID != nil {
		clauses = append(clauses, "video_id = ?")
		args = append(args, *videoID)
	}
	statement := "SELECT * FROM chat_generations WHERE id = ?"
	if len(clauses) > 0 {
		statement += " AND " + strings.Join(clauses, " AND ")
	}
	rows, err := s.getRows(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return decodeChatGeneration(rows[0]), nil
}

// ListChatGenerations returns a video's generations, oldest first.
func (s *Store) ListChatGenerations(ctx context.Context, videoID string, owner *string, limit int) ([]map[string]any, error) {
	owned, err := s.owns(ctx, videoID, owner)
	if err != nil || !owned {
		return []map[string]any{}, err
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > MaxChatGenerations {
		limit = MaxChatGenerations
	}
	rows, err := s.getRows(ctx,
		"SELECT * FROM chat_generations WHERE video_id = ? ORDER BY created_at DESC, "+db.Ordinal(s.db)+" DESC LIMIT ?",
		videoID, limit)
	if err != nil {
		return nil, err
	}
	generations := make([]map[string]any, 0, len(rows))
	for index := len(rows) - 1; index >= 0; index-- {
		generations = append(generations, decodeChatGeneration(rows[index]))
	}
	return generations, nil
}

// FinishChatGeneration records how one generation ended. It returns the row
// afterwards whether or not it moved, so a cancelled generation still reports.
func (s *Store) FinishChatGeneration(ctx context.Context, generationID, status, failure string, answerMessageID *string, videoID *string) (map[string]any, error) {
	// The outcome must land even when the asking request has disconnected: a
	// generation left running can never be finished by its client again.
	ctx = context.WithoutCancel(ctx)
	valid := false
	for _, candidate := range ChatGenerationStatuses {
		if candidate == status && status != "running" {
			valid = true
			break
		}
	}
	if !valid {
		return nil, validationText("生成狀態不正確。")
	}
	if runes := []rune(failure); len(runes) > 1000 {
		failure = string(runes[:1000])
	}
	now := s.timestamp()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		guard := ""
		args := []any{status, failure, answerMessageID, now, now, generationID}
		if videoID != nil {
			guard = " AND video_id = ?"
			args = append(args, *videoID)
		}
		_, err := tx.ExecContext(ctx,
			"UPDATE chat_generations SET status = ?, error = ?, answer_message_id = ?, "+
				"updated_at = ?, finished_at = ? WHERE id = ? AND status = 'running'"+guard,
			args...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetChatGeneration(ctx, generationID, nil, nil)
}

// CancelChatGeneration asks a running answer to be dropped. A finished
// generation keeps its result and is returned unchanged.
func (s *Store) CancelChatGeneration(ctx context.Context, generationID string, owner *string) (map[string]any, error) {
	now := s.timestamp()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		scope := ""
		args := []any{generationID}
		if owner != nil {
			scope = " AND owner = ?"
			args = append(args, *owner)
		}
		rows, err := queryRowsTx(ctx, tx,
			"SELECT * FROM chat_generations WHERE id = ?"+scope, args...)
		if err != nil || len(rows) == 0 {
			return err
		}
		if textOf(rows[0]["status"]) != "running" {
			return nil
		}
		_, err = tx.ExecContext(ctx,
			"UPDATE chat_generations SET status = 'cancelled', error = '使用者停止生成。', "+
				"updated_at = ?, finished_at = ? WHERE id = ?", now, now, generationID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetChatGeneration(ctx, generationID, owner, nil)
}

// ChatGenerationCancelled reports whether someone stopped this generation, so
// nothing may be written back to the personal conversation.
func (s *Store) ChatGenerationCancelled(ctx context.Context, generationID string, videoID *string) (bool, error) {
	statement := "SELECT status FROM chat_generations WHERE id = ?"
	args := []any{generationID}
	if videoID != nil {
		statement += " AND video_id = ?"
		args = append(args, *videoID)
	}
	rows, err := s.getRows(ctx, statement, args...)
	if err != nil {
		return false, err
	}
	return len(rows) > 0 && textOf(rows[0]["status"]) == "cancelled", nil
}

// queryVideoContextRow reads store._video_context inside a transaction.
func queryVideoContextRow(ctx context.Context, tx *sql.Tx, videoID string) (map[string]any, error) {
	rows, err := queryRowsTx(ctx, tx,
		"SELECT id AS video_id, owner, media_key, current_source_version, "+
			"current_subtitle_revision FROM videos WHERE id = ?", videoID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// ownsTx reports whether the caller can see the video, inside a transaction.
func ownsTx(ctx context.Context, tx *sql.Tx, videoID string, owner *string) (bool, error) {
	if owner == nil {
		return true, nil
	}
	rows, err := queryRowsTx(ctx,
		tx, "SELECT 1 AS found FROM videos WHERE id = ? AND owner = ?", videoID, *owner)
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// queryRowsTx collects every row of one statement inside a transaction.
func queryRowsTx(ctx context.Context, tx *sql.Tx, statement string, args ...any) ([]map[string]any, error) {
	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]map[string]any, 0, 8)
	for rows.Next() {
		row, err := rowMap(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
