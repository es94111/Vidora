package activity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/share"
)

// The recorder side of vidora/activity.py: explicit playback events are the
// only source of watch records, and every one of them re-checks authorization.

const (
	// MaxDurationSeconds bounds readings when the video's duration is unknown.
	MaxDurationSeconds = 7 * 24 * 3600
	// MaxSessionSeconds bounds how long one client session may stay open.
	MaxSessionSeconds = 24 * 3600
	// heartbeatSeconds is the minimum spacing used to drop redundant events.
	heartbeatSeconds = 5
	// startBurst caps new sessions a scope may open within one minute.
	startBurst = 20
)

// watchStatus is activity.EVENTS: the status each event leaves the row in.
var watchStatus = map[string]string{
	"start":     "playing",
	"heartbeat": "playing",
	"pause":     "paused",
	"ended":     "ended",
	"seek":      "paused",
}

var sessionPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

// watchFields is the exact key set activity._event accepts, plus the ordered
// variant that carries a sequence number.
var watchFields = []string{"session_id", "event", "position", "duration", "watch_seconds"}

// watchVideo is the projection _record needs from the videos table.
type watchVideo struct {
	ID        string
	Title     string
	DurationS float64
}

// watchEvent is the validated form of one playback event.
type watchEvent struct {
	sessionID string
	event     string
	position  float64
	duration  float64
	seconds   float64
	sequence  *int
	occurred  time.Time
}

// RecordWatch is activity.record_watch: an owner-scoped playback event.
func (s *Service) RecordWatch(ctx context.Context, videoID, owner string, payload map[string]any) (map[string]any, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	video, err := s.playable(ctx, s.Admin.Store.DB(), videoID, owner)
	if err != nil {
		return nil, err
	}
	return s.write(ctx, func(tx *sql.Tx) (map[string]any, error) {
		return s.record(ctx, tx, video, owner, hashValues("account", owner), "", payload)
	})
}

// RecordShareWatch is activity.record_share_watch: the viewer is re-authorized
// on every event, and an anonymous grant is hashed so the record cannot be tied
// back to the content owner. The record belongs to whoever actually watches:
// the grant's verified e-mail, else the viewer a signed-in visitor passes, else
// the anonymous pool.
func (s *Service) RecordShareWatch(ctx context.Context, token, session, viewer string, payload map[string]any, videoID string) (map[string]any, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if s.Shares == nil {
		return nil, admin.New(503, "分享服務尚未就緒。")
	}
	var access share.Access
	var err error
	if videoID != "" {
		access, err = s.Shares.AuthorizedVideo(ctx, token, session, videoID)
	} else {
		access, err = s.Shares.AuthorizedView(ctx, token, session)
	}
	if err != nil {
		return nil, err
	}
	current := access.Share
	if current.FolderID != nil && videoID == "" {
		return nil, share.NewError(404, "請先選取分享影片。")
	}
	if current.VideoID == nil || *current.VideoID == "" {
		return nil, share.NewError(410, "這部影片已不在此分享範圍。")
	}
	video, err := s.playable(ctx, s.Admin.Store.DB(), *current.VideoID, current.Owner)
	if err != nil {
		return nil, share.NewError(410, "這部影片已不在此分享範圍。")
	}
	owner := access.ViewerEmail
	if owner == "" {
		owner = viewer
	}
	scope := hashValues("share", current.ID, share.HashValue(session), owner)
	return s.write(ctx, func(tx *sql.Tx) (map[string]any, error) {
		return s.record(ctx, tx, video, owner, scope, current.ID, payload)
	})
}

// ready guards the handlers that write rows.
func (s *Service) ready() error {
	if s.Admin == nil || s.Admin.Store == nil {
		return admin.New(503, "管理資料庫尚未就緒。")
	}
	return nil
}

// write runs one recording attempt in a transaction. Authorization happens
// just before this call: the pool holds a single connection, so a nested read
// inside the transaction would deadlock, and serialising the writer is what
// keeps the bookkeeping consistent.
func (s *Service) write(ctx context.Context, fn func(*sql.Tx) (map[string]any, error)) (map[string]any, error) {
	var result map[string]any
	err := s.Admin.Store.Transaction(ctx, func(tx *sql.Tx) error {
		value, err := fn(tx)
		if err != nil {
			return err
		}
		result = value
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// playable selects the row _record needs, rejecting unplayable videos.
func (s *Service) playable(ctx context.Context, db *sql.DB, videoID, owner string) (watchVideo, error) {
	var video watchVideo
	err := db.QueryRowContext(ctx,
		"SELECT id, title, COALESCE(duration_ms, 0) / 1000.0 FROM videos "+
			"WHERE id = ? AND owner = ? AND media_key IS NOT NULL AND media_key != ''",
		videoID, owner).Scan(&video.ID, &video.Title, &video.DurationS)
	if err == sql.ErrNoRows {
		return watchVideo{}, admin.New(404, "找不到可播放的影片。")
	}
	if err != nil {
		return watchVideo{}, err
	}
	return video, nil
}

// record is activity._record: validate, deduplicate, then append the event.
func (s *Service) record(ctx context.Context, tx *sql.Tx, video watchVideo,
	owner, scopeKey, shareRef string, payload map[string]any) (map[string]any, error) {
	maxDuration := math.Max(MaxDurationSeconds, video.DurationS+math.Max(2, video.DurationS*0.01))
	event, err := s.parseEvent(payload, maxDuration)
	if err != nil {
		return nil, err
	}
	if video.DurationS > 0 {
		if event.position > video.DurationS+2 || math.Abs(event.duration-video.DurationS) > math.Max(2, video.DurationS*0.01) {
			return nil, admin.New(400, "觀看位置或長度與影片不符。")
		}
		event.duration = video.DurationS
	}
	event.position = math.Min(event.position, event.duration)

	now := s.now()
	occurred := now
	if event.sequence != nil {
		occurred = event.occurred
	}
	stamp := formatStamp(occurred)
	sessionKey := hashValues(scopeKey, video.ID, shareRef, event.sessionID)

	old, found, err := loadActivity(ctx, tx, sessionKey)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"recorded": true, "throttled": false, "retention_days": RetentionDays}
	duplicate := map[string]any{"recorded": false, "throttled": true, "retention_days": RetentionDays}

	if found && event.sequence != nil {
		same, exists, err := loadEvent(ctx, tx, old.id, *event.sequence)
		if err != nil {
			return nil, err
		}
		if exists && (same.event != event.event || same.position != event.position ||
			same.duration != event.duration || same.watchSeconds != event.seconds ||
			!same.stamp.Equal(occurred)) {
			return nil, admin.New(409, "相同觀看事件識別碼不可變更內容。")
		}
		if exists {
			return duplicate, nil
		}
		var last sql.NullInt64
		if err := tx.QueryRowContext(ctx,
			"SELECT MAX(sequence) FROM video_watch_events WHERE activity_id = ?", old.id).Scan(&last); err != nil {
			return nil, err
		}
		if !last.Valid || int64(*event.sequence) != last.Int64+1 {
			return nil, admin.New(409, "觀看事件順序不連續，請先重送未送達的事件。")
		}
	}

	activityID := ""
	if !found {
		if event.event != "start" || event.seconds != 0 || (event.sequence != nil && *event.sequence != 0) {
			return nil, admin.New(409, "請先以零累計秒數開始觀看工作階段。")
		}
		var burst int
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(DISTINCT e.activity_id) FROM video_watch_events e "+
				"JOIN video_watch_activity w ON w.id = e.activity_id "+
				"WHERE w.scope_key = ? AND e.received_at >= ? AND e.event = 'start' "+
				"AND (e.sequence = 0 OR e.sequence IS NULL)",
			scopeKey, formatStamp(now.Add(-time.Minute))).Scan(&burst); err != nil {
			return nil, err
		}
		if burst >= startBurst {
			return nil, admin.New(429, "觀看工作階段建立過於頻繁，請稍後再試。")
		}
		activityID = newID()
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO video_watch_activity(id, session_key, scope_key, session_id, owner, video_id, "+
				"video_title, share_id, created_at, updated_at, event, status, position, duration, watch_seconds) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			activityID, sessionKey, scopeKey, event.sessionID, owner, video.ID, video.Title,
			shareRef, stamp, stamp, event.event, watchStatus[event.event],
			event.position, event.duration, event.seconds); err != nil {
			return nil, err
		}
	} else {
		elapsed := occurred.Sub(old.updatedAt).Seconds()
		age := occurred.Sub(old.createdAt).Seconds()
		if age > MaxSessionSeconds || elapsed < 0 {
			return nil, admin.New(409, "觀看工作階段已到期，請建立新的識別碼。")
		}
		if event.seconds < old.watchSeconds || event.seconds-old.watchSeconds > elapsed+heartbeatSeconds ||
			event.seconds > age+heartbeatSeconds {
			return nil, admin.New(400, "累計觀看秒數不正確。")
		}
		if old.status == "ended" {
			if event.event == "ended" && event.seconds == old.watchSeconds {
				return duplicate, nil
			}
			return nil, admin.New(409, "觀看工作階段已結束，請建立新的識別碼。")
		}
		if event.event == "heartbeat" && old.status != "playing" {
			return nil, admin.New(409, "請先恢復播放再送出觀看事件。")
		}
		if old.status != "playing" && event.seconds != old.watchSeconds {
			return nil, admin.New(400, "暫停期間不可增加累計觀看秒數。")
		}
		if event.sequence == nil && elapsed < heartbeatSeconds && (event.event == "heartbeat" || event.event == old.event) {
			return duplicate, nil
		}
		activityID = old.id
		stored := event.event
		if stored == "seek" {
			stored = "pause"
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE video_watch_activity SET updated_at = ?, event = ?, status = ?, position = ?, "+
				"duration = ?, watch_seconds = ? WHERE id = ?",
			stamp, stored, watchStatus[event.event], event.position, event.duration,
			event.seconds, activityID); err != nil {
			return nil, err
		}
	}

	var sequence any
	if event.sequence != nil {
		sequence = *event.sequence
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO video_watch_events(id, activity_id, sequence, created_at, received_at, event, "+
			"position, duration, watch_seconds) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		newID(), activityID, sequence, stamp, formatStamp(now), event.event,
		event.position, event.duration, event.seconds); err != nil {
		return nil, err
	}
	return result, nil
}

// parseEvent is activity._event: strict shape, range and clock validation.
func (s *Service) parseEvent(payload map[string]any, maxDuration float64) (watchEvent, error) {
	if !watchShape(payload) {
		return watchEvent{}, admin.New(400, "觀看事件欄位不正確。")
	}
	var event watchEvent
	if raw, present := payload["sequence"]; present {
		sequence, ok := wholeNumber(raw)
		if !ok || sequence < 0 || sequence > 9999 {
			return watchEvent{}, admin.New(400, "觀看事件順序不正確。")
		}
		index := int(sequence)
		event.sequence = &index
		milliseconds, err := watchNumber(payload, "occurred_at", 253402300799000, true)
		if err != nil {
			return watchEvent{}, err
		}
		event.occurred = time.UnixMilli(int64(math.Round(milliseconds))).UTC()
		now := s.now()
		if event.occurred.Before(now.Add(-MaxSessionSeconds*time.Second)) || event.occurred.After(now.Add(5*time.Minute)) {
			return watchEvent{}, admin.New(409, "觀看事件已到期或裝置時間不正確。")
		}
	}
	sessionID, ok := payload["session_id"].(string)
	if !ok || !sessionPattern.MatchString(sessionID) {
		return watchEvent{}, admin.New(400, "觀看工作階段識別碼格式不正確。")
	}
	event.sessionID = sessionID
	name, ok := payload["event"].(string)
	if !ok {
		return watchEvent{}, admin.New(400, "觀看事件類型不正確。")
	}
	if _, known := watchStatus[name]; !known {
		return watchEvent{}, admin.New(400, "觀看事件類型不正確。")
	}
	event.event = name
	position, err := watchNumber(payload, "position", maxDuration, false)
	if err != nil {
		return watchEvent{}, err
	}
	event.position = position
	duration, err := watchNumber(payload, "duration", maxDuration, true)
	if err != nil {
		return watchEvent{}, err
	}
	event.duration = duration
	seconds, err := watchNumber(payload, "watch_seconds", MaxSessionSeconds, false)
	if err != nil {
		return watchEvent{}, err
	}
	event.seconds = seconds
	if event.position > event.duration+2 {
		return watchEvent{}, admin.New(400, "觀看位置超出影片長度。")
	}
	return event, nil
}

// watchShape accepts exactly the base field set, or that set plus the ordered
// pair, mirroring the two sets activity._event allows.
func watchShape(payload map[string]any) bool {
	ordered := map[string]bool{"sequence": true, "occurred_at": true}
	present := make(map[string]bool, len(payload))
	for key := range payload {
		present[key] = true
	}
	extra := 0
	for key := range present {
		if ordered[key] {
			extra++
			continue
		}
		known := false
		for _, field := range watchFields {
			if field == key {
				known = true
				break
			}
		}
		if !known {
			return false
		}
	}
	hasSequence := present["sequence"]
	hasOccurred := present["occurred_at"]
	if hasSequence != hasOccurred {
		return false
	}
	if extra == 0 {
		return true
	}
	return hasSequence && extra == 2
}

// watchNumber is activity._number: a finite JSON number inside the range.
func watchNumber(payload map[string]any, field string, maximum float64, positive bool) (float64, error) {
	value, ok := jsonNumber(payload[field])
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, admin.New(400, field+" 必須是有效的非負秒數。")
	}
	if positive {
		if !(value > 0 && value <= maximum) {
			return 0, admin.New(400, field+" 必須是有效的非負秒數。")
		}
		return value, nil
	}
	if !(value >= 0 && value <= maximum) {
		return 0, admin.New(400, field+" 必須是有效的非負秒數。")
	}
	return value, nil
}

// wholeNumber accepts only integral JSON numbers; booleans and fractions fail
// exactly like Python's `type(value) is int` check.
func wholeNumber(value any) (int64, bool) {
	if typed, ok := value.(json.Number); ok {
		if strings.ContainsAny(string(typed), ".eE") {
			return 0, false
		}
		parsed, err := strconv.ParseInt(string(typed), 10, 64)
		return parsed, err == nil
	}
	number, ok := value.(float64)
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number {
		return 0, false
	}
	if number < math.MinInt64 || number > math.MaxInt64 {
		return 0, false
	}
	return int64(number), true
}

// jsonNumber reads a JSON number that arrived either as json.Number (request
// bodies keep int/float literals distinct) or as a plain float.
func jsonNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	case float64:
		return typed, true
	case int64:
		return float64(typed), true
	case int:
		return float64(typed), true
	default:
		return 0, false
	}
}

// activityRow is one video_watch_activity row reduced to the columns _record
// compares.
type activityRow struct {
	id           string
	createdAt    time.Time
	updatedAt    time.Time
	event        string
	status       string
	position     float64
	duration     float64
	watchSeconds float64
}

func loadActivity(ctx context.Context, tx *sql.Tx, sessionKey string) (activityRow, bool, error) {
	var row activityRow
	var createdAt, updatedAt string
	err := tx.QueryRowContext(ctx,
		"SELECT id, created_at, updated_at, event, status, position, duration, watch_seconds "+
			"FROM video_watch_activity WHERE session_key = ?", sessionKey).
		Scan(&row.id, &createdAt, &updatedAt, &row.event, &row.status,
			&row.position, &row.duration, &row.watchSeconds)
	if err == sql.ErrNoRows {
		return activityRow{}, false, nil
	}
	if err != nil {
		return activityRow{}, false, err
	}
	row.createdAt = parseStamp(createdAt)
	row.updatedAt = parseStamp(updatedAt)
	return row, true, nil
}

// storedEvent is the immutable part of one numbered event.
type storedEvent struct {
	event        string
	position     float64
	duration     float64
	watchSeconds float64
	stamp        time.Time
}

func loadEvent(ctx context.Context, tx *sql.Tx, activityID string, sequence int) (storedEvent, bool, error) {
	var row storedEvent
	var createdAt string
	err := tx.QueryRowContext(ctx,
		"SELECT event, position, duration, watch_seconds, created_at FROM video_watch_events "+
			"WHERE activity_id = ? AND sequence = ?", activityID, sequence).
		Scan(&row.event, &row.position, &row.duration, &row.watchSeconds, &createdAt)
	if err == sql.ErrNoRows {
		return storedEvent{}, false, nil
	}
	if err != nil {
		return storedEvent{}, false, err
	}
	row.stamp = parseStamp(createdAt)
	return row, true, nil
}

// formatStamp renders a UTC instant the way store.FormatTimestamp does, so
// julianday() ordering and Python's fromisoformat both keep working.
func formatStamp(value time.Time) string {
	return value.UTC().Format(timestampLayout)
}

// parseStamp reads a stored timestamp; a value the database somehow mangled is
// treated as the zero instant, which then trips the session-age guard.
func parseStamp(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

// hashValues is activity._hash: sha256 over NUL-joined values.
func hashValues(values ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(values, "\x00")))
	return hex.EncodeToString(sum[:])
}

// newID returns a 32-character hex identifier, like uuid.uuid4().hex.
func newID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}
