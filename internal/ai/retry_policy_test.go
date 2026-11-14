package ai_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/ai"
)

// retryHarness serves attempts from a scripted list of statuses and records
// the waits the retry policy slept through. retryAfter is the header the first
// refusal carries when the provider names its own wait.
type retryHarness struct {
	server        *httptest.Server
	mu            sync.Mutex
	waited        []time.Duration
	attempt       int
	script        []int
	retryAfter    string
	requestBodies []string
}

func newRetryHarness(t *testing.T, script []int, retryAfter string) *retryHarness {
	t.Helper()
	harness := &retryHarness{script: script, retryAfter: retryAfter}
	harness.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		harness.mu.Lock()
		index := harness.attempt
		harness.attempt++
		harness.requestBodies = append(harness.requestBodies, string(body))
		harness.mu.Unlock()
		status := harness.script[index]
		if status != http.StatusOK {
			if harness.retryAfter != "" && index == 0 {
				writer.Header().Set("Retry-After", harness.retryAfter)
			}
			writer.WriteHeader(status)
			_, _ = io.WriteString(writer, `{"error":"redacted"}`)
			return
		}
		_, _ = io.WriteString(writer, `{"ok":true}`)
	}))
	t.Cleanup(harness.server.Close)
	original := ai.Sleep
	ai.Sleep = func(_ context.Context, delay time.Duration) error {
		harness.mu.Lock()
		harness.waited = append(harness.waited, delay)
		harness.mu.Unlock()
		return nil
	}
	t.Cleanup(func() { ai.Sleep = original })
	return harness
}

func (h *retryHarness) open(t *testing.T, policy ai.RetryPolicy) (ai.HTTPResponse, error) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, h.server.URL, strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	return ai.OpenRetry(h.server.Client(), request, 30, policy)
}

func (h *retryHarness) record() (int, []time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.attempt, append([]time.Duration(nil), h.waited...)
}

func (h *retryHarness) bodies() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.requestBodies...)
}

// TestOpenRetryPolicy checks the behaviour one administrator-configured retry
// policy buys: a flat wait between a bounded number of extra attempts, with the
// provider's own Retry-After still winning when it names one.
func TestOpenRetryPolicy(t *testing.T) {
	t.Run("flat waits between extra attempts", func(t *testing.T) {
		harness := newRetryHarness(t, []int{429, 429, 429}, "")
		_, err := harness.open(t, ai.RetryPolicy{Retries: 2, WaitSeconds: 5})
		if err == nil {
			t.Fatalf("refused request must fail")
		}
		attempts, waits := harness.record()
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
		if len(waits) != 2 {
			t.Fatalf("waits = %v, want two jittered 5s steps", waits)
		}
		jitteredWait(t, waits[0], 5*time.Second)
		jitteredWait(t, waits[1], 5*time.Second)
	})
	t.Run("success after one refusal", func(t *testing.T) {
		harness := newRetryHarness(t, []int{503, 200}, "")
		response, err := harness.open(t, ai.RetryPolicy{Retries: 3, WaitSeconds: 5})
		if err != nil || response.Status != http.StatusOK {
			t.Fatalf("response = %+v, %v", response, err)
		}
		attempts, waits := harness.record()
		if attempts != 2 || len(waits) != 1 {
			t.Fatalf("attempts = %d, waits = %v", attempts, waits)
		}
		bodies := harness.bodies()
		if len(bodies) != 2 || bodies[0] != `{}` || bodies[1] != `{}` {
			t.Fatalf("request bodies = %q, want the same body on both attempts", bodies)
		}
		jitteredWait(t, waits[0], 5*time.Second)
	})
	t.Run("408 is retryable", func(t *testing.T) {
		harness := newRetryHarness(t, []int{408, 200}, "")
		response, err := harness.open(t, ai.RetryPolicy{Retries: 1, WaitSeconds: 5})
		if err != nil || response.Status != http.StatusOK {
			t.Fatalf("response = %+v, %v", response, err)
		}
		attempts, waits := harness.record()
		if attempts != 2 || len(waits) != 1 {
			t.Fatalf("attempts = %d, waits = %v", attempts, waits)
		}
	})
	t.Run("retry-after wins over the flat wait", func(t *testing.T) {
		harness := newRetryHarness(t, []int{429, 200}, "7")
		response, err := harness.open(t, ai.RetryPolicy{Retries: 3, WaitSeconds: 30})
		if err != nil || response.Status != http.StatusOK {
			t.Fatalf("response = %+v, %v", response, err)
		}
		_, waits := harness.record()
		if len(waits) != 1 || waits[0] != 7*time.Second {
			t.Fatalf("waits = %v, want the provider's 7s", waits)
		}
	})
	t.Run("non-replayable request body is not retried", func(t *testing.T) {
		harness := newRetryHarness(t, []int{503, 200}, "")
		request, err := http.NewRequest(http.MethodPost, harness.server.URL, nil)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		request.Body = io.NopCloser(strings.NewReader(`{}`))
		request.ContentLength = 2
		_, err = ai.OpenRetry(harness.server.Client(), request, 30, ai.RetryPolicy{Retries: 1, WaitSeconds: 5})
		if err == nil {
			t.Fatal("refused non-replayable request must fail without retrying")
		}
		attempts, waits := harness.record()
		if attempts != 1 || len(waits) != 0 {
			t.Fatalf("attempts = %d, waits = %v, want a single send", attempts, waits)
		}
	})
	t.Run("cancellation interrupts retry wait", func(t *testing.T) {
		harness := newRetryHarness(t, []int{503, 200}, "")
		request, err := http.NewRequest(http.MethodPost, harness.server.URL, strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		request = request.WithContext(ctx)

		original := ai.Sleep
		ai.Sleep = func(ctx context.Context, _ time.Duration) error {
			cancel()
			return ctx.Err()
		}
		defer func() { ai.Sleep = original }()

		_, err = ai.OpenRetry(harness.server.Client(), request, 30, ai.RetryPolicy{Retries: 1, WaitSeconds: 3600})
		if err != context.Canceled {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
		attempts, waits := harness.record()
		if attempts != 1 || len(waits) != 0 {
			t.Fatalf("attempts = %d, waits = %v, want one send and no completed wait", attempts, waits)
		}
	})
	t.Run("zero retries stops after the first failure", func(t *testing.T) {
		harness := newRetryHarness(t, []int{503}, "")
		_, err := harness.open(t, ai.RetryPolicy{Retries: 0, WaitSeconds: 5})
		if err == nil {
			t.Fatalf("refused request must fail")
		}
		attempts, waits := harness.record()
		if attempts != 1 || len(waits) != 0 {
			t.Fatalf("attempts = %d, waits = %v, want a single send", attempts, waits)
		}
	})
	t.Run("statuses outside the retry set are reported at once", func(t *testing.T) {
		for _, status := range []int{400, 500, 502, 504, 529} {
			t.Run(http.StatusText(status), func(t *testing.T) {
				harness := newRetryHarness(t, []int{status}, "")
				_, err := harness.open(t, ai.RetryPolicy{Retries: 3, WaitSeconds: 5})
				if err == nil {
					t.Fatalf("refused request must fail")
				}
				attempts, waits := harness.record()
				if attempts != 1 || len(waits) != 0 {
					t.Fatalf("attempts = %d, waits = %v, want a single send", attempts, waits)
				}
			})
		}
	})
	t.Run("never-sent transport failures share the same count", func(t *testing.T) {
		var (
			mu     sync.Mutex
			waited []time.Duration
		)
		original := ai.Sleep
		ai.Sleep = func(_ context.Context, delay time.Duration) error {
			mu.Lock()
			waited = append(waited, delay)
			mu.Unlock()
			return nil
		}
		defer func() { ai.Sleep = original }()
		request, err := http.NewRequest(http.MethodPost, "http://provider.invalid/v1", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		_, err = ai.OpenRetry(refusingDoer{}, request, 30, ai.RetryPolicy{Retries: 2, WaitSeconds: 5})
		if err == nil {
			t.Fatalf("unreachable provider must fail")
		}
		if len(waited) != 2 {
			t.Fatalf("waits = %v, want two jittered 5s steps", waited)
		}
		jitteredWait(t, waited[0], 5*time.Second)
		jitteredWait(t, waited[1], 5*time.Second)
	})
}

// jitteredWait asserts the wait lies in the jittered half-open range
// [base/2, base) that jitteredDelay produces.
func jitteredWait(t *testing.T, wait time.Duration, base time.Duration) {
	t.Helper()
	if wait < base/2 || wait >= base {
		t.Fatalf("wait = %v, want [%v, %v)", wait, base/2, base)
	}
}

// refusingDoer fails before any byte leaves, which is the only transport
// failure the policy retries.
type refusingDoer struct{}

func (refusingDoer) Do(*http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
}
