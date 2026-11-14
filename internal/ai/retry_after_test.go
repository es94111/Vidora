package ai_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/ai"
)

func TestRetryAfterHTTPDate(t *testing.T) {
	future := time.Now().Add(45 * time.Second).UTC().Format(http.TimeFormat)
	got := ai.RetryAfter(future, "")
	if got == nil {
		t.Fatal("future HTTP-date: want a wait, got nil")
	}
	if *got < 40 || *got > 45 {
		t.Fatalf("future HTTP-date: RetryAfter = %v, want between 40s and 45s", *got)
	}

	past := time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)
	if got := ai.RetryAfter(past, ""); got != nil {
		t.Fatalf("past HTTP-date: RetryAfter = %v, want nil", *got)
	}
}
