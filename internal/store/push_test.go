package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/store"
)

func TestPushDevicesRegisterRebindAndForget(t *testing.T) {
	ctx := context.Background()
	handle, data := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	now := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	data.SetClock(func() time.Time { return now })

	if err := data.RegisterPushDevice(ctx, "aa", "owner@example.com", "jti-1", store.PushEnvironmentProduction); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := data.RegisterPushDevice(ctx, "bb", "owner@example.com", "jti-2", store.PushEnvironmentDevelopment); err != nil {
		t.Fatalf("register: %v", err)
	}
	devices, err := data.PushDevicesFor(ctx, "owner@example.com")
	if err != nil || len(devices) != 2 {
		t.Fatalf("devices = %v (%v), want 2", devices, err)
	}

	// The same phone signed in with another account moves to that account.
	if err := data.RegisterPushDevice(ctx, "aa", "other@example.com", "jti-3", store.PushEnvironmentProduction); err != nil {
		t.Fatalf("rebind: %v", err)
	}
	owned, _ := data.PushDevicesFor(ctx, "owner@example.com")
	moved, _ := data.PushDevicesFor(ctx, "other@example.com")
	if len(owned) != 1 || owned[0].Token != "bb" || len(moved) != 1 || moved[0].SessionJTI != "jti-3" {
		t.Fatalf("after rebind owner=%v other=%v", owned, moved)
	}

	// Only the owner may unregister a token.
	if removed, err := data.UnregisterPushDevice(ctx, "aa", "owner@example.com"); err != nil || removed {
		t.Fatalf("foreign unregister removed=%v (%v), want false", removed, err)
	}
	if removed, err := data.UnregisterPushDevice(ctx, "aa", "other@example.com"); err != nil || !removed {
		t.Fatalf("own unregister removed=%v (%v), want true", removed, err)
	}

	if err := data.RegisterPushDevice(ctx, "cc", "owner@example.com", "jti-2", store.PushEnvironmentProduction); err != nil {
		t.Fatalf("register: %v", err)
	}
	if removed, err := data.ForgetSessionPushDevices(ctx, "jti-2", "owner@example.com"); err != nil || removed != 2 {
		t.Fatalf("forget session removed %d (%v), want 2", removed, err)
	}

	if err := data.RegisterPushDevice(ctx, "dd", "owner@example.com", "jti-4", store.PushEnvironmentProduction); err != nil {
		t.Fatalf("register: %v", err)
	}
	if removed, err := data.ForgetAccountPushDevices(ctx, "owner@example.com"); err != nil || removed != 1 {
		t.Fatalf("forget account removed %d (%v), want 1", removed, err)
	}

	if err := data.RegisterPushDevice(ctx, "ee", "owner@example.com", "jti-5", store.PushEnvironmentProduction); err != nil {
		t.Fatalf("register: %v", err)
	}
	if removed, err := data.ForgetPushDevice(ctx, "ee"); err != nil || removed != 1 {
		t.Fatalf("forget token removed %d (%v), want 1", removed, err)
	}
}

func TestPrunePushDevicesDropsStaleRegistrations(t *testing.T) {
	ctx := context.Background()
	handle, data := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	now := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	data.SetClock(func() time.Time { return now.Add(-31 * 24 * time.Hour) })
	if err := data.RegisterPushDevice(ctx, "old", "owner@example.com", "", store.PushEnvironmentProduction); err != nil {
		t.Fatalf("register: %v", err)
	}
	data.SetClock(func() time.Time { return now.Add(-29 * 24 * time.Hour) })
	if err := data.RegisterPushDevice(ctx, "recent", "owner@example.com", "", store.PushEnvironmentProduction); err != nil {
		t.Fatalf("register: %v", err)
	}
	data.SetClock(func() time.Time { return now })
	removed, err := data.PrunePushDevices(ctx, 30)
	if err != nil || removed != 1 {
		t.Fatalf("prune removed %d (%v), want 1", removed, err)
	}
	devices, _ := data.PushDevicesFor(ctx, "owner@example.com")
	if len(devices) != 1 || devices[0].Token != "recent" {
		t.Fatalf("remaining = %v, want only recent", devices)
	}
}
