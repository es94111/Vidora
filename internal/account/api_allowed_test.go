package account

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// TestAPIAllowedFailsClosedWhenRoleReadFails pins review 低風險 #14: the API
// gateway must fail closed on an unreadable or unrecognised role instead of
// letting anything that is not "guest" through.
func TestAPIAllowedFailsClosedWhenRoleReadFails(t *testing.T) {
	ctx := context.Background()
	key, err := hex.DecodeString(strings.Repeat("6c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer handle.Close()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply: %v", err)
	}
	records := store.New(handle)

	// A member row with an unknown role cannot even be stored (the CHECK
	// allows only admin/user/guest); what remains is an unreadable database,
	// which previously read as "" and passed the old != RoleGuest test.
	if err := handle.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if APIAllowed(ctx, records, "member@example.test", "GET", "/api/videos") {
		t.Fatal("APIAllowed must fail closed when the role cannot be read")
	}
}
