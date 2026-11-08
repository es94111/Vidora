package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"
)

// ErrDrainTimeout reports that the old colour still holds work past the drain
// deadline. The transaction ends deferred and the colour keeps running —
// stopping it is never how a drain ends (plan §3.5).
var ErrDrainTimeout = errors.New("舊色未在期限內排空，已保留執行中並延後退役")

// ErrNoTransaction reports that Resume found nothing to continue.
var ErrNoTransaction = errors.New("沒有可續行的部署交易")

// switchHealthTimeout bounds the pre-cutover health wait; tests shorten it.
var switchHealthTimeout = 30 * time.Second

// Hooks customise one update run. The CLI wires the real verification and
// observation; tests wire fakes.
type Hooks struct {
	// Verify checks the prepared standby (named by colour) before any traffic
	// moves — readiness and build identity against its direct address.
	Verify func(colour string) error
	// Observe runs the post-switch observation window against the new active
	// colour. A failure triggers the rollback path while the old colour is
	// still alive.
	Observe func(colour string) error
	// DrainDeadline bounds the drain wait; zero means one minute.
	DrainDeadline time.Duration
	// Webhook receives best-effort JSON event notifications when set.
	Webhook string
	// TxnID names the transaction when an outer driver already minted one —
	// the panel's request document id — so the run and its request can be
	// linked later. Empty mints a fresh id.
	TxnID string
}

// Event is one notified deployment milestone.
type Event struct {
	TxnID   string `json:"txn_id"`
	Phase   string `json:"phase"`
	Message string `json:"message"`
	Error   string `json:"error,omitempty"`
}

// Switch moves traffic to the target colour in two documented, individually
// verified steps (plan §4.2-7): raise the target first, wait until the edge's
// health checks call it UP, then lower the old colour. The intent is already
// in the journal, so an interruption here is exactly what Recover classifies.
func (c *Controller) Switch(journal *Journal, to string) error {
	from := otherColour(to)
	if err := c.Edge.SetWeight(c.Settings.server(to), 100); err != nil {
		return fmt.Errorf("啟用 %s 失敗：%w", to, err)
	}
	if weight, err := c.Edge.Weight(c.Settings.server(to)); err != nil || weight != 100 {
		return fmt.Errorf("%s 權重回讀 %d/%v，與切換意圖不符", to, weight, err)
	}
	// Weight alone routes nothing to a DOWN server. Wait for the edge's health
	// checks to call the target UP before the old colour stops receiving —
	// otherwise every cutover has a systematic 503 window (review issue 9).
	if err := c.waitHealthy(to, switchHealthTimeout); err != nil {
		return err
	}
	if err := c.Edge.SetWeight(c.Settings.server(from), 0); err != nil {
		return fmt.Errorf("排下 %s 失敗：%w", from, err)
	}
	if weight, err := c.Edge.Weight(c.Settings.server(from)); err != nil || weight != 0 {
		return fmt.Errorf("%s 權重回讀 %d/%v，與切換意圖不符", from, weight, err)
	}
	return nil
}

// waitHealthy polls the edge's health view of one colour until it reports UP
// or the deadline passes. The old colour keeps its weight meanwhile, so the
// wait never costs availability.
func (c *Controller) waitHealthy(colour string, deadline time.Duration) error {
	limit := time.Now().Add(deadline)
	for {
		healthy, err := c.Edge.Healthy(c.Settings.server(colour))
		if err == nil && healthy {
			return nil
		}
		if time.Now().After(limit) {
			return fmt.Errorf("%s 未在期限內通過健康檢查（%v），切換停止於第一步", colour, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Update runs one complete update transaction (plan §4.2 steps 2–11) with the
// deployment lock held for the whole run — a second trigger is refused while
// this one lives (review issue 5). Every terminal outcome — committed,
// rolled_back, deferred — is recorded before it returns, so the next step is
// always decidable from the journal alone.
func (c *Controller) Update(targetImage string, stager Stager, hooks Hooks) (*Journal, error) {
	if hooks.DrainDeadline <= 0 {
		hooks.DrainDeadline = time.Minute
	}
	release, err := c.Lock.Acquire()
	if err != nil {
		return nil, err
	}
	defer release()

	report, err := c.reconcileUnlocked()
	if err != nil {
		return nil, err
	}
	if report.Journal != nil && !TerminalPhase(report.Journal.Phase) {
		return nil, ErrTransactionOpen
	}
	if !report.Safe || (report.Active != ColourBlue && report.Active != ColourGreen) {
		// No silent auto-recovery here: an ambiguous picture is the operator's
		// `recover` decision, never something a second trigger may force.
		return nil, ErrUnsafe
	}
	from := report.Active
	to := otherColour(from)
	fromImage := report.Blue.Container.Image
	if from == ColourGreen {
		fromImage = report.Green.Container.Image
	}

	// Pull first: a freshly released tag is not local yet, and both the
	// compatibility gate and the version pin must judge the pulled content —
	// reading a stale local manifest mis-gates moving tags (review issue 1).
	if err := c.Engine.PullImage(targetImage); err != nil {
		return nil, fmt.Errorf("拉取目標映像失敗：%w", err)
	}
	current, err := LoadManifest(c.Engine, fromImage)
	if err != nil {
		return nil, fmt.Errorf("讀不到現役 manifest：%w", err)
	}
	target, targetErr := LoadManifest(c.Engine, targetImage)
	if targetErr != nil {
		target = nil
	}
	verdict := Check(current, target)
	journal, err := c.beginLocked(hooks.TxnID, from, to, fromImage, targetImage, verdict)
	if err != nil {
		return nil, err
	}
	c.notify(hooks, journal, journal.Phase, "部署交易已建立，準備候選", "")
	return c.runFrom(journal, PhasePreparing, stager, hooks)
}

// Resume continues an interrupted transaction from its journaled phase
// (review issue 6: every crash point needs an executor, not only a verdict).
// Switching interruptions go through the same deterministic recovery the
// crash table pins; observation is skipped on resume and the flow proceeds to
// drain and commit.
func (c *Controller) Resume(stager Stager, hooks Hooks) (*Journal, error) {
	if hooks.DrainDeadline <= 0 {
		hooks.DrainDeadline = time.Minute
	}
	release, err := c.Lock.Acquire()
	if err != nil {
		return nil, err
	}
	defer release()

	journal, err := c.Journal.Load()
	if err != nil {
		return nil, err
	}
	if journal == nil {
		return nil, ErrNoTransaction
	}
	if TerminalPhase(journal.Phase) {
		return nil, fmt.Errorf("部署交易 %s 已結束（%s），無需續行", journal.TxnID, journal.Phase)
	}
	switch journal.Phase {
	case PhasePreparing:
		// Nothing routed anywhere; the clean end is a rollback record.
		return c.abort(hooks, journal, errors.New("續行判定切換尚未開始，交易回復原狀"))
	case PhaseSwitching:
		// Complete-or-rollback is the crash table's deterministic decision.
		if _, err := c.recoverLocked(stager); err != nil {
			return journal, err
		}
		reloaded, err := c.Journal.Load()
		if err != nil {
			return nil, err
		}
		if reloaded.Phase == PhaseRolledBack {
			return reloaded, nil
		}
		if reloaded.Phase != PhaseObserving {
			return reloaded, ErrUnsafe
		}
		*journal = *reloaded
	case PhaseObserving, PhaseDraining, PhaseCommitting:
		// Continue forward from the journaled phase.
	default:
		// A phase this build does not know is an unknown record, not a
		// licence to stop containers (review NEW-2).
		return journal, fmt.Errorf("未知的部署階段 %q，拒絕續行", journal.Phase)
	}
	return c.runFrom(journal, journal.Phase, stager, hooks)
}

// runFrom executes the forward choreography from one phase onward. The
// deployment lock is held by its callers.
func (c *Controller) runFrom(journal *Journal, phase string, stager Stager, hooks Hooks) (*Journal, error) {
	from, to := journal.From, journal.To

	if phase == PhasePreparing {
		// preparing: rebuild the standby and verify it before any traffic
		// moves. Failures here abort — the active is untouched.
		if err := stager.PrepareStandby(c.Settings.container(to), journal.ToImage); err != nil {
			return c.abort(hooks, journal, fmt.Errorf("候選準備失敗：%w", err))
		}
		if hooks.Verify != nil {
			if err := hooks.Verify(to); err != nil {
				return c.abort(hooks, journal, fmt.Errorf("候選驗證失敗：%w", err))
			}
		}
		// switching: the intent is durable before the first weight moves.
		if err := c.noteLocked(journal, PhaseSwitching); err != nil {
			return journal, err
		}
		if err := c.Switch(journal, to); err != nil {
			c.notify(hooks, journal, journal.Phase, "切換中斷；執行 recover 可判定並恢復", err.Error())
			return journal, err
		}
		// Role handover at cutover. A failure here means traffic already moved,
		// so it belongs to the rollback path — never to abort (review issue 4).
		if err := stager.Signal(c.Settings.container(to), SignalActivate); err != nil {
			return c.rollback(hooks, stager, journal, fmt.Errorf("啟用新色工作失敗：%w", err))
		}
		if err := stager.Signal(c.Settings.container(from), SignalDrain); err != nil {
			return c.rollback(hooks, stager, journal, fmt.Errorf("排空舊色失敗：%w", err))
		}
		c.notify(hooks, journal, PhaseSwitching, "流量已切至 "+to, "")
		if err := c.noteLocked(journal, PhaseObserving); err != nil {
			return journal, err
		}
		phase = PhaseObserving
	}

	if phase == PhaseObserving {
		// observing: a failed window rolls back while the old colour is alive.
		if hooks.Observe != nil {
			if err := hooks.Observe(to); err != nil {
				return c.rollback(hooks, stager, journal, fmt.Errorf("觀察期失敗：%w", err))
			}
		}
		if err := c.noteLocked(journal, PhaseDraining); err != nil {
			return journal, err
		}
		phase = PhaseDraining
	}

	if phase == PhaseDraining {
		// draining: wait for the old colour's connections to end. The deadline
		// defers the retirement; it never forces one.
		deadline := time.Now().Add(hooks.DrainDeadline)
		for {
			connections, err := c.Edge.Connections(c.Settings.server(from))
			if err != nil {
				return c.defer_(hooks, journal, fmt.Errorf("無法確認舊色連線數：%w", err))
			}
			if connections <= 0 {
				break
			}
			if time.Now().After(deadline) {
				return c.defer_(hooks, journal,
					fmt.Errorf("%w：%s 仍有 %d 條連線", ErrDrainTimeout, from, connections))
			}
			time.Sleep(500 * time.Millisecond)
		}
		if err := c.noteLocked(journal, PhaseCommitting); err != nil {
			return journal, err
		}
		phase = PhaseCommitting
	}

	if phase != PhaseCommitting {
		return journal, fmt.Errorf("未知的部署階段 %q，拒絕退役舊色", phase)
	}
	// committing: the old colour is drained — stop it and finish.
	if err := stager.StopColour(c.Settings.container(from)); err != nil {
		return c.defer_(hooks, journal, fmt.Errorf("停止舊色失敗：%w", err))
	}
	if err := c.finishLocked(journal, PhaseCommitted, ""); err != nil {
		return journal, err
	}
	c.notify(hooks, journal, PhaseCommitted, "部署完成："+from+"→"+journal.To, "")
	return journal, nil
}

// abort ends a preparation failure: nothing routed anywhere, the transaction
// closes rolled_back and the untouched active keeps serving.
func (c *Controller) abort(hooks Hooks, journal *Journal, cause error) (*Journal, error) {
	if err := c.finishLocked(journal, PhaseRolledBack, cause.Error()); err != nil {
		return journal, err
	}
	c.notify(hooks, journal, PhaseRolledBack, "已回復原狀，現役未受影響", cause.Error())
	return journal, cause
}

// rollback moves traffic back to the still-running old colour and re-hands
// over the job roles. Nothing touches the database: writes the new colour
// already accepted stay (plan §3.3).
func (c *Controller) rollback(hooks Hooks, stager Stager, journal *Journal, cause error) (*Journal, error) {
	from, to := journal.From, journal.To
	if err := c.Edge.SetWeight(c.Settings.server(from), 100); err != nil {
		return journal, fmt.Errorf("回切 %s 失敗：%w", from, err)
	}
	if err := c.Edge.SetWeight(c.Settings.server(to), 0); err != nil {
		return journal, fmt.Errorf("回切 %s 失敗：%w", to, err)
	}
	// Role handover back. Best-effort — recover replays whatever is missing —
	// and both colours stay running: rollback never stops anything.
	_ = stager.Signal(c.Settings.container(from), SignalActivate)
	_ = stager.Signal(c.Settings.container(to), SignalDrain)
	if err := c.finishLocked(journal, PhaseRolledBack, cause.Error()); err != nil {
		return journal, err
	}
	c.notify(hooks, journal, PhaseRolledBack, "已回切至 "+from+"；切換後寫入保留", cause.Error())
	return journal, cause
}

// defer_ ends with the old colour kept alive and running (plan: 未排空就延後).
func (c *Controller) defer_(hooks Hooks, journal *Journal, cause error) (*Journal, error) {
	if err := c.finishLocked(journal, PhaseDeferred, cause.Error()); err != nil {
		return journal, err
	}
	c.notify(hooks, journal, PhaseDeferred, "舊色保留執行中，退役已延後", cause.Error())
	return journal, cause
}

// notify logs every milestone and best-effort posts it to the webhook.
func (c *Controller) notify(hooks Hooks, journal *Journal, phase, message, errorText string) {
	event := Event{TxnID: journal.TxnID, Phase: phase, Message: message, Error: errorText}
	log.Printf("Vidora deploy %s: %s", phase, message)
	if hooks.Webhook == "" {
		return
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, hooks.Webhook, bytes.NewReader(encoded))
	if err != nil {
		return
	}
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(request)
	if err == nil {
		response.Body.Close()
	}
}
