package store_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/store"
)

func TestInsertAPITokenCappedHoldsUnderConcurrency(t *testing.T) {
	handle, reads := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	now := time.Now().UTC()
	expires := store.FormatTimestamp(now.Add(24 * time.Hour))
	row := func(i int) store.APIToken {
		return store.APIToken{Owner: "Cap@Example.test", Kind: store.APITokenKindPersonal, Name: "k",
			TokenHash: fmt.Sprintf("hash-%02d", i), ExpiresAt: expires}
	}
	for i := 0; i < 9; i++ {
		if _, ok, err := reads.InsertAPITokenCapped(ctx, row(i), 10, now); err != nil || !ok {
			t.Fatalf("seed %d: ok=%v err=%v", i, ok, err)
		}
	}
	var wg sync.WaitGroup
	for i := 9; i < 15; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, _, err := reads.InsertAPITokenCapped(ctx, row(i), 10, now); err != nil {
				t.Errorf("insert %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	live, err := reads.CountLiveAPITokens(ctx, "cap@example.test", store.APITokenKindPersonal, now)
	if err != nil || live != 10 {
		t.Fatalf("live keys = %d (%v), want 10", live, err)
	}
}

func TestRevokeAccountSessionsRevokesAPITokens(t *testing.T) {
	handle, reads := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	now := time.Now().UTC()
	expires := store.FormatTimestamp(now.Add(24 * time.Hour))
	for i, owner := range []string{"gone@example.test", "gone@example.test", "kept@example.test"} {
		if _, err := reads.InsertAPIToken(ctx, store.APIToken{Owner: owner, Kind: store.APITokenKindPersonal,
			TokenHash: fmt.Sprintf("h%d", i), ExpiresAt: expires}); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	if _, err := reads.RevokeAccountSessions(ctx, "Gone@Example.test", nil); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	for owner, want := range map[string]int{"gone@example.test": 0, "kept@example.test": 1} {
		live, err := reads.CountLiveAPITokens(ctx, owner, store.APITokenKindPersonal, now)
		if err != nil || live != want {
			t.Fatalf("%s live = %d (%v), want %d", owner, live, err, want)
		}
	}
}

func TestPruneOAuthClientsKeepsClientsWithLiveGrants(t *testing.T) {
	handle, reads := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	now := time.Now().UTC()
	old := store.FormatTimestamp(now.Add(-48 * time.Hour))
	for _, id := range []string{"never", "idle", "live", "fresh"} {
		used := old
		if id == "never" {
			used = ""
		}
		if id == "fresh" {
			used = store.FormatTimestamp(now)
		}
		if _, err := handle.ExecContext(ctx,
			"INSERT INTO oauth_clients (client_id, client_name, redirect_uris, created_at, last_used_at) VALUES (?, ?, ?, ?, ?)",
			id, id, `["https://c.example/cb"]`, old, used); err != nil {
			t.Fatalf("insert client: %v", err)
		}
	}
	if _, err := reads.InsertAPIToken(ctx, store.APIToken{Owner: "u@example.test", Kind: store.APITokenKindRefresh,
		TokenHash: "rt", ClientID: "live", ExpiresAt: store.FormatTimestamp(now.Add(time.Hour))}); err != nil {
		t.Fatalf("insert token: %v", err)
	}
	if err := reads.PruneOAuthClients(ctx, now.Add(-24*time.Hour), now.Add(-24*time.Hour), now); err != nil {
		t.Fatalf("prune: %v", err)
	}
	for id, want := range map[string]bool{"never": false, "idle": false, "live": true, "fresh": true} {
		_, found, err := reads.OAuthClientByID(ctx, id)
		if err != nil || found != want {
			t.Fatalf("client %s found = %v (%v), want %v", id, found, err, want)
		}
	}
}

func TestInsertOAuthClientCappedHoldsUnderConcurrency(t *testing.T) {
	handle, s := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = s.InsertOAuthClientCapped(ctx, store.OAuthClient{ClientID: fmt.Sprintf("client-%d", i), ClientName: "x", RedirectURIs: "[]"}, 5, time.Time{})
		}(i)
	}
	wg.Wait()
	count, err := s.CountOAuthClients(ctx)
	if err != nil || count != 5 {
		t.Fatalf("clients = %d (%v)", count, err)
	}
}

func TestFullClientTableMakesRoomFromUnusedRegistrations(t *testing.T) {
	handle, s := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	now := time.Now().UTC()
	old := store.FormatTimestamp(now.Add(-time.Hour))
	for _, id := range []string{"flood-1", "flood-2"} {
		if _, err := s.InsertOAuthClientCapped(ctx, store.OAuthClient{ClientID: id, ClientName: "x", RedirectURIs: "[]", CreatedAt: old}, 2, time.Time{}); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	stored, err := s.InsertOAuthClientCapped(ctx, store.OAuthClient{ClientID: "real", ClientName: "x", RedirectURIs: "[]"}, 2, now.Add(-10*time.Minute))
	if err != nil || !stored {
		t.Fatalf("new client refused while the table held only unused registrations: %v %v", stored, err)
	}
	if count, _ := s.CountOAuthClients(ctx); count != 2 {
		t.Fatalf("client count = %d, want the cap of 2", count)
	}
	for _, id := range []string{"flood-2", "real"} {
		if err := s.MarkOAuthClientUsed(ctx, id, now); err != nil {
			t.Fatalf("mark: %v", err)
		}
	}
	if stored, _ := s.InsertOAuthClientCapped(ctx, store.OAuthClient{ClientID: "late", ClientName: "x", RedirectURIs: "[]"}, 2, now.Add(-10*time.Minute)); stored {
		t.Fatal("a client that completed an authorization was evicted")
	}
}

func TestAuthorizedClientOutlivesItsGrantForReconnect(t *testing.T) {
	handle, s := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	now := time.Now().UTC()
	if _, err := s.InsertOAuthClientCapped(ctx, store.OAuthClient{ClientID: "desktop", ClientName: "x", RedirectURIs: "[]",
		CreatedAt: store.FormatTimestamp(now.Add(-72 * time.Hour))}, 5, time.Time{}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := s.MarkOAuthClientUsed(ctx, "desktop", now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if err := s.PruneOAuthClients(ctx, now.Add(-24*time.Hour), now.Add(-400*24*time.Hour), now); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if _, found, _ := s.OAuthClientByID(ctx, "desktop"); !found {
		t.Fatal("a once-authorized client was pruned two days after its grant ended")
	}
}

func TestFamilyRevokedAheadCannotStoreItsFirstPair(t *testing.T) {
	handle, s := openStore(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	now := time.Now().UTC()
	family := store.NewUUID()
	if err := s.RevokeOAuthFamilyAhead(ctx, family, now.Add(10*time.Minute)); err != nil {
		t.Fatalf("revoke ahead: %v", err)
	}
	stamp := store.FormatTimestamp
	outcome, err := s.InsertOAuthTokenPair(ctx,
		store.APIToken{Owner: "u@example.test", Kind: store.APITokenKindAccess, TokenHash: "a" + family, ClientID: "c1",
			FamilyID: family, Scopes: "vidora.read", ExpiresAt: stamp(now.Add(time.Hour)), FamilyExpiresAt: stamp(now.Add(24 * time.Hour))},
		store.APIToken{Owner: "u@example.test", Kind: store.APITokenKindRefresh, TokenHash: "r" + family, ClientID: "c1",
			FamilyID: family, Scopes: "vidora.read", ExpiresAt: stamp(now.Add(24 * time.Hour)), FamilyExpiresAt: stamp(now.Add(24 * time.Hour))},
		"", stamp(now), now)
	if err != nil || outcome != store.PairRevoked {
		t.Fatalf("pair for a family revoked ahead = %v (%v), want refused", outcome, err)
	}
}
