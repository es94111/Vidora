package share

import (
	"context"
	"database/sql"

	"time"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/auth"
	vidoradb "github.com/es94111/vidora/internal/db"
)

// Link states, in the order Status reports them.
const (
	StateActive        = "active"
	StateRevoked       = "revoked"
	StateExpired       = "expired"
	StateUnavailable   = "unavailable"
	StateSourceChanged = "source_changed"
	StateExhausted     = "exhausted"
)

// SelectShare is vidora.sharing._SHARE_QUERY: the share joined with the live
// video and folder so Status never needs a second round trip.
const SelectShare = "SELECT s.*, v.current_source_version AS live_source_version, v.media_key, " +
	"v.media_type, COALESCE(v.title, f.name) AS title, v.translated_title, v.duration_ms, " +
	"f.archived AS folder_archived, f.owner AS folder_owner " +
	"FROM video_shares s LEFT JOIN videos v ON v.id = s.video_id AND v.owner = s.owner " +
	"LEFT JOIN folders f ON f.id = s.folder_id AND f.owner = s.owner "

// Share is one video_shares row plus the joined display columns.
type Share struct {
	ID                string
	VideoID           *string
	FolderID          *string
	Owner             string
	TokenHash         string
	SourceVersion     int64
	Label             string
	PasswordHash      string
	ExpiresAt         *int64
	MaxViews          *int64
	AllowedEmailsJSON string
	WatermarkEnabled  bool
	WatermarkText     string
	SubtitlesEnabled  bool
	ViewCount         int64
	LastViewAt        *int64
	RevokedAt         *int64
	CreatedAt         int64
	AllowAI           bool
	AllowChaptersFlag bool
	AIAnonymousLimit  *int64
	AIAnonymousUsed   int64
	AIRevision        int64
	SettingsRevision  int64
	ContentAdded      int64
	ContentRemoved    int64
	ContentRevision   int64
	ContentChangedAt  *string

	LiveSourceVersion *int64
	MediaKey          *string
	MediaType         *string
	Title             *string
	TranslatedTitle   *string
	DurationMS        *int64
	FolderArchived    *int64
	FolderOwner       *string

	// Raw keeps the columns this struct does not name, so a future migration
	// cannot silently disappear from payloads.
	Raw row
}

func scanShare(entry row) Share {
	share := Share{
		ID:                textOf(entry["id"]),
		VideoID:           pointerText(entry["video_id"]),
		FolderID:          pointerText(entry["folder_id"]),
		Owner:             textOf(entry["owner"]),
		TokenHash:         textOf(entry["token_hash"]),
		SourceVersion:     intOf(entry["source_version"]),
		Label:             textOf(entry["label"]),
		PasswordHash:      textOf(entry["password_hash"]),
		ExpiresAt:         intPtr(entry["expires_at"]),
		MaxViews:          intPtr(entry["max_views"]),
		AllowedEmailsJSON: textOf(entry["allowed_emails_json"]),
		WatermarkEnabled:  boolOf(entry["watermark_enabled"]),
		WatermarkText:     textOf(entry["watermark_text"]),
		SubtitlesEnabled:  boolOf(entry["subtitles_enabled"]),
		ViewCount:         intOf(entry["view_count"]),
		LastViewAt:        intPtr(entry["last_view_at"]),
		RevokedAt:         intPtr(entry["revoked_at"]),
		CreatedAt:         intOf(entry["created_at"]),
		AllowAI:           boolOf(entry["allow_ai"]),
		AllowChaptersFlag: boolOf(entry["allow_chapters"]),
		AIAnonymousLimit:  intPtr(entry["ai_anonymous_limit"]),
		AIAnonymousUsed:   intOf(entry["ai_anonymous_used"]),
		AIRevision:        intOf(entry["ai_revision"]),
		SettingsRevision:  intOf(entry["settings_revision"]),
		ContentAdded:      intOf(entry["content_added"]),
		ContentRemoved:    intOf(entry["content_removed"]),
		ContentRevision:   intOf(entry["content_revision"]),
		ContentChangedAt:  pointerText(entry["content_changed_at"]),
		LiveSourceVersion: intPtr(entry["live_source_version"]),
		MediaKey:          pointerText(entry["media_key"]),
		MediaType:         pointerText(entry["media_type"]),
		Title:             pointerText(entry["title"]),
		TranslatedTitle:   pointerText(entry["translated_title"]),
		DurationMS:        intPtr(entry["duration_ms"]),
		FolderArchived:    intPtr(entry["folder_archived"]),
		FolderOwner:       pointerText(entry["folder_owner"]),
		Raw:               entry,
	}
	if share.AllowedEmailsJSON == "" {
		share.AllowedEmailsJSON = "[]"
	}
	return share
}

func pointerText(value any) *string {
	if value == nil {
		return nil
	}
	text := textOf(value)
	return &text
}

// Status is vidora.sharing._status.
//
// capacity is false for reads by an already-authorized viewer: spending the last
// allowed view must not lock that viewer out of the page they just opened.
func Status(share *Share, now int64, capacity bool) string {
	if share.RevokedAt != nil {
		return StateRevoked
	}
	if share.ExpiresAt != nil && *share.ExpiresAt <= now {
		return StateExpired
	}
	if share.FolderID != nil {
		if share.FolderOwner == nil || share.FolderArchived == nil ||
			*share.FolderOwner != share.Owner || *share.FolderArchived != 0 {
			return StateUnavailable
		}
	} else {
		if share.LiveSourceVersion == nil || *share.LiveSourceVersion != share.SourceVersion {
			return StateSourceChanged
		}
		if share.MediaKey == nil || *share.MediaKey == "" {
			return StateUnavailable
		}
	}
	if capacity && share.MaxViews != nil && share.ViewCount >= *share.MaxViews {
		return StateExhausted
	}
	return StateActive
}

// statusMessage is the viewer-facing sentence for a non-active state.
func statusMessage(status string) string {
	switch status {
	case StateExpired:
		return "這個分享連結已到期。"
	case StateExhausted:
		return "這個分享連結已達觀看次數上限。"
	case StateRevoked:
		return "這個分享連結已取消。"
	case StateSourceChanged:
		return "影片來源已變更，請向分享者索取新連結。"
	default:
		return "這個分享連結已無法使用。"
	}
}

// Enabled reports whether sharing can work, which requires a complete Google
// sign-in configuration: guests must be provably read-only.
func Enabled() bool {
	ok, err := auth.Load().Validate()
	return err == nil && ok
}

func (s *Service) requireEnabled() error {
	if !Enabled() {
		return errDisabled
	}
	return nil
}

// ownerAllowed is vidora.sharing._owner_allowed: an owner who has been disabled
// or removed from the deployment loses every link they made.
//
// The check runs on the caller's connection. Handing it a *sql.Tx is required
// inside a transaction, because the database allows a single open connection.
func (s *Service) ownerAllowed(ctx context.Context, db account.Queryer, owner string) (bool, error) {
	return account.AllowedWithin(ctx, db, owner, auth.Load().AllowedEmails)
}

// assertActive fails when the link may not be read at all. db is the connection
// the caller already holds: a transaction must pass its own.
func (s *Service) assertActive(ctx context.Context, db account.Queryer, share *Share, now int64, capacity bool) error {
	if share == nil {
		return newError(StatusNotFound, "找不到這個分享連結。")
	}
	status := Status(share, now, capacity)
	if status != StateActive {
		return newError(StatusGone, statusMessage(status))
	}
	allowed, err := s.ownerAllowed(ctx, db, share.Owner)
	if err != nil {
		return err
	}
	if !allowed {
		return newError(StatusGone, "這個分享連結已無法使用。")
	}
	return nil
}

// iso renders an epoch the way Python's datetime.isoformat does, and nil stays
// nil so JSON encodes it as null.
func iso(timestamp *int64) any {
	if timestamp == nil {
		return nil
	}
	return time.Unix(*timestamp, 0).UTC().Format("2006-01-02T15:04:05+00:00")
}

// isoPtr renders an optional ISO column that is already stored as text.
func isoPtr(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// dayKey is the UTC date of an epoch, used for the daily-view counters.
func dayKey(timestamp int64) string {
	return time.Unix(timestamp, 0).UTC().Format("2006-01-02")
}

// Payload is one entry of list_shares. It stays a map because the owner UI reads
// it as JSON and the field set grew across migrations.
func (s *Service) payload(ctx context.Context, db *sql.DB, share *Share, now int64, ownerAllowed bool) (map[string]any, error) {
	item := map[string]any{
		"id":                 share.ID,
		"label":              share.Label,
		"max_views":          nullableInt(share.MaxViews),
		"view_count":         share.ViewCount,
		"watermark_text":     share.WatermarkText,
		"created_at":         iso(&share.CreatedAt),
		"expires_at":         iso(share.ExpiresAt),
		"revoked_at":         iso(share.RevokedAt),
		"last_view_at":       iso(share.LastViewAt),
		"watermark_enabled":  share.WatermarkEnabled,
		"subtitles_enabled":  share.SubtitlesEnabled,
		"allow_ai":           share.AllowAI,
		"allow_chapters":     share.AllowChapters(),
		"ai_anonymous_limit": nullableInt(share.AIAnonymousLimit),
		"ai_anonymous_used":  share.AIAnonymousUsed,
		"ai_anonymous_remaining": func() any {
			if share.AIAnonymousLimit == nil {
				return nil
			}
			remaining := *share.AIAnonymousLimit - share.AIAnonymousUsed
			if remaining < 0 {
				remaining = 0
			}
			return remaining
		}(),
		"ai_revision":        share.AIRevision,
		"settings_revision":  share.SettingsRevision,
		"password_protected": share.PasswordHash != "",
		"allowed_emails":     jsonStrings(share.AllowedEmailsJSON),
	}
	status := Status(share, now, true)
	if !ownerAllowed && status == StateActive {
		status = StateUnavailable
	}
	item["status"] = status
	if ownerAllowed {
		item["path"] = "/s/" + Token(secret(), share.ID) + "/"
	} else {
		item["path"] = nil
	}

	daily, err := queryRows(ctx, db, "SELECT day, views FROM share_daily_views WHERE share_id = ? AND day >= ? ORDER BY day",
		share.ID, dayKey(now-int64(HistoryDays-1)*86400))
	if err != nil {
		return nil, err
	}
	dailyViews := make([]map[string]any, 0, len(daily))
	for _, entry := range daily {
		dailyViews = append(dailyViews, map[string]any{"day": textOf(entry["day"]), "views": intOf(entry["views"])})
	}
	item["daily_views"] = dailyViews

	recent, err := queryRows(ctx, db,
		"SELECT created_at, viewer_email FROM share_views WHERE share_id = ? AND created_at >= ? "+
			"ORDER BY created_at DESC, "+vidoradb.Ordinal(db)+" DESC LIMIT 20", share.ID, now-int64(HistoryDays)*86400)
	if err != nil {
		return nil, err
	}
	recentViews := make([]map[string]any, 0, len(recent))
	for _, entry := range recent {
		started := intOf(entry["created_at"])
		recentViews = append(recentViews, map[string]any{
			"started_at": iso(&started),
			"email":      MaskedEmail(textOf(entry["viewer_email"])),
		})
	}
	item["recent_views"] = recentViews

	if share.FolderID != nil {
		videos, err := folderVideos(ctx, db, share)
		if err != nil {
			return nil, err
		}
		ids := make([]any, 0, len(videos))
		for _, video := range videos {
			ids = append(ids, video["id"])
		}
		item["video_ids"] = ids
		changes, err := changeSummary(ctx, db, share.ID)
		if err != nil {
			return nil, err
		}
		item["changes"] = changes
		history, err := changeHistory(ctx, db, share.ID)
		if err != nil {
			return nil, err
		}
		item["change_history"] = history
	}
	return item, nil
}

func nullableInt(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

// AllowChapters reports whether this link exposes chapter navigation.
func (s *Share) AllowChapters() bool { return s.AllowChaptersFlag }

// changeSummary is vidora.sharing._change_summary.
func changeSummary(ctx context.Context, db querier, shareID string) (map[string]any, error) {
	entry, found, err := queryOne(ctx, db,
		"SELECT content_revision AS revision, content_added AS added, content_removed AS removed, "+
			"content_changed_at AS changed_at FROM video_shares WHERE id = ?", shareID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errViewInvalid
	}
	var changedAt any
	if entry["changed_at"] != nil {
		changedAt = textOf(entry["changed_at"])
	}
	return map[string]any{
		"revision":   intOf(entry["revision"]),
		"added":      intOf(entry["added"]),
		"removed":    intOf(entry["removed"]),
		"changed_at": changedAt,
	}, nil
}

// changeHistory lists the retained delivery audit for a folder share.
func changeHistory(ctx context.Context, db querier, shareID string) ([]map[string]any, error) {
	entries, err := queryRowsIn(ctx, db,
		"SELECT * FROM share_content_changes WHERE share_id = ? ORDER BY id DESC LIMIT 1000", shareID)
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		item := map[string]any{}
		for key, value := range entry {
			if key == "share_id" {
				continue
			}
			item[key] = value
		}
		if createdAt, ok := item["created_at"]; ok {
			timestamp := intOf(createdAt)
			item["created_at"] = iso(&timestamp)
		}
		deliveries, err := queryRowsIn(ctx, db,
			"SELECT recipient, status FROM share_change_deliveries WHERE change_id = ? ORDER BY recipient",
			intOf(entry["id"]))
		if err != nil {
			return nil, err
		}
		rows := make([]map[string]any, 0, len(deliveries))
		for _, delivery := range deliveries {
			rows = append(rows, map[string]any{
				"recipient": textOf(delivery["recipient"]),
				"status":    textOf(delivery["status"]),
			})
		}
		item["deliveries"] = rows
		result = append(result, item)
	}
	return result, nil
}

// folderVideos is vidora.sharing._folder_videos: the still-shareable slice of a
// folder, in folder order.
func folderVideos(ctx context.Context, db querier, share *Share) ([]map[string]any, error) {
	if share.FolderID == nil {
		return nil, nil
	}
	entries, err := queryRowsIn(ctx, db,
		"SELECT v.id, v.title, v.translated_title, v.duration_ms, v.media_key, v.media_type "+
			"FROM folder_share_videos m JOIN videos v ON v.id = m.video_id "+
			"JOIN folders f ON f.id = v.folder_id AND f.owner = v.owner "+
			"WHERE m.share_id = ? AND v.folder_id = ? AND v.owner = ? AND f.archived = 0 "+
			"AND v.media_key IS NOT NULL AND v.media_key != '' AND m.source_version = v.current_source_version "+
			"ORDER BY v.folder_position, v.created_at, v.id LIMIT 2000", share.ID, *share.FolderID, share.Owner)
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		result = append(result, map[string]any{
			"id":               textOf(entry["id"]),
			"title":            entry["title"],
			"translated_title": entry["translated_title"],
			"duration_ms":      intOf(entry["duration_ms"]),
			"media_key":        entry["media_key"],
			"media_type":       entry["media_type"],
		})
	}
	return result, nil
}

// findShare is vidora.sharing._find_share, including the legacy alias form: a
// link minted before share UUIDs were stored still resolves by hash, and its
// redisplayable alias resolves to the same row rather than a second share.
func (s *Service) findShare(ctx context.Context, db *sql.DB, token string) (*Share, error) {
	if !ValidToken(token) {
		return nil, nil
	}
	entry, found, err := queryOne(ctx, db, SelectShare+"WHERE s.token_hash = ?", HashValue(token))
	if err != nil {
		return nil, err
	}
	if found {
		share := scanShare(entry)
		return &share, nil
	}
	shareID, ok := TokenShareID(token)
	if !ok {
		return nil, nil
	}
	if Token(secret(), shareID) != token {
		return nil, nil
	}
	entry, found, err = queryOne(ctx, db, SelectShare+"WHERE s.id = ?", shareID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	share := scanShare(entry)
	return &share, nil
}

// lookup is vidora.sharing._lookup: the caller needs an enabled deployment and
// an active link, otherwise there is nothing to show.
func (s *Service) lookup(ctx context.Context, token string, capacity bool) (*Share, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	share, err := s.findShare(ctx, s.store.DB(), token)
	if err != nil {
		return nil, err
	}
	if err := s.assertActive(ctx, s.store.DB(), share, s.now(), capacity); err != nil {
		return nil, err
	}
	return share, nil
}
