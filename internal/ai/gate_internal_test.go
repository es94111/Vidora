package ai

import (
	"context"
	"sync"
	"testing"
	"time"
)

// fakeClock is the gate's time source in tests.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 6, 1, 8, 0, 0, 0, time.Local)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(delay time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delay)
}

// recordingSleep finishes each wait instantly but moves the fake clock by the
// waited span and records it.
type recordingSleep struct {
	clock *fakeClock
	mu    sync.Mutex
	waits []time.Duration
}

func (s *recordingSleep) sleep(_ context.Context, delay time.Duration) error {
	s.mu.Lock()
	s.waits = append(s.waits, delay)
	s.mu.Unlock()
	s.clock.Advance(delay)
	return nil
}

func (s *recordingSleep) recorded() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.waits...)
}

// blockingSleep parks each sleeper until the test releases it, so queue order
// is observable.
type blockingSleep struct {
	clock   *fakeClock
	started chan time.Duration
	release chan struct{}
}

func (s *blockingSleep) sleep(ctx context.Context, delay time.Duration) error {
	select {
	case s.started <- delay:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-s.release:
		s.clock.Advance(delay)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestGateSpacesDispatchesEvenly(t *testing.T) {
	clock := newFakeClock()
	sleeps := &recordingSleep{clock: clock}
	gate := &Gate{now: clock.Now, sleep: sleeps.sleep, entries: map[string]*gateEntry{}}
	ctx := context.Background()
	limits := ModelLimits{RPM: 3} // one dispatch every 20 seconds

	for count := 0; count < 4; count++ {
		if err := gate.Wait(ctx, "model", limits); err != nil {
			t.Fatalf("wait %d: %v", count, err)
		}
	}
	waits := sleeps.recorded()
	if len(waits) != 3 || waits[0] != 20*time.Second || waits[1] != 20*time.Second || waits[2] != 20*time.Second {
		t.Fatalf("waits = %v, want three 20s steps", waits)
	}
	if today := gate.Today("model"); today != 4 {
		t.Fatalf("today = %d, want 4", today)
	}
}

func TestGateQueuesWaitersInArrivalOrder(t *testing.T) {
	clock := newFakeClock()
	sleeps := &blockingSleep{clock: clock, started: make(chan time.Duration), release: make(chan struct{})}
	gate := &Gate{now: clock.Now, sleep: sleeps.sleep, entries: map[string]*gateEntry{}}
	ctx := context.Background()
	limits := ModelLimits{RPM: 1} // one dispatch per minute

	if err := gate.Wait(ctx, "model", limits); err != nil {
		t.Fatalf("first dispatch: %v", err)
	}

	type waiterResult struct {
		tokens int
		err    error
	}
	done := make(chan waiterResult, 2)
	waiter := func(tokens int, waiterLimits ModelLimits) {
		err := gate.Wait(ctx, "model", waiterLimits)
		if err == nil {
			gate.Observe("model", tokens)
		}
		done <- waiterResult{tokens: tokens, err: err}
	}

	go waiter(200, limits)
	if delay := <-sleeps.started; delay != time.Minute {
		t.Fatalf("second waiter waited %v, want 1m", delay)
	}
	// The second waiter now holds the queue slot inside its sleep; a third
	// waiter started behind it must be served only after it books.
	go waiter(300, ModelLimits{RPM: 2})
	time.Sleep(50 * time.Millisecond)
	sleeps.release <- struct{}{}
	if delay := <-sleeps.started; delay != 30*time.Second {
		t.Fatalf("third waiter waited %v, want 30s after the second waiter books", delay)
	}
	first := <-done
	if first.err != nil {
		t.Fatalf("second waiter: %v", first.err)
	}
	if first.tokens != 200 {
		t.Fatalf("first queued dispatch observed %d tokens, want 200", first.tokens)
	}
	sleeps.release <- struct{}{}
	second := <-done
	if second.err != nil {
		t.Fatalf("third waiter: %v", second.err)
	}
	if second.tokens != 300 {
		t.Fatalf("second queued dispatch observed %d tokens, want 300", second.tokens)
	}

	entry := gate.entry("model")
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if len(entry.samples) != 2 || entry.samples[0].tokens != 200 || entry.samples[1].tokens != 300 {
		t.Fatalf("samples = %+v, want [200 300] in arrival order", entry.samples)
	}
	if entry.dayCount != 3 {
		t.Fatalf("day count = %d, want 3", entry.dayCount)
	}
}

func TestGateHoldsBackOnTokenBudget(t *testing.T) {
	clock := newFakeClock()
	sleeps := &recordingSleep{clock: clock}
	gate := &Gate{now: clock.Now, sleep: sleeps.sleep, entries: map[string]*gateEntry{}}
	ctx := context.Background()
	limits := ModelLimits{TPM: 100}

	gate.Observe("model", 90) // T0
	clock.Advance(30 * time.Second)
	gate.Observe("model", 90)       // T0+30s
	clock.Advance(10 * time.Second) // now T0+40s: 180 tokens in the window

	if err := gate.Wait(ctx, "model", limits); err != nil {
		t.Fatalf("wait: %v", err)
	}
	// The budget frees when the oldest sample (T0) ages out at T0+60s, which
	// is 20 seconds away.
	waits := sleeps.recorded()
	if len(waits) != 1 || waits[0] != 20*time.Second {
		t.Fatalf("waits = %v, want one 20s step", waits)
	}
}

func TestGateWaitStopsOnCancel(t *testing.T) {
	gate := NewGate()
	ctx, cancel := context.WithCancel(context.Background())
	if err := gate.Wait(ctx, "model", ModelLimits{RPM: 1}); err != nil {
		t.Fatalf("first dispatch: %v", err)
	}
	cancel()
	err := gate.Wait(ctx, "model", ModelLimits{RPM: 1})
	if err == nil {
		t.Fatalf("queued wait must fail once its context is cancelled")
	}
}

func TestGateTodayRollsOverTheLocalDay(t *testing.T) {
	clock := newFakeClock()
	sleeps := &recordingSleep{clock: clock}
	gate := &Gate{now: clock.Now, sleep: sleeps.sleep, entries: map[string]*gateEntry{}}
	ctx := context.Background()

	for count := 0; count < 2; count++ {
		if err := gate.Wait(ctx, "model", ModelLimits{}); err != nil {
			t.Fatalf("wait: %v", err)
		}
	}
	if today := gate.Today("model"); today != 2 {
		t.Fatalf("today = %d, want 2", today)
	}
	clock.Advance(24 * time.Hour)
	if today := gate.Today("model"); today != 0 {
		t.Fatalf("today after midnight = %d, want 0", today)
	}
	if err := gate.Wait(ctx, "model", ModelLimits{}); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if today := gate.Today("model"); today != 1 {
		t.Fatalf("today = %d, want 1", today)
	}
}

func TestResponseTokens(t *testing.T) {
	cases := []struct {
		name     string
		response map[string]any
		want     int
	}{
		{name: "no usage", response: map[string]any{}, want: 0},
		{name: "openai pair", response: map[string]any{
			"usage": map[string]any{"prompt_tokens": 120.0, "completion_tokens": 30.0, "total_tokens": 150.0},
		}, want: 150},
		{name: "gemini pair", response: map[string]any{
			"usage": map[string]any{"input_tokens": int64(40), "output_tokens": int64(10)},
		}, want: 50},
		{name: "zeros", response: map[string]any{
			"usage": map[string]any{"prompt_tokens": 0, "completion_tokens": 0},
		}, want: 0},
	}
	for _, testCase := range cases {
		if got := responseTokens(testCase.response); got != testCase.want {
			t.Fatalf("%s: tokens = %d, want %d", testCase.name, got, testCase.want)
		}
	}
}
