package admin

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/deploy"
)

// Blue-green deployment updates (plan PR-09): the admin console drives the
// deploy controller instead of the in-place updater. The response keeps the
// updater's status shape so the frontend panel is shared; the extra fields
// (mode/txn/colours) let it render the transaction. Mutations queue a request
// document in the state volume (runbook §7); the root deploy-recover keeper
// runs it with `vidora-deploy run-pending`, whose flock is the single
// transaction — concurrent triggers surface its busy answer instead of
// starting a second run, and the app container never needs the Docker socket.

// deployMode reports whether this deployment routes updates through the
// deploy controller.
func (s *Service) deployMode() bool {
	return strings.TrimSpace(s.env("VIDORA_DEPLOY_MODE")) == "bluegreen"
}

func (s *Service) deployStateDir() string {
	if value := strings.TrimSpace(s.env("VIDORA_DEPLOY_STATE_DIR")); value != "" {
		return value
	}
	return "/state"
}

// deployCheck is the last explicit "檢查最新版" verdict: the resolved upgrade
// destination, when the check ran, and whether it differs from what runs.
// The verdict is scoped to the journal transaction it was judged against —
// once another transaction lands, what runs has changed and the verdict is
// stale. The update button follows this verdict: an update needs a check.
type deployCheck struct {
	Target    updateTarget
	At        string
	TxnID     string // the journal transaction the verdict was judged against
	Available bool
}

// journalTxID identifies the transaction a check is judged against; "" means
// no transaction has ever been recorded.
func journalTxID(journal *deploy.Journal) string {
	if journal == nil {
		return ""
	}
	return journal.TxnID
}

// deployedImage reports the image actually serving traffic under the
// journal's transaction: the switch moves traffic to ToImage before observe,
// and a rollback leaves FromImage serving.
func deployedImage(journal *deploy.Journal) string {
	if journal == nil {
		return ""
	}
	switch journal.Phase {
	case deploy.PhaseObserving, deploy.PhaseDraining, deploy.PhaseCommitting,
		deploy.PhaseCommitted, deploy.PhaseDeferred:
		return journal.ToImage
	default:
		return journal.FromImage
	}
}

// imageIdentity returns the value only when it is a Docker image ID
// (sha256:…); tag and digest references identify no single local image ID.
func imageIdentity(reference string) string {
	if updateImagePattern.MatchString(reference) {
		return reference
	}
	return ""
}

// deployCheckMessage states the verdict with both sides of the comparison.
func deployCheckMessage(checked *deployCheck, runningVersion string) string {
	if checked.Available {
		if runningVersion != "" {
			return "有可用更新：" + checked.Target.Image + "（執行中 " + runningVersion + "）。"
		}
		return "有可用更新：" + checked.Target.Image + "。"
	}
	if runningVersion != "" {
		return "目前版本 " + runningVersion + " 已是最新（" + checked.Target.Image + "）。"
	}
	return "目前映像已是最新（" + checked.Target.Image + "）。"
}

// deployUpdatesStatus is the never-throwing status read: the durable journal
// is the phase of record, plus this process's async run bookkeeping and the
// last explicit check verdict.
func (s *Service) deployUpdatesStatus() map[string]any {
	result := map[string]any{
		"mode":          "bluegreen",
		"configured":    true,
		"reachable":     false,
		"phase":         "idle",
		"can_update":    false,
		"message":       "尚無部署交易；可開始零中斷更新。",
		"app_version":   s.appVersion(),
		"build_commit":  s.buildCommit(),
		"update_source": "https://hub.docker.com/r/" + s.updateRepository(),
		"txn_id":        nil,
		"from_colour":   nil,
		"to_colour":     nil,
	}
	if _, err := os.Stat(s.deployStateDir()); err != nil {
		result["message"] = "找不到部署狀態目錄；請確認 VIDORA_DEPLOY_STATE_DIR 與 deploy-state volume。"
		return result
	}
	result["reachable"] = true

	s.deployMu.Lock()
	checked := s.deployChecked
	s.deployMu.Unlock()
	request, requestErr := deploy.ReadRequest(s.deployStateDir())

	journal, err := deploy.NewJournalStore(s.deployStateDir()).Load()
	if err != nil {
		result["phase"] = "unavailable"
		result["message"] = err.Error() + "；deploy-recover 看護會自動修復，或手動執行 vidora-deploy recover 封存損壞紀錄後重建狀態。"
		return result
	}
	if journal != nil {
		result["txn_id"] = journal.TxnID
		result["from_colour"] = journal.From
		result["to_colour"] = journal.To
		if deployed := deployedImage(journal); deployed != "" {
			result["current_version"] = deployed
			result["current_image_id"] = imageIdentity(deployed)
		}
		result["checked_at"] = journal.UpdatedAt
		result["phase"] = journal.Phase
		result["message"] = deployPhaseMessage(journal)
		if deploy.TerminalPhase(journal.Phase) {
			result["finished_at"] = journal.UpdatedAt
		}
	}
	// A deferred journal blocks the next deploy until the retiring colour is
	// gone (review issue 7) — mirror the controller's rule here. A live queued
	// request blocks the same way.
	busy := requestErr != nil || (request != nil && request.Live()) || (journal != nil &&
		(!deploy.TerminalPhase(journal.Phase) || journal.Phase == deploy.PhaseDeferred))
	pinned := strings.TrimSpace(s.env("VIDORA_DEPLOY_TARGET_IMAGE"))
	result["target_configured"] = pinned != ""
	// The "available" side of the comparison: while a transaction rolls out it
	// is that transaction's target image; otherwise it is the last explicit
	// check verdict, and without one only the pinned target is known.
	switch {
	case busy:
		if journal != nil && journal.ToImage != "" {
			result["latest_version"] = journal.ToImage
			result["latest_image_id"] = imageIdentity(journal.ToImage)
		} else if pinned != "" {
			result["latest_version"] = pinned
			result["latest_image_id"] = imageIdentity(pinned)
			result["target_source"] = "target"
		}
	case checked != nil && checked.TxnID == journalTxID(journal):
		// The verdict lives only for the transaction it was judged against.
		result["latest_version"] = checked.Target.Image
		result["latest_image_id"] = firstNonEmptyID(checked.Target.ImageID, imageIdentity(checked.Target.Image))
		result["target_source"] = checked.Target.Source
		result["checked_at"] = checked.At
		result["can_update"] = checked.Available
		if checked.Available {
			result["phase"] = "available"
		} else {
			result["phase"] = "current"
		}
		result["message"] = deployCheckMessage(checked, s.appVersion())
	default:
		if pinned != "" {
			result["latest_version"] = pinned
			result["latest_image_id"] = imageIdentity(pinned)
			result["target_source"] = "target"
		}
	}
	if request != nil {
		switch request.Status {
		case deploy.RequestPending, deploy.RequestRunning:
			result["phase"] = "updating"
			result["message"] = request.Message + s.requestWaitHint(request)
		case deploy.RequestFailed:
			// The last run's failure outlives the run itself — a failed run
			// must never look like "nothing happened" (review issue 6), now
			// durably in the request document. A successful run defers to the
			// journal's own outcome message.
			if request.Message != "" {
				result["message"] = request.Message
			}
		case deploy.RequestDone:
			// The verdict is spent once the request it judged has finished —
			// but a check run AFTER that settlement is fresh and must survive
			// even its own response rendering (CodeReview #1: clearing on the
			// read path made every later install 409 for ever).
			s.deployMu.Lock()
			fresh := false
			if s.deployChecked != nil && request.FinishedAt != "" {
				if finished, errF := time.Parse(time.RFC3339, request.FinishedAt); errF == nil {
					if checkedAt, errC := time.Parse(time.RFC3339, s.deployChecked.At); errC == nil {
						// 同秒結案/檢查也算新 verdict（秒精度時間戳）。
						fresh = !checkedAt.Before(finished)
					}
				}
			}
			if !fresh {
				s.deployChecked = nil
			}
			s.deployMu.Unlock()
		}
	} else if requestErr != nil {
		result["message"] = requestErr.Error() + "；請確認 deploy-state volume 內的 " + deploy.RequestFileName + "。"
	}
	result["auto_update"] = deploy.AutoUpdateEnabled(s.deployStateDir())
	return result
}

// requestWaitHint warns when a queued request has waited past the keeper's
// pickup window — the sign of a deploy-recover container that is missing or
// still running a pre-run-pending image.
func (s *Service) requestWaitHint(request *deploy.Request) string {
	if request.Status != deploy.RequestPending || request.RequestedAt == "" {
		return ""
	}
	at, err := time.Parse(time.RFC3339, request.RequestedAt)
	if err != nil || s.Now().Sub(at) <= time.Minute {
		return ""
	}
	return "；看護逾時未接手，請確認 deploy-recover 容器執行中的映像已更新（run-pending 迴圈）。"
}

// runDeployCheck resolves the upgrade destination and records the verdict so
// the panel can answer "is there an update?": pinned target or latest
// allowlisted Docker Hub tag against the running version and the journal's
// deployed image. The check never mutates anything — the update itself stays
// behind the deploy controller's compatibility gate.
func (s *Service) runDeployCheck(ctx context.Context) (map[string]any, error) {
	target, err := s.resolveUpdateTarget(ctx)
	if err != nil {
		s.deployMu.Lock()
		s.deployChecked = nil
		s.deployMu.Unlock()
		result := s.deployUpdatesStatus()
		result["phase"] = "unavailable"
		result["message"] = "無法取得可用更新：" + err.Error() + "；請稍後再試。"
		result["can_update"] = false
		return result, nil
	}
	journal, err := deploy.NewJournalStore(s.deployStateDir()).Load()
	if err == nil {
		verdict := targetAvailable(target, s.appVersion(), deployedImage(journal))
		s.deployMu.Lock()
		s.deployChecked = &deployCheck{
			Target:    target,
			At:        s.Now().UTC().Format(time.RFC3339),
			TxnID:     journalTxID(journal),
			Available: verdict,
		}
		s.deployMu.Unlock()
	}
	return s.deployUpdatesStatus(), nil
}

func deployPhaseMessage(journal *deploy.Journal) string {
	if journal.LastError != "" {
		return journal.LastError
	}
	switch journal.Phase {
	case deploy.PhaseCommitted:
		return "部署完成：" + journal.From + " → " + journal.To
	case deploy.PhaseRolledBack:
		return "已回切 " + journal.From + "；切換後寫入保留"
	case deploy.PhaseDeferred:
		return "舊色退役已延後，仍保留執行中；完成退役前暫緩新交易"
	default:
		return "部署交易進行中（" + journal.Phase + "）"
	}
}

// requireDeployExecutor enforces VIDORA_DEPLOY_EXECUTORS, an optional
// comma-separated allowlist of accounts that may trigger installs and the
// unattended schedule. Unset keeps the historical behaviour: any admin holding
// updates.write may deploy.
func (s *Service) requireDeployExecutor(actor string) error {
	list := strings.TrimSpace(s.env("VIDORA_DEPLOY_EXECUTORS"))
	if list == "" {
		return nil
	}
	wanted := strings.ToLower(strings.TrimSpace(actor))
	for _, part := range strings.Split(list, ",") {
		if strings.ToLower(strings.TrimSpace(part)) == wanted {
			return nil
		}
	}
	return New(403, "此帳號未被授權執行部署更新（VIDORA_DEPLOY_EXECUTORS）。")
}

// requestDeployOperation validates, audits and drives the controller. "check"
// refreshes the status; "install" starts one `vidora-deploy update` run and
// returns immediately — the journal carries progress from there.
func (s *Service) requestDeployOperation(ctx context.Context, actor, operation string, payload any) (map[string]any, error) {
	object, ok := payload.(map[string]any)
	if !ok {
		return nil, New(400, "更新要求必須是 JSON 物件。")
	}
	// Least privilege for the RCE-capable verbs (審查 C3-3): a deployment may
	// narrow deploy execution to a subset of its admins.
	if operation == "install" || operation == "auto" {
		if err := s.requireDeployExecutor(actor); err != nil {
			return nil, err
		}
	}
	switch operation {
	case "check":
		if len(object) != 0 {
			return nil, New(400, "檢查更新不接受額外參數。")
		}
		return s.runDeployCheck(ctx)
	case "auto":
		// The unattended-schedule switch (plan PR-13): enabling automation is
		// always a deliberate admin act; disabling falls back to one-click.
		confirm, _ := object["confirm"].(string)
		enabled, isBool := object["enabled"].(bool)
		if confirm != "AUTO" || !isBool || len(object) != 2 {
			return nil, New(400, "請明確確認排程自動更新的開關變更。")
		}
		verb := "disable"
		action := "update.auto.disabled"
		if enabled {
			verb = "enable"
			action = "update.auto.enabled"
		}
		_ = verb
		if err := deploy.SetAutoUpdate(s.deployStateDir(), enabled); err != nil {
			return nil, New(503, "無法寫入排程開關；請確認 deploy-state volume。")
		}
		// Audit only after the switch landed (review issue 11).
		if err := Audit(ctx, s.Store.DB(), actor, action, "schedule", ""); err != nil {
			return nil, err
		}
		return s.deployUpdatesStatus(), nil
	case "install":
		confirm, _ := object["confirm"].(string)
		if confirm != "UPDATE" {
			return nil, New(400, "請明確確認要執行零中斷更新。")
		}
		// The confirmation must name the image it saw: without this the admin
		// approves one artifact and the server may install another (審查
		// C3-3 的 TOCTOU 缺口).
		expectedRef, _ := object["expected_ref"].(string)
		if strings.TrimSpace(expectedRef) == "" {
			return nil, New(400, "請附上確認時看到的目標映像，再重新檢查並確認。")
		}
	default:
		return nil, New(404, "找不到更新操作。")
	}

	// Pre-check the durable transaction before queueing (review issue 8): a
	// run driven by the CLI or the schedule already holds the lock, and the
	// admin must get the busy answer here. A deferred record blocks too (its
	// retirement is still live), and so does a queued request the keeper has
	// not settled.
	journal, err := deploy.NewJournalStore(s.deployStateDir()).Load()
	if err != nil {
		return nil, New(503, err.Error()+"；請先執行 vidora-deploy recover 封存損壞紀錄後重建狀態。")
	}
	if journal != nil && (!deploy.TerminalPhase(journal.Phase) || journal.Phase == deploy.PhaseDeferred) {
		return nil, New(409, "另一筆部署交易進行中，請稍後再試。")
	}
	queued, err := deploy.ReadRequest(s.deployStateDir())
	if err != nil {
		return nil, New(503, err.Error()+"；請確認 deploy-state volume 內的 "+deploy.RequestFileName+"。")
	}
	if queued != nil && queued.Live() {
		return nil, New(409, "另一筆部署交易進行中，請稍後再試。")
	}

	// The in-process flag covers the window before the durable request lands;
	// after that the request document itself is the blocker of record.
	s.deployMu.Lock()
	if s.deployRunning {
		s.deployMu.Unlock()
		return nil, New(409, "另一筆部署交易進行中，請稍後再試。")
	}
	s.deployRunning = true
	s.deployMu.Unlock()

	// The destination resolves behind the busy flag: a pinned target is
	// instant, and the unpinned case may consult the tag service — a
	// concurrent trigger must get the busy answer meanwhile.
	target, err := s.installTarget(ctx)
	if err != nil {
		s.releaseDeployReservation()
		return nil, New(503, "尚未設定更新目標（VIDORA_DEPLOY_TARGET_IMAGE），且無法取得最新映像標籤："+err.Error()+"；請設定固定目標或稍後再試。")
	}
	// Bind the approval to the artifact: what the admin confirmed must still
	// be what this run installs (審查 C3-3).
	expectedRef, _ := object["expected_ref"].(string)
	if expected := strings.TrimSpace(expectedRef); expected != target {
		s.releaseDeployReservation()
		return nil, New(409, "更新目標已變更（確認的是 "+expected+"，目前解析為 "+target+"）；請重新檢查後再確認。")
	}
	expectedID, _ := object["expected_image_id"].(string)
	// 比對與寫入共用同一次解析結果（CodeReview #1 的 TOCTOU）。
	targetID := s.installTargetID(target)
	if id := strings.TrimSpace(expectedID); id != "" && targetID != id {
		s.releaseDeployReservation()
		return nil, New(409, "目標映像識別碼已變更；請重新檢查後再確認。")
	}

	// Audit after the guards: a rejected trigger must not read like a run
	// (review issue 11).
	if err := Audit(ctx, s.Store.DB(), actor, "update.install.requested", target, ""); err != nil {
		s.releaseDeployReservation()
		return nil, err
	}

	// The run outlives this request on purpose: the keeper executes it, the
	// journal carries progress, and the request document carries the outcome
	// back to this panel (mirroring the updater's async install).
	request := &deploy.Request{
		ID:          deploy.NewTxnID(),
		Image:       target,
		ImageID:     targetID,
		Actor:       actor,
		RequestedAt: s.Now().UTC().Format(time.RFC3339),
		Status:      deploy.RequestPending,
		Message:     "零中斷更新已排入佇列：" + target + "；deploy-recover 看護將接手執行。",
	}
	if err := deploy.SaveRequest(s.deployStateDir(), request); err != nil {
		s.releaseDeployReservation()
		return nil, New(503, "無法寫入更新請求；請確認 deploy-state volume 可寫。")
	}
	s.releaseDeployReservation()
	return s.deployUpdatesStatus(), nil
}

// installTargetID resolves the content digest for a resolved target so the
// request can pin what the admin approved (審查 B1): the check verdict's
// digest for release targets, or the digest a pinned repo@sha256: reference
// carries. Empty means the deployment pinned a mutable tag.
func firstNonEmptyID(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (s *Service) installTargetID(target string) string {
	if id := pinnedImageID(target); id != "" {
		return id
	}
	s.deployMu.Lock()
	checked := s.deployChecked
	s.deployMu.Unlock()
	if checked != nil && checked.Target.Image == target {
		return checked.Target.ImageID
	}
	return ""
}

// releaseDeployReservation clears the in-process queue flag once the durable
// request document (or a failure) is the blocker of record.
func (s *Service) releaseDeployReservation() {
	s.deployMu.Lock()
	s.deployRunning = false
	s.deployMu.Unlock()
}
