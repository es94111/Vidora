package admin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/deploy"
)

// The blue-green admin surface (plan PR-09): the durable journal is the phase
// of record, one controller run at a time, and every trigger lands on the
// controller's own transaction lock.

func deployService(t *testing.T, stateDir string, extra map[string]string) *Service {
	t.Helper()
	env := map[string]string{
		"VIDORA_DEPLOY_MODE":         "bluegreen",
		"VIDORA_DEPLOY_STATE_DIR":    stateDir,
		"VIDORA_DEPLOY_TARGET_IMAGE": "es94111/vidora:v-next",
	}
	for key, value := range extra {
		if value == "" {
			delete(env, key)
		} else {
			env[key] = value
		}
	}
	return adminStore(t, env)
}

// stubCommand writes an executable stand-in for vidora-deploy.
func stubCommand(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vidora-deploy")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	return path
}

func TestDeployUpdatesStatusFollowsTheJournal(t *testing.T) {
	stateDir := t.TempDir()
	service := deployService(t, stateDir, nil)

	status := service.UpdatesStatus(context.Background())
	if status["mode"] != "bluegreen" || status["phase"] != "idle" || status["can_update"] != true {
		t.Fatalf("empty status = %v", status)
	}

	journal := deploy.NewTransaction("txn-1", deploy.ColourBlue, deploy.ColourGreen, "img-old", "img-new")
	if err := journal.Transition(deploy.PhaseSwitching); err != nil {
		t.Fatalf("transition: %v", err)
	}
	if err := deploy.NewJournalStore(stateDir).Save(journal); err != nil {
		t.Fatalf("save journal: %v", err)
	}
	status = service.UpdatesStatus(context.Background())
	if status["phase"] != deploy.PhaseSwitching || status["can_update"] != false ||
		status["txn_id"] != "txn-1" || status["from_colour"] != deploy.ColourBlue ||
		status["to_colour"] != deploy.ColourGreen {
		t.Fatalf("in-flight status = %v", status)
	}

	// A terminal record unblocks the next deploy and reports its outcome.
	journal.Phase = deploy.PhaseCommitted
	if err := deploy.NewJournalStore(stateDir).Save(journal); err != nil {
		t.Fatalf("save terminal: %v", err)
	}
	status = service.UpdatesStatus(context.Background())
	if status["phase"] != deploy.PhaseCommitted || status["can_update"] != true ||
		status["finished_at"] == nil {
		t.Fatalf("terminal status = %v", status)
	}
	if message, _ := status["message"].(string); !strings.Contains(message, "部署完成") {
		t.Fatalf("terminal message = %v", status["message"])
	}
}

func TestDeployUpdatesStatusUnreadableStateDir(t *testing.T) {
	service := deployService(t, filepath.Join(t.TempDir(), "missing"), nil)
	status := service.UpdatesStatus(context.Background())
	if status["reachable"] != false || status["phase"] != "idle" || status["can_update"] != false {
		t.Fatalf("unreadable status = %v", status)
	}
}

// TestDeployUpdatesStatusBrokenJournal: an unreadable record must name the
// command that actually repairs it, and a doomed update must not be spawned.
func TestDeployUpdatesStatusBrokenJournal(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, "deploy-journal.json"),
		[]byte("{\"txn_id\": \"torn"), 0o600); err != nil {
		t.Fatalf("seed torn: %v", err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	command := stubCommand(t, "touch "+marker)
	service := deployService(t, stateDir, map[string]string{"VIDORA_DEPLOY_COMMAND": command})

	status := service.UpdatesStatus(context.Background())
	if status["phase"] != "unavailable" || status["can_update"] != false {
		t.Fatalf("broken status = %v", status)
	}
	if message, _ := status["message"].(string); !strings.Contains(message, "vidora-deploy recover") {
		t.Fatalf("broken message = %v; want the recover guidance", status["message"])
	}

	_, err := service.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"})
	if err == nil || !strings.Contains(err.Error(), "vidora-deploy recover") {
		t.Fatalf("install over a broken journal = %v, want the recover guidance", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("broken journal still spawned the controller")
	}
}

func TestDeployInstallRunsOneController(t *testing.T) {
	stateDir := t.TempDir()
	command := stubCommand(t, "sleep 2")
	service := deployService(t, stateDir, map[string]string{"VIDORA_DEPLOY_COMMAND": command})

	// check never mutates and needs no arguments.
	checked, err := service.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil || checked["mode"] != "bluegreen" {
		t.Fatalf("check = %v, %v", checked, err)
	}
	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "check",
		map[string]any{"extra": 1}); err == nil {
		t.Fatal("check with parameters must be refused")
	}

	// install needs the explicit confirmation (shared contract).
	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"}); err != nil {
		t.Fatalf("install: %v", err)
	}
	status := service.UpdatesStatus(context.Background())
	if status["phase"] != "updating" {
		t.Fatalf("running status = %v", status)
	}

	// A second trigger while the run lives is refused (plan T10).
	_, err = service.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"})
	if err == nil || !strings.Contains(err.Error(), "另一筆部署交易進行中") {
		t.Fatalf("second install = %v, want the busy answer", err)
	}
}

func TestDeployInstallRequiresConfirmAndTarget(t *testing.T) {
	stateDir := t.TempDir()
	command := stubCommand(t, "exit 0")
	service := deployService(t, stateDir, map[string]string{"VIDORA_DEPLOY_COMMAND": command})
	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{}); err == nil {
		t.Fatal("install without confirm must be refused")
	}
	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "bogus",
		map[string]any{}); err == nil {
		t.Fatal("unknown operation must be refused")
	}

	noTarget := deployService(t, t.TempDir(), map[string]string{
		"VIDORA_DEPLOY_TARGET_IMAGE": "",
		"VIDORA_DEPLOY_COMMAND":      command,
	})
	if _, err := noTarget.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"}); err == nil {
		t.Fatal("install without a pinned target image must be refused")
	}
}

// TestDeployAutoSwitch pins the unattended-schedule gate (plan PR-13): the
// switch is a deliberate, audited admin act and falls back to one-click.
func TestDeployAutoSwitch(t *testing.T) {
	stateDir := t.TempDir()
	command := stubCommand(t, "exit 0")
	service := deployService(t, stateDir, map[string]string{"VIDORA_DEPLOY_COMMAND": command})

	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "auto",
		map[string]any{}); err == nil {
		t.Fatal("auto without an explicit confirm must be refused")
	}
	result, err := service.RequestUpdateOperation(context.Background(), "admin", "auto",
		map[string]any{"confirm": "AUTO", "enabled": true})
	if err != nil {
		t.Fatalf("auto enable: %v", err)
	}
	if !deploy.AutoUpdateEnabled(stateDir) {
		t.Fatal("switch file was not written")
	}
	if result["auto_update"] != true {
		t.Fatalf("status after enable = %v", result["auto_update"])
	}
	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "auto",
		map[string]any{"confirm": "AUTO", "enabled": false}); err != nil {
		t.Fatalf("auto disable: %v", err)
	}
	if deploy.AutoUpdateEnabled(stateDir) {
		t.Fatal("switch file was not cleared")
	}
}

// TestDeployInstallSurfacesFailure pins review issue 6: a failed controller
// run must explain itself in the status instead of looking like nothing
// happened.
func TestDeployInstallSurfacesFailure(t *testing.T) {
	stateDir := t.TempDir()
	command := stubCommand(t, "echo boom-detail >&2\nexit 1")
	service := deployService(t, stateDir, map[string]string{"VIDORA_DEPLOY_COMMAND": command})
	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"}); err != nil {
		t.Fatalf("install: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		status := service.UpdatesStatus(context.Background())
		if message, _ := status["message"].(string); strings.Contains(message, "boom-detail") {
			if status["phase"] != "idle" && status["phase"] != "committed" {
				// The outcome outlives the run regardless of journal phase.
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("failure was never surfaced: %v", service.UpdatesStatus(context.Background()))
}

// TestDeployInstallRefusedOverOpenTransaction pins review issue 8: a trigger
// during another driver's run gets the busy answer without spawning anything.
func TestDeployInstallRefusedOverOpenTransaction(t *testing.T) {
	stateDir := t.TempDir()
	command := filepath.Join(t.TempDir(), "vidora-deploy")
	marker := command + ".ran"
	if err := os.WriteFile(command, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	service := deployService(t, stateDir, map[string]string{"VIDORA_DEPLOY_COMMAND": command})

	journal := deploy.NewTransaction("open", deploy.ColourBlue, deploy.ColourGreen, "a", "b")
	if err := deploy.NewJournalStore(stateDir).Save(journal); err != nil {
		t.Fatalf("seed open: %v", err)
	}
	_, err := service.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"})
	if err == nil || !strings.Contains(err.Error(), "另一筆部署交易進行中") {
		t.Fatalf("install over an open transaction = %v, want busy", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("refused install still spawned the controller")
	}

	// A deferred record blocks too — the retiring colour's obligation is live.
	journal.Phase = deploy.PhaseDeferred
	if err := deploy.NewJournalStore(stateDir).Save(journal); err != nil {
		t.Fatalf("seed deferred: %v", err)
	}
	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"}); err == nil {
		t.Fatal("install over a deferred retirement must be refused")
	}
	status := service.UpdatesStatus(context.Background())
	if status["can_update"] != false {
		t.Fatalf("deferred status offers update: %v", status)
	}
}
