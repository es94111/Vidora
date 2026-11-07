package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestLockIsSingleTransaction pins the deployment mutex: concurrent triggers
// serialise here, and a released lock is immediately re-acquirable.
func TestLockIsSingleTransaction(t *testing.T) {
	stateDir := t.TempDir()
	lock := NewLock(stateDir)
	release, err := lock.Acquire()
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if _, err := NewLock(stateDir).Acquire(); !errors.Is(err, ErrBusy) {
		t.Fatalf("second acquire = %v, want ErrBusy", err)
	}
	release()
	release() // idempotent

	reacquired, err := NewLock(stateDir).Acquire()
	if err != nil {
		t.Fatalf("reacquire: %v", err)
	}
	reacquired()
}

// TestLockRefusesSymlink keeps the state directory tamper-evident.
func TestLockRefusesSymlink(t *testing.T) {
	stateDir := t.TempDir()
	target := filepath.Join(stateDir, "elsewhere")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatalf("write target: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(stateDir, "deploy.lock")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := NewLock(stateDir).Acquire(); err == nil {
		t.Fatal("symlinked lock file must be refused")
	}
}
