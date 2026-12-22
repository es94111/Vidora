// Package jobs runs the limited-concurrency background worker pool.
//
// A job is claimed under a lease, renewed by a heartbeat, and every write-back
// re-checks both the lease and the cancel flag. Expired leases are requeued, so a
// restarted process or a wedged worker never leaves a job running forever, and a
// worker whose lease expired cannot overwrite the results of its successor.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/es94111/vidora/internal/logging"
	"github.com/es94111/vidora/internal/store"
)

// Error detail limits, matching vidora.jobs.
const (
	ErrorDetailStage        = "錯誤詳細資料"
	ErrorDetailLevel        = "detail"
	ErrorDetailMessageLimit = 1500
	ErrorDetailExtraLimit   = 9000
	ErrorDetailTraceLimit   = 4000
)

// ErrCancelled reports that the user asked the job to stop.
var ErrCancelled = errors.New("使用者取消工作。")

// ErrLeaseLost reports that another worker took the job over, so this worker must
// stop writing.
var ErrLeaseLost = errors.New("執行權已失效。")

// ErrLeaseLostCheckpoint is the message used while saving progress.
var ErrLeaseLostCheckpoint = errors.New("執行權已失效，停止保存進度。")

// ErrStageQueued yields the worker while the job waits for its next stage.
var ErrStageQueued = errors.New("等待處理階段。")

// Handler performs one kind of job. Returning an error fails the job.
type Handler func(ctx context.Context, job *Context) error

// ErrorDetail renders the full failure report: type and message, an optional
// "detail" attribute, and the tail of the stack.
//
// Python appends a traceback. Go has no exception traceback, so the stack is
// captured by whoever handles the failure (the run goroutine, which is the same
// goroutine that failed); the tail is kept so the failure site stays in budget.
func ErrorDetail(err error) string {
	lines := []string{truncateRunes(fmt.Sprintf("%T: %s", err, trimSpace(err.Error())), ErrorDetailMessageLimit)}
	if extra := errorExtra(err); extra != "" {
		lines = append(lines, truncateRunes(extra, ErrorDetailExtraLimit))
	}
	lines = append(lines, "Traceback：\n"+truncateTail(string(debug.Stack()), ErrorDetailTraceLimit))
	return joinLines(lines)
}

// panicError carries a recovered panic together with the stack captured at the
// panic site, so the failure report still shows where a handler blew up.
type panicError struct {
	value any
	stack []byte
}

func (e *panicError) Error() string {
	return fmt.Sprintf("背景工作發生未預期錯誤：%v", e.value)
}

// Detail feeds errorExtra the panic-site stack (the report's own stack section
// would only show the recovery frames).
func (e *panicError) Detail() string {
	return truncateTail(string(e.stack), ErrorDetailTraceLimit)
}

// runGuarded converts a panicking handler into an ordinary error: a panic in
// any goroutine takes the whole Go process down, so job failures must surface
// as errors and go through the normal FinishJob("failed") path instead.
func runGuarded(fn func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = &panicError{value: recovered, stack: debug.Stack()}
		}
	}()
	return fn()
}

// errorExtra returns the operator-only text an error carries beyond its
// message. Errors whose Detail field cannot be a method expose it as
// Evidence; Detail wins so an error offering both is not printed twice.
func errorExtra(err error) string {
	var detailed interface{ Detail() string }
	if errors.As(err, &detailed) {
		if extra := trimSpace(detailed.Detail()); extra != "" {
			return extra
		}
	}
	var evidenced interface{ Evidence() string }
	if errors.As(err, &evidenced) {
		return trimSpace(evidenced.Evidence())
	}
	return ""
}

func trimSpace(value string) string {
	start, end := 0, len(value)
	for start < end && isSpace(value[start]) {
		start++
	}
	for end > start && isSpace(value[end-1]) {
		end--
	}
	return value[start:end]
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// truncateTail keeps the end of text, which is where the failure site is.
func truncateTail(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return "…" + string(runes[len(runes)-limit:])
}

func joinLines(lines []string) string {
	joined := ""
	for index, line := range lines {
		if index > 0 {
			joined += "\n\n"
		}
		joined += line
	}
	return joined
}

// Context is everything a handler may touch while it holds the lease.
type Context struct {
	Service  *Service
	Job      map[string]any
	JobID    string
	VideoID  string
	Kind     string
	Language string

	AutoProcess bool
	Glossary    []any
	Params      map[string]any
	Checkpoint  map[string]any

	LeaseOwner    string
	Step          string
	Progress      int
	ResultAssetID *string
	CompletedJob  map[string]any

	// Logger mirrors job log lines to the process log ("info" / "warn" /
	// "error"); nil disables mirroring.
	Logger logging.Sink

	stageKnown bool
	stage      store.JobStage
	mu         sync.Mutex
	cancelled  bool
	leaseLost  bool
}

// Video reloads the job's video through the pool. Call it outside transactions.
func (c *Context) Video(ctx context.Context) (map[string]any, error) {
	return c.Service.store().GetVideo(ctx, c.VideoID, nil)
}

// Check raises once the user cancelled the job or the lease moved on.
func (c *Context) Check(ctx context.Context) error {
	c.mu.Lock()
	leaseLost := c.leaseLost
	cancelled := c.cancelled
	c.mu.Unlock()
	if leaseLost {
		return ErrLeaseLost
	}
	if cancelled {
		return ErrCancelled
	}
	requested, err := c.Service.store().JobCancelRequested(ctx, c.JobID)
	if err != nil {
		return err
	}
	if requested {
		c.mu.Lock()
		c.cancelled = true
		c.mu.Unlock()
		return ErrCancelled
	}
	return nil
}

// UseStage holds the appropriate ticket through all attempts at the stage.
// Passing an empty stage returns the ticket before unrestricted work begins.
func (c *Context) UseStage(ctx context.Context, stage store.JobStage) error {
	if c.stageKnown && c.stage == stage {
		return nil
	}
	admission, err := c.Service.Store.SetJobStage(ctx, c.JobID, c.LeaseOwner, stage)
	if err != nil {
		return err
	}
	switch admission {
	case store.StageLeaseLost:
		if err := c.Check(ctx); err != nil {
			return err
		}
		c.setLeaseLost()
		return ErrLeaseLost
	case store.StageParked:
		c.Service.WakeQueued(ctx)
		return ErrStageQueued
	}
	c.stage, c.stageKnown = stage, true
	c.Service.WakeQueued(ctx)
	return nil
}

// currentStep is the step as last reported. Requests a stage runs side by side
// may log at the same moment.
func (c *Context) currentStep() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Step
}

// Note appends a log line. Logging must never break a job, so failures are only
// reported to the service logger.
func (c *Context) Note(ctx context.Context, message string) map[string]any {
	return c.Service.recordEvent(ctx, c.JobID, c.currentStep(), message, logging.LevelInfo)
}

// Warn appends an owner-visible warning without changing job progress.
func (c *Context) Warn(ctx context.Context, message string) {
	c.Service.recordEvent(ctx, c.JobID, c.currentStep(), message, logging.LevelWarn)
}

// Diagnostic appends a larger admin-only event that owner-scoped job logs hide.
func (c *Context) Diagnostic(ctx context.Context, message string) map[string]any {
	event, err := c.Service.store().AddJobEvent(ctx, c.JobID, store.Redact(message),
		store.JobEventLevelDiagnostic, c.currentStep(), store.MaxJobDetailBytes)
	if err != nil {
		logging.Emit(c.Logger, logging.LevelWarn, "Vidora job %s diagnostic log failed: %v", c.JobID, err)
		return nil
	}
	return event
}

// Report publishes progress. Losing the lease here stops the job immediately.
func (c *Context) Report(ctx context.Context, step string, progress *int, message string) (map[string]any, error) {
	return c.reportLevel(ctx, step, progress, message, logging.LevelInfo)
}

func (c *Context) reportLevel(ctx context.Context, step string, progress *int, message string, level logging.Level) (map[string]any, error) {
	if err := c.Check(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if step != "" {
		c.Step = truncateRunes(step, 200)
	}
	if progress != nil {
		c.Progress = clamp(*progress, 0, 100)
	}
	step, percent := c.Step, c.Progress
	c.mu.Unlock()
	updated, err := c.Service.store().UpdateLeasedJob(ctx, c.JobID, c.LeaseOwner, map[string]any{
		"step": step, "progress": percent,
	})
	if err != nil {
		return nil, err
	}
	if updated == nil {
		c.setLeaseLost()
		return nil, ErrLeaseLost
	}
	if message != "" {
		c.Service.recordEvent(ctx, c.JobID, step, message, level)
	}
	return updated, nil
}

// SaveCheckpoint persists stage results so a restart resumes instead of redoing
// the work.
func (c *Context) SaveCheckpoint(ctx context.Context, values map[string]any) (map[string]any, error) {
	c.mu.Lock()
	payload := map[string]any{}
	for key, value := range c.Checkpoint {
		payload[key] = value
	}
	for key, value := range values {
		payload[key] = value
	}
	c.Checkpoint = payload
	c.mu.Unlock()
	return c.writeCheckpoint(ctx, payload)
}

// DropCheckpoint forgets the named stage results so they run again.
func (c *Context) DropCheckpoint(ctx context.Context, names ...string) (map[string]any, error) {
	c.mu.Lock()
	for _, name := range names {
		delete(c.Checkpoint, name)
	}
	payload := map[string]any{}
	for key, value := range c.Checkpoint {
		payload[key] = value
	}
	c.mu.Unlock()
	return c.writeCheckpoint(ctx, payload)
}

// ReplaceCheckpoint adopts a checkpoint another writer already stored under
// this lease (a store transaction that saved stage results with its own
// write), so a later SaveCheckpoint keeps those results instead of
// overwriting them with the stale in-memory copy.
func (c *Context) ReplaceCheckpoint(values map[string]any) {
	payload := map[string]any{}
	for key, value := range values {
		payload[key] = value
	}
	c.mu.Lock()
	c.Checkpoint = payload
	c.mu.Unlock()
}

func (c *Context) writeCheckpoint(ctx context.Context, payload map[string]any) (map[string]any, error) {
	updated, err := c.Service.store().SaveJobCheckpoint(ctx, c.JobID, c.LeaseOwner, payload)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		c.setLeaseLost()
		return nil, ErrLeaseLostCheckpoint
	}
	return payload, nil
}

// MarkResult records the asset the job produced so a finished job can link to it.
func (c *Context) MarkResult(ctx context.Context, assetID *string) (map[string]any, error) {
	c.ResultAssetID = assetID
	updated, err := c.Service.store().UpdateLeasedJob(ctx, c.JobID, c.LeaseOwner, map[string]any{
		"result_asset_id": assetID,
	})
	if err != nil {
		return nil, err
	}
	if updated == nil {
		c.setLeaseLost()
		return nil, ErrLeaseLost
	}
	return updated, nil
}

func (c *Context) setLeaseLost() {
	c.mu.Lock()
	c.leaseLost = true
	c.mu.Unlock()
}

func (c *Context) isLeaseLost() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.leaseLost
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

// Service is a small in-process worker pool that drains the processing_jobs table.
type Service struct {
	Concurrency      int
	LeaseSeconds     float64
	HeartbeatSeconds float64
	PollSeconds      float64
	Handlers         map[string]Handler
	// Logger mirrors job log lines to the process log with their level, so
	// container logs (docker logs / Synology Container Manager) show the same
	// errors, warnings and progress the job log carries.
	Logger     logging.Sink
	LeaseOwner string
	Store      *store.Store

	// Guard wraps a job run so the online-restore barrier can see that work is in
	// flight. The backup service installs it; nil runs the job directly.
	Guard func(run func())
	// RestoreIntent reports an online restore waiting for the snapshot barrier.
	// Such a job stays queued so it survives the database swap.
	RestoreIntent func() bool
	// Redactor produces the redactor used for failure reports.
	Redactor func() func(string) string
	// RecordError records a service error. The admin service installs it.
	RecordError func(owner, operation, jobID, videoID string, err error)
	// AttributeUsage scopes AI accounting to this job and returns its cleanup.
	AttributeUsage func(owner, operation, videoID, jobID string) func()

	mu      sync.Mutex
	pending []string
	queued  map[string]bool
	running sync.WaitGroup
	stopped chan struct{}
	wake    chan struct{}
	cancel  context.CancelFunc
	started bool
	// onFinished observes every job this worker settled as completed, failed
	// or cancelled (see SetOnFinished). Guarded by mu.
	onFinished func(job map[string]any)
	// drained freezes the pool: no new claims, no reclaim writes. Guarded by mu.
	// Set by the deployment "draining" role and by candidate startup; cleared by
	// Activate. Running jobs keep their lease and finish normally.
	drained bool
	stopMu  sync.Mutex
	claims  atomic.Uint64
}

// NewService builds a service with the documented defaults.
func NewService(database *store.Store, concurrency int, leaseSeconds, pollSeconds float64, logger logging.Sink) *Service {
	service := &Service{
		Concurrency:  intEnv("VIDORA_JOB_CONCURRENCY", 2),
		LeaseSeconds: floatEnv("VIDORA_JOB_LEASE_SECONDS", 120),
		PollSeconds:  floatEnv("VIDORA_JOB_POLL_SECONDS", 1.5),
		Handlers:     map[string]Handler{},
		Logger:       logger,
		Store:        database,
		queued:       map[string]bool{},
	}
	if concurrency > 0 {
		service.Concurrency = concurrency
	}
	if leaseSeconds > 0 {
		service.LeaseSeconds = leaseSeconds
	}
	if pollSeconds > 0 {
		service.PollSeconds = pollSeconds
	}
	service.HeartbeatSeconds = math.Max(0.5, service.LeaseSeconds/3.0)
	if service.Logger == nil {
		service.Logger = func(logging.Level, string, ...any) {}
	}
	service.LeaseOwner = defaultLeaseOwner()
	return service
}

// SetName replaces the random suffix of the lease owner, which makes logs and
// tests readable.
func (s *Service) SetName(name string) {
	host, _ := os.Hostname()
	service := name
	if service == "" {
		service = "main"
	}
	if len(service) > 12 {
		service = service[:12]
	}
	s.LeaseOwner = fmt.Sprintf("%s:%d:%s", host, os.Getpid(), service)
}

// Register installs a handler for one job kind.
func (s *Service) Register(kind string, handler Handler) Handler {
	s.mu.Lock()
	s.Handlers[kind] = handler
	s.mu.Unlock()
	return handler
}

// Submit queues a job in memory. It reports false when the id is already pending.
func (s *Service) Submit(jobID string) bool {
	s.mu.Lock()
	if s.queued[jobID] {
		s.mu.Unlock()
		return false
	}
	s.queued[jobID] = true
	s.pending = append(s.pending, jobID)
	s.mu.Unlock()
	s.signal()
	return true
}

func (s *Service) takePending() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drained {
		return "", false
	}
	if len(s.pending) == 0 {
		return "", false
	}
	jobID := s.pending[0]
	s.pending = s.pending[1:]
	delete(s.queued, jobID)
	return jobID, true
}

// PendingCount reports how many jobs are waiting for a worker.
func (s *Service) PendingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

// Start adopts queued jobs and spawns the workers plus the reclaimer.
func (s *Service) Start(ctx context.Context, adoptQueued bool) *Service {
	s.stopMu.Lock()
	if s.started {
		s.stopMu.Unlock()
		return s
	}
	s.started = true
	s.stopped = make(chan struct{})
	s.wake = make(chan struct{}, 1)
	s.stopMu.Unlock()

	if adoptQueued {
		s.adopt(ctx)
	}
	workerCtx, cancel := context.WithCancel(ctx)
	// Publish the cancel handle under stopMu like Stop reads it, so a
	// concurrent Start/Stop can never touch s.cancel unsynchronized.
	s.stopMu.Lock()
	s.cancel = cancel
	s.stopMu.Unlock()
	for index := 0; index < s.Concurrency; index++ {
		s.running.Add(1)
		go s.worker(workerCtx)
	}
	s.running.Add(1)
	go s.reclaimer(workerCtx)
	return s
}

// adopt hands the pool every database-queued job. The reclaim sweep owns that
// adoption, so this is its first run at start or activation.
func (s *Service) adopt(ctx context.Context) {
	s.Reclaim(ctx)
}

// Drain freezes the pool without stopping it: pending ids and queued rows stay
// for the next adopt, reclaim stops touching the table, and jobs already
// running keep their lease and finish normally. This is the deployment
// "draining" role transition, not a shutdown — use Stop to shut down.
func (s *Service) Drain() {
	s.mu.Lock()
	s.drained = true
	s.mu.Unlock()
}

// Activate reopens the pool for work after Drain (or starts it when the pool
// was left stopped): the database queue is adopted and workers resume taking
// pending ids. This is the candidate -> active deployment transition.
func (s *Service) Activate(ctx context.Context) {
	s.mu.Lock()
	s.drained = false
	s.mu.Unlock()
	s.stopMu.Lock()
	started := s.started
	s.stopMu.Unlock()
	if !started {
		s.Start(ctx, true)
		return
	}
	s.adopt(ctx)
	s.signal()
}

func (s *Service) isDrained() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.drained
}

// stopChan reads the stop channel under the lock Start/Stop swap it with, so
// worker goroutines never race that write (review 資料競爭 #7).
func (s *Service) stopChan() chan struct{} {
	s.stopMu.Lock()
	defer s.stopMu.Unlock()
	return s.stopped
}

// Stop signals the workers and waits for them to return.
func (s *Service) Stop(timeout time.Duration) {
	s.stopMu.Lock()
	if !s.started {
		s.stopMu.Unlock()
		return
	}
	close(s.stopped)
	s.started = false
	cancel := s.cancel
	s.stopMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.signal()
	done := make(chan struct{})
	go func() {
		s.running.Wait()
		close(done)
	}()
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// Reclaim resubmits abandoned jobs and adopts every database-queued job,
// returning the ids that were requeued. A drained pool leaves the job table
// untouched so the next active instance owns recovery instead of two processes
// fighting over stale leases.
func (s *Service) Reclaim(ctx context.Context) []string {
	ids := []string{}
	if s.isDrained() {
		return ids
	}
	expired, err := s.Store.ReclaimExpiredJobs(ctx)
	if err != nil {
		logging.Emit(s.Logger, logging.LevelError, "Vidora job reclaim failed: %s", store.Redact(err.Error()))
		return ids
	}
	ids = append(ids, expired...)
	leases, err := s.Store.RunningJobLeases(ctx)
	if err != nil {
		logging.Emit(s.Logger, logging.LevelError, "Vidora job reclaim failed: %s", store.Redact(err.Error()))
		return ids
	}
	stale := [][2]string{}
	for _, lease := range leases {
		if !LeaseOwnerAlive(lease[1]) {
			stale = append(stale, lease)
		}
	}
	if len(stale) > 0 {
		requeued, err := s.Store.RequeueJobLeases(ctx, stale, "原 worker 已結束，工作由新的 worker 接續。")
		if err != nil {
			logging.Emit(s.Logger, logging.LevelError, "Vidora job reclaim failed: %s", store.Redact(err.Error()))
			return ids
		}
		ids = append(ids, requeued...)
	}
	if err := s.Store.AdoptQueuedJobStages(ctx); err != nil {
		logging.Emit(s.Logger, logging.LevelError, "Vidora stage queue adoption failed: %s", store.Redact(err.Error()))
	}
	// A queued row must not depend on the one-shot in-memory handoff alone:
	// adopt runnable ids on each sweep too (Submit dedupes), so a handoff
	// lost to a restart window, a request served by a drained peer instance or
	// a transient claim failure heals within one sweep instead of leaving the
	// job queued forever.
	s.WakeQueued(ctx)
	return ids
}

// WakeQueued hands runnable jobs to local workers after a stage is released.
// Other instances also pick up the same queue through their recovery sweep.
func (s *Service) WakeQueued(ctx context.Context) {
	if s.isDrained() || ctx.Err() != nil {
		return
	}
	queued, err := s.Store.RunnableJobIDs(ctx)
	if err != nil {
		logging.Emit(s.Logger, logging.LevelError, "Vidora job reclaim failed: %s", store.Redact(err.Error()))
		return
	}
	for _, id := range queued {
		s.Submit(id)
	}
}

func (s *Service) reclaimer(ctx context.Context) {
	defer s.running.Done()
	// Last-ditch: a panic escaping here would end the whole process.
	defer func() {
		if recovered := recover(); recovered != nil {
			logging.Emit(s.Logger, logging.LevelError, "Vidora job reclaimer crashed: %v", recovered)
		}
	}()
	ticker := time.NewTicker(time.Duration(math.Max(2.0, s.PollSeconds*4) * float64(time.Second)))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stopChan():
			return
		case <-ticker.C:
			s.Reclaim(ctx)
		}
	}
}

func (s *Service) worker(ctx context.Context) {
	defer s.running.Done()
	// Last-ditch: a panic escaping the loop would end the whole process.
	defer func() {
		if recovered := recover(); recovered != nil {
			logging.Emit(s.Logger, logging.LevelError, "Vidora job worker crashed: %v", recovered)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stopChan():
			return
		default:
		}
		jobID, ok := s.takePending()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-s.stopChan():
				return
			case <-s.wake:
			case <-time.After(time.Duration(s.PollSeconds * float64(time.Second))):
			}
			continue
		}
		// Guard the whole run: a panic inside claiming/finishing must log and
		// keep the worker alive, not take the process down.
		if err := runGuarded(func() error {
			_, err := s.RunJob(ctx, jobID)
			return err
		}); err != nil {
			logging.Emit(s.Logger, logging.LevelError, "Vidora job %s crashed: %s", jobID, store.Redact(err.Error()))
		}
	}
}

// RunJob claims and runs one job. It returns the final job row, or nil when the
// job was not claimable.
func (s *Service) RunJob(ctx context.Context, jobID string) (map[string]any, error) {
	var finished map[string]any
	var result error
	run := func() {
		finished, result = s.runJob(ctx, jobID)
	}
	if s.Guard != nil {
		s.Guard(run)
	} else {
		run()
	}
	return finished, result
}

func (s *Service) runJob(ctx context.Context, jobID string) (map[string]any, error) {
	if s.RestoreIntent != nil && s.RestoreIntent() {
		// An online restore is waiting for the snapshot barrier. Leave the job
		// queued so it survives the swap instead of racing the database swap.
		return nil, nil
	}
	leaseOwner := fmt.Sprintf("%s-%d", s.LeaseOwner, s.claims.Add(1))
	job, err := s.Store.ClaimJob(ctx, jobID, leaseOwner, s.LeaseSeconds)
	if err != nil {
		return nil, err
	}
	if job == nil {
		return nil, nil
	}
	defer s.WakeQueued(ctx)
	jobContext := newContext(s, job, leaseOwner)
	handlerCtx, cancelHandler := context.WithCancel(ctx)
	defer cancelHandler()
	heartbeatDone := make(chan struct{})
	heartbeatStop := make(chan struct{})
	go s.heartbeat(jobContext, heartbeatDone, heartbeatStop, cancelHandler)
	// The heartbeat must stop whenever runJob returns — including the early
	// FinishJob failure below — or it renews the lease forever and the job is
	// stuck "running" with no worker attached (review 高風險 #1).
	defer func() {
		close(heartbeatStop)
		<-heartbeatDone
	}()

	handler := s.handler(jobContext.Kind)
	if handler == nil {
		err = fmt.Errorf("不支援的工作類型：%s", jobContext.Kind)
	} else {
		release := func() {}
		if s.AttributeUsage != nil {
			release = s.AttributeUsage(textOf(job["owner"]), jobContext.Kind, jobContext.VideoID, jobID)
		}
		err = runGuarded(func() error { return handler(handlerCtx, jobContext) })
		release()
	}
	if errors.Is(err, ErrStageQueued) {
		return nil, nil
	}
	if handlerCtx.Err() != nil && ctx.Err() == nil {
		if stopped := jobContext.Check(ctx); stopped != nil {
			err = stopped
		}
	}

	var finished map[string]any
	if err == nil {
		if jobContext.CompletedJob != nil {
			finished = jobContext.CompletedJob
		} else if checkErr := jobContext.Check(ctx); checkErr != nil {
			err = checkErr
		} else {
			step := jobContext.Step
			if step == "" {
				step = "處理完成"
			}
			finished, err = s.Store.FinishJob(ctx, jobID, leaseOwner, "completed", step, "")
			if err != nil {
				return nil, err
			}
			if finished != nil {
				jobContext.Step = textOf(finished["step"])
				if jobContext.Step == "" {
					jobContext.Step = "處理完成"
				}
				jobContext.Note(ctx, "工作完成。")
			}
		}
	}

	switch {
	case errors.Is(err, ErrCancelled), errors.Is(err, store.ErrSubtitleWriteCancelled):
		finished, _ = s.Store.FinishJob(ctx, jobID, leaseOwner, "cancelled", "已取消", "使用者取消工作。")
		s.recordEvent(ctx, jobID, jobContext.Step, "工作已取消。", logging.LevelWarn)
	case errors.Is(err, ErrLeaseLost), errors.Is(err, ErrLeaseLostCheckpoint), errors.Is(err, store.ErrSubtitleWriteLeaseLost):
		finished = nil
		s.recordEvent(ctx, jobID, jobContext.Step, "執行權已失效，停止寫回結果。", logging.LevelWarn)
	case err != nil:
		redactFailure := s.redactor()
		message := truncateRunes(firstNonEmpty(redactFailure(trimSpace(err.Error())), "背景工作失敗。"), 2000)
		requested, cancelErr := s.Store.JobCancelRequested(ctx, jobID)
		if cancelErr == nil && requested {
			finished, _ = s.Store.FinishJob(ctx, jobID, leaseOwner, "cancelled", "已取消", "使用者取消工作。")
			s.recordEvent(ctx, jobID, jobContext.Step, "已取消；停止前的訊息："+message, logging.LevelWarn)
		} else {
			finished, _ = s.Store.FinishJob(ctx, jobID, leaseOwner, "failed", "處理失敗", message)
			s.recordEvent(ctx, jobID, jobContext.Step, message, logging.LevelError)
			s.Store.AddJobEvent(ctx, jobID, redactFailure(ErrorDetail(err)), ErrorDetailLevel, ErrorDetailStage, store.MaxJobDetailBytes)
			if s.RecordError != nil {
				s.RecordError(textOf(job["owner"]), jobContext.Kind, jobID, jobContext.VideoID, err)
			}
		}
	}

	s.reportFinished(finished)
	return finished, nil
}

// recordEvent writes one job-event line and mirrors it to the process log —
// the shared shape behind notes, warnings and every settle path above. The
// mirror goes first and unconditionally, so container logs (docker logs,
// Synology Container Manager) show job progress and warnings even when the
// job-event write fails; it is truncated like every other log line.
func (s *Service) recordEvent(ctx context.Context, jobID, step, message string, level logging.Level) map[string]any {
	redacted := store.Redact(message)
	logging.Emit(s.Logger, level, "Vidora job %s: %s", jobID, truncateRunes(redacted, 2000))
	event, err := s.Store.AddJobEvent(ctx, jobID, redacted, string(level), step, store.MaxJobEventBytes)
	if err != nil {
		logging.Emit(s.Logger, logging.LevelWarn, "Vidora job %s log failed: %v", jobID, err)
		return nil
	}
	return event
}

// SetOnFinished installs the observer told about every job this worker
// settled — completed, failed or cancelled; a lost lease is not reported
// because another worker owns the outcome. It runs after the job's final row
// is written and can never change it: a panic is contained and logged. The
// push notifier uses it to tell the owner's phone a transcription finished.
func (s *Service) SetOnFinished(observer func(job map[string]any)) {
	s.mu.Lock()
	s.onFinished = observer
	s.mu.Unlock()
}

func (s *Service) reportFinished(finished map[string]any) {
	if finished == nil {
		return
	}
	s.mu.Lock()
	observer := s.onFinished
	s.mu.Unlock()
	if observer == nil {
		return
	}
	if err := runGuarded(func() error {
		observer(finished)
		return nil
	}); err != nil {
		logging.Emit(s.Logger, logging.LevelError, "Vidora job %s finish observer crashed: %s", textOf(finished["id"]), store.Redact(err.Error()))
	}
}

func (s *Service) heartbeat(jobContext *Context, done chan<- struct{}, stop <-chan struct{}, cancelHandler context.CancelFunc) {
	defer close(done)
	// A panic here would take the process down; the lease then simply expires
	// and the reclaimer requeues the job.
	defer func() {
		if recovered := recover(); recovered != nil {
			logging.Emit(s.Logger, logging.LevelError, "Vidora job %s heartbeat crashed: %v", jobContext.JobID, recovered)
		}
	}()
	interval := time.Duration(s.HeartbeatSeconds * float64(time.Second))
	leaseSeconds := s.LeaseSeconds
	stopped := s.stopChan()
	for {
		if jobContext.isLeaseLost() {
			return
		}
		select {
		case <-stop:
			return
		case <-stopped:
			return
		case <-time.After(interval):
		}
		if jobContext.isLeaseLost() {
			return
		}
		ctx := context.Background()
		alive, err := s.Store.HeartbeatJob(ctx, jobContext.JobID, jobContext.LeaseOwner, leaseSeconds)
		if err != nil {
			logging.Emit(s.Logger, logging.LevelWarn, "Vidora job %s heartbeat failed: %s", jobContext.JobID, store.Redact(err.Error()))
			continue
		}
		if !alive {
			jobContext.setLeaseLost()
			cancelHandler()
			return
		}
		if requested, err := s.Store.JobCancelRequested(ctx, jobContext.JobID); err == nil && requested {
			jobContext.mu.Lock()
			jobContext.cancelled = true
			jobContext.mu.Unlock()
			// The stage ticket remains live until the cancelled handler exits.
			cancelHandler()
		}
	}
}

func (s *Service) handler(kind string) Handler {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Handlers[kind]
}

func (s *Service) store() *store.Store { return s.Store }

func (s *Service) redactor() func(string) string {
	if s.Redactor != nil {
		if redact := s.Redactor(); redact != nil {
			return redact
		}
	}
	// Without an admin service there are no stored credentials to hide, so the
	// generic redaction is the faithful default; the admin service installs the
	// key-aware redactor once it exists.
	return store.Redact
}

func (s *Service) signal() {
	s.stopMu.Lock()
	wake := s.wake
	s.stopMu.Unlock()
	if wake == nil {
		return
	}
	select {
	case wake <- struct{}{}:
	default:
	}
}

func newContext(service *Service, job map[string]any, leaseOwner string) *Context {
	return &Context{
		Service:       service,
		Job:           job,
		JobID:         textOf(job["id"]),
		VideoID:       textOf(job["video_id"]),
		Kind:          firstNonEmpty(textOf(job["kind"]), "pipeline"),
		Language:      textOf(job["language"]),
		AutoProcess:   truthy(job["auto_process"]),
		Glossary:      anySliceOf(job["glossary"]),
		Params:        objectOf(job["params"]),
		Checkpoint:    objectOf(job["checkpoint"]),
		LeaseOwner:    leaseOwner,
		Step:          textOf(job["step"]),
		Progress:      int(toIntValue(job["progress"])),
		ResultAssetID: optionalText(job["result_asset_id"]),
		Logger:        service.Logger,
	}
}

func anySliceOf(value any) []any {
	if list, ok := value.([]any); ok {
		if list == nil {
			return []any{}
		}
		return list
	}
	return []any{}
}

func objectOf(value any) map[string]any {
	if object, ok := value.(map[string]any); ok && object != nil {
		return object
	}
	return map[string]any{}
}

func toIntValue(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	}
	return 0
}

func optionalText(value any) *string {
	text := textOf(value)
	if text == "" {
		return nil
	}
	return &text
}

func textOf(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	}
	return ""
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case int64:
		return typed != 0
	case int:
		return typed != 0
	case float64:
		return typed != 0
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func intEnv(name string, fallback int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	if parsed < 1 {
		return 1
	}
	return parsed
}

func floatEnv(name string, fallback float64) float64 {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback
	}
	return parsed
}
