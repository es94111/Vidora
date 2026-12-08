// Package resticcontrol defines the interface to the independent backup worker.
package resticcontrol

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

const (
	StatusPath   = "/restic"
	SchedulePath = "/restic/schedule"
	RunPath      = "/restic/run"
	TokenEnv     = "VIDORA_RESTIC_CONTROL_TOKEN"
	URLEnv       = "VIDORA_RESTIC_CONTROL_URL"
	TimeZone     = "Asia/Taipei"
	DefaultTime  = "23:40"
	MaxSnapshots = 20
)

type Availability string

const (
	Unconfigured          Availability = "unconfigured"
	WorkerUnavailable     Availability = "worker_unavailable"
	Checking              Availability = "checking"
	RepositoryUnavailable Availability = "repository_unavailable"
	Ready                 Availability = "ready"
)

type Schedule struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
}

func (s Schedule) Validate() error {
	parsed, err := time.Parse("15:04", s.Time)
	if err != nil || parsed.Format("15:04") != s.Time {
		return errors.New("每日時間須為 24 小時制的 HH:MM")
	}
	return nil
}

func ReadSchedule(r io.Reader) (Schedule, error) {
	var input struct {
		Enabled *bool  `json:"enabled"`
		Time    string `json:"time"`
	}
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Enabled == nil {
		return Schedule{}, errors.New("請提供排程啟用狀態與每日時間")
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return Schedule{}, errors.New("無法讀取排程設定")
	}
	schedule := Schedule{Enabled: *input.Enabled, Time: input.Time}
	return schedule, schedule.Validate()
}

type RunStatus string

const (
	Running   RunStatus = "running"
	Succeeded RunStatus = "succeeded"
	Failed    RunStatus = "failed"
)

type Run struct {
	ID         string     `json:"id"`
	Trigger    string     `json:"trigger"`
	Status     RunStatus  `json:"status"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	SnapshotID string     `json:"snapshot_id,omitempty"`
	Message    string     `json:"message,omitempty"`
}

type Snapshot struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
}

type Status struct {
	Availability Availability `json:"availability"`
	Timezone     string       `json:"timezone"`
	Schedule     *Schedule    `json:"schedule,omitempty"`
	NextRunAt    *time.Time   `json:"next_run_at,omitempty"`
	LastRun      *Run         `json:"last_run,omitempty"`
	Snapshots    []Snapshot   `json:"snapshots"`
}

func EmptyStatus(availability Availability) Status {
	return Status{Availability: availability, Timezone: TimeZone, Snapshots: []Snapshot{}}
}

// ValidToken checks the shape shared by the two independently configured services.
func ValidToken(token string) bool {
	return len(token) >= 32 && len(token) <= 256 && strings.IndexFunc(token, func(r rune) bool {
		return r <= ' ' || r > '~'
	}) < 0
}
