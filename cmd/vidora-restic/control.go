package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/resticcontrol"
)

const (
	controlStateFile = ".vidora-restic-control.json"
	interruptedRun   = "容器重新啟動，上次執行結果待確認。"
)

type controlState struct {
	Schedule  resticcontrol.Schedule   `json:"schedule"`
	LastRun   *resticcontrol.Run       `json:"last_run"`
	Snapshots []resticcontrol.Snapshot `json:"snapshots"`
}

type controller struct {
	workDir   string
	zone      *time.Location
	backup    func(context.Context, string) (resticSnapshot, error)
	snapshots func(context.Context, string) ([]resticSnapshot, error)

	mu           sync.Mutex
	state        controlState
	dirty        bool
	availability resticcontrol.Availability
	next         time.Time
	wake         chan struct{}
	runs         sync.WaitGroup
}

func openController(settings config, defaultTime string) (*controller, error) {
	zone, err := time.LoadLocation(resticcontrol.TimeZone)
	if err != nil {
		return nil, err
	}
	if defaultTime == "" {
		defaultTime = resticcontrol.DefaultTime
	}
	state := controlState{Schedule: resticcontrol.Schedule{Time: defaultTime}}
	raw, err := os.ReadFile(filepath.Join(settings.workDir, controlStateFile))
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &state); err != nil {
			return nil, errors.New("無法讀取已保存的 Restic 排程與執行紀錄")
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	if err := state.Schedule.Validate(); err != nil {
		return nil, err
	}
	control := &controller{
		workDir: settings.workDir, zone: zone, backup: settings.backup, snapshots: settings.snapshots,
		state: state, availability: resticcontrol.Checking, wake: make(chan struct{}, 1),
		next: nextDaily(state.Schedule, time.Now(), zone),
	}
	if run := state.LastRun; run != nil && run.Status == resticcontrol.Running {
		now := time.Now().UTC()
		run.Status, run.FinishedAt = resticcontrol.Failed, &now
		run.Message = interruptedRun
		if err := control.persist(state); err != nil {
			return nil, err
		}
	}
	return control, nil
}

func nextDaily(schedule resticcontrol.Schedule, now time.Time, zone *time.Location) time.Time {
	if !schedule.Enabled {
		return time.Time{}
	}
	now = now.In(zone)
	clock, _ := time.Parse("15:04", schedule.Time) // validated when read or saved
	next := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, zone)
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

func (c *controller) persist(state controlState) error {
	file, err := os.CreateTemp(c.workDir, ".restic-control-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(state)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(c.workDir, controlStateFile))
}

func (c *controller) flushLocked() {
	if !c.dirty {
		return
	}
	if err := c.persist(c.state); err != nil {
		slog.Error("無法保存 Restic 狀態", "error", err)
		return
	}
	c.dirty = false
}

func (c *controller) status() resticcontrol.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	schedule := c.state.Schedule
	status := resticcontrol.EmptyStatus(c.availability)
	status.Schedule = &schedule
	status.LastRun = c.state.LastRun
	status.Snapshots = append(status.Snapshots, c.state.Snapshots...)
	if !c.next.IsZero() {
		next := c.next
		status.NextRunAt = &next
	}
	return status
}

func (c *controller) saveSchedule(schedule resticcontrol.Schedule, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	updated := c.state
	updated.Schedule = schedule
	if err := c.persist(updated); err != nil {
		return err
	}
	if c.state.Schedule != schedule {
		c.next = nextDaily(schedule, now, c.zone)
	}
	c.state = updated
	c.dirty = false
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

func (c *controller) start(ctx context.Context, trigger string) (resticcontrol.Run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.startLocked(ctx, trigger)
}

func (c *controller) startLocked(ctx context.Context, trigger string) (resticcontrol.Run, error) {
	if err := ctx.Err(); err != nil {
		return resticcontrol.Run{}, err
	}
	unlock, err := lockWorkDir(c.workDir)
	if err != nil {
		return resticcontrol.Run{}, err
	}
	run := resticcontrol.Run{
		ID: rand.Text(), Trigger: trigger, Status: resticcontrol.Running, StartedAt: time.Now().UTC(),
	}
	active := c.state
	active.LastRun = &run
	if err := c.persist(active); err != nil {
		unlock()
		return resticcontrol.Run{}, err
	}
	c.state = active
	c.dirty = false
	c.runs.Go(func() {
		defer unlock()
		c.completeRun(ctx, run)
	})
	return run, nil
}

func (c *controller) completeRun(ctx context.Context, run resticcontrol.Run) {
	complete, err := c.backup(ctx, managedRunTag(run.ID))
	snapshot, verified := snapshotInfo(complete)
	if err == nil && !verified {
		err = errors.New("無法辨認已完成的快照")
	}
	now := time.Now().UTC()
	run.FinishedAt = &now
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.state
	if err != nil {
		run.Status = resticcontrol.Failed
		run.Message = "備份失敗，請在 Coolify 查看備份容器日誌。"
		slog.Error("Restic 備份失敗", "run_id", run.ID, "error", err)
	} else {
		run.Status, run.SnapshotID = resticcontrol.Succeeded, snapshot.ID
		state.Snapshots = latestSnapshots(append(append([]resticcontrol.Snapshot{}, state.Snapshots...), snapshot))
		c.availability = resticcontrol.Ready
	}
	state.LastRun = &run
	c.state = state
	c.dirty = true
	c.flushLocked()
}

func managedRunTag(id string) string { return "vidora-control-" + id }

func (c *controller) runDue(ctx context.Context, due time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.next.IsZero() || !c.next.Equal(due) {
		return
	}
	now := time.Now()
	if now.Before(due) {
		now = due
	}
	_, err := c.startLocked(ctx, "scheduled")
	if err != nil && ctx.Err() == nil {
		c.next = now.Add(30 * time.Second)
		if !errors.Is(err, errWorkDirBusy) {
			slog.Warn("排程備份啟動失敗，稍後再試", "error", err)
		}
		return
	}
	c.next = nextDaily(c.state.Schedule, now, c.zone)
}

func (c *controller) schedule(ctx context.Context) {
	for ctx.Err() == nil {
		c.mu.Lock()
		next := c.next
		c.mu.Unlock()
		var timer *time.Timer
		var tick <-chan time.Time
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-c.wake:
		case <-tick:
			c.runDue(ctx, next)
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (c *controller) refreshSnapshots(ctx context.Context) {
	c.mu.Lock()
	c.flushLocked()
	lastRun := c.state.LastRun
	c.mu.Unlock()
	if lastRun != nil && lastRun.Status == resticcontrol.Running {
		return
	}
	check, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := c.snapshots(check, completeTag)
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.LastRun != lastRun {
		return // The backup owns the newer snapshot list.
	}
	if err != nil {
		if c.availability != resticcontrol.RepositoryUnavailable {
			slog.Warn("Restic 快照清單暫時無法更新", "error", err)
		}
		c.availability = resticcontrol.RepositoryUnavailable
		return
	}
	snapshots := []resticcontrol.Snapshot{}
	for _, entry := range list {
		if snapshot, ok := snapshotInfo(entry); ok {
			snapshots = append(snapshots, snapshot)
			if lastRun != nil && lastRun.Status == resticcontrol.Failed &&
				slices.Contains(entry.Tags, managedRunTag(lastRun.ID)) {
				run := *lastRun
				run.Status, run.SnapshotID, run.Message = resticcontrol.Succeeded, snapshot.ID, ""
				c.state.LastRun = &run
				c.dirty = true
			}
		}
	}
	verified := latestSnapshots(snapshots)
	if !slices.Equal(c.state.Snapshots, verified) {
		c.state.Snapshots = verified
		c.dirty = true
	}
	c.flushLocked()
	c.availability = resticcontrol.Ready
}

func snapshotInfo(entry resticSnapshot) (resticcontrol.Snapshot, bool) {
	stamp, err := time.Parse(time.RFC3339Nano, entry.Time)
	return resticcontrol.Snapshot{ID: entry.ID, Time: stamp.UTC()},
		err == nil && fullDigest(entry.ID) && slices.Contains(entry.Tags, completeTag)
}

func latestSnapshots(list []resticcontrol.Snapshot) []resticcontrol.Snapshot {
	slices.SortFunc(list, func(a, b resticcontrol.Snapshot) int {
		return b.Time.Compare(a.Time)
	})
	seen := make(map[string]bool, len(list))
	latest := make([]resticcontrol.Snapshot, 0, min(len(list), resticcontrol.MaxSnapshots))
	for _, entry := range list {
		if !seen[entry.ID] {
			seen[entry.ID] = true
			latest = append(latest, entry)
		}
		if len(latest) == resticcontrol.MaxSnapshots {
			break
		}
	}
	return latest
}
