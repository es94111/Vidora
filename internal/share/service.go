package share

import (
	"context"
	"database/sql"
	"encoding/json"

	"strings"
	"time"

	"github.com/es94111/vidora/internal/access"
	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// Service owns every write and read of the sharing domain.
type Service struct {
	store *store.Store
	now   func() int64
	mail  Mailer
}

// New builds a service over an open, migrated database.
func New(handle *store.Store) *Service {
	return &Service{store: handle, now: func() int64 { return time.Now().Unix() }}
}

// SetClock replaces the wall clock; fixtures and golden tests freeze it.
func (s *Service) SetClock(clock func() int64) {
	if clock == nil {
		clock = func() int64 { return time.Now().Unix() }
	}
	s.now = clock
}

// Scope is the thing a link points at: exactly one of VideoID or FolderID.
type Scope struct {
	VideoID  *string
	FolderID *string
}

// VideoScope addresses a single-video link.
func VideoScope(videoID string) Scope { return Scope{VideoID: &videoID} }

// FolderScope addresses a folder link.
func FolderScope(folderID string) Scope { return Scope{FolderID: &folderID} }

// Folder reports whether this scope selects a folder share.
func (s Scope) Folder() bool { return s.FolderID != nil }

func (s Scope) subject() string {
	if s.Folder() {
		return "folder_id"
	}
	return "video_id"
}

func (s Scope) value() string {
	if s.Folder() {
		return *s.FolderID
	}
	if s.VideoID == nil {
		return ""
	}
	return *s.VideoID
}

// settingFields is vidora.sharing.SETTINGS_FIELDS in Go form.
var settingFields = map[string]bool{
	"label": true, "password": true, "expires_at": true, "max_views": true,
	"allowed_emails": true, "watermark_enabled": true, "watermark_text": true,
	"subtitles_enabled": true, "allow_chapters": true,
}

// Create makes a new link and returns its owner payload plus the guest path.
func (s *Service) Create(ctx context.Context, scope Scope, owner string, payload map[string]any) (map[string]any, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	if !scope.Folder() {
		if err := s.assertShareableVideo(ctx, s.store.DB(), scope.value(), owner); err != nil {
			return nil, err
		}
	}
	now := s.now()
	settings, err := SettingsFromPayload(payload, now, nil)
	if err != nil {
		return nil, err
	}
	if err := ValidateAIPayload(payload); err != nil {
		return nil, err
	}
	ai := normaliseAI(payload)
	shareID := NewUUID()
	token := Token(secret(), shareID)

	err = s.transaction(ctx, func(tx *sql.Tx) error {
		sourceVersion := int64(0)
		if scope.Folder() {
			if err := ownedFolder(ctx, tx, scope.value(), owner); err != nil {
				return err
			}
		} else {
			current, found, err := queryOne(ctx, tx,
				"SELECT owner, media_key, current_source_version FROM videos WHERE id = ?", scope.value())
			if err != nil {
				return err
			}
			if !found || textOf(current["owner"]) != owner || textOf(current["media_key"]) == "" {
				return newError(StatusNotFound, "找不到可分享的影片檔案。")
			}
			sourceVersion = intOf(current["current_source_version"])
		}
		var videoID any
		if !scope.Folder() {
			videoID = scope.value()
		}
		var folderID any
		if scope.Folder() {
			folderID = scope.value()
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO video_shares(id, video_id, folder_id, owner, token_hash, source_version, label, password_hash, "+
				"expires_at, max_views, allowed_emails_json, watermark_enabled, watermark_text, subtitles_enabled, "+
				"allow_ai, ai_anonymous_limit, allow_chapters, created_at) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			shareID, videoID, folderID, owner, HashValue(token), sourceVersion,
			settings.Label, settings.PasswordHash, nullableInt(settings.ExpiresAt), nullableInt(settings.MaxViews),
			settings.AllowedEmailsJSON, boolInt(settings.WatermarkEnabled), settings.WatermarkText,
			boolInt(settings.SubtitlesEnabled), boolInt(ai.AllowAI), nullableInt(ai.AnonymousLimit),
			boolInt(settings.AllowChapters), now,
		); err != nil {
			return err
		}
		if scope.Folder() {
			if err := replaceSelection(ctx, tx, shareID, scope.value(), owner, payload["video_ids"]); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM share_content_changes WHERE share_id = ?", shareID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				"UPDATE video_shares SET content_added = 0, content_removed = 0, content_revision = 0, "+
					"content_changed_at = NULL WHERE id = ?", shareID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	items, err := s.List(ctx, scope, owner)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if textOf(item["id"]) == shareID {
			item["path"] = "/s/" + token + "/"
			return item, nil
		}
	}
	return nil, errLinkUnavailable
}

func (s *Service) assertShareableVideo(ctx context.Context, db querier, videoID, owner string) error {
	entry, found, err := queryOne(ctx, db, "SELECT owner, media_key FROM videos WHERE id = ?", videoID)
	if err != nil {
		return err
	}
	if !found || textOf(entry["owner"]) != owner || textOf(entry["media_key"]) == "" {
		return newError(StatusNotFound, "找不到可分享的影片檔案。")
	}
	return nil
}

// List returns the owner's links for one subject, newest first.
func (s *Service) List(ctx context.Context, scope Scope, owner string) ([]map[string]any, error) {
	now := s.now()
	ownerAllowed := false
	if Enabled() {
		allowed, err := s.ownerAllowed(ctx, s.store.DB(), owner)
		if err != nil {
			return nil, err
		}
		ownerAllowed = allowed
	}
	entries, err := queryRows(ctx, s.store.DB(),
		SelectShare+"WHERE s."+scope.subject()+" = ? AND s.owner = ? ORDER BY s.created_at DESC, s."+db.Ordinal(s.store.DB())+" DESC",
		scope.value(), owner)
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		share := scanShare(entry)
		item, err := s.payload(ctx, s.store.DB(), &share, now, ownerAllowed)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, nil
}

// AdminList mirrors sharing.admin_list_shares: the deployment admin role alone
// gates every owner's links, and the payload is the trimmed admin card.
func (s *Service) AdminList(ctx context.Context, actor, owner string) ([]map[string]any, error) {
	if access.Role(actor) != "admin" {
		return nil, newError(StatusForbidden, "只有完整管理員可以管理其他帳號的分享連結。")
	}
	entries, err := queryRows(ctx, s.store.DB(),
		SelectShare+"WHERE s.owner = ? ORDER BY s.created_at DESC", owner)
	if err != nil {
		return nil, err
	}
	now := s.now()
	result := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		share := scanShare(entry)
		result = append(result, map[string]any{
			"id":         share.ID,
			"label":      share.Label,
			"status":     Status(&share, now, true),
			"created_at": iso(&share.CreatedAt),
			"expires_at": iso(share.ExpiresAt),
			"revoked_at": iso(share.RevokedAt),
			"folder":     share.FolderID != nil,
		})
	}
	return result, nil
}

// Update edits a link in place without resetting its URL, statistics, or other
// revisions.
func (s *Service) Update(ctx context.Context, scope Scope, shareID, owner string, payload map[string]any) (map[string]any, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	if !settingsPayload(payload) {
		return nil, newError(StatusBadRequest, "請將分享設定、AI 設定及影片選取分開更新。")
	}
	expected, ok := integer(payload["expected_settings_revision"])
	if !ok || expected < 0 {
		return nil, newError(StatusBadRequest, "請提供正確的分享設定版本。")
	}
	now := s.now()
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		entry, found, err := queryOne(ctx, tx,
			"SELECT * FROM video_shares WHERE id = ? AND "+scope.subject()+" = ? AND owner = ?",
			shareID, scope.value(), owner)
		if err != nil {
			return err
		}
		if !found {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		current := scanShare(entry)
		if current.RevokedAt != nil {
			return newError(StatusGone, "這個分享連結已取消，無法再修改。")
		}
		if current.SettingsRevision != expected {
			return newError(StatusConflict, "分享設定已被其他視窗更新，請重新載入後再儲存。")
		}
		settings, err := SettingsFromPayload(payload, now, &current)
		if err != nil {
			return err
		}
		changed := changedFields(settings, entry)
		if len(changed) == 0 {
			return nil
		}
		assignments := make([]string, 0, 9)
		values := make([]any, 0, 10)
		assignments = append(assignments, "label = ?")
		values = append(values, settings.Label)
		assignments = append(assignments, "password_hash = ?")
		values = append(values, settings.PasswordHash)
		assignments = append(assignments, "expires_at = ?")
		values = append(values, nullableInt(settings.ExpiresAt))
		assignments = append(assignments, "max_views = ?")
		values = append(values, nullableInt(settings.MaxViews))
		assignments = append(assignments, "allowed_emails_json = ?")
		values = append(values, settings.AllowedEmailsJSON)
		assignments = append(assignments, "watermark_enabled = ?")
		values = append(values, boolInt(settings.WatermarkEnabled))
		assignments = append(assignments, "watermark_text = ?")
		values = append(values, settings.WatermarkText)
		assignments = append(assignments, "subtitles_enabled = ?")
		values = append(values, boolInt(settings.SubtitlesEnabled))
		assignments = append(assignments, "allow_chapters = ?")
		values = append(values, boolInt(settings.AllowChapters))
		values = append(values, shareID)
		if _, err := tx.ExecContext(ctx,
			"UPDATE video_shares SET "+strings.Join(assignments, ", ")+
				", settings_revision = settings_revision + 1 WHERE id = ?", values...); err != nil {
			return err
		}
		if changedOutsideLabelAndCapacity(changed) {
			if _, err := tx.ExecContext(ctx,
				"UPDATE share_views SET expires_at = CASE WHEN expires_at < ? THEN expires_at ELSE ? END WHERE share_id = ?", now, now, shareID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM share_challenges WHERE share_id = ?", shareID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.item(ctx, scope, owner, shareID)
}

// settingsPayload mirrors the Python guard: a settings request may not carry AI
// or selection fields, and must carry at least one settings field.
func settingsPayload(payload map[string]any) bool {
	found := false
	for key := range payload {
		if key == "expected_settings_revision" {
			continue
		}
		if !settingFields[key] {
			return false
		}
		found = true
	}
	return found
}

// CarriesSettings reports whether a payload asks for a settings update, which is
// Python's SETTINGS_FIELDS.intersection test plus expected_settings_revision.
// The HTTP layer uses it to choose between Update and UpdateAI.
func CarriesSettings(payload map[string]any) bool {
	for key := range payload {
		if key == "expected_settings_revision" || settingFields[key] {
			return true
		}
	}
	return false
}

// changedFields compares validated settings with the stored row. Byte equality
// is correct here because SettingsFromPayload reproduces the stored forms.
func changedFields(settings Settings, stored row) []string {
	changed := make([]string, 0, 9)
	if settings.Label != textOf(stored["label"]) {
		changed = append(changed, "label")
	}
	if settings.PasswordHash != textOf(stored["password_hash"]) {
		changed = append(changed, "password_hash")
	}
	if !sameInt(settings.ExpiresAt, stored["expires_at"]) {
		changed = append(changed, "expires_at")
	}
	if !sameInt(settings.MaxViews, stored["max_views"]) {
		changed = append(changed, "max_views")
	}
	if settings.AllowedEmailsJSON != textOf(stored["allowed_emails_json"]) {
		changed = append(changed, "allowed_emails_json")
	}
	if settings.WatermarkEnabled != boolOf(stored["watermark_enabled"]) {
		changed = append(changed, "watermark_enabled")
	}
	if settings.WatermarkText != textOf(stored["watermark_text"]) {
		changed = append(changed, "watermark_text")
	}
	if settings.SubtitlesEnabled != boolOf(stored["subtitles_enabled"]) {
		changed = append(changed, "subtitles_enabled")
	}
	if settings.AllowChapters != boolOf(stored["allow_chapters"]) {
		changed = append(changed, "allow_chapters")
	}
	return changed
}

func sameInt(value *int64, stored any) bool {
	if value == nil {
		return stored == nil
	}
	if stored == nil {
		return false
	}
	return *value == intOf(stored)
}

// changedOutsideLabelAndCapacity reports whether a change must invalidate open
// viewing grants. Renames, capacity changes, and normalising retired viewer
// capability settings do not change access conditions for existing grants.
func changedOutsideLabelAndCapacity(changed []string) bool {
	for _, field := range changed {
		switch field {
		case "label", "max_views", "watermark_enabled", "watermark_text", "subtitles_enabled", "allow_chapters":
			continue
		default:
			return true
		}
	}
	return false
}

// UpdateSelection replaces which folder videos a link exposes. expectedRevision
// is nil when the caller accepts whatever the current revision is.
func (s *Service) UpdateSelection(ctx context.Context, folderID, shareID, owner string,
	videoIDs any, expectedRevision any) (map[string]any, error) {
	if err := s.requireEnabled(); err != nil {
		return nil, err
	}
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		if err := ownedFolder(ctx, tx, folderID, owner); err != nil {
			return err
		}
		entry, found, err := queryOne(ctx, tx,
			"SELECT id, content_revision FROM video_shares WHERE id = ? AND folder_id = ? AND owner = ? "+
				"AND revoked_at IS NULL", shareID, folderID, owner)
		if err != nil {
			return err
		}
		if !found {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		revision := intOf(entry["content_revision"])
		if expectedRevision != nil {
			expected, ok := integer(expectedRevision)
			if !ok || expected != revision {
				return newError(StatusConflict, "分享內容已變更，請重新整理後再選取。")
			}
		}
		return replaceSelection(ctx, tx, shareID, folderID, owner, videoIDs)
	})
	if err != nil {
		return nil, err
	}
	return s.item(ctx, FolderScope(folderID), owner, shareID)
}

// Revoke marks a link cancelled. The link id and statistics stay readable.
func (s *Service) Revoke(ctx context.Context, scope Scope, shareID, owner string) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"UPDATE video_shares SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ? AND "+
				scope.subject()+" = ? AND owner = ?", s.now(), shareID, scope.value(), owner)
		if err != nil {
			return err
		}
		if affected, err := result.RowsAffected(); err != nil {
			return err
		} else if affected == 0 {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM share_challenges WHERE share_id = ?", shareID)
		return err
	})
}

// deleteStatements are the share-scoped rows Delete removes explicitly. The
// foreign keys cascade most of them anyway; the tables without a foreign key
// (and the management records the owner expects to vanish with the link) have
// to be swept by hand. Order matters: folder_share_videos writes a "removed"
// change row while the link still exists, so share_content_changes is swept
// after it. The question sweeps must precede the ai_activity sweep (they find
// rows through it and through ai_usage). The ai_usage rows themselves are the
// owner's billing record and survive, exactly like ai_cost_ledger (see
// TestPermanentDeleteRemovesEveryShareRecord); migration 52's trigger guard
// keeps a later usage.settle on a surviving row from resurrecting the deleted
// activity mirror (review 中風險 #4).
var deleteKeys = map[string]string{
	"shared_video_history":    "viewer_email, share_id, video_id",
	"share_ai_requests":       "share_id, request_hash",
	"share_chat_messages":     "id",
	"video_watch_events":      "id",
	"video_watch_activity":    "id",
	"ai_activity_questions":   "activity_id",
	"ai_activity":             "id",
	"folder_share_videos":     "share_id, video_id",
	"share_change_deliveries": "change_id, recipient",
	"share_content_changes":   "id",
	"share_challenges":        "id_hash",
	"share_daily_views":       "share_id, day",
	"share_views":             "session_hash",
}

var deleteStatements = []string{
	"DELETE FROM shared_video_history WHERE share_id = ?",
	"DELETE FROM share_ai_requests WHERE share_id = ?",
	"DELETE FROM share_chat_messages WHERE share_id = ?",
	"DELETE FROM video_watch_events WHERE activity_id IN (SELECT id FROM video_watch_activity WHERE share_id = ?)",
	"DELETE FROM video_watch_activity WHERE share_id = ?",
	"DELETE FROM ai_activity_questions WHERE activity_id IN (SELECT id FROM ai_activity WHERE share_id = ?)",
	"DELETE FROM ai_activity_questions WHERE activity_id IN (SELECT id FROM ai_usage WHERE activity_share_id = ?)",
	"DELETE FROM ai_activity WHERE share_id = ?",
	"DELETE FROM folder_share_videos WHERE share_id = ?",
	"DELETE FROM share_change_deliveries WHERE change_id IN (SELECT id FROM share_content_changes WHERE share_id = ?)",
	"DELETE FROM share_content_changes WHERE share_id = ?",
	"DELETE FROM share_challenges WHERE share_id = ?",
	"DELETE FROM share_daily_views WHERE share_id = ?",
	"DELETE FROM share_views WHERE share_id = ?",
}

// Delete permanently removes the link and every record that belongs to it:
// grants, view statistics and the share-scoped watch/ask history. Unlike Revoke
// nothing readable is kept, so the operation cannot be undone. The usage and
// cost accounting rows (ai_usage, ai_cost_ledger, ai_cost_monthly) survive as
// the owner's billing record — the same policy as the cost ledger — while their
// viewer-facing activity history does not.
func (s *Service) Delete(ctx context.Context, scope Scope, shareID, owner string) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		_, found, err := queryOne(ctx, tx,
			"SELECT id FROM video_shares WHERE id = ? AND "+scope.subject()+" = ? AND owner = ?",
			shareID, scope.value(), owner)
		if err != nil {
			return err
		}
		if !found {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		// 每段以 2000 列為一批（P1 技術債）：單一巨量 DELETE 會長時間佔住
		// 唯一連線；分批仍留在同一交易內，保留原子性與 deleteStatements
		// 註明的 trigger 順序契約。
		for _, statement := range deleteStatements {
			table, condition, ok := strings.Cut(strings.TrimPrefix(statement, "DELETE FROM "), " WHERE ")
			if !ok {
				if _, err := tx.ExecContext(ctx, statement, shareID); err != nil {
					return err
				}
				continue
			}
			for {
				outcome, err := tx.ExecContext(ctx,
					db.DeleteBatchSQL(table, deleteKeys[table], condition, "2000"),
					shareID)
				if err != nil {
					return err
				}
				affected, err := outcome.RowsAffected()
				if err != nil {
					return err
				}
				if affected < 2000 {
					break
				}
			}
		}
		result, err := tx.ExecContext(ctx,
			"DELETE FROM video_shares WHERE id = ? AND "+scope.subject()+" = ? AND owner = ?",
			shareID, scope.value(), owner)
		if err != nil {
			return err
		}
		if affected, err := result.RowsAffected(); err != nil {
			return err
		} else if affected == 0 {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		return nil
	})
}

// AdminRevoke is vidora.sharing.admin_revoke_share: a full administrator
// cancels someone else's link, which has to leave a trail in admin_audit.
//
// The role is re-read from the environment rather than trusted from the
// caller: authorisation is a property of the request, not of the argument.
func (s *Service) AdminRevoke(ctx context.Context, actor, owner, shareID string) (map[string]any, error) {
	if access.Role(actor) != "admin" {
		return nil, newError(StatusForbidden, "只有完整管理員可以撤銷其他帳號的分享連結。")
	}
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		entry, found, err := queryOne(ctx, tx,
			"SELECT id, owner FROM video_shares WHERE id = ? AND owner = ?", shareID, owner)
		if err != nil {
			return err
		}
		if !found {
			return newError(StatusNotFound, "找不到這個分享連結。")
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE video_shares SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?",
			s.now(), shareID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM share_challenges WHERE share_id = ?", shareID); err != nil {
			return err
		}
		return account.Audit(ctx, tx, actor, "share.revoke_admin", shareID, "owner="+textOf(entry["owner"]))
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"revoked": true}, nil
}

// item re-reads one link for update responses.
func (s *Service) item(ctx context.Context, scope Scope, owner, shareID string) (map[string]any, error) {
	items, err := s.List(ctx, scope, owner)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if textOf(item["id"]) == shareID {
			return item, nil
		}
	}
	return nil, errLinkUnavailable
}

// transaction runs fn in one write transaction. The pool holds a single
// connection, so this is BEGIN IMMEDIATE semantics: no concurrent writer can
// interleave, which is what the max_views hand-out check depends on.
func (s *Service) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ownedFolder is vidora.sharing._owned_folder.
func ownedFolder(ctx context.Context, db querier, folderID, owner string) error {
	entry, found, err := queryOne(ctx, db,
		"SELECT id FROM folders WHERE id = ? AND owner = ? AND archived = 0", folderID, owner)
	if err != nil {
		return err
	}
	if !found || entry["id"] == nil {
		return newError(StatusNotFound, "找不到使用中的資料夾。")
	}
	return nil
}

// replaceSelection validates and applies a folder selection diff.
func replaceSelection(ctx context.Context, tx *sql.Tx, shareID, folderID, owner string, videoIDs any) error {
	selected, err := selectionIDs(videoIDs)
	if err != nil {
		return err
	}
	rows := make([]row, 0, len(selected))
	for _, videoID := range selected {
		entry, found, err := queryOne(ctx, tx,
			"SELECT id, current_source_version, title, translated_title FROM videos WHERE id = ? AND folder_id = ? "+
				"AND owner = ? AND media_key IS NOT NULL AND media_key != ''", videoID, folderID, owner)
		if err != nil {
			return err
		}
		if !found {
			return newError(StatusBadRequest, "只能選取此資料夾內自己擁有且可播放的影片。")
		}
		rows = append(rows, entry)
	}
	previousEntries, err := queryRowsIn(ctx, tx,
		"SELECT video_id FROM folder_share_videos WHERE share_id = ?", shareID)
	if err != nil {
		return err
	}
	previous := map[string]bool{}
	for _, entry := range previousEntries {
		previous[textOf(entry["video_id"])] = true
	}
	selectedSet := map[string]bool{}
	for _, videoID := range selected {
		selectedSet[videoID] = true
	}
	for videoID := range previous {
		if selectedSet[videoID] {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM folder_share_videos WHERE share_id = ? AND video_id = ?", shareID, videoID); err != nil {
			return err
		}
	}
	for _, entry := range rows {
		videoID := textOf(entry["id"])
		if previous[videoID] {
			continue
		}
		title := textOf(entry["translated_title"])
		if title == "" {
			title = textOf(entry["title"])
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO folder_share_videos(share_id, video_id, source_version, shared_title) VALUES (?, ?, ?, ?)",
			shareID, videoID, intOf(entry["current_source_version"]), title); err != nil {
			return err
		}
	}
	return nil
}

// selectionIDs enforces "unique list of at most 1000 ids".
func selectionIDs(value any) ([]string, error) {
	invalid := newError(StatusBadRequest, "請提供不重複的影片清單（最多 1000 部）。")
	var raw []any
	switch typed := value.(type) {
	case nil:
		raw = nil
	case []any:
		raw = typed
	case []string:
		raw = make([]any, len(typed))
		for index, item := range typed {
			raw[index] = item
		}
	default:
		return nil, invalid
	}
	if len(raw) > 1000 {
		return nil, invalid
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(raw))
	for _, item := range raw {
		typed, ok := item.(string)
		if !ok || seen[typed] {
			return nil, invalid
		}
		seen[typed] = true
		result = append(result, typed)
	}
	return result, nil
}

// jsonObject decodes a request body the way the handlers do: numbers stay
// json.Number so an integer check cannot be fooled by 5.0.
func jsonObject(body []byte) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	value := map[string]any{}
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}
