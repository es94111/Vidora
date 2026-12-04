// Cloudflare Tunnel routes: the administrator stores the tunnel token
// (sealed, never returned) and toggles the integration; the service
// applies edits to the supervised cloudflared child immediately, so
// there is no test action — the reported state is the live one.
// Everything here is admin-only (the dispatch already enforced the
// session, role and settings capability before these handlers run).
package web

import (
	"errors"
	"net/http"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/tunnel"
)

// adminTunnel serves GET|PUT tunnel.
func (s *Server) adminTunnel(r *http.Request, method, suffix string) (int, any, error) {
	if s.tunnel == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	ctx := r.Context()
	switch {
	case method == http.MethodGet && suffix == "tunnel":
		status, err := s.tunnel.Get(ctx)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, status, nil
	case method == http.MethodPut && suffix == "tunnel":
		payload, err := readAdminPayload(r, adminJSONLimit)
		if err != nil {
			return 0, nil, admin.New(http.StatusBadRequest, adminBodyMessage)
		}
		enabled, _ := payload["enabled"].(bool)
		token, _ := payload["token"].(string)
		status, err := s.tunnel.Update(ctx, tunnel.Update{Enabled: enabled, Token: token})
		if err != nil {
			return 0, nil, tunnelError(err)
		}
		return http.StatusOK, status, nil
	}
	return 0, nil, admin.New(http.StatusNotFound, adminPathMessage)
}

// tunnelError maps the service's validation errors to a 400 and passes
// everything else through for the dispatch's generic handling.
func tunnelError(err error) error {
	var invalid *tunnel.InvalidError
	if errors.As(err, &invalid) {
		return admin.New(http.StatusBadRequest, invalid.Message)
	}
	return err
}
