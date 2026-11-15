package gdrive

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// TestBeginSyncClaimsExactlyOnce hammers the claim from many goroutines: the
// settings row is one read-modify-write payload, so without the settingsMu
// critical section several triggers would all read Syncing=false and start.
func TestBeginSyncClaimsExactlyOnce(t *testing.T) {
	stub := newStubGoogle(t)
	service, _ := testService(t, stub)

	const triggers = 16
	var wg sync.WaitGroup
	results := make(chan error, triggers)
	for range triggers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- service.BeginSync(context.Background(), 3)
		}()
	}
	wg.Wait()
	close(results)

	claimed, rejected := 0, 0
	for err := range results {
		switch {
		case err == nil:
			claimed++
		case errors.Is(err, ErrSyncRunning):
			rejected++
		default:
			t.Fatalf("BeginSync returned an unexpected error: %v", err)
		}
	}
	if claimed != 1 || rejected != triggers-1 {
		t.Fatalf("claimed=%d rejected=%d, want claimed=1 rejected=%d", claimed, rejected, triggers-1)
	}
}
