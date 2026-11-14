package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestDialWebSocketWithRetry(t *testing.T) {
	originalSleep := Sleep
	Sleep = func(context.Context, time.Duration) error { return nil }
	t.Cleanup(func() { Sleep = originalSleep })

	for _, status := range HTTPRetryCodes {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if attempts.Add(1) == 1 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(status)
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err == nil {
					_ = conn.CloseNow()
				}
			}))
			t.Cleanup(server.Close)

			url := "ws" + strings.TrimPrefix(server.URL, "http")
			conn, _, err := dialWebSocketWithRetry(context.Background(), url, nil, time.Second,
				&RetryPolicy{Retries: 1})
			if err != nil {
				t.Fatalf("dial after retry: %v", err)
			}
			_ = conn.CloseNow()
			if got := attempts.Load(); got != 2 {
				t.Fatalf("handshake attempts = %d, want 2", got)
			}
		})
	}

	t.Run("does not retry other server errors", func(t *testing.T) {
		var attempts atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(server.Close)

		url := "ws" + strings.TrimPrefix(server.URL, "http")
		conn, response, err := dialWebSocketWithRetry(context.Background(), url, nil, time.Second,
			&RetryPolicy{Retries: 3})
		if err == nil || conn != nil {
			t.Fatalf("dial = (%v, %v), want handshake error", conn, err)
		}
		if response == nil || response.StatusCode != http.StatusInternalServerError {
			t.Fatalf("response = %v, want HTTP 500", response)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("handshake attempts = %d, want 1", got)
		}
	})
}

func TestDialWebSocketWithRetryHonorsBodyRetryDelay(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"details":[{"retryDelay":"7s"}]}}`)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err == nil {
			_ = conn.CloseNow()
		}
	}))
	defer server.Close()

	var waited time.Duration
	originalSleep := Sleep
	Sleep = func(_ context.Context, delay time.Duration) error {
		waited = delay
		return nil
	}
	defer func() { Sleep = originalSleep }()

	url := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := dialWebSocketWithRetry(context.Background(), url, nil, time.Second,
		&RetryPolicy{Retries: 1, WaitSeconds: 30})
	if err != nil {
		t.Fatalf("dial after retry: %v", err)
	}
	_ = conn.CloseNow()
	if waited != 7*time.Second {
		t.Fatalf("retry wait = %s, want provider delay 7s", waited)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("handshake attempts = %d, want 2", got)
	}
}

func TestDialWebSocketWithRetryCancellationInterruptsWait(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	originalSleep := Sleep
	Sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	t.Cleanup(func() { Sleep = originalSleep })

	url := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, response, err := dialWebSocketWithRetry(ctx, url, nil, time.Second, &RetryPolicy{Retries: 1, WaitSeconds: 3600})
	if conn != nil || response != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("dial = (%v, %v, %v), want canceled wait", conn, response, err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("handshake attempts = %d, want 1", got)
	}
}
