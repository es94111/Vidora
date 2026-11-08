package deploy

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
)

// Colour names.
const (
	ColourBlue  = "blue"
	ColourGreen = "green"
)

// ErrUnsafe reports that reality is ambiguous and destructive work is refused
// (plan §3.6: protect the running active, never guess).
var ErrUnsafe = errors.New("部署狀態不明或不一致，已拒絕破壞性動作；請先執行 recover")

// ErrTransactionOpen reports that an in-flight transaction must be recovered
// or resumed before a new one may begin.
var ErrTransactionOpen = errors.New("有未結束的部署交易，請先 recover 或續行")

// ErrIncompatible reports that the compatibility gate refused the target
// image; it is evaluated before anything touches shared data (plan T8).
var ErrIncompatible = errors.New("目標版本與現役不相容，拒絕部署")

// Settings configures one controller against a compose.bluegreen.yaml stack.
type Settings struct {
	StateDir       string
	BlueContainer  string
	GreenContainer string
	Backend        string // HAProxy backend name, "be_vidora"
	BlueServer     string // HAProxy server names inside the backend
	GreenServer    string
}

// DefaultSettings mirrors compose.bluegreen.yaml and deploy/haproxy.cfg.
func DefaultSettings(stateDir string) Settings {
	return Settings{
		StateDir:       stateDir,
		BlueContainer:  "vidora-blue",
		GreenContainer: "vidora-green",
		Backend:        "be_vidora",
		BlueServer:     "blue",
		GreenServer:    "green",
	}
}

// Container returns the container name for one colour — the compose service
// name is also the Docker-network DNS name the verification hooks dial.
func (s Settings) Container(colour string) string { return s.container(colour) }

func (s Settings) container(colour string) string {
	if colour == ColourBlue {
		return s.BlueContainer
	}
	return s.GreenContainer
}

func (s Settings) server(colour string) string {
	if colour == ColourBlue {
		return s.BlueServer
	}
	return s.GreenServer
}

// Controller ties the lock, the journal, Docker and the edge together.
type Controller struct {
	Settings Settings
	Engine   Engine
	Edge     Edge
	Journal  *JournalStore
	Lock     *Lock
}

// New builds a controller over the real Docker and HAProxy clients.
func New(settings Settings, engine Engine, edge Edge) *Controller {
	return &Controller{
		Settings: settings,
		Engine:   engine,
		Edge:     edge,
		Journal:  NewJournalStore(settings.StateDir),
		Lock:     NewLock(settings.StateDir),
	}
}

// NewTxnID mints a transaction id.
func NewTxnID() string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%d", now().UnixNano())
	}
	return hex.EncodeToString(raw)
}

// ColourStatus is one colour's combined reality.
type ColourStatus struct {
	Name      string
	Weight    int
	Healthy   bool
	Container ContainerState
}

// Report is the reconcile verdict: what is really active, where reality
// diverges, whether destructive work is safe and — when it is not — exactly
// which deterministic recovery applies.
type Report struct {
	Journal     *Journal `json:"journal,omitempty"`
	Blue        ColourStatus
	Green       ColourStatus
	EdgeActive  string   `json:"edge_active"`
	Active      string   `json:"active"`
	Divergences []string `json:"divergences,omitempty"`
	Recovery    string   `json:"recovery,omitempty"`
	Safe        bool     `json:"safe"`
	broken      bool     // journal unreadable: never guess a transaction
	repair      repairPlan
}

// repairPlan is the deterministic fix reconcile computed. Applying nothing is
// always valid: the plan is data so tests can pin each phase's recovery.
type repairPlan struct {
	weights   map[string]int // colour → target weight
	nextPhase string         // journal phase after repair ("" = unchanged)
	terminal  bool           // finish the transaction after repair
}

func (p repairPlan) empty() bool { return len(p.weights) == 0 && p.nextPhase == "" }

// gather reads journal, Docker and the edge into one picture.
func (c *Controller) gather() (*Report, error) {
	report := &Report{repair: repairPlan{weights: map[string]int{}}}
	journal, err := c.Journal.Load()
	if err != nil {
		report.Divergences = append(report.Divergences, err.Error())
		report.EdgeActive = "unknown"
		report.Recovery = "交易紀錄無法解析；recover 會先封存損壞紀錄（內容保留供人工確認），再依現況重建"
		report.broken = true
		return report, nil
	}
	report.Journal = journal

	for _, colour := range []string{ColourBlue, ColourGreen} {
		state, err := InspectColour(c.Engine, c.Settings.container(colour))
		if err != nil {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("%s 容器狀態讀取失敗：%v", colour, err))
			report.EdgeActive = "unknown"
			return report, nil
		}
		status := ColourStatus{Name: colour, Container: state}
		if weight, err := c.Edge.Weight(c.Settings.server(colour)); err == nil {
			status.Weight = weight
		} else {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("%s edge 權重讀取失敗：%v", colour, err))
			report.EdgeActive = "unknown"
			return report, nil
		}
		if healthy, err := c.Edge.Healthy(c.Settings.server(colour)); err == nil {
			status.Healthy = healthy
		} else {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("%s edge 健康讀取失敗：%v", colour, err))
			report.EdgeActive = "unknown"
			return report, nil
		}
		if colour == ColourBlue {
			report.Blue = status
		} else {
			report.Green = status
		}
	}

	blue, green := report.Blue.Weight > 0, report.Green.Weight > 0
	switch {
	case blue && green:
		report.EdgeActive = "both"
	case blue:
		report.EdgeActive = ColourBlue
	case green:
		report.EdgeActive = ColourGreen
	default:
		report.EdgeActive = "none"
	}
	return report, nil
}

// Reconcile classifies reality without changing anything (plan T9).
func (c *Controller) Reconcile() (*Report, error) {
	report, err := c.gather()
	if err != nil {
		return nil, err
	}
	c.classify(report)
	return report, nil
}

func (c *Controller) reconcileUnlocked() (*Report, error) {
	return c.Reconcile()
}

// colourHealthy reads the gathered health for one colour.
func colourHealthy(report *Report, colour string) bool {
	if colour == ColourBlue {
		return report.Blue.Healthy
	}
	return report.Green.Healthy
}

// classify computes the deterministic verdict and repair plan for one picture.
func (c *Controller) classify(report *Report) {
	if report.broken {
		return
	}
	journal := report.Journal
	weightsFor := func(active string) map[string]int {
		return map[string]int{active: 100, otherColour(active): 0}
	}
	drifted := func(active string) bool {
		return report.EdgeActive != active
	}
	containerRunning := func(colour string) bool {
		if colour == ColourBlue {
			return report.Blue.Container.Running
		}
		return report.Green.Container.Running
	}

	switch {
	case journal == nil:
		if (report.EdgeActive == ColourBlue || report.EdgeActive == ColourGreen) &&
			containerRunning(report.EdgeActive) {
			report.Active = report.EdgeActive
			report.Safe = true
			report.Recovery = "無交易紀錄，現役明確；可開始新的部署交易"
			return
		}
		report.Divergences = append(report.Divergences,
			fmt.Sprintf("無交易紀錄但 edge 狀態為 %q", report.EdgeActive))
		report.Recovery = "先手動確認現役顏色（bootstrap 或人工恢復），再寫入交易紀錄"

	case journal.Phase == PhaseDeferred:
		// Deferred means the switch and observation already completed: traffic
		// lives on To and From is kept only to retire it. Routing repairs point
		// at To — never back at the retiring colour (review issue 3) — and the
		// plan blocks the next deploy until the retirement finishes.
		report.Active = journal.To
		if drifted(journal.To) {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("deferred 交易的 edge 指向 %q，應為 %q", report.EdgeActive, journal.To))
			report.Recovery = "recover 將重建 " + journal.To + "=100（不回退流量）"
			report.repair.weights = weightsFor(journal.To)
		}
		if containerRunning(journal.From) {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("舊色 %s 仍在執行中（退役延後）", journal.From))
			report.Recovery += "；舊色退役完成前暫緩新交易"
			report.Safe = false
		} else if len(report.repair.weights) == 0 {
			report.Recovery = "退役已完成；可開始新的部署交易"
			report.Safe = true
		}
		return

	case TerminalPhase(journal.Phase):
		active := journal.From
		if journal.Phase == PhaseCommitted {
			active = journal.To
		}
		report.Active = active
		if !containerRunning(active) {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("交易 %s 已 %s 但 %s 容器未運行", journal.TxnID, journal.Phase, active))
			report.Recovery = "先恢復 " + active + " 容器，再執行 recover 重建路由"
			return
		}
		if drifted(active) {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("edge 指向 %q，與交易結果 %q 不一致", report.EdgeActive, active))
			report.Recovery = "recover 將把權重重建為 " + active + "=100"
			report.repair.weights = weightsFor(active)
		}
		report.Safe = true
		if len(report.repair.weights) > 0 {
			report.Safe = false // repair first; Recover flips this back
		}
		return

	case journal.Phase == PhasePreparing:
		report.Active = journal.From
		// The switch never started: the from colour must still be active.
		if drifted(journal.From) {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("preparing 階段 edge 卻指向 %q", report.EdgeActive))
			report.Recovery = "recover 將回復 " + journal.From + "=100 並結束交易（rolled_back）"
		} else {
			report.Recovery = "recover 將結束未開始的交易（rolled_back）"
		}
		report.repair.weights = weightsFor(journal.From)
		report.repair.nextPhase = PhaseRolledBack
		report.repair.terminal = true

	case journal.Phase == PhaseCommitting:
		report.Active = journal.To
		// The decision was made and verified: finish the transaction.
		if drifted(journal.To) {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("committing 階段 edge 指向 %q", report.EdgeActive))
		}
		report.Recovery = "recover 將完成交易（" + journal.To + "=100、committed）"
		report.repair.weights = weightsFor(journal.To)
		report.repair.nextPhase = PhaseCommitted
		report.repair.terminal = true

	case journal.Phase == PhaseSwitching:
		// The intent is recorded before any weight moves. "to" — or "both"
		// with a healthy target — means the forward switch had started and
		// can finish; "both" with a DOWN target or "from" means roll back.
		// Neither touches the database.
		if report.EdgeActive == "both" && !colourHealthy(report, journal.To) {
			report.Active = journal.From
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("切換中斷且 %s 未通過健康檢查，完成切換會造成空窗", journal.To))
			report.Recovery = "recover 將回復未完成的切換（" + journal.From + "=100、rolled_back）"
			report.repair.weights = weightsFor(journal.From)
			report.repair.nextPhase = PhaseRolledBack
			report.repair.terminal = true
			return
		}
		switch report.EdgeActive {
		case journal.To, "both":
			report.Active = journal.To
			report.Recovery = "recover 將完成已開始的切換（" + journal.To + "=100、" +
				journal.From + "=0、進入 observing）"
			report.repair.weights = weightsFor(journal.To)
			report.repair.nextPhase = PhaseObserving
		case journal.From:
			report.Active = journal.From
			report.Recovery = "recover 將回復未開始的切換（rolled_back）"
			report.repair.weights = weightsFor(journal.From)
			report.repair.nextPhase = PhaseRolledBack
			report.repair.terminal = true
		default:
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("switching 階段 edge 狀態為 %q，無法判定切換方向", report.EdgeActive))
			report.Recovery = "edge 狀態不明；先手動確認兩色，再執行 recover"
		}

	case journal.Phase == PhaseObserving || journal.Phase == PhaseDraining:
		report.Active = journal.To
		// The switch completed; only the choreography is unfinished. The world
		// is consistent either way — safe to continue, never safe to Begin a
		// second transaction on top (the open-transaction guard blocks that).
		if drifted(journal.To) {
			report.Divergences = append(report.Divergences,
				fmt.Sprintf("%s 階段 edge 指向 %q，應為 %q", journal.Phase, report.EdgeActive, journal.To))
			report.Recovery = "recover 將重建 " + journal.To + "=100，之後續行原階段"
			report.repair.weights = weightsFor(journal.To)
		} else {
			report.Recovery = "切換已完成；可安全續行 " + journal.Phase + "（更新流程接手）"
		}
		report.Safe = true
	}
}

// Recover applies the deterministic repair classify computed and persists the
// journal outcome. Running it twice is a no-op (plan: 重跑腳本冪等). With a
// stager it also re-establishes the role handover (active takes work, the
// other drains) — recover is the one repair verb after any reboot or crash
// (review issue 2).
func (c *Controller) Recover(stager Stager) (*Report, error) {
	release, err := c.Lock.Acquire()
	if err != nil {
		return nil, err
	}
	defer release()
	return c.recoverLocked(stager)
}

func (c *Controller) recoverLocked(stager Stager) (*Report, error) {
	report, err := c.gather()
	if err != nil {
		return nil, err
	}
	if report.broken {
		// A record that cannot be read is never guessed at (撕裂紀錄視為
		// 「不明」絕不猜測): its bytes are archived for inspection and the
		// rebuild below works only from Docker and edge reality.
		archived, err := c.Journal.Archive()
		if err != nil {
			return report, err
		}
		report, err = c.gather()
		if err != nil {
			return nil, err
		}
		if archived != "" {
			report.Divergences = append(report.Divergences, "損壞的部署交易紀錄已封存："+archived)
		}
	}
	c.classify(report)
	if report.repair.empty() {
		if !report.Safe {
			return report, ErrUnsafe
		}
		c.syncRoles(stager, report.Active, report)
		return report, nil
	}
	for _, colour := range []string{ColourBlue, ColourGreen} {
		if weight, present := report.repair.weights[colour]; present {
			if err := c.Edge.SetWeight(c.Settings.server(colour), weight); err != nil {
				report.Divergences = append(report.Divergences, err.Error())
				report.Recovery = "權重重建失敗；保持現狀並通知管理員"
				return report, err
			}
		}
	}
	if report.repair.nextPhase != "" && report.Journal != nil {
		if report.repair.terminal {
			report.Journal.Phase = report.repair.nextPhase
		} else {
			if err := report.Journal.Transition(report.repair.nextPhase); err != nil {
				return report, err
			}
		}
		if err := c.Journal.Save(report.Journal); err != nil {
			return report, err
		}
	}
	updated, err := c.reconcileUnlocked()
	if err != nil {
		return report, err
	}
	c.syncRoles(stager, updated.Active, updated)
	return updated, nil
}

// syncRoles (re-)establishes the job-role handover: the active colour takes
// work, the standby drains. Best-effort — the weight repair is what protects
// users, and a later recover retries the signals.
func (c *Controller) syncRoles(stager Stager, active string, report *Report) {
	if stager == nil || active == "" {
		return
	}
	_ = stager.Signal(c.Settings.container(active), SignalActivate)
	_ = stager.Signal(c.Settings.container(otherColour(active)), SignalDrain)
}

// Begin starts one update transaction. It refuses while reality is ambiguous
// or another transaction is unfinished, so two mechanisms can never overlap.
func (c *Controller) Begin(from, to, fromImage, toImage string, verdict CheckVerdict) (*Journal, error) {
	release, err := c.Lock.Acquire()
	if err != nil {
		return nil, err
	}
	defer release()
	report, err := c.gather()
	if err != nil {
		return nil, err
	}
	c.classify(report)
	if report.Journal != nil && !TerminalPhase(report.Journal.Phase) {
		return nil, ErrTransactionOpen
	}
	if !report.Safe {
		return nil, ErrUnsafe
	}
	return c.beginLocked("", from, to, fromImage, toImage, verdict)
}

// beginLocked records the transaction intent. An outer driver (the panel's
// request document) may name the id so the two records stay linkable; a bare
// CLI run mints a fresh one.
func (c *Controller) beginLocked(txnID, from, to, fromImage, toImage string, verdict CheckVerdict) (*Journal, error) {
	if !verdict.OK {
		// The compatibility gate refuses before anything is recorded or
		// touched (plan T8) — every entry point shares this core.
		return nil, fmt.Errorf("%w：%s", ErrIncompatible, verdict.Note)
	}
	if txnID == "" {
		txnID = NewTxnID()
	}
	journal := NewTransaction(txnID, from, to, fromImage, toImage)
	journal.CompatOK = verdict.OK
	journal.CompatNote = verdict.Note
	if err := c.Journal.Save(journal); err != nil {
		return nil, err
	}
	return journal, nil
}

// Adopt bootstraps the journal for a stack that predates the controller — the
// onboarding path (plan PR-12): it names the first active colour with an
// already-committed record and re-establishes the role handover. Refuses while
// a transaction is open.
func (c *Controller) Adopt(colour string, stager Stager) (*Journal, error) {
	if colour != ColourBlue && colour != ColourGreen {
		return nil, fmt.Errorf("未知的顏色 %q", colour)
	}
	release, err := c.Lock.Acquire()
	if err != nil {
		return nil, err
	}
	defer release()
	existing, err := c.Journal.Load()
	if err != nil {
		return nil, err
	}
	if existing != nil && !TerminalPhase(existing.Phase) {
		return nil, ErrTransactionOpen
	}
	if existing != nil && existing.Phase == PhaseDeferred {
		// Deferred is terminal for locking but carries a live retirement —
		// overwriting it would erase the obligation and licence a force-remove
		// of the still-draining colour (review issue 5).
		return nil, fmt.Errorf("%w：%s", ErrTransactionOpen,
			"deferred 交易的舊色退役未完成，adopt 不得覆寫")
	}
	adopted := NewTransaction(NewTxnID(), colour, colour, "", "")
	if state, err := InspectColour(c.Engine, c.Settings.container(colour)); err == nil {
		adopted.FromImage = state.Image
		adopted.ToImage = state.Image
	}
	if err := adopted.Transition(PhaseCommitted); err != nil {
		return nil, err
	}
	if err := c.Journal.Save(adopted); err != nil {
		return nil, err
	}
	report, _ := c.reconcileUnlocked()
	c.syncRoles(stager, colour, report)
	return adopted, nil
}

// Finish records a terminal outcome with its error, if any.
func (c *Controller) Finish(journal *Journal, phase, lastError string) error {
	release, err := c.Lock.Acquire()
	if err != nil {
		return err
	}
	defer release()
	return c.finishLocked(journal, phase, lastError)
}

// NoteTransition persists one forward phase change.
func (c *Controller) NoteTransition(journal *Journal, phase string) error {
	release, err := c.Lock.Acquire()
	if err != nil {
		return err
	}
	defer release()
	return c.noteLocked(journal, phase)
}

// checkStale refuses a write from a caller whose transaction no longer matches
// the durable record — a stale driver must never overwrite a newer journal.
func (c *Controller) checkStale(journal *Journal) error {
	onDisk, err := c.Journal.Load()
	if err != nil {
		return err
	}
	if onDisk == nil || onDisk.TxnID != journal.TxnID {
		return fmt.Errorf("部署交易 %s 已被取代，拒絕寫入過期狀態", journal.TxnID)
	}
	*journal = *onDisk
	return nil
}

func (c *Controller) finishLocked(journal *Journal, phase, lastError string) error {
	if err := c.checkStale(journal); err != nil {
		return err
	}
	journal.LastError = lastError
	if err := journal.Transition(phase); err != nil {
		return err
	}
	return c.Journal.Save(journal)
}

func (c *Controller) noteLocked(journal *Journal, phase string) error {
	if err := c.checkStale(journal); err != nil {
		return err
	}
	if err := journal.Transition(phase); err != nil {
		return err
	}
	return c.Journal.Save(journal)
}

func otherColour(colour string) string {
	if colour == ColourBlue {
		return ColourGreen
	}
	return ColourBlue
}

// Render draws the report for operators.
func (r *Report) Render() string {
	out := fmt.Sprintf("現役（edge）: %s\n交易: %s\nblue:  %s weight=%d\ngreen: %s weight=%d\n",
		r.EdgeActive, journalLine(r.Journal),
		r.Blue.Container, r.Blue.Weight, r.Green.Container, r.Green.Weight)
	for _, divergence := range r.Divergences {
		out += "⚠ " + divergence + "\n"
	}
	if r.Recovery != "" {
		out += "→ " + r.Recovery + "\n"
	}
	switch {
	case !r.Safe:
		out += "狀態未就緒；破壞性動作已拒絕。\n"
	case r.Journal != nil && !TerminalPhase(r.Journal.Phase):
		out += "狀態一致；交易可安全續行（未結束，新交易會被拒）。\n"
	default:
		out += "狀態一致；可進行部署。\n"
	}
	return out
}

func journalLine(journal *Journal) string {
	if journal == nil {
		return "（無）"
	}
	return fmt.Sprintf("%s %s→%s [%s]（%s）", journal.TxnID, journal.From, journal.To,
		journal.Phase, journal.UpdatedAt)
}
