package ai_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/ai"
)

// TestReplyGolden replays the reply-parsing and error-text baseline. Junk model
// replies must be reported as errors, never as a traceback.
func TestReplyGolden(t *testing.T) {
	replies := mustMap(t, mustMap(t, loadJSONFixture(t, "provider.json")["provider"])["replies"])
	t.Run("json", func(t *testing.T) {
		for _, item := range mustSlice(t, replies["json"]) {
			fields := mustMap(t, item)
			raw := stringField(t, fields, "raw")
			recorded := mustMap(t, fields["outcome"])
			value, err := ai.ParseJSONReply(raw)
			want, isValue := recorded["value"]
			if isValue {
				if err != nil {
					t.Fatalf("%q: wanted a value, got %v", raw, err)
				}
				compareJSON(t, want, value)
				continue
			}
			if err == nil {
				t.Fatalf("%q: wanted an error, got %v", raw, value)
			}
			// The wording of a Python decoder error is not reproduced, only the fact
			// that the reply was rejected.
			if err.Error() == "" {
				t.Fatalf("%q: error has no message", raw)
			}
		}
	})
	t.Run("http_messages", func(t *testing.T) {
		for _, item := range mustSlice(t, replies["http_messages"]) {
			fields := mustMap(t, item)
			code := int(numberOf(t, fields["code"]))
			expectOutcome(t, fields["outcome"],
				func() any { return ai.HTTPErrorText(code) }, func() error { return nil })
		}
	})
	t.Run("retry_after", func(t *testing.T) {
		for _, item := range mustSlice(t, replies["retry_after"]) {
			fields := mustMap(t, item)
			body := stringField(t, fields, "body")
			header := stringField(t, fields, "header")
			expectOutcome(t, fields["outcome"],
				func() any { return optionalJSON(ai.RetryAfter(header, body)) },
				func() error { return nil })
		}
	})
	t.Run("live_http_messages", func(t *testing.T) {
		for _, item := range mustSlice(t, replies["live_http_messages"]) {
			fields := mustMap(t, item)
			status := int(numberOf(t, fields["status"]))
			expectOutcome(t, fields["outcome"],
				func() any { return ai.LiveHTTPMessage(status) }, func() error { return nil })
		}
	})
}

// TestOpenRetriesLadder checks the retry ladder without reaching a provider:
// throttling is retried with the wait the answer asked for, and a status
// outside the ladder is reported immediately.
func TestOpenRetriesLadder(t *testing.T) {
	var (
		lock    sync.Mutex
		waits   []time.Duration
		request int
	)
	original := ai.Sleep
	ai.Sleep = func(_ context.Context, delay time.Duration) error {
		lock.Lock()
		waits = append(waits, delay)
		lock.Unlock()
		return nil
	}
	defer func() { ai.Sleep = original }()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		lock.Lock()
		request++
		attempt := request
		lock.Unlock()
		if attempt == 1 {
			writer.Header().Set("Retry-After", "7")
			writer.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(writer, `{"error":"redacted"}`)
			return
		}
		_, _ = io.WriteString(writer, `{"ok":true}`)
	}))
	defer server.Close()

	build := func() *http.Request {
		req, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		return req
	}

	response, err := ai.Open(server.Client(), build(), 30, true)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if response.Status != http.StatusOK || string(response.Body) != `{"ok":true}` {
		t.Fatalf("unexpected response %d %q", response.Status, response.Body)
	}
	if len(waits) != 1 || waits[0] != 7*time.Second {
		t.Fatalf("wanted one 7s wait, got %v", waits)
	}
}

// TestOpenReportsWithoutRetry checks that a rejected request is reported with
// the provider body discarded, and that retries stop when they are disabled.
func TestOpenReportsWithoutRetry(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		requests++
		writer.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(writer, `{"error":"secret body"}`)
	}))
	defer server.Close()

	req, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	_, err = ai.Open(server.Client(), req, 30, false)
	if err == nil {
		t.Fatalf("wanted an error")
	}
	if requests != 1 {
		t.Fatalf("wanted one attempt, got %d", requests)
	}
	if strings.Contains(err.Error(), "secret body") {
		t.Fatalf("provider body leaked into %q", err)
	}
	want := ai.HTTPErrorText(http.StatusServiceUnavailable)
	if err.Error() != want {
		t.Fatalf("wanted %q, got %q", want, err)
	}
	// The status travels with the error so the usage record can say "HTTP 503"
	// without quoting the body.
	var failure interface{ HTTPStatus() int }
	if !errors.As(err, &failure) || failure.HTTPStatus() != http.StatusServiceUnavailable {
		t.Fatalf("wanted the provider status on %v", err)
	}
}

// TestHTTPErrorTextMatchesBaseline keeps the wording of the 429 answer checked
// against Python even when the retry ladder runs out.
func TestHTTPErrorTextMatchesBaseline(t *testing.T) {
	replies := mustMap(t, mustMap(t, loadJSONFixture(t, "provider.json")["provider"])["replies"])
	want := mustSlice(t, replies["http_messages"])
	for _, item := range want {
		fields := mustMap(t, item)
		text, recorded := mustMap(t, fields["outcome"])["value"]
		if !recorded {
			continue
		}
		code := int(numberOf(t, fields["code"]))
		if got := ai.HTTPErrorText(code); got != text {
			t.Fatalf("%d: wanted %q, got %q", code, text, got)
		}
	}
}
