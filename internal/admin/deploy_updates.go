package admin

import (
	"context"
	"os"
	"os/exec"
	"strings"

	"github.com/es94111/vidora/internal/deploy"
)

// Blue-green deployment updates (plan PR-09): the admin console drives the
// deploy controller instead of the in-place updater. The response keeps the
// updater's status shape so the frontend panel is shared; the extra fields
// (mode/txn/colours) let it render the transaction. Mutations shell out to
// `vidora-deploy`, whose flock is the single transaction — concurrent
// triggers surface its busy answer instead of starting a second run.

// limitedBuffer keeps only the tail of a stream — just enough for a failure
// message without unbounded memory.
type limitedBuffer struct {
	parts []byte
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.parts = append(b.parts, p...)
	if len(b.parts) > b.limit {
		b.parts = b.parts[len(b.parts)-b.limit:]
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return string(b.parts) }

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

func (s *Service) deployCommand() string {
	if value := strings.TrimSpace(s.env("VIDORA_DEPLOY_COMMAND")); value != "" {
		return value
	}
	return "vidora-deploy"
}

// deployUpdatesStatus is the never-throwing status read: the durable journal
// is the phase of record, plus this process's async run bookkeeping.
func (s *Service) deployUpdatesStatus() map[string]any {
	result := map[string]any{
		"mode":         "bluegreen",
		"configured":   true,
		"reachable":    false,
		"phase":        "idle",
		"can_update":   false,
		"message":      "尚無部署交易；可開始零中斷更新。",
		"app_version":  s.appVersion(),
		"build_commit": s.buildCommit(),
		"txn_id":       nil,
		"from_colour":  nil,
		"to_colour":    nil,
	}
	if _, err := os.Stat(s.deployStateDir()); err != nil {
		result["message"] = "找不到部署狀態目錄；請確認 VIDORA_DEPLOY_STATE_DIR 與 deploy-state volume。"
		return result
	}
	result["reachable"] = true

	s.deployMu.Lock()
	running, message := s.deployRunning, s.deployMessage
	s.deployMu.Unlock()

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
		result["current_version"] = journal.FromImage
		result["latest_version"] = journal.ToImage
		result["checked_at"] = journal.UpdatedAt
		result["phase"] = journal.Phase
		result["message"] = deployPhaseMessage(journal)
		if deploy.TerminalPhase(journal.Phase) {
			result["finished_at"] = journal.UpdatedAt
		}
	}
	if target := strings.TrimSpace(s.env("VIDORA_DEPLOY_TARGET_IMAGE")); target != "" {
		result["latest_version"] = target
	}
	if running {
		result["phase"] = "updating"
		result["message"] = message
	} else if s.deployFailed && message != "" {
		// The last run's failure outlives the run itself — a failed spawn must
		// never look like "nothing happened" (review issue 6). A successful run
		// defers to the journal's own outcome message.
		result["message"] = message
	}
	// A deferred journal blocks the next deploy until the retiring colour is
	// gone (review issue 7) — mirror the controller's rule here.
	busy := running || (journal != nil &&
		(!deploy.TerminalPhase(journal.Phase) || journal.Phase == deploy.PhaseDeferred))
	result["can_update"] = !busy && strings.TrimSpace(s.env("VIDORA_DEPLOY_TARGET_IMAGE")) != ""
	result["target_configured"] = strings.TrimSpace(s.env("VIDORA_DEPLOY_TARGET_IMAGE")) != ""
	result["auto_update"] = deploy.AutoUpdateEnabled(s.deployStateDir())
	return result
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

// requestDeployOperation validates, audits and drives the controller. "check"
// refreshes the status; "install" starts one `vidora-deploy update` run and
// returns immediately — the journal carries progress from there.
func (s *Service) requestDeployOperation(ctx context.Context, actor, operation string, payload any) (map[string]any, error) {
	object, ok := payload.(map[string]any)
	if !ok {
		return nil, New(400, "更新要求必須是 JSON 物件。")
	}
	switch operation {
	case "check":
		if len(object) != 0 {
			return nil, New(400, "檢查更新不接受額外參數。")
		}
		return s.deployUpdatesStatus(), nil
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
	default:
		return nil, New(404, "找不到更新操作。")
	}

	target := strings.TrimSpace(s.env("VIDORA_DEPLOY_TARGET_IMAGE"))
	if target == "" {
		return nil, New(503, "尚未設定更新目標；請在部署環境設定 VIDORA_DEPLOY_TARGET_IMAGE（固定 tag 或 digest）。")
	}
	// Pre-check the durable transaction before spawning (review issue 8): a
	// run driven by the CLI or the schedule already holds the lock, and the
	// admin must get the busy answer here — not a doomed child process. A
	// deferred record blocks too: its retirement is still live.
	journal, err := deploy.NewJournalStore(s.deployStateDir()).Load()
	if err != nil {
		return nil, New(503, err.Error()+"；請先執行 vidora-deploy recover 封存損壞紀錄後重建狀態。")
	}
	if journal != nil && (!deploy.TerminalPhase(journal.Phase) || journal.Phase == deploy.PhaseDeferred) {
		return nil, New(409, "另一筆部署交易進行中，請稍後再試。")
	}

	s.deployMu.Lock()
	if s.deployRunning {
		s.deployMu.Unlock()
		return nil, New(409, "另一筆部署交易進行中，請稍後再試。")
	}
	s.deployRunning = true
	s.deployMessage = "正在啟動零中斷更新：" + target
	s.deployFailed = false
	s.deployMu.Unlock()

	// Audit after the guards: a rejected trigger must not read like a run
	// (review issue 11).
	if err := Audit(ctx, s.Store.DB(), actor, "update.install.requested", target, ""); err != nil {
		s.deployMu.Lock()
		s.deployRunning = false
		s.deployMessage = ""
		s.deployMu.Unlock()
		return nil, err
	}

	// The run outlives this request on purpose: progress lives in the journal
	// and the frontend polls status (mirroring the updater's async install).
	command := exec.Command(s.deployCommand(), "update", target)
	// Keep a bounded tail of the child's output so a failed run explains
	// itself (review issue 6).
	output := &limitedBuffer{limit: 2048}
	command.Stdout = output
	command.Stderr = output
	if err := command.Start(); err != nil {
		s.deployMu.Lock()
		s.deployRunning = false
		s.deployMessage = "無法啟動部署控制器：" + err.Error()
		s.deployMu.Unlock()
		return nil, New(503, "無法啟動部署控制器；請確認 VIDORA_DEPLOY_COMMAND 可執行。")
	}
	go func() {
		err := command.Wait()
		s.deployMu.Lock()
		s.deployRunning = false
		if err != nil {
			s.deployFailed = true
			s.deployMessage = "部署控制器結束於錯誤：" + err.Error()
			if tail := strings.TrimSpace(output.String()); tail != "" {
				s.deployMessage += "：" + tail
			}
		} else {
			s.deployMessage = ""
		}
		s.deployMu.Unlock()
	}()

	result := s.deployUpdatesStatus()
	result["phase"] = "updating"
	result["message"] = "零中斷更新已啟動：" + target
	return result, nil
}
