package ai

import (
	"context"
	"sync"
	"time"
)

// ModelLimits is one model's pacing budget, configured per AI service. A zero
// value means unlimited: RPM and TPM pace dispatches, while RPD is only the
// advisory figure the administrator interface shows beside today's count —
// calls are never refused for reaching the daily number.
type ModelLimits struct {
	// RPM caps the requests one minute may hold. Dispatches are spaced evenly
	// (60/RPM seconds apart), so a burst of callers queues and reaches the
	// provider one by one instead of all at once.
	RPM int
	// TPM caps the tokens one minute may hold, measured from the counts the
	// provider itself returns. A queued dispatch waits while the last minute's
	// observed tokens fill the budget; one in-flight request may pass the line
	// before its own tokens are known.
	TPM int
	// RPD is the advisory requests-per-day figure.
	RPD int
}

// Gate paces provider dispatches per model. Waiters for one model form a FIFO
// queue, so the caller that asked first is dispatched first and nothing hits
// the provider as a burst.
type Gate struct {
	now   func() time.Time
	sleep func(context.Context, time.Duration) error

	mu      sync.Mutex
	entries map[string]*gateEntry
}

// maxGateEntries bounds the per-model pacing table (審查 B2-2).
const maxGateEntries = 256

// gateEntry is one model's queue and accounting.
type gateEntry struct {
	// slot serialises pacing decisions in arrival order: a capacity-one
	// channel wakes its waiters FIFO, unlike a mutex.
	slot chan struct{}

	mu       sync.Mutex
	last     time.Time     // when the previous dispatch was booked
	samples  []tokenSample // observed token usage inside the minute window
	dayKey   string        // local date the count belongs to
	dayCount int           // dispatches booked today
}

// tokenSample is one finished call's token usage.
type tokenSample struct {
	at     time.Time
	tokens int
}

// Limiter paces every provider call the server makes. Tests replace it with a
// gate on a fake clock.
var Limiter = NewGate()

// NewGate builds a pacing gate on the real clock.
func NewGate() *Gate {
	return &Gate{
		now:     time.Now,
		sleep:   sleepContext,
		entries: map[string]*gateEntry{},
	}
}

// Wait blocks until one dispatch to the key fits the pacing budget, then books
// it. The wait is FIFO per model and stops as soon as ctx is cancelled.
func (g *Gate) Wait(ctx context.Context, key string, limits ModelLimits) error {
	entry := g.entry(key)
	if limits.RPM <= 0 && limits.TPM <= 0 {
		entry.mu.Lock()
		entry.book(g.now())
		entry.mu.Unlock()
		return nil
	}
	// 排隊取得 slot 必須可取消：工作取消後不應再佔用 RPM 配額。
	select {
	case entry.slot <- struct{}{}:
	case <-ctx.Done():
		return runtimeErrorf("%s", "AI 呼叫已取消。")
	}
	defer func() { <-entry.slot }()
	if err := ctx.Err(); err != nil {
		return runtimeErrorf("%s", "AI 呼叫已取消。")
	}
	for {
		now := g.now()
		entry.mu.Lock()
		wait := entry.waitLocked(now, limits)
		if wait <= 0 {
			entry.book(now)
			entry.mu.Unlock()
			return nil
		}
		entry.mu.Unlock()
		if err := g.sleep(ctx, wait); err != nil {
			return runtimeErrorf("%s", "AI 呼叫已取消。")
		}
	}
}

// Observe books one finished call's token usage into the minute window.
func (g *Gate) Observe(key string, tokens int) {
	if tokens <= 0 {
		return
	}
	entry := g.entry(key)
	now := g.now()
	entry.mu.Lock()
	defer entry.mu.Unlock()
	entry.samples = append(entry.samples, tokenSample{at: now, tokens: tokens})
	entry.samples = entry.samplesSince(now.Add(-time.Minute))
}

// Today returns how many dispatches the key has booked since the local day
// began. It is the number the RPD figure is measured against.
func (g *Gate) Today(key string) int {
	entry := g.entry(key)
	now := g.now()
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.dayKey != dayKey(now) {
		return 0
	}
	return entry.dayCount
}

// Reset forgets every model's queue and counts.
func (g *Gate) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.entries = map[string]*gateEntry{}
}

// entry returns the key's queue, creating it on first use. Model keys come
// from configuration so growth is normally bounded; the cap plus idle eviction
// still keeps a key-churn configuration history from growing memory for ever
// (審查 B2-2).
func (g *Gate) entry(key string) *gateEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.entries[key]
	if !ok {
		if len(g.entries) >= maxGateEntries {
			g.evictOldestLocked()
		}
		entry = &gateEntry{slot: make(chan struct{}, 1)}
		g.entries[key] = entry
	}
	return entry
}

// evictOldestLocked drops the least recently booked entry to make room. An
// entry with a dispatch in flight is spared when any quieter entry exists:
// evicting a live queue would split one model's pacing state (審查 B12).
// Caller holds g.mu.
func (g *Gate) evictOldestLocked() {
	pick := func(quietOnly bool) (string, time.Time, bool) {
		oldestKey := ""
		var oldest time.Time
		found := false
		for key, entry := range g.entries {
			entry.mu.Lock()
			last := entry.last
			entry.mu.Unlock()
			if quietOnly && len(entry.slot) > 0 {
				continue
			}
			if !found || last.Before(oldest) {
				oldestKey, oldest, found = key, last, true
			}
		}
		return oldestKey, oldest, found
	}
	oldestKey, _, found := pick(true)
	if !found {
		oldestKey, _, found = pick(false)
	}
	if found {
		delete(g.entries, oldestKey)
	}
}

// waitLocked is how long this entry must hold back the next dispatch: until
// the even RPM spacing allows it and the observed token usage leaves budget.
// Caller holds entry.mu.
func (e *gateEntry) waitLocked(now time.Time, limits ModelLimits) time.Duration {
	var wait time.Duration
	if limits.RPM > 0 && !e.last.IsZero() {
		spacing := time.Minute / time.Duration(limits.RPM)
		if next := e.last.Add(spacing); now.Before(next) {
			wait = next.Sub(now)
		}
	}
	if limits.TPM > 0 {
		e.samples = e.samplesSince(now.Add(-time.Minute))
		total := 0
		for _, sample := range e.samples {
			total += sample.tokens
		}
		if total >= limits.TPM {
			// The budget frees only as the oldest samples age out of the
			// minute; wait for the first moment the remainder fits again.
			budget := total
			for _, sample := range e.samples {
				budget -= sample.tokens
				if budget < limits.TPM {
					if until := sample.at.Add(time.Minute).Sub(now); until > wait {
						wait = until
					}
					break
				}
			}
		}
	}
	return wait
}

// book records one admitted dispatch. Caller holds entry.mu.
func (e *gateEntry) book(now time.Time) {
	e.last = now
	day := dayKey(now)
	if e.dayKey != day {
		e.dayKey, e.dayCount = day, 0
	}
	e.dayCount++
}

// samplesSince drops the samples older than cutoff.
func (e *gateEntry) samplesSince(cutoff time.Time) []tokenSample {
	kept := e.samples[:0]
	for _, sample := range e.samples {
		if !sample.at.Before(cutoff) {
			kept = append(kept, sample)
		}
	}
	return kept
}

// dayKey is the local calendar date a dispatch counts under.
func dayKey(now time.Time) string { return now.Format("2006-01-02") }

// sleepContext waits without blocking cancellation: a queued call whose job is
// cancelled must leave the queue instead of holding it.
func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// responseTokens reads the provider's own token counts out of a completion or
// transcription response. A provider that reports none counts as zero.
func responseTokens(response map[string]any) int {
	block, ok := response["usage"].(map[string]any)
	if !ok {
		return 0
	}
	for _, pair := range [][2]string{
		{"prompt_tokens", "completion_tokens"},
		{"input_tokens", "output_tokens"},
	} {
		total, found := 0, false
		for _, name := range pair {
			if value, is := intValue(block[name]); is && value > 0 {
				total += value
				found = true
			}
		}
		if found {
			return total
		}
	}
	return 0
}
