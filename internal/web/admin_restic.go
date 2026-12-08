package web

import (
	"errors"
	"net/http"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/resticcontrol"
)

func (s *Server) adminRestic(w http.ResponseWriter, r *http.Request, actor string) (int, any, error) {
	ctx := r.Context()
	if r.Method == http.MethodGet {
		result := resticcontrol.EmptyStatus(resticcontrol.Unconfigured)
		if s.restic != nil {
			var err error
			result, err = s.restic.Status(ctx)
			if err != nil {
				result = resticcontrol.EmptyStatus(resticcontrol.WorkerUnavailable)
			}
		}
		return http.StatusOK, result, nil
	}
	if s.restic == nil || s.admin == nil || s.admin.Store == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, resticcontrol.ErrUnavailable.Error())
	}
	if r.Method == http.MethodPut {
		schedule, err := resticcontrol.ReadSchedule(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			return 0, nil, admin.New(http.StatusBadRequest, err.Error())
		}
		detail := "time=" + schedule.Time + " timezone=" + resticcontrol.TimeZone
		action := "restic.schedule.disable.request"
		if schedule.Enabled {
			action = "restic.schedule.enable.request"
		}
		if err := admin.Audit(ctx, s.admin.Store.DB(), actor, action, "restic", detail); err != nil {
			return 0, nil, err
		}
		state, err := s.restic.SaveSchedule(ctx, schedule)
		return http.StatusOK, state, resticAdminError(err)
	}
	body, err := readAdminPayload(r, 4096)
	if err != nil || len(body) != 0 {
		return 0, nil, admin.New(http.StatusBadRequest, "立即備份不接受額外參數。")
	}
	if err := admin.Audit(ctx, s.admin.Store.DB(), actor, "restic.run.request", "restic", ""); err != nil {
		return 0, nil, err
	}
	run, err := s.restic.Start(ctx)
	return http.StatusAccepted, run, resticAdminError(err)
}

func resticAdminError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, resticcontrol.ErrBusy):
		return admin.New(http.StatusConflict, resticcontrol.ErrBusy.Error())
	default:
		return admin.New(http.StatusServiceUnavailable, resticcontrol.ErrUnavailable.Error())
	}
}
