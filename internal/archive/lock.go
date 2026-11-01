// Package archive ports vidora/backups.py and vidora/restore.py: registered,
// encrypted database/media archives plus their offline and online restore.
package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/admin"
)

// Busy is the message every backup route returns when another maintenance
// operation owns the operations lock.
const Busy = "已有備份、還原或其他維護作業進行中，請稍後再試。"

// ErrUpgrade mirrors the RuntimeError Python raises when code asks for an
// exclusive snapshot barrier while already inside a shared mutation guard.
var ErrUpgrade = errors.New("Cannot upgrade activity guard to snapshot barrier")

// ErrBarrierTimeout mirrors the 409 raised when the barrier cannot be taken in
// time because requests are still in flight.
const BarrierMessage = "仍有進行中的請求，無法取得快照屏障；請稍後重試。"

const busyLockMessage = "Server or backup operation is running"

const lockPollInterval = 50 * time.Millisecond

// Locks is the process-wide, named coordination lockset. Every cooperating
// writer must hold the operation lock before touching the database or media,
// which is what makes a snapshot quiescent across processes.
type Locks struct {
	dir   string
	mu    sync.Mutex
	names map[string]*sync.Mutex
}

// NewLocks builds a lockset rooted at dataDir.
func NewLocks(dataDir string) *Locks {
	return &Locks{dir: dataDir, names: map[string]*sync.Mutex{}}
}

// SetDir repoints the lockset (tests move the data directory).
func (l *Locks) SetDir(dataDir string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dir = dataDir
}

func (l *Locks) named(name string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	guard, ok := l.names[name]
	if !ok {
		guard = &sync.Mutex{}
		l.names[name] = guard
	}
	return guard
}

func (l *Locks) path(name string) (string, error) {
	l.mu.Lock()
	dir := l.dir
	l.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, ".vidora-"+name+".lock")
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("Unsafe lock file")
	}
	return path, nil
}

// Acquire takes the named lock without waiting. The caller must call release.
func (l *Locks) Acquire(name string) (func(), error) {
	guard := l.named(name)
	if !guard.TryLock() {
		return nil, admin.New(409, busyLockMessage)
	}
	release, err := l.lockFile(name, false)
	if err != nil {
		guard.Unlock()
		return nil, err
	}
	return func() {
		release()
		guard.Unlock()
	}, nil
}

// AcquireBlocking takes the named lock, waiting for other processes.
func (l *Locks) AcquireBlocking(name string) (func(), error) {
	guard := l.named(name)
	guard.Lock()
	release, err := l.lockFile(name, true)
	if err != nil {
		guard.Unlock()
		return nil, err
	}
	return func() {
		release()
		guard.Unlock()
	}, nil
}

func (l *Locks) lockFile(name string, blocking bool) (func(), error) {
	path, err := l.path(name)
	if err != nil {
		return nil, err
	}
	stream, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if info, err := stream.Stat(); err == nil && info.Size() == 0 {
		if _, err := stream.Write([]byte("0")); err != nil {
			stream.Close()
			return nil, err
		}
	}
	for {
		// Probe without blocking so a refused non-blocking acquire reports the
		// busy error instead of parking the caller in the kernel forever.
		acquired, err := flock(stream, true, !blocking)
		if err != nil {
			stream.Close()
			return nil, err
		}
		if acquired {
			break
		}
		if !blocking {
			stream.Close()
			return nil, admin.New(409, busyLockMessage)
		}
		time.Sleep(lockPollInterval)
	}
	return func() {
		unlockFile(stream)
		stream.Close()
	}, nil
}

// ServerGuard reports whether this process may act as the single cooperating
// server. Hold the release for the process lifetime.
func (l *Locks) ServerGuard() (func(), error) {
	guard := l.named("server")
	if !guard.TryLock() {
		return nil, admin.New(409, "Server or restore is already running")
	}
	release, err := l.lockFile("server", false)
	if err != nil {
		guard.Unlock()
		return nil, err
	}
	return func() {
		release()
		guard.Unlock()
	}, nil
}

// Probe reports whether the named lock is free, never waiting.
func (l *Locks) Probe(name string) (bool, func(), error) {
	guard := l.named(name)
	if !guard.TryLock() {
		return false, nil, nil
	}
	release, err := l.lockFile(name, false)
	if err != nil {
		guard.Unlock()
		var target *admin.Error
		if errors.As(err, &target) {
			return false, nil, nil
		}
		return false, nil, err
	}
	return true, func() {
		release()
		guard.Unlock()
	}, nil
}

// OperationsOrBusy takes the maintenance lock, reporting the operator-facing
// busy message instead of the internal lock message.
func (l *Locks) OperationsOrBusy() (func(), error) {
	release, err := l.Acquire("operations")
	if err != nil {
		return nil, admin.New(409, Busy)
	}
	return release, nil
}

// Activity is the cross-process quiescence barrier: shared holders may run
// concurrently, the exclusive holder needs the database and media to be idle.
// A shared guard must never be upgraded in place; ask for exclusive first.
type Activity struct {
	mu        sync.Mutex
	path      string
	shared    int
	exclusive bool
}

// NewActivity builds the barrier for dataDir.
func NewActivity(dataDir string) *Activity {
	return &Activity{path: filepath.Join(dataDir, ".vidora-activity.lock")}
}

// SetDir repoints the barrier (tests move the data directory).
func (a *Activity) SetDir(dataDir string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.path = filepath.Join(dataDir, ".vidora-activity.lock")
}

func (a *Activity) open() (*os.File, error) {
	a.mu.Lock()
	path := a.path
	a.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Unsafe activity lock")
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
}

// Shared enters the guard as a mutation holder.
func (a *Activity) Shared(ctx context.Context) (func(), error) {
	return a.enter(ctx, false, 0)
}

// Exclusive enters the guard as the snapshot barrier, waiting at most timeout.
func (a *Activity) Exclusive(ctx context.Context, timeout time.Duration) (func(), error) {
	return a.enter(ctx, true, timeout)
}

func (a *Activity) enter(ctx context.Context, exclusive bool, timeout time.Duration) (func(), error) {
	a.mu.Lock()
	if a.exclusive {
		// Already inside the barrier: nested guards are no-ops. Concurrent
		// shared holders each take their own descriptor below, so they never
		// borrow the barrier from one another.
		a.mu.Unlock()
		return func() {}, nil
	}
	if exclusive && a.shared > 0 {
		a.mu.Unlock()
		return nil, ErrUpgrade
	}
	a.mu.Unlock()

	stream, err := a.open()
	if err != nil {
		return nil, err
	}
	deadline := time.Time{}
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	for {
		// Poll with the lock probe so the context deadline and the snapshot
		// timeout stay observable while another process holds the barrier.
		acquired, err := flock(stream, exclusive, true)
		if err != nil {
			stream.Close()
			return nil, err
		}
		if acquired {
			break
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			stream.Close()
			return nil, admin.New(409, BarrierMessage)
		}
		select {
		case <-ctx.Done():
			stream.Close()
			return nil, ctx.Err()
		case <-time.After(lockPollInterval):
		}
	}

	a.mu.Lock()
	if exclusive {
		a.exclusive = true
	} else {
		a.shared++
	}
	a.mu.Unlock()

	return func() {
		a.mu.Lock()
		if exclusive {
			a.exclusive = false
		} else {
			a.shared--
		}
		a.mu.Unlock()
		unlockFile(stream)
		stream.Close()
	}, nil
}
