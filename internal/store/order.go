package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// Library ordering, mirrored from vidora/store.py.
//
// Ordering is the one part of the library where a lost update is visible: two
// editors dragging at once would otherwise silently overwrite each other. The
// contract is therefore an explicit revision, checked before anything is
// written, plus an undo record so a move can be taken back for 24 hours.

// MaxFolderVideos is the largest batch a move or reorder accepts.
const MaxFolderVideos = 1000

// UndoTTL is how long a move can be undone.
const UndoTTL = 24 * time.Hour

// folderVideoIDs validates a batch of video ids.
func folderVideoIDs(videoIDs []string, allowEmpty bool) error {
	if len(videoIDs) > MaxFolderVideos || (!allowEmpty && len(videoIDs) == 0) {
		return validationf("影片清單必須包含不重複的影片 ID，且最多 1000 部。")
	}
	seen := map[string]bool{}
	for _, videoID := range videoIDs {
		if strings.TrimSpace(videoID) == "" {
			return validationf("影片清單必須包含不重複的影片 ID，且最多 1000 部。")
		}
		if seen[videoID] {
			return validationf("影片清單必須包含不重複的影片 ID，且最多 1000 部。")
		}
		seen[videoID] = true
	}
	return nil
}

// folderOrderRow is the (id, owner) pair the reorder check compares.
type folderOrderRow struct {
	ID    string
	Owner string
}

// FolderOrderSnapshot returns the folder's current order and the revision a
// client must echo back when it saves a new order.
func (s *Store) FolderOrderSnapshot(ctx context.Context, folderID, owner string) (map[string]any, error) {
	var revision int64
	err := s.db.QueryRowContext(ctx,
		"SELECT library_revision FROM folders WHERE id = ? AND owner = ?", folderID, owner).Scan(&revision)
	if err == sql.ErrNoRows {
		return nil, validationf("找不到資料夾。")
	}
	if err != nil {
		return nil, err
	}
	statement := "SELECT v.*, f.name AS folder_name, f.archived AS folder_archived, " +
		"(SELECT COUNT(*) FROM transcript_segments s WHERE s.video_id = v.id) AS segment_count " +
		"FROM videos v JOIN folders f ON f.id = v.folder_id " +
		"WHERE v.folder_id = ? AND v.owner = ? " +
		"ORDER BY v.folder_position, v.created_at ASC, v.id ASC"
	defaults, err := s.captionDefaultsForOwner(ctx, owner)
	if err != nil {
		return nil, err
	}
	videos := make([]any, 0, 16)
	err = s.query(ctx, statement, []any{folderID, owner}, func(rows *sql.Rows) error {
		row, err := rowMap(rows)
		if err != nil {
			return err
		}
		video, err := decodeVideo(row)
		if err != nil {
			return err
		}
		applyCaptionDefaults(video, defaults)
		videos = append(videos, video)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"revision": revision, "videos": videos}, nil
}

// ReorderFolderVideos replaces the folder's whole order in one transaction.
//
// The complete list is required on purpose: a partial list would leave the
// untouched videos at positions that now mean something else.
func (s *Store) ReorderFolderVideos(ctx context.Context, folderID string, videoIDs []string, owner string, expectedRevision int64) ([]map[string]any, error) {
	if err := folderVideoIDs(videoIDs, true); err != nil {
		return nil, err
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var revision int64
		var archived int
		err := tx.QueryRow(
			"SELECT library_revision, archived FROM folders WHERE id = ? AND owner = ?",
			folderID, owner).Scan(&revision, &archived)
		if err == sql.ErrNoRows {
			return validationf("找不到使用中的資料夾。")
		}
		if err != nil {
			return err
		}
		if revision != expectedRevision {
			return &ConflictError{Reason: "排序版本衝突：資料夾已變更，請載入最新狀態後再調整。"}
		}
		if archived != 0 {
			return validationf("找不到使用中的資料夾。")
		}
		current := make([]folderOrderRow, 0, 16)
		rows, err := tx.Query("SELECT id, owner FROM videos WHERE folder_id = ? LIMIT 10001", folderID)
		if err != nil {
			return err
		}
		for rows.Next() {
			if len(current) >= 10000 {
				rows.Close()
				return validationf("資料夾影片數過多，無法一次重新排序。")
			}
			var row folderOrderRow
			if err := rows.Scan(&row.ID, &row.Owner); err != nil {
				rows.Close()
				return err
			}
			current = append(current, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(current) != len(videoIDs) {
			return validationf("請提供資料夾內全部影片，且不能包含其他資料夾的影片。")
		}
		present := map[string]bool{}
		for _, row := range current {
			if row.Owner != owner {
				return validationf("請提供資料夾內全部影片，且不能包含其他資料夾的影片。")
			}
			present[row.ID] = true
		}
		for _, videoID := range videoIDs {
			if !present[videoID] {
				return validationf("請提供資料夾內全部影片，且不能包含其他資料夾的影片。")
			}
		}
		for position, videoID := range videoIDs {
			if _, err := tx.Exec(
				"UPDATE videos SET folder_position = ? WHERE id = ? AND owner = ?",
				position, videoID, owner); err != nil {
				return err
			}
		}
		folder := folderID
		return s.touchFolder(tx, &folder)
	})
	if err != nil {
		return nil, err
	}
	return s.ListVideos(ctx, LibraryQuery{FolderID: &folderID, Owner: &owner})
}

// MoveVideos moves a batch into a folder and records how to undo it.
func (s *Store) MoveVideos(ctx context.Context, videoIDs []string, folderID, owner string, includeUndo bool) (map[string]any, error) {
	if err := folderVideoIDs(videoIDs, false); err != nil {
		return nil, err
	}
	var undo map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := requireActiveFolder(tx, folderID, owner); err != nil {
			return err
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(videoIDs)), ", ")
		args := make([]any, 0, len(videoIDs))
		for _, videoID := range videoIDs {
			args = append(args, videoID)
		}
		type moveRow struct {
			ID       string
			Owner    string
			FolderID sql.NullString
			Position int64
		}
		rows, err := tx.Query(
			"SELECT id, owner, folder_id, folder_position FROM videos WHERE id IN ("+placeholders+")",
			args...)
		if err != nil {
			return err
		}
		found := make([]moveRow, 0, len(videoIDs))
		for rows.Next() {
			var row moveRow
			if err := rows.Scan(&row.ID, &row.Owner, &row.FolderID, &row.Position); err != nil {
				rows.Close()
				return err
			}
			found = append(found, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(found) != len(videoIDs) {
			return validationf("找不到清單中的影片。")
		}
		byID := make(map[string]moveRow, len(found))
		for _, row := range found {
			if row.Owner != owner {
				return validationf("找不到清單中的影片。")
			}
			byID[row.ID] = row
		}
		position, err := nextFolderPosition(tx, folderID)
		if err != nil {
			return err
		}
		touched := map[string]bool{}
		moved := make([]map[string]any, 0, len(videoIDs))
		for _, videoID := range videoIDs {
			source := byID[videoID]
			if source.FolderID.Valid && source.FolderID.String == folderID {
				continue
			}
			if _, err := tx.Exec(
				"UPDATE videos SET folder_id = ?, folder_position = ? WHERE id = ? AND owner = ?",
				folderID, position, videoID, owner); err != nil {
				return err
			}
			moved = append(moved, map[string]any{
				"id":              videoID,
				"folder_id":       nullableString(pointerOf(source.FolderID)),
				"folder_position": source.Position,
				"target_id":       folderID,
			})
			position++
			touched[folderID] = true
			if source.FolderID.Valid {
				touched[source.FolderID.String] = true
			}
		}
		for folder := range touched {
			id := folder
			if err := s.touchFolder(tx, &id); err != nil {
				return err
			}
		}
		if len(moved) > 0 {
			revisions := map[string]any{}
			for folder := range touched {
				if folder == "" {
					continue
				}
				var revision int64
				if err := tx.QueryRow(
					"SELECT library_revision FROM folders WHERE id = ?", folder).Scan(&revision); err != nil {
					if err == sql.ErrNoRows {
						continue
					}
					return err
				}
				revisions[folder] = revision
			}
			movesJSON, err := json.Marshal(moved)
			if err != nil {
				return err
			}
			foldersJSON, err := json.Marshal(revisions)
			if err != nil {
				return err
			}
			created := s.now().UTC()
			undo = map[string]any{
				"id":          newUUID(),
				"created_at":  FormatTimestamp(created),
				"expires_at":  FormatTimestamp(created.Add(UndoTTL)),
				"video_count": len(moved),
			}
			if _, err := tx.Exec(
				"INSERT INTO library_move_undos (id, owner, created_at, expires_at, moves_json, "+
					"folders_json) VALUES (?, ?, ?, ?, ?, ?)",
				undo["id"], owner, undo["created_at"], undo["expires_at"],
				string(movesJSON), string(foldersJSON)); err != nil {
				return err
			}
		}
		_, err = tx.Exec(
			"DELETE FROM library_move_undos WHERE owner = ? AND expires_at <= ?", owner, s.timestamp())
		return err
	})
	if err != nil {
		return nil, err
	}
	videos := make([]any, 0, len(videoIDs))
	for _, videoID := range videoIDs {
		video, err := s.GetVideo(ctx, videoID, &owner)
		if err != nil {
			return nil, err
		}
		videos = append(videos, video)
	}
	if includeUndo {
		return map[string]any{"videos": videos, "undo": undo}, nil
	}
	return map[string]any{"videos": videos}, nil
}

// ListMoveUndos lists the moves that can still be undone.
func (s *Store) ListMoveUndos(ctx context.Context, owner string) ([]map[string]any, error) {
	statement := "SELECT id, created_at, expires_at, moves_json FROM library_move_undos " +
		"WHERE owner = ? AND consumed_at IS NULL AND expires_at > ? " +
		"ORDER BY created_at DESC, id DESC"
	undos := make([]map[string]any, 0, 4)
	err := s.query(ctx, statement, []any{owner, s.timestamp()}, func(rows *sql.Rows) error {
		var id, createdAt, expiresAt, movesJSON string
		if err := rows.Scan(&id, &createdAt, &expiresAt, &movesJSON); err != nil {
			return err
		}
		undos = append(undos, map[string]any{
			"id":          id,
			"created_at":  createdAt,
			"expires_at":  expiresAt,
			"video_count": len(jsonArray(movesJSON)),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return undos, nil
}

// UndoMove restores a batch to the folders and positions it came from.
//
// Share memberships are never restored: revoking access must stay revoked even
// when the move that carried the videos around is undone.
func (s *Store) UndoMove(ctx context.Context, undoID, owner string) (map[string]any, error) {
	var videoIDs []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var consumedAt sql.NullString
		var expiresAt, movesJSON, foldersJSON string
		err := tx.QueryRow(
			"SELECT consumed_at, expires_at, moves_json, folders_json FROM library_move_undos "+
				"WHERE id = ? AND owner = ?", undoID, owner).Scan(
			&consumedAt, &expiresAt, &movesJSON, &foldersJSON)
		if err == sql.ErrNoRows {
			return validationf("找不到這筆移動復原紀錄。")
		}
		if err != nil {
			return err
		}
		if consumedAt.Valid || expiresAt <= s.timestamp() {
			return &ConflictError{Reason: "復原紀錄已使用或超過 24 小時。"}
		}
		var revisions map[string]any
		if err := json.Unmarshal([]byte(foldersJSON), &revisions); err != nil {
			return err
		}
		var moves []map[string]any
		if err := json.Unmarshal([]byte(movesJSON), &moves); err != nil {
			return err
		}
		for folderID, raw := range revisions {
			var revision int64
			err := tx.QueryRow(
				"SELECT library_revision FROM folders WHERE id = ? AND owner = ? AND archived = 0",
				folderID, owner).Scan(&revision)
			if err == sql.ErrNoRows {
				return &ConflictError{Reason: "無法復原：資料夾、成員或排序已變更，未移動任何影片。"}
			}
			if err != nil {
				return err
			}
			if revision != toInt(raw) {
				return &ConflictError{Reason: "無法復原：資料夾、成員或排序已變更，未移動任何影片。"}
			}
		}
		for _, move := range moves {
			var found int
			err := tx.QueryRow(
				"SELECT 1 FROM videos WHERE id = ? AND owner = ? AND folder_id = ?",
				textOf(move["id"]), owner, textOf(move["target_id"])).Scan(&found)
			if err == sql.ErrNoRows {
				return &ConflictError{Reason: "無法復原：影片已變更或不存在，未移動任何影片。"}
			}
			if err != nil {
				return err
			}
			// 來源是「無資料夾」（folder_id 為 null）時沒有來源資料夾可追蹤，
			// 只有實際來自某個資料夾的移動才需要該資料夾仍在追蹤清單中。
			if source := optionalString(move["folder_id"]); source != nil && *source != "" {
				if _, tracked := revisions[*source]; !tracked {
					return &ConflictError{Reason: "無法復原：影片已變更或不存在，未移動任何影片。"}
				}
			}
		}
		for _, move := range moves {
			videoID := textOf(move["id"])
			if _, err := tx.Exec(
				"UPDATE videos SET folder_id = ?, folder_position = ? WHERE id = ? AND owner = ?",
				nullableString(optionalString(move["folder_id"])), toInt(move["folder_position"]),
				videoID, owner); err != nil {
				return err
			}
			videoIDs = append(videoIDs, videoID)
		}
		for folderID := range revisions {
			folder := folderID
			if err := s.touchFolder(tx, &folder); err != nil {
				return err
			}
		}
		_, err = tx.Exec("UPDATE library_move_undos SET consumed_at = ? WHERE id = ?",
			s.timestamp(), undoID)
		return err
	})
	if err != nil {
		return nil, err
	}
	ids := make([]any, 0, len(videoIDs))
	for _, videoID := range videoIDs {
		ids = append(ids, videoID)
	}
	return map[string]any{"restored": true, "video_ids": ids}, nil
}

// optionalString turns an optional JSON value into a *string.
func optionalString(value any) *string {
	if value == nil {
		return nil
	}
	text := textOf(value)
	return &text
}
