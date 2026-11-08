// Command vidora-deploy is the blue-green deployment controller (plan PR-07).
// It owns the durable deployment transaction: one lock, one journal, and a
// reconcile that rebuilds the true active colour from the journal, Docker and
// the HAProxy runtime. Phase 2 (PR-08) drives the actual switch through the
// same core.
//
//	vidora-deploy status     # read-only picture + classification
//	vidora-deploy reconcile  # alias of status (both are read-only)
//	vidora-deploy recover    # apply the deterministic repair, idempotent
//	vidora-deploy resume     # continue an interrupted transaction to its end
//	vidora-deploy update IMG # full zero-downtime update to one pinned image
//	vidora-deploy check IMG  # compatibility gate for an image, no data touched
//	vidora-deploy run-pending # run the panel's queued update request, if any
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/compat"
	"github.com/es94111/vidora/internal/deploy"
)

func main() {
	settings := deploy.DefaultSettings(strings.TrimSpace(os.Getenv("VIDORA_DEPLOY_STATE_DIR")))
	if settings.StateDir == "" {
		settings.StateDir = "/state"
	}
	engine := deploy.NewDockerEngine(envOr("VIDORA_DOCKER_SOCKET", "/var/run/docker.sock"))
	edge := deploy.NewEdgeSocket(
		envOr("VIDORA_HAPROXY_SOCKET", "/var/lib/haproxy/haproxy.sock"), settings.Backend)
	if value := strings.TrimSpace(os.Getenv("VIDORA_BLUE_CONTAINER")); value != "" {
		settings.BlueContainer = value
	}
	if value := strings.TrimSpace(os.Getenv("VIDORA_GREEN_CONTAINER")); value != "" {
		settings.GreenContainer = value
	}
	controller := deploy.New(settings, engine, edge)
	stager := &deploy.DockerStager{Engine: engine}
	hooks := deploy.Hooks{Webhook: strings.TrimSpace(os.Getenv("VIDORA_DEPLOY_WEBHOOK"))}

	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "status", "reconcile":
		report, err := controller.Reconcile()
		if err != nil {
			fatal(err)
		}
		fmt.Print(report.Render())
	case "recover":
		report, err := controller.Recover(stager)
		if err != nil {
			fmt.Print(report.Render())
			fatal(err)
		}
		fmt.Print(report.Render())
	case "adopt":
		if len(os.Args) < 3 {
			usage()
		}
		journal, err := controller.Adopt(os.Args[2], stager)
		if journal != nil {
			fmt.Printf("已登記現役顏色 %s（交易 %s）\n", journal.From, journal.TxnID)
		}
		if err != nil {
			fatal(err)
		}
	case "resume":
		journal, err := controller.Resume(stager, hooks)
		if journal != nil {
			fmt.Printf("交易 %s 結束於 %s（%s → %s）\n",
				journal.TxnID, journal.Phase, journal.From, journal.To)
		}
		if err != nil {
			fatal(err)
		}
	case "update":
		if len(os.Args) < 3 {
			usage()
		}
		journal, err := update(controller, stager, hooks, os.Args[2])
		printJournal(journal)
		if err != nil {
			fatal(err)
		}
	case "run-pending":
		runPending(controller, stager, hooks)
	case "auto":
		if len(os.Args) < 3 {
			fatal(deploy.ErrAutoSwitch)
		}
		switch os.Args[2] {
		case "enable":
			if err := deploy.SetAutoUpdate(settings.StateDir, true); err != nil {
				fatal(err)
			}
			fmt.Println("auto-update: enabled")
		case "disable":
			if err := deploy.SetAutoUpdate(settings.StateDir, false); err != nil {
				fatal(err)
			}
			fmt.Println("auto-update: disabled")
		case "status":
			if deploy.AutoUpdateEnabled(settings.StateDir) {
				fmt.Println("auto-update: enabled")
			} else {
				fmt.Println("auto-update: disabled")
			}
		default:
			fatal(deploy.ErrAutoSwitch)
		}
	case "check":
		if len(os.Args) < 3 {
			usage()
		}
		runCheck(controller, os.Args[2])
	default:
		usage()
	}
}

// update drives one complete zero-downtime update and returns the transaction
// it recorded. The verify hook proves the candidate answers readiness with the
// expected build identity before any traffic moves; the observe hook watches
// the new active's health for the configured window and triggers the rollback
// path on failure (plan T2/T11).
func update(controller *deploy.Controller, stager deploy.Stager, hooks deploy.Hooks, image string) (*deploy.Journal, error) {
	if err := controller.Engine.PullImage(image); err != nil {
		return nil, fmt.Errorf("拉取目標映像失敗：%w", err)
	}
	expected, err := deploy.LoadManifest(controller.Engine, image)
	if err != nil {
		return nil, fmt.Errorf("讀不到目標 manifest：%w", err)
	}
	baseURL := func(colour string) string {
		return "http://" + controller.Settings.Container(colour) + ":8000"
	}
	hooks.Verify = func(colour string) error {
		return verifyColour(baseURL(colour), expected.AppVersion, 60*time.Second)
	}
	observeSeconds := 60
	if raw := strings.TrimSpace(os.Getenv("VIDORA_DEPLOY_OBSERVE_SECONDS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 0 {
			observeSeconds = parsed
		}
	}
	hooks.Observe = func(colour string) error {
		return observeColour(baseURL(colour), time.Duration(observeSeconds)*time.Second)
	}
	return controller.Update(image, stager, hooks)
}

func printJournal(journal *deploy.Journal) {
	if journal != nil {
		fmt.Printf("交易 %s 結束於 %s（%s → %s）\n",
			journal.TxnID, journal.Phase, journal.From, journal.To)
	}
}

// runPending is the deploy-recover keeper's per-tick hand-off executor (runbook
// §7): the admin console queues an update request in the state volume, this
// command — running where the engine and edge sockets live — admits the image,
// runs the full update transaction and records the outcome in the same
// document. A request left "running" by a dead keeper resumes its own
// transaction; a lock held by another driver (CLI or schedule) is left alone
// and re-tried on the next tick.
func runPending(controller *deploy.Controller, stager deploy.Stager, hooks deploy.Hooks) {
	stateDir := controller.Settings.StateDir
	request, err := deploy.ReadRequest(stateDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", err)
		os.Exit(1)
	}
	if request == nil || !request.Live() {
		return
	}
	if request.Status == deploy.RequestPending {
		if err := deploy.AdmitRequestImage(request.Image,
			os.Getenv("VIDORA_DEPLOY_TARGET_IMAGE"),
			os.Getenv("VIDORA_UPDATE_REPOSITORY"),
			os.Getenv("VIDORA_UPDATE_ALLOW")); err != nil {
			settleRequest(stateDir, request, deploy.RequestFailed, err.Error())
			return
		}
		request.Status = deploy.RequestRunning
		request.Message = "正在執行零中斷更新：" + request.Image
		if err := deploy.SaveRequest(stateDir, request); err != nil {
			fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", err)
			os.Exit(1)
		}
	}
	var journal *deploy.Journal
	var runErr error
	if open, loadErr := deploy.NewJournalStore(stateDir).Load(); loadErr == nil && open != nil && !deploy.TerminalPhase(open.Phase) {
		journal, runErr = controller.Resume(stager, hooks)
	} else {
		journal, runErr = update(controller, stager, hooks, request.Image)
	}
	if errors.Is(runErr, deploy.ErrBusy) || errors.Is(runErr, deploy.ErrTransactionOpen) {
		// Another driver owns the transaction: the flock refused us and the
		// next tick re-tries without disturbing it.
		return
	}
	message := ""
	switch {
	case runErr != nil:
		message = runErr.Error()
	case journal != nil && journal.Phase == deploy.PhaseRolledBack:
		message = journal.LastError
		if message == "" {
			message = "已回切 " + journal.From + "；切換後寫入保留"
		}
	}
	printJournal(journal)
	if runErr != nil {
		fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", runErr)
	}
	if runErr != nil || message != "" {
		settleRequest(stateDir, request, deploy.RequestFailed, message)
		return
	}
	settleRequest(stateDir, request, deploy.RequestDone, "")
}

// settleRequest records the run's terminal outcome in the same document the
// panel reads, so a failed run never looks like nothing happened.
func settleRequest(stateDir string, request *deploy.Request, status, message string) {
	request.Status = status
	request.Message = message
	request.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	if err := deploy.SaveRequest(stateDir, request); err != nil {
		fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", err)
	}
}

// verifyColour polls readiness until the candidate answers, then pins its
// build identity against the target manifest.
func verifyColour(baseURL, expectedVersion string, deadline time.Duration) error {
	limit := time.Now().Add(deadline)
	client := &http.Client{Timeout: 5 * time.Second}
	for {
		response, err := client.Get(baseURL + "/readyz")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(limit) {
			return fmt.Errorf("候選 %s 未在期限內就緒", baseURL)
		}
		time.Sleep(500 * time.Millisecond)
	}
	response, err := client.Get(baseURL + "/api/compat")
	if err != nil {
		return fmt.Errorf("候選 manifest 讀取失敗：%w", err)
	}
	defer response.Body.Close()
	payload := struct {
		AppVersion string `json:"app_version"`
	}{}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return fmt.Errorf("候選 manifest 解析失敗：%w", err)
	}
	if payload.AppVersion != expectedVersion {
		return fmt.Errorf("候選版本 %q 與目標 %q 不符", payload.AppVersion, expectedVersion)
	}
	return nil
}

// observeColour watches the new active's health for the whole window; one
// failed poll triggers the rollback path while the old colour is alive.
func observeColour(baseURL string, window time.Duration) error {
	if window <= 0 {
		return nil
	}
	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		response, err := client.Get(baseURL + "/healthz")
		if err != nil {
			return fmt.Errorf("觀察期健康檢查失敗：%w", err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("觀察期健康檢查回應 %d", response.StatusCode)
		}
		time.Sleep(5 * time.Second)
	}
	return nil
}

// runCheck applies the compatibility gate to one target image. The verdict is
// printed as JSON so schedules can branch on it; no data is touched.
func runCheck(controller *deploy.Controller, image string) {
	currentImage := os.Getenv("VIDORA_CURRENT_IMAGE")
	if currentImage == "" {
		fmt.Fprintln(os.Stderr, "vidora-deploy check 需要 VIDORA_CURRENT_IMAGE（現役映像）")
		os.Exit(2)
	}
	current, err := deploy.LoadManifest(controller.Engine, currentImage)
	if err != nil {
		fatal(fmt.Errorf("讀不到現役 manifest：%w", err))
	}
	target, err := deploy.LoadManifest(controller.Engine, image)
	verdict := deploy.Check(current, targetOrMissing(target, err))
	encoded, _ := json.Marshal(map[string]any{
		"ok": verdict.OK, "note": verdict.Note, "image": image,
	})
	fmt.Println(string(encoded))
	if !verdict.OK {
		os.Exit(1)
	}
}

// targetOrMissing turns a missing manifest into a refused check.
func targetOrMissing(target *compat.Manifest, err error) *compat.Manifest {
	if err != nil {
		return nil
	}
	return target
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func usage() {
	fmt.Fprintln(os.Stderr, "用法：vidora-deploy status|recover|resume|adopt <colour>|update <image>|check <image>|run-pending")
	os.Exit(2)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "vidora-deploy:", err)
	os.Exit(1)
}
