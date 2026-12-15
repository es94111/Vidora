package store

import (
	"context"
	"log"
	"strings"
	"unicode/utf8"
)

// User activity sources: a signed-in web session, the /api/v1 REST surface,
// and the MCP endpoint.
const (
	UserActivityWeb = "web"
	UserActivityAPI = "api"
	UserActivityMCP = "mcp"
)

// UserActivity is one operation a user (or an AI tool acting for them) made.
// It records the action and the object only: request and response bodies are
// never stored.
type UserActivity struct {
	Owner      string
	Source     string
	Action     string
	Method     string
	Target     string
	VideoID    string
	StatusCode int
	TokenID    string
	ClientID   string
	IPAddress  string
}

// Field bounds keep a hostile path or tool name from bloating the log.
const (
	userActivityShortField = 128
	userActivityLongField  = 512
)

// RecordUserActivity appends one entry. Like the other telemetry writers it
// never fails the request: a lost row is logged and dropped.
func (s *Store) RecordUserActivity(ctx context.Context, entry UserActivity) {
	owner := strings.ToLower(strings.TrimSpace(entry.Owner))
	if owner == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO user_activity_log(id, owner, source, action, method, target, video_id, "+
			"status_code, token_id, client_id, ip_address, created_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		NewUUID(), clip(owner, 320), clip(entry.Source, 16), clip(entry.Action, userActivityLongField),
		clip(entry.Method, 16), clip(entry.Target, userActivityLongField),
		clip(entry.VideoID, userActivityShortField), entry.StatusCode,
		clip(entry.TokenID, userActivityShortField), clip(entry.ClientID, userActivityShortField),
		clip(entry.IPAddress, userActivityShortField), s.timestamp())
	if err != nil {
		log.Printf("Unable to record user activity.")
	}
}

// AskAnswerLimit caps a stored Ask AI answer, in characters.
const AskAnswerLimit = 20000

// clip trims a value to at most limit characters without splitting a rune.
func clip(value string, limit int) string {
	value = strings.ToValidUTF8(value, "")
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}
