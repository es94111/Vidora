package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"

	"os"
	"strings"

	"github.com/es94111/vidora/internal/db"
)

// Share chat memory: one signed-in viewer's conversation for exactly one
// shared video. A signed-out visitor never gets a server-side memory, and a
// saved turn belongs to the viewer key rather than to an e-mail column.

// MaxShareChatMessages is MAX_SHARE_CHAT_MESSAGES: how many messages one
// viewer's memory keeps for one shared video.
const MaxShareChatMessages = 200

// ShareViewerKey is store.share_viewer_key: an unlinkable key for one signed-in
// viewer, stable across sessions. The share page never needs the raw e-mail to
// read its own memory, and a key cannot be reversed into an address from a
// database dump.
func ShareViewerKey(email string) string {
	normalized := strings.ToLower(strings.TrimSpace(email))
	if normalized == "" {
		return ""
	}
	// VIDORA_SHARE_LINK_SECRET (審查 C3-4) keeps viewer-memory keys in the
	// share-link domain, falling back to the session secret so existing
	// deployments keep their keys.
	secret := strings.TrimSpace(os.Getenv("VIDORA_SHARE_LINK_SECRET"))
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("VIDORA_SESSION_SECRET"))
	}
	if secret == "" {
		secret = "vidora-local-share-viewer"
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("share-viewer:v1:" + normalized))
	return hex.EncodeToString(mac.Sum(nil))
}

// GuestViewerKey is ShareViewerKey for one signed-out visitor's guest cookie,
// so an anonymous visitor keeps the same kind of unlinkable memory a signed-in
// viewer has.
func GuestViewerKey(guestID string) string {
	if guestID == "" {
		return ""
	}
	return ShareViewerKey("guest:" + guestID)
}

// ListShareChatMessages is store.list_share_chat_messages: one viewer's saved
// conversation for exactly one shared video, oldest first.
func (s *Store) ListShareChatMessages(ctx context.Context, shareID, videoID, viewerKey string, limit int) ([]map[string]any, error) {
	messages := []map[string]any{}
	if shareID == "" || videoID == "" || viewerKey == "" {
		return messages, nil
	}
	if limit == 0 {
		limit = MaxShareChatMessages
	}
	if limit < 1 {
		limit = 1
	}
	if limit > MaxShareChatMessages {
		limit = MaxShareChatMessages
	}
	rows, err := s.getRows(ctx,
		"SELECT * FROM share_chat_messages WHERE share_id = ? AND video_id = ? AND viewer_key = ? "+
			"ORDER BY created_at DESC, "+db.Ordinal(s.db)+" DESC LIMIT ?",
		shareID, videoID, viewerKey, limit)
	if err != nil {
		return nil, err
	}
	for index := len(rows) - 1; index >= 0; index-- {
		messages = append(messages, decodeChat(rows[index]))
	}
	return messages, nil
}

// AppendShareChatTurn is store.append_share_chat_turn: a question and its
// answer saved atomically. A resent request hits the unique request index and
// is a no-op that saves nothing.
func (s *Store) AppendShareChatTurn(ctx context.Context, shareID, videoID, viewerKey, question, answer, requestHash string,
	sources, webSources []any, turnContext, metadata map[string]any) ([]map[string]any, error) {
	question = chatMessageText(question)
	answer = chatMessageText(answer)
	if shareID == "" || videoID == "" || viewerKey == "" || question == "" || answer == "" {
		return nil, validationText("分享對話內容不完整。")
	}
	requestHash = strings.TrimSpace(requestHash)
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
	now := s.timestamp()
	rows := []map[string]any{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var cancelled bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM share_ai_requests "+
			"WHERE share_id = ? AND request_hash = ? AND cancelled = 1)", shareID, requestHash).Scan(&cancelled); err != nil {
			return err
		}
		if cancelled {
			return ErrChatGenerationCancelled
		}
		rows = rows[:0]
		turns := []struct {
			role                  string
			content               string
			sources, webSources   []any
			turnContext, metadata map[string]any
		}{
			{"user", question, []any{}, []any{}, map[string]any{}, map[string]any{}},
			{"assistant", answer, sources, webSources, turnContext, metadata},
		}
		for _, turn := range turns {
			messageID := NewUUID()
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO share_chat_messages(id, share_id, video_id, viewer_key, request_hash, role, content, "+
					"sources_json, web_sources_json, context_json, metadata_json, created_at) "+
					"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
				messageID, shareID, videoID, viewerKey, requestHash, turn.role, turn.content,
				canonicalJSON(turn.sources), canonicalJSON(turn.webSources),
				canonicalJSON(turn.turnContext), canonicalJSON(turn.metadata), now); err != nil {
				return err
			}
			rows = append(rows, map[string]any{
				"id": messageID, "role": turn.role, "content": turn.content,
				"sources": turn.sources, "web_sources": turn.webSources,
				"context": turn.turnContext, "metadata": turn.metadata, "created_at": now,
			})
		}
		// Keep the newest whole turns; the memory never grows past the bound.
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM share_chat_messages WHERE id IN (SELECT id FROM share_chat_messages "+
				"WHERE share_id = ? AND video_id = ? AND viewer_key = ? "+
				"ORDER BY created_at DESC, "+db.Ordinal(s.db)+" DESC LIMIT "+db.Unlimited(s.db)+" OFFSET ?)",
			shareID, videoID, viewerKey, MaxShareChatMessages); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return []map[string]any{}, nil
		}
		return nil, err
	}
	return rows, nil
}

// ClearShareChatMessages is store.clear_share_chat_messages: only one
// viewer's memory for one share and video goes away.
func (s *Store) ClearShareChatMessages(ctx context.Context, shareID, videoID, viewerKey string) (int64, error) {
	if shareID == "" || videoID == "" || viewerKey == "" {
		return 0, nil
	}
	result, err := s.DB().ExecContext(ctx,
		"DELETE FROM share_chat_messages WHERE share_id = ? AND video_id = ? AND viewer_key = ?",
		shareID, videoID, viewerKey)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
