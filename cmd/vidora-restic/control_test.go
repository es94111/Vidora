package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/resticcontrol"
)

func TestControlScheduleAndRuns(t *testing.T) {
	ctx := t.Context()
	settings := config{workDir: t.TempDir()}
	control, err := openController(settings, "")
	if err != nil {
		t.Fatal(err)
	}
	first := resticSnapshot{ID: strings.Repeat("a", 64), Time: "2026-12-07T01:00:00Z", Tags: []string{completeTag}}
	second := resticSnapshot{ID: strings.Repeat("b", 64), Time: "2026-12-08T01:00:00Z", Tags: []string{completeTag}}
	control.snapshots = func(context.Context, string) ([]resticSnapshot, error) {
		return []resticSnapshot{first, {ID: strings.Repeat("c", 64), Time: second.Time, Tags: []string{pendingTag}}}, nil
	}
	control.refreshSnapshots(ctx)
	release := make(chan struct{})
	control.backup = func(ctx context.Context, _ string) (resticSnapshot, error) {
		select {
		case <-ctx.Done():
			return resticSnapshot{}, ctx.Err()
		case <-release:
			return second, nil
		}
	}
	token := strings.Repeat("t", 40)
	worker := httptest.NewServer(control.handler(ctx, token))
	t.Cleanup(worker.Close)
	client, err := resticcontrol.NewClient(worker.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	response, err := worker.Client().Get(worker.URL + resticcontrol.StatusPath)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("private status without token = %d", response.StatusCode)
	}
	state, err := client.Status(ctx)
	if err != nil || state.Schedule == nil || state.Schedule.Enabled || state.Schedule.Time != "23:40" ||
		state.NextRunAt != nil || state.Availability != resticcontrol.Ready || len(state.Snapshots) != 1 {
		t.Fatalf("initial status = %+v (%v)", state, err)
	}
	wanted := resticcontrol.Schedule{Enabled: true, Time: "06:15"}
	state, err = client.SaveSchedule(ctx, wanted)
	if err != nil || state.Schedule == nil || *state.Schedule != wanted || state.NextRunAt == nil ||
		state.NextRunAt.In(control.zone).Format("15:04") != wanted.Time {
		t.Fatalf("saved status = %+v (%v)", state, err)
	}
	restarted, err := openController(settings, "10:59")
	if err != nil || *restarted.status().Schedule != wanted {
		t.Fatalf("reloaded schedule = %+v (%v)", restarted, err)
	}
	active, err := client.Start(ctx)
	if err != nil || active.Status != resticcontrol.Running {
		t.Fatalf("manual run = %+v (%v)", active, err)
	}
	if _, err := client.Start(ctx); !errors.Is(err, resticcontrol.ErrBusy) {
		t.Fatalf("overlapping manual run = %v", err)
	}
	control.runDue(ctx, *state.NextRunAt)
	state, err = client.Status(ctx)
	if err != nil || state.LastRun == nil || state.LastRun.ID != active.ID || state.NextRunAt == nil ||
		state.NextRunAt.In(control.zone).Format("15:04:05") != "06:15:30" {
		t.Fatalf("scheduled trigger replaced the manual run: %+v (%v)", state.LastRun, err)
	}
	close(release)
	control.runs.Wait()
	state, err = client.Status(ctx)
	if err != nil || state.LastRun == nil || state.LastRun.SnapshotID != second.ID ||
		state.LastRun.Status != resticcontrol.Succeeded || len(state.Snapshots) != 2 || state.Snapshots[0].ID != second.ID {
		t.Fatalf("completed run and snapshots = %+v (%v)", state, err)
	}
	control.backup = func(context.Context, string) (resticSnapshot, error) {
		return resticSnapshot{}, errors.New("simulated unavailable source")
	}
	if _, err = client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	control.runs.Wait()
	state, err = client.SaveSchedule(ctx, resticcontrol.Schedule{Time: "07:15"})
	if err != nil || state.Schedule == nil || state.Schedule.Enabled || state.NextRunAt != nil ||
		state.LastRun.Status != resticcontrol.Failed || len(state.Snapshots) != 2 {
		t.Fatalf("failed run and disabled schedule = %+v (%v)", state, err)
	}
}

func TestControlRestartsAnInterruptedRunAsFailed(t *testing.T) {
	settings := config{workDir: t.TempDir()}
	control, err := openController(settings, "")
	if err != nil {
		t.Fatal(err)
	}
	state := control.state
	state.LastRun = &resticcontrol.Run{
		ID: "interrupted", Status: resticcontrol.Running, Trigger: "scheduled", StartedAt: time.Now(),
	}
	if err := control.persist(state); err != nil {
		t.Fatal(err)
	}
	control, err = openController(settings, "")
	if err != nil {
		t.Fatal(err)
	}
	if run := control.status().LastRun; run.Status != resticcontrol.Failed || run.FinishedAt == nil {
		t.Fatalf("interrupted run = %+v", run)
	}
	snapshotID := strings.Repeat("a", 64)
	control.snapshots = func(context.Context, string) ([]resticSnapshot, error) {
		return []resticSnapshot{{ID: snapshotID, Time: "2026-12-08T01:00:00Z",
			Tags: []string{completeTag, managedRunTag("interrupted")}}}, nil
	}
	control.refreshSnapshots(t.Context())
	if run := control.status().LastRun; run.Status != resticcontrol.Succeeded || run.SnapshotID != snapshotID {
		t.Fatalf("reconciled run = %+v", run)
	}
	restarted, err := openController(settings, "")
	if err != nil || restarted.status().LastRun.SnapshotID != snapshotID {
		t.Fatalf("reconciled run was not persisted: %v", err)
	}
}
