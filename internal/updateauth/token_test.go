package updateauth

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProvisioningPublishesOnePersistentToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if _, err := ReadToken(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read before provisioning = %v", err)
	}

	type result struct {
		token string
		err   error
	}
	results := make(chan result, 8)
	for range cap(results) {
		go func() {
			token, err := EnsureToken(path)
			results <- result{token, err}
		}()
	}
	token, err := EnsureToken(path)
	if err != nil || !ValidToken(token) {
		t.Fatalf("provision token: %v", err)
	}
	for range cap(results) {
		other := <-results
		if other.err != nil || other.token != token {
			t.Fatalf("concurrent provisioning did not reuse the token: %v", other.err)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("permissions = %o, want 644 for the isolated read-only mount", info.Mode().Perm())
	}
	saved, err := ReadToken(path)
	if err != nil || saved != token {
		t.Fatalf("read persistent token: %v", err)
	}
}

func TestProvisioningPreservesInvalidFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	invalid := strings.Repeat("a", 1024)
	if err := os.WriteFile(path, []byte(invalid), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureToken(path); err == nil {
		t.Fatal("oversized credential accepted")
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != invalid {
		t.Fatalf("invalid token was overwritten: %v", err)
	}
	link := filepath.Join(dir, "symlink")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureToken(link); err == nil {
		t.Fatal("token symlink accepted")
	}
}
