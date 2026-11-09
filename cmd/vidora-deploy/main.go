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
	"context"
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

// verifyPinnedDigest binds the approved pin to the reference's CURRENT content
// (CodeReview #2): the digest the registry serves for the tag right now must
// equal the approved ImageID. A forged request naming another digest in the
// repository, or a tag re-pushed after approval, both fail this comparison.
// Verification goes through the engine socket API — the runtime image has no
// docker CLI (CodeReview #2-1).
func verifyPinnedDigest(engine deploy.Engine, reference, imageID string) error {
	if imageID == "" {
		return nil
	}
	resolver, ok := engine.(deploy.DigestResolver)
	if !ok {
		return fmt.Errorf("更新引擎無法解析映像 digest，拒絕以未驗證的內容安裝（%s）", reference)
	}
	digest, err := resolver.ResolveDigest(context.Background(), reference)
	if err != nil {
		return fmt.Errorf("無法驗證映像 digest（%s）；請重新檢查更新", reference)
	}
	if digest != imageID {
		return fmt.Errorf("映像內容與核准的 digest 不符（%s 目前為 %s）；請重新檢查更新", reference, digest)
	}
	return nil
}

// runPending is the deploy-recover keeper's per-tick hand-off executor (runbook
// §7): the admin console queues an update request in the state volume, this
// command — running where the engine and edge sockets live — admits the image,
// runs the full update transaction and records the outcome in the same
// document. The document is app-writable and therefore untrusted: admission
// runs on every execution path, and a request only continues the transaction
// its own id began (a foreign live transaction is left alone, a foreign
// terminal one is irrelevant).
func runPending(controller *deploy.Controller, stager deploy.Stager, hooks deploy.Hooks) {
	stateDir := controller.Settings.StateDir
	deploy.EnsureSharedState(stateDir)
	request, err := deploy.ReadRequest(stateDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", err)
		os.Exit(1)
	}
	if request == nil || !request.Live() {
		return
	}
	// Admission runs for every live document — a forged one cannot skip the
	// gate by arriving already "running".
	if err := deploy.AdmitRequestImage(request.Image,
		os.Getenv("VIDORA_DEPLOY_TARGET_IMAGE"),
		os.Getenv("VIDORA_UPDATE_REPOSITORY"),
		os.Getenv("VIDORA_UPDATE_ALLOW")); err != nil {
		settleRequest(stateDir, request, nil, err)
		return
	}
	if err := deploy.AdmitRequestImageID(request.ImageID); err != nil {
		settleRequest(stateDir, request, nil, err)
		return
	}
	// pin 必填（CodeReview #3-1）：偽造請求「省略」image_id 不得退回信任 tag
	// 當下內容。唯一例外是部署設定自己固定的可變 tag——那是操作者的明示選擇。
	if request.ImageID == "" {
		pinned := strings.TrimSpace(os.Getenv("VIDORA_DEPLOY_TARGET_IMAGE"))
		if pinned == "" || request.Image != pinned {
			settleRequest(stateDir, request, nil,
				fmt.Errorf("請求缺少映像 digest 綁定（image_id）；請重新檢查更新"))
			return
		}
	}
	// The request file is app-writable, so ImageID alone is not proof
	// (審查 Alert 1): it must equal the digest the registry currently serves
	// for the approved reference — a forged or stale pin cannot install
	// arbitrary content, and a tag re-pushed after approval is refused.
	if err := verifyPinnedDigest(controller.Engine, request.Image, request.ImageID); err != nil {
		settleRequest(stateDir, request, nil, err)
		return
	}
	// A run that never settled must not block the panel for ever (審查 B8):
	// the pull timeout is 30 minutes, so two hours means the driver is gone.
	if request.Status == deploy.RequestRunning && request.StartedAt != "" {
		if started, parseErr := time.Parse(time.RFC3339, request.StartedAt); parseErr == nil &&
			time.Since(started) > 2*time.Hour {
			// Force the verdict: settleRequest keeps "running" beside a live
			// journal of the same id, which is exactly this stuck case (審查
			// B8/#1)。直接以 failed 結案，解除面板的永久 409。
			request.Status = deploy.RequestFailed
			request.Message = fmt.Sprintf("更新執行逾時（%s 起無回應）；請重新檢查更新。", request.StartedAt)
			request.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			if saveErr := deploy.SaveRequest(stateDir, request); saveErr != nil {
				fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", saveErr)
			}
			return
		}
	}
	hooks.TxnID = request.ID
	if request.Status == deploy.RequestRunning {
		if open, loadErr := deploy.NewJournalStore(stateDir).Load(); loadErr == nil && open != nil {
			if open.TxnID == request.ID {
				if deploy.TerminalPhase(open.Phase) {
					// This request's own run already reached its end (the
					// keeper died before settling): record that outcome —
					// never redeploy for it.
					settleRequest(stateDir, request, open, nil)
					return
				}
				// The request's own transaction was interrupted: complete or
				// roll it back (the flock refuses while its driver lives).
				journal, runErr := controller.Resume(stager, hooks)
				printJournal(journal)
				if errors.Is(runErr, deploy.ErrBusy) {
					return
				}
				settleRequest(stateDir, request, journal, runErr)
				return
			}
			if !deploy.TerminalPhase(open.Phase) {
				// A foreign driver owns a live transaction — leave it alone;
				// the next tick re-tries this request.
				return
			}
		}
	} else {
		request.Status = deploy.RequestRunning
		request.StartedAt = time.Now().UTC().Format(time.RFC3339)
		request.Message = "正在執行零中斷更新：" + request.Image
		if err := deploy.SaveRequest(stateDir, request); err != nil {
			fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", err)
			os.Exit(1)
		}
	}
	// Install by the approved digest when one was pinned: re-pushing the tag
	// cannot swap the artifact after approval (審查 B1).
	journal, runErr := update(controller, stager, hooks, request.PullReference())
	printJournal(journal)
	if errors.Is(runErr, deploy.ErrBusy) || errors.Is(runErr, deploy.ErrTransactionOpen) {
		// Another driver owns the transaction: the flock refused us and the
		// next tick re-tries without disturbing it.
		return
	}
	settleRequest(stateDir, request, journal, runErr)
}

// settleRequest records the run's terminal outcome in the same document the
// panel reads, so a failed run never looks like nothing happened. This
// request's own terminal journal is the verdict of record — even when a crash
// meant a later tick re-derived it — and an own journal left open keeps the
// request running for that continuation.
func settleRequest(stateDir string, request *deploy.Request, journal *deploy.Journal, err error) {
	if journal == nil || journal.TxnID != request.ID {
		if loaded, loadErr := deploy.NewJournalStore(stateDir).Load(); loadErr == nil &&
			loaded != nil && loaded.TxnID == request.ID {
			journal = loaded
		}
	}
	if journal != nil && journal.TxnID == request.ID && !deploy.TerminalPhase(journal.Phase) {
		// The transaction is still open (a hard stop mid-run): keep the
		// request running; the next tick re-derives its continuation.
		return
	}
	status, message := deploy.RequestFailed, ""
	switch {
	case journal != nil && journal.TxnID == request.ID:
		switch journal.Phase {
		case deploy.PhaseCommitted, deploy.PhaseDeferred:
			status = deploy.RequestDone
		case deploy.PhaseRolledBack:
			message = journal.LastError
			if message == "" {
				message = "已回切 " + journal.From + "；切換後寫入保留"
			}
		default:
			message = journal.LastError
		}
	case err != nil:
		message = err.Error()
		fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", err)
	default:
		status = deploy.RequestDone
	}
	request.Status = status
	request.Message = message
	request.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	if saveErr := deploy.SaveRequest(stateDir, request); saveErr != nil {
		fmt.Fprintln(os.Stderr, "vidora-deploy run-pending:", saveErr)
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
