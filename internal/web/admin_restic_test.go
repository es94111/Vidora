package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/resticcontrol"
)

func TestAdminResticPermissionsAndProxy(t *testing.T) {
	token := strings.Repeat("r", 40)
	var starts atomic.Int32
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("worker did not receive the server credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		state := resticcontrol.EmptyStatus(resticcontrol.Ready)
		state.Schedule = &resticcontrol.Schedule{Time: "23:40"}
		switch r.URL.Path {
		case resticcontrol.StatusPath:
			writeJSON(w, http.StatusOK, state)
		case resticcontrol.SchedulePath:
			schedule, err := resticcontrol.ReadSchedule(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			state.Schedule = &schedule
			writeJSON(w, http.StatusOK, state)
		case resticcontrol.RunPath:
			if starts.Add(1) == 1 {
				writeJSON(w, http.StatusAccepted, resticcontrol.Run{ID: "run-1", Trigger: "manual", Status: resticcontrol.Running, StartedAt: time.Now()})
			} else {
				w.WriteHeader(http.StatusConflict)
			}
		default:
			t.Errorf("unexpected worker path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(worker.Close)
	client, err := resticcontrol.NewClient(worker.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	s, sessions, service := adminTestServerWith(t, func(o *Options) { o.Restic = client })
	owner := signedIn(t, sessions, adminTestStaff)
	viewer := signedIn(t, sessions, adminTestViewer)
	const status = "/api/admin/restic"
	wanted := map[string]any{"enabled": true, "time": "06:15"}
	for _, row := range []struct {
		method, path string
		cookie       *http.Cookie
		body         map[string]any
		status       int
	}{
		{http.MethodGet, status, nil, nil, http.StatusUnauthorized},
		{http.MethodGet, status, viewer, nil, http.StatusForbidden},
		{http.MethodPut, status + "/schedule", viewer, wanted, http.StatusForbidden},
		{http.MethodPost, status + "/run", viewer, map[string]any{}, http.StatusForbidden},
		{http.MethodGet, status, owner, nil, http.StatusOK},
		{http.MethodPut, status + "/schedule", owner, map[string]any{"enabled": true, "time": "99:00"}, http.StatusBadRequest},
		{http.MethodPut, status + "/schedule", owner, wanted, http.StatusOK},
		{http.MethodPost, status + "/run", owner, map[string]any{}, http.StatusAccepted},
		{http.MethodPost, status + "/run", owner, map[string]any{}, http.StatusConflict},
	} {
		recorder := adminRequest(t, s, row.method, row.path, row.cookie, "application/json", row.body)
		if recorder.Code != row.status || strings.Contains(recorder.Body.String(), token) {
			t.Errorf("%s %s = %d %s, want %d", row.method, row.path, recorder.Code, recorder.Body, row.status)
		}
	}
	var audits int
	if err := service.Store.DB().QueryRowContext(t.Context(),
		"SELECT COUNT(*) FROM admin_audit WHERE actor = ? AND action LIKE 'restic.%'", adminTestStaff,
	).Scan(&audits); err != nil || audits != 3 {
		t.Fatalf("Restic audit requests = %d (%v)", audits, err)
	}
	worker.Close()
	out := adminRequest(t, s, http.MethodGet, status, owner, "", nil)
	if out.Code != http.StatusOK || decodeJSON(t, out)["availability"] != string(resticcontrol.WorkerUnavailable) {
		t.Fatalf("offline status = %d %s", out.Code, out.Body)
	}
}
