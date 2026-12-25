package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"strings"

	"github.com/es94111/vidora/internal/db"
)

// Folder and video writes, mirrored from vidora/store.py.
//
// Every write runs in one transaction because the Python contract couples the
// row change to its folder bookkeeping: a created video and the folder's
// updated_at must not be able to disagree.

// MaxFolderNameLength is the length the interface accepts for a folder name.
const MaxFolderNameLength = 120

// cleanLine collapses whitespace and truncates a single-line field.
func cleanLine(value any, limit int) string {
	text := strings.Join(strings.Fields(textOf(value)), " ")
	if limit > 0 {
		if runes := []rune(text); len(runes) > limit {
			text = string(runes[:limit])
		}
	}
	return text
}

// touchFolder stamps a folder and bumps its version.
//
// “library_revision“ is deliberately untouched: it is maintained by the
// database triggers added in migration 32 so a cascade or an unrelated writer
// cannot bypass the ordering contract.
func (s *Store) touchFolder(tx *sql.Tx, folderID *string) error {
	if folderID == nil || *folderID == "" {
		return nil
	}
	_, err := tx.Exec(
		"UPDATE folders SET updated_at = ?, revision = revision + 1 WHERE id = ?",
		s.timestamp(), *folderID)
	return err
}

// nextFolderPosition appends to the end of a folder's manual order.
func nextFolderPosition(tx *sql.Tx, folderID string) (int, error) {
	var position int
	err := tx.QueryRow(
		"SELECT COALESCE(MAX(folder_position), -1) + 1 FROM videos WHERE folder_id = ?",
		folderID).Scan(&position)
	return position, err
}

// requireActiveFolder insists on an unarchived folder the owner controls.
func requireActiveFolder(tx *sql.Tx, folderID, owner string) error {
	var found int
	err := tx.QueryRow(
		"SELECT 1 FROM folders WHERE id = ? AND archived = 0 AND owner = ?",
		folderID, owner).Scan(&found)
	if err == sql.ErrNoRows {
		return validationf("找不到使用中的資料夾。")
	}
	return err
}

// CreateFolder adds a folder owned by the caller.
func (s *Store) CreateFolder(ctx context.Context, name string, owner string) (map[string]any, error) {
	cleaned := cleanLine(name, MaxFolderNameLength)
	if cleaned == "" {
		return nil, validationf("請輸入資料夾名稱。")
	}
	folderID := newUUID()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var found int
		err := tx.QueryRow(
			"SELECT 1 FROM folders WHERE lower(name) = "+db.LowerASCII(s.db, "?")+" AND owner = ?",
			cleaned, owner).Scan(&found)
		if err == nil {
			return validationf("已有同名資料夾。")
		}
		if err != sql.ErrNoRows {
			return err
		}
		now := s.timestamp()
		_, err = tx.Exec(
			"INSERT INTO folders(id, name, created_at, owner, updated_at) VALUES (?, ?, ?, ?, ?)",
			folderID, cleaned, now, owner, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetFolder(ctx, folderID, nil)
}

// UpdateFolder renames or archives a folder.
func (s *Store) UpdateFolder(ctx context.Context, folderID string, values map[string]any, owner *string) (map[string]any, error) {
	updates := map[string]any{}
	if raw, present := values["name"]; present {
		name := cleanLine(raw, MaxFolderNameLength)
		if name == "" {
			return nil, validationf("資料夾名稱不能空白。")
		}
		updates["name"] = name
	}
	if raw, present := values["archived"]; present {
		flag, ok := asBool(raw)
		if !ok {
			return nil, validationf("archived 必須是布林值。")
		}
		updates["archived"] = boolInt(flag)
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var currentOwner string
		err := tx.QueryRow(
			"SELECT owner FROM folders WHERE id = ?"+ownerClause(owner),
			append([]any{folderID}, ownerArgs(owner)...)...).Scan(&currentOwner)
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if len(updates) == 0 {
			return nil
		}
		if name, present := updates["name"]; present {
			var found int
			err := tx.QueryRow(
				"SELECT 1 FROM folders WHERE lower(name) = "+db.LowerASCII(s.db, "?")+" AND id != ? AND owner = ?",
				name, folderID, currentOwner).Scan(&found)
			if err == nil {
				return validationf("已有同名資料夾。")
			}
			if err != sql.ErrNoRows {
				return err
			}
		}
		columns := ""
		args := make([]any, 0, len(updates)+2)
		for _, key := range []string{"name", "archived"} {
			value, present := updates[key]
			if !present {
				continue
			}
			if columns != "" {
				columns += ", "
			}
			columns += key + " = ?"
			args = append(args, value)
		}
		args = append(args, s.timestamp(), folderID)
		_, err = tx.Exec("UPDATE folders SET "+columns+", updated_at = ? WHERE id = ?", args...)
		return err
	})
	if err == ErrNotFound {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetFolder(ctx, folderID, nil)
}

// DeleteFolder permanently removes an archived folder and everything in it.
//
// It returns the media keys the caller must delete from storage, because the
// database cannot remove the objects themselves.
func (s *Store) DeleteFolder(ctx context.Context, folderID string, owner *string, expectedRevision *int64) (map[string]any, error) {
	var result map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var name string
		var archived int
		var revision int64
		err := tx.QueryRow(
			"SELECT name, archived, library_revision FROM folders WHERE id = ?"+ownerClause(owner),
			append([]any{folderID}, ownerArgs(owner)...)...).Scan(&name, &archived, &revision)
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if expectedRevision != nil && revision != *expectedRevision {
			return &ConflictError{Reason: "資料夾內容已變更，請重新整理影片庫後再確認刪除。"}
		}
		if archived == 0 {
			return validationf("請先封存資料夾，再永久刪除。")
		}
		// 全部以 folder_id 子查詢取代逐影片佔位符（P1 技術債）：大量影片時
		// IN 清單會逼近 SQLite 變數上限；影片刪除以 500/批分段，cascade 扇出
		// 每段有界，不再單一巨量陳述長時間佔住唯一連線。
		var busy bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM processing_jobs j JOIN videos v ON j.video_id=v.id WHERE v.folder_id=? AND j.status IN ('queued','running'))", folderID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return &ConflictError{Reason: "資料夾內有影片正在背景處理，請等待完成或取消後再刪除。"}
		}
		var videoCount int
		if err := tx.QueryRow(
			"SELECT COUNT(*) FROM videos WHERE folder_id = ?", folderID).Scan(&videoCount); err != nil {
			return err
		}
		counts := map[string]any{"video_count": videoCount}
		for _, pair := range [][2]string{
			{"segment_count", "transcript_segments"},
			{"version_count", "transcript_versions"},
			{"reading_asset_count", "reading_assets"},
			{"reading_asset_version_count", "reading_asset_versions"},
			{"job_count", "processing_jobs"},
		} {
			var total int
			if err := tx.QueryRow(
				"SELECT COUNT(*) FROM "+pair[1]+" WHERE video_id IN (SELECT id FROM videos WHERE folder_id = ?)",
				folderID).Scan(&total); err != nil {
				return err
			}
			counts[pair[0]] = total
		}
		mediaKeys := []any{}
		rows, err := tx.Query(
			"SELECT storage_key FROM media_assets WHERE video_id IN (SELECT id FROM videos WHERE folder_id = ?) "+
				"UNION SELECT media_key FROM videos WHERE folder_id = ?",
			folderID, folderID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var key sql.NullString
			if err := rows.Scan(&key); err != nil {
				rows.Close()
				return err
			}
			if key.Valid && key.String != "" {
				mediaKeys = append(mediaKeys, key.String)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if err := s.purgeVideoOrphansTx(tx,
			"video_id IN (SELECT id FROM videos WHERE folder_id = ?)", []any{folderID}); err != nil {
			return err
		}
		storageKeys := make([]string, 0, len(mediaKeys))
		for _, key := range mediaKeys {
			if text, ok := key.(string); ok {
				storageKeys = append(storageKeys, text)
			}
		}
		if err := s.enqueuePendingDeletionsTx(tx, PendingDeletionStorage, storageKeys); err != nil {
			return err
		}
		for {
			outcome, err := tx.Exec(
				db.DeleteBatchSQL("videos", "id", "folder_id = ?", "500"),
				folderID)
			if err != nil {
				return err
			}
			affected, err := outcome.RowsAffected()
			if err != nil {
				return err
			}
			if affected < 500 {
				break
			}
		}
		if _, err := tx.Exec("DELETE FROM folders WHERE id = ?", folderID); err != nil {
			return err
		}
		result = map[string]any{
			"folder_id":  folderID,
			"name":       name,
			"media_keys": mediaKeys,
		}
		for key, value := range counts {
			result[key] = value
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// CreateVideo adds a video to a folder the owner controls.
//
// A missing folder means "the first active one", matching the interface where a
// new import lands in the leftmost folder rather than nowhere.
func (s *Store) CreateVideo(ctx context.Context, title string, folderID *string, sourceURL *string, owner string, translatedTitle string) (map[string]any, error) {
	cleanedTitle := cleanLine(title, 160)
	if cleanedTitle == "" {
		return nil, validationf("請輸入影片名稱。")
	}
	cleanedTranslated := cleanLine(translatedTitle, 160)
	videoID := newUUID()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var target string
		if folderID == nil || *folderID == "" {
			err := tx.QueryRow(
				"SELECT id FROM folders WHERE archived = 0 AND owner = ? ORDER BY created_at LIMIT 1",
				owner).Scan(&target)
			if err == sql.ErrNoRows {
				target = newUUID()
				now := s.timestamp()
				if _, err := tx.Exec(
					"INSERT INTO folders(id, name, created_at, owner, updated_at) VALUES (?, ?, ?, ?, ?)",
					target, "未分類", now, owner, now); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		} else {
			target = *folderID
			if err := requireActiveFolder(tx, target, owner); err != nil {
				return err
			}
		}
		position, err := nextFolderPosition(tx, target)
		if err != nil {
			return err
		}
		// New videos start from the owner's remembered caption parameters so
		// a fresh upload does not need the same style adjustments again.
		defaults := DefaultSettings()
		remembered, err := captionDefaultsForTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		for key, value := range remembered {
			defaults[key] = value
		}
		for key, value := range CleanCaptionStyle(defaults) {
			defaults[key] = value
		}
		settings, err := json.Marshal(defaults)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(
			"INSERT INTO videos(id, title, translated_title, settings_json, created_at, "+
				"folder_id, source_url, owner, folder_position) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			videoID, cleanedTitle, cleanedTranslated, string(settings), s.timestamp(),
			target, nullableString(sourceURL), owner, position); err != nil {
			return err
		}
		folder := target
		return s.touchFolder(tx, &folder)
	})
	if err != nil {
		return nil, err
	}
	return s.GetVideo(ctx, videoID, nil)
}

// UpdateVideo applies the editable video fields.
func (s *Store) UpdateVideo(ctx context.Context, videoID string, values map[string]any, owner *string) (map[string]any, error) {
	allowed := map[string]string{
		"title": "title", "translated_title": "translated_title", "filename": "filename",
		"media_size_bytes": "media_size_bytes", "media_key": "media_key",
		"media_type": "media_type", "duration_ms": "duration_ms", "folder_id": "folder_id",
		"favorite": "favorite", "last_played_ms": "last_played_ms", "source_url": "source_url",
	}
	updates := map[string]any{}
	for key, column := range allowed {
		if raw, present := values[key]; present {
			updates[column] = raw
		}
	}
	if raw, present := values["tags"]; present {
		tags, ok := raw.([]any)
		if !ok {
			return nil, validationf("標籤必須是清單。")
		}
		names := make([]string, 0, len(tags))
		for _, tag := range tags {
			names = append(names, textOf(tag))
		}
		cleaned, err := FilterTags(names)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(cleaned)
		if err != nil {
			return nil, err
		}
		updates["tags_json"] = string(encoded)
	}
	if raw, present := updates["title"]; present {
		title := cleanLine(raw, 160)
		if title == "" {
			return nil, validationf("影片名稱不能空白。")
		}
		updates["title"] = title
	}
	if raw, present := updates["translated_title"]; present {
		updates["translated_title"] = cleanLine(raw, 160)
	}
	for _, key := range []string{"duration_ms", "media_size_bytes", "last_played_ms"} {
		if raw, present := updates[key]; present {
			number := toInt(raw)
			if number < 0 {
				number = 0
			}
			updates[key] = number
		}
	}
	if _, present := updates["last_played_ms"]; present {
		// The position alone cannot say which recording was watched last.
		updates["last_played_at"] = s.timestamp()
	}
	if raw, present := updates["favorite"]; present {
		flag, ok := asBool(raw)
		if !ok {
			return nil, validationf("favorite 必須是布林值。")
		}
		updates["favorite"] = boolInt(flag)
	}
	expectedMediaKey, guardedProgress := values["playback_media_key"].(string)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var currentOwner, currentTitle string
		var currentFolder, currentMediaKey sql.NullString
		err := tx.QueryRow(
			"SELECT owner, folder_id, title, media_key FROM videos WHERE id = ?"+ownerClause(owner),
			append([]any{videoID}, ownerArgs(owner)...)...).Scan(
			&currentOwner, &currentFolder, &currentTitle, &currentMediaKey)
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if guardedProgress && (!currentMediaKey.Valid || currentMediaKey.String != expectedMediaKey) {
			return &ConflictError{Reason: "影片檔案已變更，請重新開啟影片。"}
		}
		if title, present := updates["title"]; present {
			if _, explicit := values["translated_title"]; !explicit {
				if title == currentTitle {
					delete(updates, "title")
				} else {
					// A translation of the previous title must never outlive it.
					updates["translated_title"] = ""
				}
			}
		}
		if raw, present := updates["folder_id"]; present {
			target := textOf(raw)
			if err := requireActiveFolder(tx, target, currentOwner); err != nil {
				return err
			}
			if !currentFolder.Valid || target != currentFolder.String {
				position, err := nextFolderPosition(tx, target)
				if err != nil {
					return err
				}
				updates["folder_position"] = position
			}
		}
		if settings, ok := values["settings"].(map[string]any); ok {
			if err := s.updateSettingsTx(ctx, tx, videoID, settings, currentOwner); err != nil {
				return err
			}
		}
		if len(updates) == 0 {
			return nil
		}
		// Fixed column order keeps the statement stable between runs.
		columns := []string{"title", "translated_title", "filename", "media_size_bytes",
			"media_key", "media_type", "duration_ms", "folder_id", "favorite",
			"last_played_ms", "last_played_at", "source_url", "tags_json", "folder_position"}
		assignments := make([]string, 0, len(updates))
		args := make([]any, 0, len(updates)+1)
		for _, column := range columns {
			value, present := updates[column]
			if !present {
				continue
			}
			assignments = append(assignments, column+" = ?")
			args = append(args, value)
		}
		args = append(args, videoID)
		if _, err := tx.Exec(
			"UPDATE videos SET "+strings.Join(assignments, ", ")+" WHERE id = ?", args...); err != nil {
			return err
		}
		if guardedProgress {
			return nil
		}
		if raw, present := updates["folder_id"]; present {
			newFolder := textOf(raw)
			if err := s.touchFolder(tx, &newFolder); err != nil {
				return err
			}
			if !currentFolder.Valid || newFolder != currentFolder.String {
				oldFolder := currentFolder.String
				if err := s.touchFolder(tx, &oldFolder); err != nil {
					return err
				}
			}
			return nil
		}
		if currentFolder.Valid {
			folder := currentFolder.String
			return s.touchFolder(tx, &folder)
		}
		return nil
	})
	if err == ErrNotFound {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetVideo(ctx, videoID, owner)
}

// UpdateSettings merges a settings patch into the video's saved settings.
//
// The merge happens in Go rather than SQL because the contract is about field
// validation, not about the column: every style field is re-validated by the
// shared schema so the stored value is exactly what the player and the export
// receive.
func (s *Store) UpdateSettings(ctx context.Context, videoID string, settings map[string]any, owner *string) (map[string]any, error) {
	return s.UpdateVideo(ctx, videoID, map[string]any{"settings": settings}, owner)
}

// Commit caption defaults and video metadata together, after field validation.
func (s *Store) updateSettingsTx(ctx context.Context, tx *sql.Tx, videoID string, settings map[string]any, ownerKey string) error {
	var raw sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT settings_json FROM videos WHERE id = ?", videoID).Scan(&raw); err != nil {
		return err
	}
	merged := DefaultSettings()
	if saved, ok := jsonLoads(raw.String, map[string]any{}).(map[string]any); ok {
		for key, value := range saved {
			merged[key] = value
		}
	}
	for key, value := range settings {
		merged[key] = value
	}
	if _, explicit := settings["caption_language_override"]; !explicit {
		if raw, present := settings["caption_mode"]; present {
			mode := textOf(raw)
			if mode == "original" || mode == "translated" || mode == "bilingual" {
				merged["caption_language_override"] = mode
			} else {
				merged["caption_language_override"] = nil
			}
		}
	}
	for key, value := range CleanCaptionStyle(merged) {
		merged[key] = value
	}
	if !oneOfString(merged["caption_mode"], "auto", "none", "original", "translated", "bilingual") {
		merged["caption_mode"] = "bilingual"
	}
	if !oneOfStringOrNil(merged["caption_language_override"], "original", "translated", "bilingual") {
		merged["caption_language_override"] = nil
	}
	if !oneOfString(merged["caption_format"], "ass", "vtt") {
		merged["caption_format"] = "vtt"
	}
	merged["glossary"] = cleanGlossary(merged["glossary"])
	// Build shared memory from its current value and only the caption fields
	// explicitly patched; an older video's saved settings may be stale.
	captionPatch := captionDefaultsPatch(settings)
	encoded, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE videos SET settings_json = ? WHERE id = ?", string(encoded), videoID); err != nil {
		return err
	}
	if len(captionPatch) == 0 || ownerKey == "" {
		return nil
	}
	defaults, err := captionDefaultsForTx(ctx, tx, ownerKey)
	if err != nil {
		return err
	}
	payload := mergeCaptionDefaults(defaults, captionPatch)
	if equalCaptionDefaults(captionDefaultsPayload(defaults), payload) {
		return nil
	}
	return rememberCaptionDefaultsTx(ctx, tx, ownerKey, payload, s.timestamp())
}

// cleanGlossary keeps the usable term pairs and drops everything else.
func cleanGlossary(value any) []any {
	items, ok := value.([]any)
	if !ok {
		return []any{}
	}
	glossary := make([]any, 0, len(items))
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		source := truncateRunes(textOf(entry["source"]), 100)
		if strings.TrimSpace(source) == "" {
			continue
		}
		glossary = append(glossary, map[string]any{
			"source": source,
			"target": truncateRunes(textOf(entry["target"]), 100),
		})
		if len(glossary) >= 100 {
			break
		}
	}
	return glossary
}

// DeleteVideo removes a video and reports every stored media key and Google
// Drive backup file id the caller should delete right away, including
// retired sources that were replaced earlier. Both sets are also recorded
// in the pending-deletion outbox inside the same transaction (write-ahead),
// so an object the caller fails to delete — or never gets to because the
// process dies — is retried by the background sweep instead of orphaned.
// Rows that reference the video without a foreign key (share watch
// history and problem reports) are deleted here too.
func (s *Store) DeleteVideo(ctx context.Context, videoID string, owner *string) ([]string, error) {
	keys := []string{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var mediaKey sql.NullString
		var folderID sql.NullString
		err := tx.QueryRow(
			"SELECT media_key, folder_id FROM videos WHERE id = ?"+ownerClause(owner),
			append([]any{videoID}, ownerArgs(owner)...)...).Scan(&mediaKey, &folderID)
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var busy bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM processing_jobs WHERE video_id=? AND status IN ('queued','running'))", videoID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return &ConflictError{Reason: "影片正在背景處理，完成前不能刪除。"}
		}
		rows, err := tx.Query(
			"SELECT storage_key FROM media_assets WHERE video_id = ? UNION SELECT ?",
			videoID, nullableString(pointerOf(mediaKey)))
		if err != nil {
			return err
		}
		for rows.Next() {
			var key sql.NullString
			if err := rows.Scan(&key); err != nil {
				rows.Close()
				return err
			}
			if key.Valid && key.String != "" {
				keys = append(keys, key.String)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if err := s.purgeVideoOrphansTx(tx, "video_id = ?", []any{videoID}); err != nil {
			return err
		}
		if err := s.enqueuePendingDeletionsTx(tx, PendingDeletionStorage, keys); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM videos WHERE id = ?", videoID); err != nil {
			return err
		}
		if folderID.Valid && folderID.String != "" {
			folder := folderID.String
			return s.touchFolder(tx, &folder)
		}
		return nil
	})
	if err == ErrNotFound {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return keys, nil
}

// ownerClause is the SQL fragment that limits a query to one owner.
func ownerClause(owner *string) string {
	if owner == nil {
		return ""
	}
	return " AND owner = ?"
}

// ownerArgs supplies the matching argument for ownerClause.
func ownerArgs(owner *string) []any {
	if owner == nil {
		return nil
	}
	return []any{*owner}
}

// asBool accepts the booleans and the 0/1 integers a JSON client sends.
func asBool(value any) (bool, bool) {
	switch typed := value.(type) {
	case bool:
		return typed, true
	case int:
		if typed == 0 || typed == 1 {
			return typed == 1, true
		}
	case int64:
		if typed == 0 || typed == 1 {
			return typed == 1, true
		}
	case float64:
		if typed == 0 || typed == 1 {
			return typed == 1, true
		}
	}
	return false, false
}

func nullableString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func pointerOf(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	copy := value.String
	return &copy
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return text
}

func oneOfString(value any, choices ...string) bool {
	text := textOf(value)
	for _, choice := range choices {
		if text == choice {
			return true
		}
	}
	return false
}

func oneOfStringOrNil(value any, choices ...string) bool {
	if value == nil {
		return true
	}
	return oneOfString(value, choices...)
}
