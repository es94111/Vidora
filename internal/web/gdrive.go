// Google Drive backup routes: the administrator connects one Google account
// and the local media originals are copied into its Drive folder as plain
// video files. Everything here is admin-only (the dispatch already enforced the
// session, role and settings capability before these handlers run).
package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/gdrive"
)

// gdriveNameCleaner keeps Drive-illegal path characters out of display names.
var gdriveNameCleaner = strings.NewReplacer(
	"/", "／", "\\", "＼", ":", "：", "*", "＊", "?", "？",
	"\"", "＂", "<", "＜", ">", "＞", "|", "｜", "\x00", "")

// gdriveCallbackPath is appended to the request origin to form the OAuth
// redirect URI. Operators register this URI on the Google Cloud project once.
const gdriveCallbackPath = "/api/admin/gdrive/callback"

// adminGDrive serves GET gdrive, POST gdrive/connect|disconnect|sync.
func (s *Server) adminGDrive(r *http.Request, method, suffix string) (int, any, error) {
	if s.gdrive == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	ctx := r.Context()
	switch {
	case method == http.MethodGet && suffix == "gdrive":
		status, err := s.gdrive.Status(ctx)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, status, nil
	case method == http.MethodPost && suffix == "gdrive/connect":
		if strings.TrimSpace(s.gdrive.ClientID) == "" {
			return 0, nil, admin.New(http.StatusServiceUnavailable,
				"尚未設定 Google 登入（VIDORA_GOOGLE_CLIENT_ID／VIDORA_GOOGLE_CLIENT_SECRET），無法連接 Google Drive。")
		}
		origin, _, _, _ := RequestInfo(r)
		authorize, err := s.gdrive.BeginConnect(ctx, strings.TrimSuffix(origin, "/")+gdriveCallbackPath)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"authorize_url": authorize}, nil
	case method == http.MethodPost && suffix == "gdrive/disconnect":
		if err := s.gdrive.Disconnect(ctx); err != nil {
			return 0, nil, err
		}
		status, err := s.gdrive.Status(ctx)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, status, nil
	case method == http.MethodPost && suffix == "gdrive/sync":
		return s.startGDriveSync(ctx)
	}
	return 0, nil, admin.New(http.StatusNotFound, adminPathMessage)
}

// startGDriveSync queues one backup run over the local media originals. S3
// deployments keep their originals in the bucket and need their own egress, so
// the route refuses them instead of silently backing up nothing.
func (s *Server) startGDriveSync(ctx context.Context) (int, any, error) {
	if archive.StorageMode() == archive.ModeS3 {
		return 0, nil, admin.New(http.StatusBadRequest,
			"影片目前存放在 S3，Google Drive 備份只支援本機媒體；請改用既有備份與復原保存 S3 內容。")
	}
	status, err := s.gdrive.Status(ctx)
	if err != nil {
		return 0, nil, err
	}
	if !status.Connected {
		return 0, nil, admin.New(http.StatusConflict, "請先連接 Google 帳號。")
	}
	if status.Syncing {
		return 0, nil, admin.New(http.StatusConflict, "備份已在進行中，請稍候再試。")
	}
	files, err := s.gdriveSyncFiles(ctx)
	if err != nil {
		return 0, nil, err
	}
	if err := s.gdrive.MarkSyncing(ctx, true); err != nil {
		return 0, nil, err
	}
	go func() {
		// The request is gone by now; one run owns the registry flag until it
		// records its summary, success or failure.
		background := context.Background()
		report, runErr := s.gdrive.Sync(background, files, nil)
		if err := s.gdrive.FinishSync(background, report, runErr); err != nil {
			s.logger.Error("Google Drive 備份狀態寫入失敗", "error", err)
		}
	}()
	return http.StatusAccepted, map[string]any{"accepted": true, "total": len(files)}, nil
}

// gdriveSyncFiles assembles the queue: one entry per library video that still
// has a local original. The display name prefers the uploaded filename so the
// Drive folder reads like the library.
func (s *Server) gdriveSyncFiles(ctx context.Context) ([]gdrive.SyncFile, error) {
	if s.db == nil {
		return nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, title, filename, media_key, media_size_bytes FROM videos WHERE media_key <> ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []gdrive.SyncFile
	for rows.Next() {
		var id, title, filename, mediaKey string
		var declared int64
		if err := rows.Scan(&id, &title, &filename, &mediaKey, &declared); err != nil {
			return nil, err
		}
		path := filepath.Join(s.dataDir, "media", filepath.FromSlash(mediaKey))
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			// A referenced original that is not on disk is the archive's
			// missing-media case; the Drive run skips it and keeps going.
			continue
		}
		name := strings.TrimSpace(filename)
		if name == "" {
			name = strings.TrimSpace(title) + filepath.Ext(mediaKey)
		}
		name = gdriveNameCleaner.Replace(name)
		if name == "" {
			name = "video" + filepath.Ext(mediaKey)
		}
		if runes := []rune(name); len(runes) > 200 {
			name = string(runes[:200])
		}
		files = append(files, gdrive.SyncFile{
			MediaKey: mediaKey, VideoID: id, Name: name, Path: path, Size: info.Size(),
		})
	}
	return files, rows.Err()
}

// adminGDriveCallback consumes the Google consent redirect. It always answers
// a browser navigation: back to the admin console with the outcome in the
// query, never a JSON body.
func (s *Server) adminGDriveCallback(w http.ResponseWriter, r *http.Request) {
	if s.gdrive == nil {
		redirect(w, "/admin?gdrive_error="+url.QueryEscape(adminNotReadyMessage))
		return
	}
	origin, _, _, _ := RequestInfo(r)
	query := r.URL.Query()
	_, err := s.gdrive.Connect(r.Context(), query.Get("state"), query.Get("code"),
		strings.TrimSuffix(origin, "/")+gdriveCallbackPath)
	if err != nil {
		redirect(w, "/admin?gdrive_error="+url.QueryEscape(err.Error())+"#google-drive")
		return
	}
	redirect(w, "/admin?gdrive=connected#google-drive")
}
