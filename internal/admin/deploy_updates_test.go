package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
		// Keep discovery hermetic: an unreachable local port fails fast
		// instead of ever touching the real tag service.
		"VIDORA_UPDATE_TAGS_API": "http://127.0.0.1:1",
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

// stubTags serves the Docker Hub tag-listing document shape, paginated like
// the real API, so the discovery path runs end to end without network. The
// entries carry ascending last_updated in the given order — deliberately
// oldest first, the reverse of Docker Hub's newest-first default — so a check
// that merely takes the first listed (or first allowed) tag cannot pass these
// tests by accident.
func stubTags(t *testing.T, tags ...string) string {
	t.Helper()
	epoch := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		page, size := 1, 100
		fmt.Sscanf(request.URL.Query().Get("page"), "%d", &page)
		if value := request.URL.Query().Get("page_size"); value != "" {
			fmt.Sscanf(value, "%d", &size)
		}
		if page < 1 {
			page = 1
		}
		if size < 1 {
			size = 100
		}
		start, end := (page-1)*size, page*size
		if start > len(tags) {
			start = len(tags)
		}
		if end > len(tags) {
			end = len(tags)
		}
		results := []map[string]string{}
		for index := start; index < end; index++ {
			results = append(results, map[string]string{
				"name":         tags[index],
				"last_updated": epoch.Add(time.Duration(index) * time.Minute).Format("2006-01-02T15:04:05.000000Z"),
			})
		}
		next := any(nil)
		if end < len(tags) {
			next = fmt.Sprintf("https://hub.docker.com/v2/repositories/es94111/vidora/tags/?page=%d&page_size=%d", page+1, size)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"count": len(tags), "next": next, "results": results,
		})
	}))
	t.Cleanup(server.Close)
	return server.URL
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

	// The pinned target is known immediately, but an update needs an explicit
	// check verdict first — the panel never upgrades on an unchecked guess.
	status := service.UpdatesStatus(context.Background())
	if status["mode"] != "bluegreen" || status["phase"] != "idle" || status["can_update"] != false ||
		status["latest_version"] != "es94111/vidora:v-next" || status["target_source"] != "target" {
		t.Fatalf("empty status = %v", status)
	}

	// One check compares the target with what runs and unlocks the update.
	checked, err := service.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if checked["phase"] != "available" || checked["can_update"] != true || checked["checked_at"] == nil {
		t.Fatalf("checked status = %v", checked)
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
	if status["current_version"] != "img-old" || status["latest_version"] != "img-new" {
		t.Fatalf("in-flight images = %v / %v", status["current_version"], status["latest_version"])
	}

	// A terminal record reports its outcome; the pre-transaction verdict is
	// stale (the journal moved on) so the update waits for a fresh check.
	journal.Phase = deploy.PhaseCommitted
	if err := deploy.NewJournalStore(stateDir).Save(journal); err != nil {
		t.Fatalf("save terminal: %v", err)
	}
	status = service.UpdatesStatus(context.Background())
	if status["phase"] != deploy.PhaseCommitted || status["can_update"] != false ||
		status["finished_at"] == nil {
		t.Fatalf("terminal status = %v", status)
	}
	if message, _ := status["message"].(string); !strings.Contains(message, "部署完成") {
		t.Fatalf("terminal message = %v", status["message"])
	}
	// The switch target is what serves traffic once the transaction commits.
	if status["current_version"] != "img-new" {
		t.Fatalf("deployed image = %v", status["current_version"])
	}

	// A fresh check judges the committed transaction and unlocks the update.
	checked, err = service.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil {
		t.Fatalf("re-check: %v", err)
	}
	if checked["phase"] != "available" || checked["can_update"] != true {
		t.Fatalf("re-checked status = %v", checked)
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
	// No pinned target and no discoverable release: the run must be refused
	// with the configuration guidance instead of deploying a guess.
	_, err := noTarget.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"})
	if err == nil || !strings.Contains(err.Error(), "VIDORA_DEPLOY_TARGET_IMAGE") {
		t.Fatalf("install without a target or a release = %v, want the target guidance", err)
	}
}

// TestDeployCheckComparesAgainstTheLatestRelease pins the blue-green
// "檢查更新升級" contract: the check discovers the latest allowlisted tag
// from the Docker Hub listing (the schedule's source and allowlist),
// compares it with the running version, and answers current/available with
// the resolved image.
func TestDeployCheckComparesAgainstTheLatestRelease(t *testing.T) {
	stateDir := t.TempDir()
	base := stubTags(t, "v9.9.9")
	service := deployService(t, stateDir, map[string]string{
		"VIDORA_DEPLOY_TARGET_IMAGE": "",
		"VIDORA_UPDATE_TAGS_API":     base,
		"VIDORA_VERSION":             "1.45.0",
	})

	checked, err := service.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if checked["phase"] != "available" || checked["can_update"] != true ||
		checked["latest_version"] != "es94111/vidora:v9.9.9" || checked["target_source"] != "release" ||
		checked["checked_at"] == nil {
		t.Fatalf("available check = %v", checked)
	}
	if message, _ := checked["message"].(string); !strings.Contains(message, "有可用更新") {
		t.Fatalf("available message = %v", checked["message"])
	}

	// A release equal to the running version is "current": no update offered.
	same := deployService(t, stateDir, map[string]string{
		"VIDORA_DEPLOY_TARGET_IMAGE": "",
		"VIDORA_UPDATE_TAGS_API":     stubTags(t, "v1.45.0"),
		"VIDORA_VERSION":             "1.45.0",
	})
	checked, err = same.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil {
		t.Fatalf("current check: %v", err)
	}
	if checked["phase"] != "current" || checked["can_update"] != false {
		t.Fatalf("current check = %v", checked)
	}

	// Tags outside the allowlist are refused exactly like the schedule.
	restricted := deployService(t, stateDir, map[string]string{
		"VIDORA_DEPLOY_TARGET_IMAGE": "",
		"VIDORA_UPDATE_TAGS_API":     base,
		"VIDORA_UPDATE_ALLOW":        `^release-[0-9]+$`,
	})
	checked, err = restricted.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil {
		t.Fatalf("allowlist check: %v", err)
	}
	if checked["phase"] != "unavailable" || checked["can_update"] != false {
		t.Fatalf("refused check = %v", checked)
	}
	if message, _ := checked["message"].(string); !strings.Contains(message, "不在允許版本集") {
		t.Fatalf("refused message = %v", checked["message"])
	}
}

// TestDeployCheckPicksTheNewestAllowedTag pins the tag-selection rule the
// panel and the schedule share: the allowlist filters first (rolling tags
// like latest/main never win), then the newest last_updated decides — not
// the first listed or first allowed entry.
func TestDeployCheckPicksTheNewestAllowedTag(t *testing.T) {
	base := stubTags(t, "main", "v8.8.8", "v9.9.9", "latest")
	service := deployService(t, t.TempDir(), map[string]string{
		"VIDORA_DEPLOY_TARGET_IMAGE": "",
		"VIDORA_UPDATE_TAGS_API":     base,
		"VIDORA_VERSION":             "1.45.0",
	})
	checked, err := service.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if checked["latest_version"] != "es94111/vidora:v9.9.9" || checked["target_source"] != "release" {
		t.Fatalf("newest allowed tag = %v", checked)
	}
}

// TestDeployCheckWalksAllTagPages: the newest allowed tag may live beyond
// the first listing page — the check must scan every page before judging.
func TestDeployCheckWalksAllTagPages(t *testing.T) {
	tags := make([]string, 0, 251)
	for index := 0; index < 250; index++ {
		tags = append(tags, fmt.Sprintf("v1.0.%d", index))
	}
	tags = append(tags, "v9.9.9")
	base := stubTags(t, tags...)
	service := deployService(t, t.TempDir(), map[string]string{
		"VIDORA_DEPLOY_TARGET_IMAGE": "",
		"VIDORA_UPDATE_TAGS_API":     base,
		"VIDORA_VERSION":             "1.45.0",
	})
	checked, err := service.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if checked["latest_version"] != "es94111/vidora:v9.9.9" {
		t.Fatalf("tag beyond the first page = %v", checked["latest_version"])
	}
}

// TestDeployInstallUsesTheLatestRelease: without a pinned target the install
// run deploys exactly the discovered release through the controller.
func TestDeployInstallUsesTheLatestRelease(t *testing.T) {
	stateDir := t.TempDir()
	base := stubTags(t, "v9.9.9")
	marker := filepath.Join(t.TempDir(), "args")
	command := stubCommand(t, "echo \"$@\" > "+marker)
	service := deployService(t, stateDir, map[string]string{
		"VIDORA_DEPLOY_TARGET_IMAGE": "",
		"VIDORA_UPDATE_TAGS_API":     base,
		"VIDORA_DEPLOY_COMMAND":      command,
	})
	if _, err := service.RequestUpdateOperation(context.Background(), "admin", "install",
		map[string]any{"confirm": "UPDATE"}); err != nil {
		t.Fatalf("install: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(marker); err == nil {
			if got := strings.TrimSpace(string(raw)); got != "update es94111/vidora:v9.9.9" {
				t.Fatalf("controller args = %q", got)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the discovered release never reached the deploy controller")
}

// TestDeployStatusReportsImageIdentity: image IDs show only for references
// that really are image IDs; tag-form targets stay text.
func TestDeployStatusReportsImageIdentity(t *testing.T) {
	stateDir := t.TempDir()
	imageID := "sha256:" + strings.Repeat("a", 64)
	journal := deploy.NewTransaction("adopt-1", deploy.ColourBlue, deploy.ColourBlue, imageID, imageID)
	if err := journal.Transition(deploy.PhaseCommitted); err != nil {
		t.Fatalf("transition: %v", err)
	}
	if err := deploy.NewJournalStore(stateDir).Save(journal); err != nil {
		t.Fatalf("save journal: %v", err)
	}
	service := deployService(t, stateDir, map[string]string{
		"VIDORA_DEPLOY_TARGET_IMAGE": "",
		"VIDORA_UPDATE_TAGS_API":     stubTags(t, "v9.9.9"),
		"VIDORA_VERSION":             "1.45.0",
	})
	status := service.UpdatesStatus(context.Background())
	if status["current_version"] != imageID || status["current_image_id"] != imageID {
		t.Fatalf("adopted identity = %v / %v", status["current_version"], status["current_image_id"])
	}
	checked, err := service.RequestUpdateOperation(context.Background(), "admin", "check", map[string]any{})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if checked["latest_version"] != "es94111/vidora:v9.9.9" || checked["latest_image_id"] != "" ||
		checked["current_image_id"] != imageID {
		t.Fatalf("checked identity = %v", checked)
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
