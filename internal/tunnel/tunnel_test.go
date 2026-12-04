package tunnel

import (
	"context"
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"encoding/hex"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// fakeSeal is a reversible stand-in for the deployment-key cipher (比照
// megas4): the stored value is visibly not the plaintext.
func fakeSeal(plain string) (string, error) {
	return "sealed:" + base64.StdEncoding.EncodeToString([]byte(plain)), nil
}

func fakeOpen(ciphertext string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, "sealed:"))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func testService(t *testing.T) *Service {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return New(handle, fakeSeal, fakeOpen)
}

func TestUpdateEnableWithoutTokenRejected(t *testing.T) {
	ctx := context.Background()
	svc := testService(t)
	_, err := svc.Update(ctx, Update{Enabled: true})
	var invalid *InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("enable without token: err = %v, want InvalidError", err)
	}
	status, err := svc.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled || status.HasToken {
		t.Fatalf("rejected edit leaked into the row: %+v", status)
	}
}

func TestUpdateSealsTokenAndNeverReturnsIt(t *testing.T) {
	ctx := context.Background()
	svc := testService(t)
	const token = "eyJhIjoiZmFrZS10dW5uZWwtdG9rZW4ifQ"
	status, err := svc.Update(ctx, Update{Enabled: true, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	if !status.Enabled || !status.HasToken || !status.Configured {
		t.Fatalf("status after save: %+v", status)
	}

	// The stored payload must hold the sealed form, never the plaintext.
	var payload string
	if err := svc.Handle.QueryRowContext(ctx,
		"SELECT payload FROM tunnel_settings WHERE id = 1").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, token) {
		t.Fatalf("plaintext token stored in payload: %s", payload)
	}

	// The supervisor's view opens the token back to the plaintext.
	cfg, err := svc.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.Token != token {
		t.Fatalf("config = %+v, want enabled with the stored token", cfg)
	}

	// An edit with an empty token keeps the stored one.
	status, err = svc.Update(ctx, Update{Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled || !status.HasToken {
		t.Fatalf("disable must keep the stored token: %+v", status)
	}
	cfg, err = svc.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled || cfg.Token != "" {
		t.Fatalf("disabled config must not open the token: %+v", cfg)
	}
}

func TestUpdatePokesSupervisor(t *testing.T) {
	ctx := context.Background()
	svc := testService(t)
	child := &fakeChild{done: make(chan struct{})}
	sup := NewSupervisor(svc, func(context.Context) error { return nil })
	sup.SetEligible(true)
	sup.BinaryPath = "/fake/cloudflared"
	sup.starter = func(string, string) (*childHandle, error) {
		return &childHandle{done: child.done, stop: child.stop}, nil
	}
	svc.AttachSupervisor(sup)

	if _, err := svc.Update(ctx, Update{Enabled: true, Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	// Refresh reconciles once synchronously (the loop is not running):
	// one healthy pass is below the recover threshold, so the child is
	// not started yet, and the next tick starts it.
	if child.stopCalls != 0 {
		t.Fatal("child must not exist yet")
	}
	sup.Tick(ctx)
	status, err := svc.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateRunning {
		t.Fatalf("state after enable = %q (error %q), want running", status.State, status.LastError)
	}

	if _, err := svc.Update(ctx, Update{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if child.stopCalls == 0 {
		t.Fatal("disable must stop the child immediately")
	}
	status, err = svc.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateDisabled {
		t.Fatalf("state after disable = %q, want disabled", status.State)
	}
}
