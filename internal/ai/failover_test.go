package ai_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// Failover switches services only for failures that mean the service could not
// serve the call at all; request-side refusals stay on the primary.
func TestFailoverClassifiesServiceFailures(t *testing.T) {
	switchable := []error{
		&ai.PlainError{Message: "無法連線至 AI 服務"},
		&ai.PlainError{Message: "逾時", Status: 0},
		&ai.PlainError{Message: "401", Status: 401},
		&ai.PlainError{Message: "403", Status: 403},
		&ai.PlainError{Message: "404", Status: 404},
		&ai.PlainError{Message: "408", Status: 408},
		&ai.PlainError{Message: "429", Status: 429},
		&ai.PlainError{Message: "500", Status: 500},
		&ai.PlainError{Message: "503", Status: 503},
		fmt.Errorf("wrapped: %w", &ai.PlainError{Message: "502", Status: 502}),
		errors.New("轉錄服務沒有回傳任何結果。"),
	}
	for _, err := range switchable {
		if !ai.Failover(err) {
			t.Errorf("Failover(%q) = false, want true", err)
		}
	}
	staying := []error{
		nil,
		&ai.PlainError{Message: "400", Status: 400},
		&ai.PlainError{Message: "413", Status: 413, Overflow: true},
		&ai.PlainError{Message: "prompt is too long", Status: 400, Overflow: true},
		&ai.PlainError{Message: "context length exceeded", Status: 422},
		&ai.PlainError{Message: "無法讀取音訊檔案。", RequestSide: true},
		&ai.PlainError{Message: "無法組裝轉錄請求。", RequestSide: true},
		fmt.Errorf("wrapped: %w", &ai.PlainError{Message: "400", Status: 400}),
		context.Canceled,
	}
	for _, err := range staying {
		if ai.Failover(err) {
			t.Errorf("Failover(%v) = true, want false", err)
		}
	}
}

// Chain walks 主服務 then 備援 services in their saved order.
func TestChainWalksBackupsInOrder(t *testing.T) {
	primary := ai.Provider{ServiceID: "a", Fallbacks: []ai.Provider{{ServiceID: "b"}, {ServiceID: "c"}}}
	chain := primary.Chain()
	if len(chain) != 3 || chain[0].ServiceID != "a" || chain[1].ServiceID != "b" || chain[2].ServiceID != "c" {
		t.Fatalf("chain = %v", chain)
	}
	if len(ai.Provider{ServiceID: "env"}.Chain()) != 1 {
		t.Fatal("an environment provider must walk alone")
	}
}

// HasAPIKey counts a keyed backup, so a capability stays available while the
// primary is unusable.
func TestHasAPIKeyAcceptsKeyedBackup(t *testing.T) {
	if !ai.HasAPIKey(ai.Provider{Fallbacks: []ai.Provider{{APIKey: "sk-backup"}}}) {
		t.Fatal("a keyed backup must keep the capability available")
	}
	if ai.HasAPIKey(ai.Provider{Fallbacks: []ai.Provider{{}}}) {
		t.Fatal("a keyless chain must report unavailable")
	}
	if !ai.HasAPIKey(ai.Provider{APIKey: "sk-primary"}) {
		t.Fatal("a keyed primary must report available")
	}
}
