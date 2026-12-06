package web

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/usage"
)

// readingClientEventKinds is the closed set of browser-side reading failures
// the client may report. Each maps to a fixed, safe summary: the client
// never supplies message text, so nothing it sends can smuggle content into
// the admin log. Deliberately absent: user pause/stop, page navigation,
// normal cancellation and autoplay blocks — those are not failures.
var readingClientEventKinds = map[string]string{
	"network_error":  "朗讀載入時網路連線中斷。",
	"timeout":        "朗讀載入逾時。",
	"decode_error":   "瀏覽器無法解析朗讀音訊。",
	"playback_error": "瀏覽器無法播放朗讀音訊。",
	"load_error":     "朗讀音訊載入失敗。",
}

// clientEventDedupeWindow collapses a retry storm of the same client event
// into the row it first created.
const clientEventDedupeWindow = 10 * time.Minute

// The endpoint's flood guard: a per-account fixed window kept in memory.
// It is deliberately separate from the API rate-limit categories (whose
// policy set is a frozen parity surface): the worst case of a restart or a
// second replica is a briefly doubled allowance on an endpoint whose rows
// are additionally deduplicated.
const (
	clientEventLimit  = 60
	clientEventWindow = 5 * time.Minute
)

// admitClientEvent reports whether this account may file another event.
func (s *Server) admitClientEvent(owner string) bool {
	now := time.Now()
	cutoff := now.Add(-clientEventWindow)
	s.clientEventsMu.Lock()
	defer s.clientEventsMu.Unlock()
	if s.clientEvents == nil {
		s.clientEvents = map[string][]time.Time{}
	}
	kept := s.clientEvents[owner][:0]
	for _, at := range s.clientEvents[owner] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) >= clientEventLimit {
		s.clientEvents[owner] = kept
		return false
	}
	s.clientEvents[owner] = append(kept, now)
	if len(s.clientEvents) > 4096 {
		for other, times := range s.clientEvents {
			if len(times) == 0 || !times[len(times)-1].After(cutoff) {
				delete(s.clientEvents, other)
			}
		}
	}
	return true
}

// apiReadingClientEvent records one browser-side reading failure in the
// service-error log and returns its event code. The owner comes from the
// session and the video permission check — never from the body — so an
// event cannot be forged for another account or another video.
func (s *Server) apiReadingClientEvent(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		s.writeError(w, http.StatusUnsupportedMediaType, "事件回報只接受 application/json。")
		return
	}
	payload, ok := readJSONObject(w, r, 1024, true)
	if !ok {
		return
	}
	kind := textOf(payload["kind"])
	summary, known := readingClientEventKinds[kind]
	if !known {
		s.writeError(w, http.StatusBadRequest, "事件種類不正確。")
		return
	}
	eventKey := textOf(payload["event_key"])
	if !usage.ValidRequestID(eventKey) {
		s.writeError(w, http.StatusBadRequest, "事件識別碼格式不正確。")
		return
	}
	if raw, supplied := payload["request_id"]; supplied {
		if requestID, valid := raw.(string); !valid || !usage.ValidRequestID(requestID) {
			s.writeError(w, http.StatusBadRequest, "請求識別碼格式不正確。")
			return
		}
	}
	if raw, supplied := payload["provider"]; supplied {
		if provider, valid := raw.(string); !valid || !readingvoice.IsProvider(provider) {
			s.writeError(w, http.StatusBadRequest, "語音服務不正確。")
			return
		}
	}
	if !s.admitClientEvent(owner) {
		writeThrottled(w, "事件回報過於頻繁，請稍後再試。", 60)
		return
	}
	if s.db == nil {
		s.writeError(w, http.StatusServiceUnavailable, "事件紀錄尚未就緒。")
		return
	}
	// The dedupe key also rides at the start of the stored message, so an
	// administrator reading the row can see which browser failure it was.
	message := fmt.Sprintf("event_key=%s；%s（種類：%s）", eventKey, summary, kind)
	id, created, err := s.recordClientEvent(r.Context(), owner, eventKey, message, admin.ServiceError{
		Owner:     owner,
		Operation: "reading_client_event",
		VideoID:   videoID,
	})
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if !created {
		writeJSON(w, http.StatusOK, map[string]any{"event_id": admin.EventCode(id), "deduplicated": true})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"event_id": admin.EventCode(id)})
}

// recordClientEvent stores one client event, deduplicated atomically on
// (owner, event_key). The reading_client_event_claims primary key is the
// arbiter — not a SELECT-then-INSERT pair — so two concurrent reports of
// the same key, in this process or in another replica sharing the
// database, cannot both create a service-error row or hand out different
// event codes: the error row and its claim commit in one transaction,
// and the loser discards its row and returns the winner's id. A claim
// older than the dedupe window no longer deduplicates; the next report
// takes it over and becomes the row later reports dedupe against.
func (s *Server) recordClientEvent(ctx context.Context, owner, eventKey, message string, fields admin.ServiceError) (string, bool, error) {
	nowText := store.FormatTimestamp(time.Now().UTC())
	cutoff := store.FormatTimestamp(time.Now().UTC().Add(-clientEventDedupeWindow))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	// Expired claims of this owner can never deduplicate again; drop them
	// so the table keeps only live claims plus the current window's.
	if _, err := tx.ExecContext(ctx,
		"DELETE FROM reading_client_event_claims WHERE owner = ? AND created_at < ?", owner, cutoff); err != nil {
		return "", false, err
	}
	id, err := admin.RecordError(ctx, tx, "reading-client", message, fields)
	if err != nil {
		return "", false, err
	}
	claimed, err := tx.ExecContext(ctx,
		"INSERT INTO reading_client_event_claims(owner, event_key, error_id, created_at) VALUES (?, ?, ?, ?) "+
			"ON CONFLICT(owner, event_key) DO NOTHING", owner, eventKey, id, nowText)
	if err != nil {
		return "", false, err
	}
	if rows, err := claimed.RowsAffected(); err != nil {
		return "", false, err
	} else if rows == 1 {
		if err := tx.Commit(); err != nil {
			return "", false, err
		}
		return id, true, nil
	}
	// Another report holds the claim. By the time the conflict surfaces —
	// SQLite serializes writers, PostgreSQL waits out the conflicting
	// transaction — the winner's row is committed and readable here.
	var winnerID, winnerAt string
	if err := tx.QueryRowContext(ctx,
		"SELECT error_id, created_at FROM reading_client_event_claims WHERE owner = ? AND event_key = ?",
		owner, eventKey).Scan(&winnerID, &winnerAt); err != nil {
		return "", false, err
	}
	if winnerAt >= cutoff {
		// Fresh claim: this report is a duplicate. Rolling back discards
		// the service-error row written above.
		return winnerID, false, nil
	}
	// Stale claim: take it over so this report becomes the row the rest
	// of the new window dedupes against. The guarded update loses
	// cleanly if a concurrent report refreshed the claim first.
	took, err := tx.ExecContext(ctx,
		"UPDATE reading_client_event_claims SET error_id = ?, created_at = ? "+
			"WHERE owner = ? AND event_key = ? AND created_at < ?", id, nowText, owner, eventKey, cutoff)
	if err != nil {
		return "", false, err
	}
	if rows, err := took.RowsAffected(); err != nil {
		return "", false, err
	} else if rows == 1 {
		if err := tx.Commit(); err != nil {
			return "", false, err
		}
		return id, true, nil
	}
	// Lost the takeover race: discard our row and answer with whoever
	// holds the claim now.
	if err := tx.Rollback(); err != nil {
		return "", false, err
	}
	if err := s.db.QueryRowContext(ctx,
		"SELECT error_id FROM reading_client_event_claims WHERE owner = ? AND event_key = ?",
		owner, eventKey).Scan(&winnerID); err != nil {
		return "", false, err
	}
	return winnerID, false, nil
}
