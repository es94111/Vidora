package web

import (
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
	// The dedupe key rides at the start of the stored message so a repeat
	// report of the same failure finds the first row with a prefix compare
	// (LIKE would treat the key's underscores as wildcards).
	prefix := "event_key=" + eventKey + "；"
	cutoff := store.FormatTimestamp(time.Now().UTC().Add(-clientEventDedupeWindow))
	var existing string
	err := s.db.QueryRowContext(r.Context(),
		"SELECT id FROM service_errors WHERE owner = ? AND source = 'reading-client' "+
			"AND created_at >= ? AND substr(message, 1, ?) = ? ORDER BY created_at DESC LIMIT 1",
		owner, cutoff, len([]rune(prefix)), prefix).Scan(&existing)
	if err == nil && existing != "" {
		writeJSON(w, http.StatusOK, map[string]any{"event_id": admin.EventCode(existing), "deduplicated": true})
		return
	}
	message := fmt.Sprintf("%s%s（種類：%s）", prefix, summary, kind)
	id, err := admin.RecordError(r.Context(), s.db, "reading-client", message, admin.ServiceError{
		Owner:     owner,
		Operation: "reading_client_event",
		VideoID:   videoID,
	})
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"event_id": admin.EventCode(id)})
}
