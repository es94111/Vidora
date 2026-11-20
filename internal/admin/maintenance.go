package admin

import (
	"context"
	"fmt"

	"github.com/es94111/vidora/internal/store"
	"log"
	"sync"
	"time"
)

// MaintenanceSteps are the periodic jobs started by the server. Each is a
// function so the caller wires the concrete stores; a nil step is skipped.
// The order matches admin.maintenance_tick.
type MaintenanceSteps struct {
	Retention     func(context.Context) error
	Activity      func(context.Context) error
	Alerts        func(context.Context) error
	RateLimits    func(context.Context) error
	UserSessions  func(context.Context) error
	LoginActivity func(context.Context) error
	GeoIP         func(context.Context) error
	Backups       func(context.Context) error
	Uploads       func(context.Context) error
	Pricing       func(context.Context) error
	AuthEphemeral func(context.Context) error
	// Playback converts older videos into MP4 playback copies one at a time
	// and sweeps copies whose source is gone ("playback_copies").
	Playback func(context.Context) error
}

func (s *Service) maintenanceSteps(steps MaintenanceSteps) []struct {
	name string
	run  func(context.Context) error
} {
	retention := steps.Retention
	if retention == nil {
		retention = func(ctx context.Context) error {
			_, err := s.Cleanup(ctx, "system", false)
			return err
		}
	}
	return []struct {
		name string
		run  func(context.Context) error
	}{
		{"retention", retention},
		{"activity", steps.Activity},
		{"alerts", steps.Alerts},
		{"rate_limits", steps.RateLimits},
		{"user_sessions", steps.UserSessions},
		{"login_activity", steps.LoginActivity},
		{"geoip", steps.GeoIP},
		{"backups", steps.Backups},
		{"auth_ephemeral", steps.AuthEphemeral},
	}
}

// MaintenanceTick runs every configured step once. A failing step never stops
// the others, matching the Python loop that retries on the next tick. A
// panicking step is treated as a failure: a panic in any goroutine would end
// the whole process (review 高風險 #2).
func (s *Service) MaintenanceTick(ctx context.Context, steps MaintenanceSteps) []string {
	failed := []string{}
	for _, step := range s.maintenanceSteps(steps) {
		if step.run == nil {
			continue
		}
		if err := guardedMaintenanceStep(ctx, step.run); err != nil {
			failed = append(failed, step.name)
			log.Printf("Vidora %s maintenance failed; it will retry on the next tick.", step.name)
		}
	}
	return failed
}

// guardedMaintenanceStep converts a panicking maintenance step into an
// ordinary error so one bad step cannot take the process down.
func guardedMaintenanceStep(ctx context.Context, run func(context.Context) error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("維護工作發生未預期錯誤：%v", store.Redact(fmt.Sprint(recovered)))
		}
	}()
	return run(ctx)
}

// StartMaintenance launches the periodic loop and returns a stop function that
// waits for the current tick to finish. The first tick runs immediately, like
// admin.start_maintenance.
func (s *Service) StartMaintenance(ctx context.Context, steps MaintenanceSteps, interval time.Duration) func() {
	if interval <= 0 {
		interval = 60 * time.Second
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		// Last-ditch: a panic escaping here would end the whole process.
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("Vidora maintenance loop crashed: %v", store.Redact(fmt.Sprint(recovered)))
			}
		}()
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-timer.C:
			}
			s.MaintenanceTick(ctx, steps)
			if steps.Uploads != nil {
				if err := guardedMaintenanceStep(ctx, steps.Uploads); err != nil {
					log.Printf("Vidora uploads maintenance failed; it will retry on the next tick.")
				}
			}
			if steps.Pricing != nil {
				if err := guardedMaintenanceStep(ctx, steps.Pricing); err != nil {
					log.Printf("Vidora pricing maintenance failed; it will retry on the next tick.")
				}
			}
			if steps.Playback != nil {
				if err := guardedMaintenanceStep(ctx, steps.Playback); err != nil {
					log.Printf("Vidora playback_copies maintenance failed; it will retry on the next tick.")
				}
			}
			timer.Reset(interval)
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-stopped
		})
	}
}
