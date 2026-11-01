package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/admin"
)

func TestLocksRefuseASecondOperator(t *testing.T) {
	locks := NewLocks(t.TempDir())
	release, err := locks.Acquire("operations")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if _, err := locks.Acquire("operations"); err == nil {
		t.Fatal("second acquire succeeded")
	}
	release()
	release, err = locks.Acquire("operations")
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	release()
}

func TestServerGuardIsProcessWide(t *testing.T) {
	locks := NewLocks(t.TempDir())
	release, err := locks.ServerGuard()
	if err != nil {
		t.Fatalf("guard: %v", err)
	}
	defer release()
	_, err = locks.ServerGuard()
	var failure *admin.Error
	if !errors.As(err, &failure) || failure.Status != 409 ||
		failure.Message != "Server or restore is already running" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestProbeNeverWaits(t *testing.T) {
	locks := NewLocks(t.TempDir())
	free, release, err := locks.Probe("backup")
	if err != nil || !free || release == nil {
		t.Fatalf("probe free: %v %v", free, err)
	}
	release()
	hold, err := locks.Acquire("backup")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer hold()
	free, release, err = locks.Probe("backup")
	if err != nil || free || release != nil {
		t.Fatalf("probe busy: %v %v", free, err)
	}
}

func TestOperationsOrBusyRewritesTheMessage(t *testing.T) {
	locks := NewLocks(t.TempDir())
	release, err := locks.Acquire("operations")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer release()
	_, err = locks.OperationsOrBusy()
	var failure *admin.Error
	if !errors.As(err, &failure) || failure.Status != 409 || failure.Message != Busy {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAcquireBlockingWaitsForTheHolder(t *testing.T) {
	locks := NewLocks(t.TempDir())
	held, err := locks.Acquire("operations")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	go func() {
		time.Sleep(120 * time.Millisecond)
		held()
	}()
	started := time.Now()
	release, err := locks.AcquireBlocking("operations")
	if err != nil {
		t.Fatalf("blocking acquire: %v", err)
	}
	release()
	if time.Since(started) < 100*time.Millisecond {
		t.Fatal("blocking acquire did not wait")
	}
}

func TestActivityRefusesAnInPlaceUpgrade(t *testing.T) {
	activity := NewActivity(t.TempDir())
	shared, err := activity.Shared(context.Background())
	if err != nil {
		t.Fatalf("shared: %v", err)
	}
	if _, err := activity.Exclusive(context.Background(), time.Second); !errors.Is(err, ErrUpgrade) {
		t.Fatalf("unexpected error: %v", err)
	}
	shared()
	exclusive, err := activity.Exclusive(context.Background(), time.Second)
	if err != nil {
		t.Fatalf("exclusive after release: %v", err)
	}
	exclusive()
}

func TestActivityNestsWithoutLeakingCounts(t *testing.T) {
	activity := NewActivity(t.TempDir())
	outer, err := activity.Shared(context.Background())
	if err != nil {
		t.Fatalf("shared: %v", err)
	}
	inner, err := activity.Shared(context.Background())
	if err != nil {
		t.Fatalf("nested shared: %v", err)
	}
	nestedExclusive, err := func() (func(), error) {
		release, err := activity.Exclusive(context.Background(), time.Second)
		return release, err
	}()
	if !errors.Is(err, ErrUpgrade) {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = nestedExclusive
	inner()
	outer()
	exclusive, err := activity.Exclusive(context.Background(), time.Second)
	if err != nil {
		t.Fatalf("exclusive after nested release: %v", err)
	}
	// Inside the barrier everything nests as a no-op.
	during, err := activity.Shared(context.Background())
	if err != nil {
		t.Fatalf("shared inside exclusive: %v", err)
	}
	during()
	again, err := activity.Exclusive(context.Background(), time.Second)
	if err != nil {
		t.Fatalf("nested exclusive: %v", err)
	}
	again()
	exclusive()
	if _, err := activity.Exclusive(context.Background(), time.Second); err != nil {
		t.Fatalf("exclusive after exclusive: %v", err)
	}
}

// holdForeignActivity locks the activity file behind Activity's back, the way
// a second process would.
func holdForeignActivity(t *testing.T, dataDir string) func() {
	t.Helper()
	path := filepath.Join(dataDir, ".vidora-activity.lock")
	stream, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("open activity lock: %v", err)
	}
	if err := syscall.Flock(int(stream.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("lock activity: %v", err)
	}
	return func() {
		unlockFile(stream)
		stream.Close()
	}
}

func TestActivityExclusiveTimesOutAndHonoursContext(t *testing.T) {
	directory := t.TempDir()
	activity := NewActivity(directory)
	release := holdForeignActivity(t, directory)
	defer release()

	started := time.Now()
	_, err := activity.Exclusive(context.Background(), 60*time.Millisecond)
	var failure *admin.Error
	if !errors.As(err, &failure) || failure.Status != 409 || failure.Message != BarrierMessage {
		t.Fatalf("unexpected error: %v", err)
	}
	if time.Since(started) < 50*time.Millisecond {
		t.Fatal("exclusive gave up before the timeout")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := activity.Shared(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestActivitySharedHoldersAreIndependent(t *testing.T) {
	activity := NewActivity(t.TempDir())
	first, err := activity.Shared(context.Background())
	if err != nil {
		t.Fatalf("shared: %v", err)
	}
	done := make(chan func(), 1)
	go func() {
		release, err := activity.Shared(context.Background())
		if err != nil {
			done <- nil
			return
		}
		done <- release
	}()
	var second func()
	select {
	case second = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a second shared holder blocked")
	}
	if second == nil {
		t.Fatal("second shared holder failed")
	}
	// Releasing one holder must keep the barrier closed for the other.
	first()
	if _, err := activity.Exclusive(context.Background(), 60*time.Millisecond); err == nil {
		t.Fatal("exclusive proceeded while a shared holder remained")
	}
	second()
	exclusive, err := activity.Exclusive(context.Background(), time.Second)
	if err != nil {
		t.Fatalf("exclusive after both released: %v", err)
	}
	exclusive()
}

func TestActivityRejectsASymlinkedLockFile(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "elsewhere")
	if err := os.WriteFile(target, []byte("0"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(directory, ".vidora-activity.lock")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	activity := NewActivity(directory)
	if _, err := activity.Exclusive(context.Background(), time.Second); err == nil {
		t.Fatal("symlinked activity lock accepted")
	}
}
