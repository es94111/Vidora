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

// SetAutoUpdate flips the switch atomically.
func SetAutoUpdate(stateDir string, enabled bool) error {
	healSharedDir(stateDir)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return err
	}
	value := "0\n"
	if enabled {
		value = "1\n"
	}
	path := filepath.Join(stateDir, "auto-update.enabled")
	temp, err := os.CreateTemp(stateDir, ".auto-update-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	// Readable across the uids that share the state volume (the root recovery
	// watch and the app's `vidora` user).
	if err := temp.Chmod(sharedStateMode); err != nil {
		temp.Close()
		os.Remove(tempName)
		return err
	}
	if _, err := temp.WriteString(value); err != nil {
		temp.Close()
		os.Remove(tempName)
		return err
	}
	if err := temp.Close(); err != nil {
		os.Remove(tempName)
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		os.Remove(tempName)
		return err
	}
	return nil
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
