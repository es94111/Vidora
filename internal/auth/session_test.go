package auth

import (
	"context"
	"testing"
)

func TestIssuedSessionRevocation(t *testing.T) {
	setAuthEnv(t)
	ctx := t.Context()
	records := openTestStore(t)
	manager := NewManager(records, WithAllow(func(context.Context, string, map[string]bool) (bool, error) {
		return true, nil
	}))
	const email = "member@example.com"
	issue := func(device string) (string, string) {
		t.Helper()
		token := manager.CreateSession(ctx, email, "subject", device, "")
		session, err := manager.ReadSession(ctx, token)
		if err != nil || session == nil {
			t.Fatalf("read issued %s session: %v", device, err)
		}
		row, err := records.GetDevice(ctx, email, session.JTI)
		if err != nil || row.Fingerprint != Fingerprint(token) {
			t.Fatalf("%s device must match the issued cookie: %v", device, err)
		}
		return token, session.JTI
	}
	check := func(token string, active bool) {
		t.Helper()
		session, err := manager.ReadSession(ctx, token)
		if err != nil || (session != nil) != active {
			t.Fatalf("session active = %t, want %t, error = %v", session != nil, active, err)
		}
	}

	current, _ := issue("desktop")
	other, tabletID := issue("tablet")
	if ok, err := manager.RevokeSessionByJTI(ctx, current, tabletID); err != nil || ok == nil || !*ok {
		t.Fatalf("revoke tablet session: %v", err)
	}
	check(other, false)
	check(current, true)

	phone, _ := issue("phone")
	if n, err := manager.RevokeOtherSessions(ctx, current); err != nil || n == nil || *n != 1 {
		t.Fatalf("expected one other session to be revoked: %v", err)
	}
	check(phone, false)
	check(current, true)
	if ok, err := manager.RevokeSession(ctx, current); err != nil || !ok {
		t.Fatalf("sign out current session: %v", err)
	}
	check(current, false)

	first, _ := issue("desktop")
	second, _ := issue("phone")
	if ok, err := manager.RevokeAccountSessions(ctx, email); err != nil || !ok {
		t.Fatalf("sign out everywhere: %v", err)
	}
	check(first, false)
	check(second, false)
}
