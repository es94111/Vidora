package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/store"
)

func TestStateConsumesExactlyOnce(t *testing.T) {
	states := NewStateStore(openTestStore(t))
	state, err := states.NewState("")
	if err != nil {
		t.Fatalf("new state: %v", err)
	}
	shareToken, ok := states.ConsumeLoginState(state)
	if !ok || shareToken != "" {
		t.Fatalf("consume = %q, %v", shareToken, ok)
	}
	if _, ok := states.ConsumeLoginState(state); ok {
		t.Fatal("state consumed twice")
	}
	if states.ConsumeState(state) {
		t.Fatal("ConsumeState accepted a consumed state")
	}
}

func TestStateKeepsShareBinding(t *testing.T) {
	states := NewStateStore(openTestStore(t))
	state, err := states.NewState("share-token")
	if err != nil {
		t.Fatalf("new state: %v", err)
	}
	shareToken, ok := states.ConsumeLoginState(state)
	if !ok || shareToken != "share-token" {
		t.Fatalf("consume = %q, %v, want share binding", shareToken, ok)
	}
}

func TestStateExpires(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	states := NewStateStore(openTestStore(t), WithStateClock(func() time.Time { return clock }))
	state, err := states.NewState("")
	if err != nil {
		t.Fatalf("new state: %v", err)
	}
	clock = clock.Add(OAuthStateTTL + time.Second)
	if _, ok := states.ConsumeLoginState(state); ok {
		t.Fatal("expired state was accepted")
	}
}

// TestStateConsumesAcrossInstances pins plan T5: the Google round trip may
// start on one instance and finish on another after a blue-green switch.
func TestStateConsumesAcrossInstances(t *testing.T) {
	records := openTestStore(t)
	first := NewStateStore(records)
	second := NewStateStore(records)
	third := NewStateStore(records)

	state, err := first.NewState("share-2")
	if err != nil {
		t.Fatalf("new state: %v", err)
	}
	shareToken, ok := second.ConsumeLoginState(state)
	if !ok || shareToken != "share-2" {
		t.Fatalf("cross-instance consume = %q, %v", shareToken, ok)
	}
	if _, ok := third.ConsumeLoginState(state); ok {
		t.Fatal("second cross-instance consume succeeded")
	}
}

func TestReserveChallengeIsOneShot(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	states := NewStateStore(openTestStore(t), WithStateClock(func() time.Time { return clock }))
	if err := states.ReserveChallenge("challenge"); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	err := states.ReserveChallenge("challenge")
	if err == nil || err.Error() != "驗證已使用或暫時無法使用，請重新驗證。" {
		t.Fatalf("replay error = %v", err)
	}
	clock = clock.Add(challengeTTL + time.Second)
	if err := states.ReserveChallenge("challenge"); err != nil {
		t.Fatalf("expired challenge must be reservable again: %v", err)
	}
}

func TestStateAdmissionLimits(t *testing.T) {
	states := NewStateStore(openTestStore(t), WithStateLimit(2))
	for index := 0; index < 2; index++ {
		if _, err := states.NewState(""); err != nil {
			t.Fatalf("new state %d: %v", index, err)
		}
	}
	if _, err := states.NewState(""); !errors.Is(err, ErrTooManyStates) {
		t.Fatalf("third state error = %v, want ErrTooManyStates", err)
	}
	if err := states.ReserveChallenge("one"); err != nil {
		t.Fatalf("challenge 1: %v", err)
	}
	if err := states.ReserveChallenge("two"); err != nil {
		t.Fatalf("challenge 2: %v", err)
	}
	if err := states.ReserveChallenge("three"); !errors.Is(err, ErrChallengeUsed) {
		t.Fatalf("third challenge error = %v, want ErrChallengeUsed", err)
	}
}

func TestPruneDropsExpiredRows(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	records := openTestStore(t)
	states := NewStateStore(records, WithStateClock(func() time.Time { return clock }))
	if _, err := states.NewState(""); err != nil {
		t.Fatalf("new state: %v", err)
	}
	clock = clock.Add(OAuthStateTTL + time.Second)
	if err := states.Prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	count, err := records.CountAuthEphemeral(context.Background(), store.AuthEphemeralState, clock)
	if err != nil || count != 0 {
		t.Fatalf("rows after prune = %d (%v), want 0", count, err)
	}
}
