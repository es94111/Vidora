// MEGA S4 storage routes: the administrator stores the connection
// settings (secret key sealed, never returned), probes the bucket, and
// migrates local media to it. Everything here is
// admin-only (the dispatch already enforced the session, role and
// settings capability before these handlers run).
package web

import (
	"errors"
	"net/http"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/megas4"
)

// megaS4StatusResponse is the GET /api/admin/megas4 body: the service
// status, with backup_available kept for older clients.
type megaS4StatusResponse struct {
	megas4.Status
	BackupAvailable bool `json:"backup_available"`
}

// adminMegaS4 serves GET|PUT megas4, POST megas4/test|migrate.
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
			Status: status,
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
