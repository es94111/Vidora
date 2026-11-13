package share

import (
	"context"
	"database/sql"
	"strings"
)

// History is vidora.membership.list_history: each share once, resuming its
// latest still-available video. A row whose link has since been revoked,
// expired, emptied or whose owner lost access is simply left out, so the list
// never offers a dead link.
func (s *Service) History(ctx context.Context, email string) ([]map[string]any, error) {
	result := []map[string]any{}
	if !Enabled() {
		return result, nil
	}
	db := s.store.DB()
	rows, err := queryRows(ctx, db,
		"SELECT share_id, video_id, position_ms, updated_at FROM shared_video_history "+
			"WHERE viewer_email = ? ORDER BY updated_at DESC",
		strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(rows))
	for _, entry := range rows {
		shareID := textOf(entry["share_id"])
		videoID := textOf(entry["video_id"])
		if seen[shareID] {
			continue
		}
		label, active, err := s.historyItemLabel(ctx, db, shareID, videoID)
		if err != nil {
			return nil, err
		}
		if !active {
			continue
		}
		token := s.historyToken(ctx, db, shareID)
		if token == "" {
			continue
		}
		seen[shareID] = true
		result = append(result, map[string]any{
			"position_ms": intOf(entry["position_ms"]),
			"updated_at":  entry["updated_at"],
			"path":        "/s/" + token + "/?resume=" + videoID,
			"label":       label,
		})
	}
	return result, nil
}

// historyItemLabel is vidora.sharing.history_item_active: the saved row still
// points at a video the link may show right now, and returns its share target's
// display name (the folder name for folder shares, otherwise the video title).
func (s *Service) historyItemLabel(ctx context.Context, db *sql.DB, shareID, videoID string) (string, bool, error) {
	entry, found, err := queryOne(ctx, db, SelectShare+"WHERE s.id = ?", shareID)
	if err != nil || !found {
		return "", false, err
	}
	link := scanShare(entry)
	if Status(&link, s.now(), true) != StateActive {
		return "", false, nil
	}
	allowed, err := s.ownerAllowed(ctx, db, link.Owner)
	if err != nil || !allowed {
		return "", false, err
	}
	if link.FolderID == nil {
		if link.VideoID == nil || *link.VideoID != videoID {
			return "", false, nil
		}
	} else {
		videos, err := folderVideos(ctx, db, &link)
		if err != nil {
			return "", false, err
		}
		foundVideo := false
		for _, video := range videos {
			if textOf(video["id"]) == videoID {
				foundVideo = true
				break
			}
		}
		if !foundVideo {
			return "", false, nil
		}
	}
	label := ""
	if link.Title != nil {
		label = strings.TrimSpace(*link.Title)
	}
	if label == "" {
		label = "分享影片"
	}
	return label, true, nil
}

// historyToken is vidora.sharing.history_token: a link that no longer exists
// has no redisplayable address.
func (s *Service) historyToken(ctx context.Context, db *sql.DB, shareID string) string {
	_, found, err := queryOne(ctx, db, "SELECT id FROM video_shares WHERE id = ?", shareID)
	if err != nil || !found {
		return ""
	}
	return Token(secret(), shareID)
}
