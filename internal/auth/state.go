package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// ErrTooManyStates is returned when the pending-state table is full; the login
// page maps it to a retry-later message.
var ErrTooManyStates = errors.New("登入要求過多，請稍後再試。")

// ErrChallengeUsed is returned when a Turnstile challenge is replayed or the
// used table is full, matching the Python message exactly.
var ErrChallengeUsed = errors.New("驗證已使用或暫時無法使用，請重新驗證。")

// challengeTTL is how long a used Turnstile challenge stays reserved.
const challengeTTL = 330 * time.Second

// StateStore holds the short-lived OAuth state values and the used Turnstile
// challenges. Both are one-shot and persist in the auth_ephemeral table
// (migration v49) as fingerprints only, so a login that starts on one instance
// completes on another — a blue-green switch in the middle of the Google round
// trip cannot lose the state.
type StateStore struct {
	mu    sync.Mutex
	now   func() time.Time
	store *store.Store
	limit int
}

// StateOption customises a StateStore.
type StateOption func(*StateStore)

// WithStateClock replaces the wall clock used for expiry.
func WithStateClock(now func() time.Time) StateOption {
	return func(s *StateStore) { s.now = now }
}

// WithStateLimit replaces the admission cap (default 10000).
func WithStateLimit(limit int) StateOption {
	return func(s *StateStore) {
		if limit > 0 {
			s.limit = limit
		}
	}
}

// NewStateStore builds a state store on the shared auth_ephemeral table.
func NewStateStore(records *store.Store, options ...StateOption) *StateStore {
	states := &StateStore{
		now:   time.Now,
		store: records,
		limit: 10000,
	}
	for _, option := range options {
		option(states)
	}
	return states
}

// stateContext is the persistence context: these operations arrive over HTTP
// without a caller-supplied context and every store call is a bounded local
// SQLite statement (busy_timeout 5s), so the background context is safe here.
func stateContext() context.Context { return context.Background() }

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
	ctx := stateContext()
	if _, err := s.store.PruneAuthEphemeral(ctx, now); err != nil {
		return "", err
	}
	count, err := s.store.CountAuthEphemeral(ctx, store.AuthEphemeralState, now)
	if err != nil {
		return "", err
	}
	if count >= s.limit {
		return "", ErrTooManyStates
	}
	inserted, err := s.store.TryInsertAuthEphemeral(ctx,
		Fingerprint(state), store.AuthEphemeralState, shareToken, now.Add(OAuthStateTTL))
	if err != nil {
		return "", err
	}
	if !inserted {
		return "", ErrTooManyStates
	}
	return state, nil
}

// ConsumeLoginState consumes a state together with its bound purpose, exactly
// once. ok is false for an unknown or expired state; the one-shot delete is
// atomic across processes.
func (s *StateStore) ConsumeLoginState(state string) (shareToken string, ok bool) {
	shareToken, ok, err := s.store.ConsumeAuthEphemeral(
		stateContext(), Fingerprint(state), store.AuthEphemeralState, s.now())
	if err != nil {
		return "", false
	}
	return shareToken, ok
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
	ctx := stateContext()
	if _, err := s.store.PruneAuthEphemeral(ctx, now); err != nil {
		return err
	}
	count, err := s.store.CountAuthEphemeral(ctx, store.AuthEphemeralTurnstile, now)
	if err != nil {
		return err
	}
	if count >= s.limit {
		return ErrChallengeUsed
	}
	inserted, err := s.store.TryInsertAuthEphemeral(ctx,
		Fingerprint(token), store.AuthEphemeralTurnstile, "", now.Add(challengeTTL))
	if err != nil {
		return err
	}
	if !inserted {
		return ErrChallengeUsed
	}
	return nil
}

// Prune deletes expired rows; the maintenance loop calls it so short-lived
// values do not accumulate between logins.
func (s *StateStore) Prune(ctx context.Context) error {
	_, err := s.store.PruneAuthEphemeral(ctx, s.now())
	return err
}
