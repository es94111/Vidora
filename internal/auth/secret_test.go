package auth

import (
	"context"
	"strings"
	"testing"
)

// TestWeakSessionSecretRefusesToSign is the defence in depth behind the startup
// validation (審查 Alert 1): even if a weak VIDORA_SESSION_SECRET ever reaches
// the manager, it mints nothing and verifies nothing.
func TestWeakSessionSecretRefusesToSign(t *testing.T) {
	ctx := context.Background()
	manager := NewManager(nil, WithConfig(func() Config {
		return Config{SessionSecret: strings.Repeat("s", 31)}
	}))
	if token := manager.CreateSession(ctx, "member@example.test", "subject", "", ""); token != "" {
		t.Fatalf("weak secret minted a cookie: %q", token)
	}
	if session, err := manager.ReadSession(ctx, "payload.mac"); session != nil || err != nil {
		t.Fatalf("weak secret verified a cookie: %v, %v", session, err)
	}
	if sign("short", "payload") != nil {
		t.Fatal("sign must refuse a weak secret")
	}
	if sign(strings.Repeat("s", 32), "payload") == nil {
		t.Fatal("sign must keep working for a 32-byte secret")
	}
}
