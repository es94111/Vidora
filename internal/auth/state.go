package auth

import (
	"crypto/rand"
	"errors"
	"sync"
	"time"
)

// ErrTooManyStates is returned when the pending-state table is full; the login
// page maps it to a retry-later message.
var ErrTooManyStates = errors.New("登入要求過多，請稍後再試。")

// StateStore holds the short-lived OAuth state values and the used Turnstile
// challenges. Both are single-process, like the Python dictionaries they
// replace: Vidora runs one process against SQLite.
type StateStore struct {
	mu      sync.Mutex
	now     func() time.Time
	pending map[string]time.Time
	share   map[string]string
	used    map[string]time.Time
	limit   int
}

// StateOption customises a StateStore.
type StateOption func(*StateStore)

// WithStateClock replaces the wall clock used for expiry.
func WithStateClock(now func() time.Time) StateOption {
	return func(s *StateStore) { s.now = now }
}

// NewStateStore builds an empty store.
func NewStateStore(options ...StateOption) *StateStore {
	store := &StateStore{
		now:     time.Now,
		pending: map[string]time.Time{},
		share:   map[string]string{},
		used:    map[string]time.Time{},
		limit:   10000,
	}
	for _, option := range options {
		option(store)
	}
	return store
}

// NewState mints a state value, optionally bound to a share token so a share
// page can resume after sign-in.
func (s *StateStore) NewState(shareToken string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	state := encodeSegment(raw)
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	pruneBefore(s.pending, now)
	for key := range s.share {
		if _, pending := s.pending[key]; !pending {
			delete(s.share, key)
		}
	}
	if len(s.pending) >= s.limit {
		return "", ErrTooManyStates
	}
	key := Fingerprint(state)
	s.pending[key] = now.Add(OAuthStateTTL)
	if shareToken != "" {
		s.share[key] = shareToken
	}
	return state, nil
}

// ConsumeLoginState consumes a state together with its bound purpose, exactly
// once. ok is false for an unknown or expired state.
func (s *StateStore) ConsumeLoginState(state string) (shareToken string, ok bool) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	key := Fingerprint(state)
	expires, present := s.pending[key]
	delete(s.pending, key)
	shareToken = s.share[key]
	delete(s.share, key)
	if !present || !expires.After(now) {
		return "", false
	}
	return shareToken, true
}

// ConsumeState reports whether the state was live.
func (s *StateStore) ConsumeState(state string) bool {
	_, ok := s.ConsumeLoginState(state)
	return ok
}

// ReserveChallenge claims a Turnstile response before the network call, so
// parallel submissions and retries cannot turn one challenge into several
// OAuth authorizations.
func (s *StateStore) ReserveChallenge(token string) error {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	pruneBefore(s.used, now)
	key := Fingerprint(token)
	if _, seen := s.used[key]; seen {
		return errors.New("驗證已使用或暫時無法使用，請重新驗證。")
	}
	if len(s.used) >= s.limit {
		return errors.New("驗證已使用或暫時無法使用，請重新驗證。")
	}
	s.used[key] = now.Add(330 * time.Second)
	return nil
}

func pruneBefore(entries map[string]time.Time, now time.Time) {
	for key, expires := range entries {
		if !expires.After(now) {
			delete(entries, key)
		}
	}
}
