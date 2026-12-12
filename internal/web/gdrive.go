// Google Drive backup routes: the administrator connects one Google account
// and each local video's original and subtitle files are copied into its own Drive subfolder.
// Everything here is admin-only (the dispatch already enforced the session,
// role and settings capability before these handlers run).
package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/captions"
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
			if errors.Is(err, gdrive.ErrSyncRunning) {
				return 0, nil, admin.New(http.StatusConflict, gdrive.ErrSyncRunning.Error())
			}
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

// startGDriveSync queues one backup run over local media originals and subtitle
// exports. S3 deployments keep their originals in the bucket and need their own
// egress, so the route refuses them instead of silently backing up nothing.
func (s *Server) startGDriveSync(ctx context.Context) (int, any, error) {
	if archive.StorageMode() == archive.ModeS3 {
		return 0, nil, admin.New(http.StatusBadRequest,
			"影片目前存放在 S3，Google Drive 備份只支援本機媒體；請改用既有備份與復原保存 S3 內容。")
	}
	status, err := s.gdrive.Status(ctx)
	if err != nil {
		return 0, nil, err
	}
	if status.ReauthRequired {
		return 0, nil, admin.New(http.StatusConflict, gdrive.ErrReauthRequired.Error())
	}
	if !status.Connected {
		return 0, nil, admin.New(http.StatusConflict, "請先連接 Google 帳號。")
	}
	if status.Syncing {
		return 0, nil, admin.New(http.StatusConflict, gdrive.ErrSyncRunning.Error())
	}
	files, err := s.gdriveSyncFiles(ctx)
	if err != nil {
		return 0, nil, err
	}
	if err := s.gdrive.BeginSync(ctx, len(files)); err != nil {
		if errors.Is(err, gdrive.ErrSyncRunning) {
			return 0, nil, admin.New(http.StatusConflict, gdrive.ErrSyncRunning.Error())
		}
		return 0, nil, err
	}
	go func() {
		// The request is gone by now; one run owns the registry flag until it
		// records its summary, success or failure. A panic must still clear
		// that flag through FinishSync (review 高風險 #2).
		background := context.Background()
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("Google Drive 備份發生未預期錯誤", "panic", recovered)
				if err := s.gdrive.FinishSync(background, gdrive.SyncReport{},
					fmt.Errorf("備份發生未預期錯誤：%v", recovered)); err != nil {
					s.logger.Error("Google Drive 備份狀態寫入失敗", "error", err)
				}
			}
		}()
		report, runErr := s.gdrive.Sync(background, files, func(report gdrive.SyncReport) {
			if err := s.gdrive.UpdateSyncProgress(background, report.Progress); err != nil {
				s.logger.Error("Google Drive 備份進度寫入失敗", "error", err)
			}
		})
		if err := s.gdrive.FinishSync(background, report, runErr); err != nil {
			s.logger.Error("Google Drive 備份狀態寫入失敗", "error", err)
		}
		// The sync snapshot may have included a video deleted while the
		// run was in flight; its copy could have been uploaded or
		// re-registered after the delete. Reconcile those orphans into
		// the pending-deletion outbox and attempt them now (the sweep
		// retries whatever is left).
		if s.store != nil {
			driveIDs, err := s.store.ReconcileDeletedVideoOrphans(background)
			if err != nil {
				s.logger.Error("Google Drive 備份孤兒清理失敗", "error", err)
			} else {
				s.discardDriveFiles(background, driveIDs)
			}
		}
	}()
	return http.StatusAccepted, map[string]any{"accepted": true, "total": len(files)}, nil
}

type gdriveVideo struct {
	id, title, filename, mediaKey string
}

// gdriveSyncFiles assembles the queue from library videos with local originals,
// then adds a generated subtitle when the video has transcript content. Each
// video's files share a stable, unique subfolder under the backup folder.
func (s *Server) gdriveSyncFiles(ctx context.Context) ([]gdrive.SyncFile, error) {
	if s.db == nil || s.store == nil {
		return nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, title, filename, media_key FROM videos WHERE media_key <> '' LIMIT 20000")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var videos []gdriveVideo
	for rows.Next() {
		var video gdriveVideo
		if err := rows.Scan(&video.id, &video.title, &video.filename, &video.mediaKey); err != nil {
			return nil, err
		}
		videos = append(videos, video)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	var files []gdrive.SyncFile
	for _, video := range videos {
		path := filepath.Join(s.dataDir, "media", filepath.FromSlash(video.mediaKey))
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			// A referenced original that is not on disk is the archive's
			// missing-media case; the Drive run skips it and keeps going.
			continue
		}
		name := strings.TrimSpace(video.filename)
		if name == "" {
			base := strings.TrimSpace(video.title)
			if base == "" {
				base = "video"
			}
			name = base + filepath.Ext(video.mediaKey)
		}
		name = gdriveNameCleaner.Replace(name)
		if name == "" {
			name = "video" + filepath.Ext(video.mediaKey)
		}
		if runes := []rune(name); len(runes) > 200 {
			name = string(runes[:200])
		}
		folderName := gdriveVideoFolderName(video.id, name)
		files = append(files, gdrive.SyncFile{
			MediaKey: video.mediaKey, VideoID: video.id, FolderName: folderName,
			Name: name, Path: path, Size: info.Size(),
		})

		ownerless, err := s.store.GetVideo(ctx, video.id, nil)
		if err != nil {
			return nil, err
		}
		segments, err := s.store.ListSegments(ctx, video.id, nil)
		if err != nil {
			return nil, err
		}
		if len(segments) == 0 {
			continue
		}
		cues, err := s.store.ListTranslationCues(ctx, video.id, nil)
		if err != nil {
			return nil, err
		}
		// Backed-up subtitle files obey one sentence per cue (一句一段) like
		// every other download.
		settings := settingsOf(ownerless)
		format := gdriveSubtitleFormat(textValue(settings["caption_format"]))
		language := gdriveSubtitleLanguage(settings)
		subtitle := captions.ExportTrack(segments, format, language, cues, settings)
		if !gdriveSubtitleHasCues(subtitle, format) {
			continue
		}
		digest := sha256.Sum256([]byte(subtitle))
		files = append(files, gdrive.SyncFile{
			MediaKey: "caption:" + video.id, VideoID: video.id, FolderName: folderName,
			Name: gdriveSubtitleName(name, format), Content: []byte(subtitle),
			ContentType: gdriveSubtitleContentType(format), Checksum: hex.EncodeToString(digest[:]),
			Size: int64(len(subtitle)),
		})
	}
	return files, nil
}

func gdriveSubtitleFormat(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ass", "srt":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return "vtt"
	}
}

func gdriveSubtitleLanguage(settings map[string]any) string {
	for _, key := range []string{"caption_language_override", "caption_mode"} {
		switch value := strings.TrimSpace(textValue(settings[key])); value {
		case "original", "translated", "bilingual":
			return value
		}
	}
	return "bilingual"
}

func gdriveSubtitleContentType(format string) string {
	switch format {
	case "ass":
		return "text/plain; charset=utf-8"
	case "srt":
		return "application/x-subrip; charset=utf-8"
	default:
		return "text/vtt; charset=utf-8"
	}
}

func gdriveSubtitleHasCues(content, format string) bool {
	if format == "ass" {
		return strings.Contains(content, "\nDialogue:")
	}
	if format == "vtt" {
		content = strings.TrimPrefix(content, "WEBVTT")
	}
	return strings.TrimSpace(content) != ""
}

func gdriveVideoFolderName(videoID, videoName string) string {
	base := strings.TrimSuffix(videoName, filepath.Ext(videoName))
	if base == "" {
		base = "video"
	}
	return base + " (" + videoID + ")"
}

func gdriveSubtitleName(videoName, format string) string {
	base := strings.TrimSuffix(videoName, filepath.Ext(videoName))
	if base == "" {
		base = "video"
	}
	extension := "." + format
	if runes := []rune(base); len(runes)+len([]rune(extension)) > 200 {
		base = string(runes[:200-len([]rune(extension))])
	}
	return base + extension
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
