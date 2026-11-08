package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The unattended-schedule switch (plan PR-13): an explicit marker in the state
// volume. The admin console and `vidora-deploy auto` write it; the schedule
// script refuses to run without it — enabling automation is always a
// deliberate act, disabling falls back to one-click updates immediately.

// SetAutoUpdate flips the switch with one lock-serialised write of the shared
// 0666 marker (pre-created by EnsureSharedState, so both the root keeper and
// the app's `vidora` user can publish it).
func SetAutoUpdate(stateDir string, enabled bool) error {
	value := []byte("0\n")
	if enabled {
		value = []byte("1\n")
	}
	return writeSharedState(stateDir, "auto-update.enabled", value)
}

// AutoUpdateEnabled reports whether the schedule may act. A missing marker is
// disabled — automation never starts by default.
func AutoUpdateEnabled(stateDir string) bool {
	path := filepath.Join(stateDir, "auto-update.enabled")
	healSharedMode(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(raw)) == "1"
}

// ErrAutoSwitch reports an unknown switch command.
var ErrAutoSwitch = errors.New("用法：vidora-deploy auto enable|disable|status")
