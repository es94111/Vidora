// MEGA S4 storage routes: the administrator stores the connection
// settings (secret key sealed, never returned), probes the bucket, and
// uploads the newest local backup archive into it. Everything here is
// admin-only (the dispatch already enforced the session, role and
// settings capability before these handlers run).
package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/megas4"
)

// megaS4StatusResponse is the GET /api/admin/megas4 body: the service
// status plus whether an in-app backup source can exist at all.
type megaS4StatusResponse struct {
	megas4.Status
	BackupAvailable bool `json:"backup_available"`
}

// megaS4BackupUnavailableMessage explains why the backup upload is
// disabled on PostgreSQL deployments, mirroring adminCoolifyBackupMessage.
const megaS4BackupUnavailableMessage = "PostgreSQL 部署的備份由 Coolify 管理（pg_dump 與資料卷備份），此上傳僅支援舊版 .vdb 本機備份來源。"

// megaS4BackupAvailable reports whether the local .vdb backup registry
// can hold anything: the in-app backup writer is deliberately disabled
// on PostgreSQL (Coolify owns pg_dump and volume backups there), so on
// a PostgreSQL handle the upload would only ever find stale archives.
func (s *Server) megaS4BackupAvailable() bool {
	return s.db == nil || !db.IsPostgres(s.db)
}

// adminMegaS4 serves GET|PUT megas4, POST megas4/test|backup|migrate.
func (s *Server) adminMegaS4(r *http.Request, method, suffix string) (int, any, error) {
	if s.megas4 == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	ctx := r.Context()
	switch {
	case method == http.MethodGet && suffix == "megas4":
		status, err := s.megas4.Get(ctx)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, megaS4StatusResponse{
			Status:          status,
			BackupAvailable: s.megaS4BackupAvailable(),
		}, nil
	case method == http.MethodPut && suffix == "megas4":
		payload, err := readAdminPayload(r, adminJSONLimit)
		if err != nil {
			return 0, nil, admin.New(http.StatusBadRequest, adminBodyMessage)
		}
		status, err := s.megas4.Update(ctx, megas4UpdateFromPayload(payload))
		if err != nil {
			return 0, nil, megas4Error(err)
		}
		return http.StatusOK, status, nil
	case method == http.MethodPost && suffix == "megas4/test":
		payload, err := readAdminPayload(r, adminJSONLimit)
		if err != nil {
			return 0, nil, admin.New(http.StatusBadRequest, adminBodyMessage)
		}
		var override *megas4.Update
		if len(payload) > 0 {
			candidate := megas4UpdateFromPayload(payload)
			override = &candidate
		}
		latency, err := s.megas4.Test(ctx, override)
		if err != nil {
			return 0, nil, megas4Error(err)
		}
		return http.StatusOK, map[string]any{"ok": true, "latency_ms": latency.Milliseconds()}, nil
	case method == http.MethodPost && suffix == "megas4/backup":
		return s.adminMegaS4Backup(r)
	case method == http.MethodPost && suffix == "megas4/migrate":
		status, err := s.megas4.StartMigrate(ctx)
		if err != nil {
			if errors.Is(err, megas4.ErrMigrateRunning) {
				return 0, nil, admin.New(http.StatusConflict, "已有搬移作業進行中，請等它完成後再重試。")
			}
			return 0, nil, megas4Error(err)
		}
		return http.StatusAccepted, status, nil
	}
	return 0, nil, admin.New(http.StatusNotFound, adminPathMessage)
}

// megas4UpdateFromPayload maps the JSON body onto the settings edit. Only
// the documented fields are read; anything else is ignored.
func megas4UpdateFromPayload(payload map[string]any) megas4.Update {
	text := func(name string) string {
		value, _ := payload[name].(string)
		return value
	}
	enabled, _ := payload["enabled"].(bool)
	return megas4.Update{
		Enabled:     enabled,
		Endpoint:    text("endpoint"),
		Bucket:      text("bucket"),
		Region:      text("region"),
		AccessKeyID: text("access_key_id"),
		SecretKey:   text("secret_key"),
	}
}

// megas4Error maps the service's validation errors to a 400 and passes
// everything else through for the dispatch's generic handling.
func megas4Error(err error) error {
	var invalid *megas4.InvalidError
	if errors.As(err, &invalid) {
		return admin.New(http.StatusBadRequest, invalid.Message)
	}
	return err
}

// adminMegaS4Backup uploads the newest completed local backup archive to
// the MEGA S4 bucket. The registry is the archive service's; the upload
// streams the file and leaves it in place. On PostgreSQL there is no
// in-app backup source at all, so refuse up front instead of answering
// a misleading "create a backup first" 404.
func (s *Server) adminMegaS4Backup(r *http.Request) (int, any, error) {
	if !s.megaS4BackupAvailable() {
		return 0, nil, admin.New(http.StatusConflict, megaS4BackupUnavailableMessage)
	}
	if s.backups == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	ctx := r.Context()
	list, err := s.backups.ListBackups(ctx, map[string]any{"status": "complete", "limit": 1})
	if err != nil {
		return 0, nil, err
	}
	if len(list.Items) == 0 {
		return 0, nil, admin.New(http.StatusNotFound, "尚無已完成的本機備份可上傳，請先建立一份備份。")
	}
	latest := list.Items[0]
	path, err := s.backups.ArchivePath(latest.ID)
	if err != nil {
		return 0, nil, err
	}
	result, err := s.megas4.UploadBackup(ctx, path)
	if err != nil {
		return 0, nil, megas4Error(err)
	}
	return http.StatusOK, map[string]any{
		"backup_id":   latest.ID,
		"key":         result.Key,
		"size_bytes":  result.SizeBytes,
		"uploaded_at": result.UploadedAt,
		"filename":    strings.TrimPrefix(result.Key, "backups/"),
	}, nil
}
