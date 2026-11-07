// Package deploy is the blue-green deployment controller core (plan PR-07):
// one deployment is one durable transaction. The lock keeps concurrent
// triggers (CLI, schedule, admin button) to a single transaction, the journal
// survives crashes between phases, and reconcile rebuilds the true active
// colour from the journal, the Docker reality and the edge's runtime state.
// Destructive operations refuse to run when those three disagree.
package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrBusy reports that another deployment transaction owns the lock.
var ErrBusy = errors.New("另一筆部署交易進行中，請稍後再試。")

// Lock is the single-transaction deployment lock: an advisory flock in the
// state directory. CLI, schedule and admin all serialise here, and the lock
// dies with its process so a crashed controller never wedges future runs.
type Lock struct {
	mu   sync.Mutex
	path string
}

// NewLock builds the lock rooted at the state directory.
func NewLock(stateDir string) *Lock {
	return &Lock{path: filepath.Join(stateDir, "deploy.lock")}
}

// Acquire takes the deployment lock without waiting. The returned release must
// be called; a second Acquire answers ErrBusy until then.
func (l *Lock) Acquire() (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(l.path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsafe lock file")
	}
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		return nil, err
	}
	// Both the root recovery watch and the app's `vidora` user flock this
	// file; keep it openable across uids. Best-effort: a foreign-owned file is
	// healed the next time a privileged holder acquires the lock.
	_ = file.Chmod(0o666)
	acquired, err := tryFlock(file)
	if err != nil {
		file.Close()
		return nil, err
	}
	if !acquired {
		file.Close()
		return nil, ErrBusy
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			unflock(file)
			file.Close()
		})
	}, nil
}

// now is the journal clock; tests freeze it.
var now = time.Now
