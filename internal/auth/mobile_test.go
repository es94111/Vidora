package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

// RFC 7636 Appendix B.
const (
	rfcVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	rfcChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

func TestVerifyPKCEMatchesRFC7636(t *testing.T) {
	if !VerifyPKCE(rfcVerifier, rfcChallenge) {
		t.Fatal("RFC 7636 vector must verify")
	}
	for name, verifier := range map[string]string{
		"wrong":    rfcVerifier[:42] + "Y",
		"short":    "abc",
		"badchars": rfcVerifier[:42] + "+",
	} {
		if VerifyPKCE(verifier, rfcChallenge) {
			t.Fatalf("%s verifier must not verify", name)
		}
	}
	for _, challenge := range []string{"", rfcChallenge + "=", rfcChallenge[:42], "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw+cM"} {
		if ValidPKCEChallenge(challenge) {
			t.Fatalf("challenge %q must be rejected", challenge)
		}
	}
}

func TestMobileCodeExchangesExactlyOnce(t *testing.T) {
	states := NewStateStore(openTestStore(t))
	code, err := states.NewMobileCode("session-token", rfcChallenge)
	if err != nil {
		t.Fatalf("new code: %v", err)
	}
	token, err := states.ExchangeMobileCode(code, rfcVerifier)
	if err != nil || token != "session-token" {
		t.Fatalf("exchange = %q (%v), want the parked session", token, err)
	}
	if _, err := states.ExchangeMobileCode(code, rfcVerifier); !errors.Is(err, ErrMobileCode) {
		t.Fatalf("second exchange err = %v, want ErrMobileCode", err)
	}
}

func TestMobileCodeWrongVerifierBurnsTheCode(t *testing.T) {
	states := NewStateStore(openTestStore(t))
	code, err := states.NewMobileCode("session-token", rfcChallenge)
	if err != nil {
		t.Fatalf("new code: %v", err)
	}
	if _, err := states.ExchangeMobileCode(code, rfcVerifier[:42]+"Y"); !errors.Is(err, ErrMobileCode) {
		t.Fatalf("wrong verifier err = %v, want ErrMobileCode", err)
	}
	if _, err := states.ExchangeMobileCode(code, rfcVerifier); !errors.Is(err, ErrMobileCode) {
		t.Fatalf("burnt code err = %v, want ErrMobileCode", err)
	}
}

func TestMobileCodeExpires(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	states := NewStateStore(openTestStore(t), WithStateClock(func() time.Time { return clock }))
	code, err := states.NewMobileCode("session-token", rfcChallenge)
	if err != nil {
		t.Fatalf("new code: %v", err)
	}
	clock = clock.Add(MobileCodeTTL + time.Second)
	if _, err := states.ExchangeMobileCode(code, rfcVerifier); !errors.Is(err, ErrMobileCode) {
		t.Fatalf("expired exchange err = %v, want ErrMobileCode", err)
	}
	if _, err := states.ExchangeMobileCode("unknown", rfcVerifier); !errors.Is(err, ErrMobileCode) {
		t.Fatalf("unknown code err = %v, want ErrMobileCode", err)
	}
	if _, err := states.NewMobileCode("session-token", "not-a-challenge"); !errors.Is(err, ErrMobileCode) {
		t.Fatalf("invalid challenge err = %v, want ErrMobileCode", err)
	}
}

func TestRevokingSessionsForgetsPushDevices(t *testing.T) {
	setAuthEnv(t)
	ctx := context.Background()
	records := openTestStore(t)
	manager := NewManager(records,
		WithAllow(func(context.Context, string, map[string]bool) (bool, error) { return true, nil }))
	first := manager.CreateSession(ctx, "owner@example.com", "sub", "phone", "127.0.0.1")
	second := manager.CreateSession(ctx, "owner@example.com", "sub", "tablet", "127.0.0.1")
	firstSession, _ := manager.ReadSession(ctx, first)
	secondSession, _ := manager.ReadSession(ctx, second)
	if firstSession == nil || secondSession == nil {
		t.Fatal("sessions must be readable")
	}
	_ = records.RegisterPushDevice(ctx, "aa", "owner@example.com", firstSession.JTI, "production")
	_ = records.RegisterPushDevice(ctx, "bb", "owner@example.com", secondSession.JTI, "production")

	if _, err := manager.RevokeSessionByJTI(ctx, first, secondSession.JTI); err != nil {
		t.Fatalf("revoke by jti: %v", err)
	}
	devices, _ := records.PushDevicesFor(ctx, "owner@example.com")
	if len(devices) != 1 || devices[0].Token != "aa" {
		t.Fatalf("after revoking one session devices = %v, want only aa", devices)
	}
	if _, err := manager.RevokeSession(ctx, first); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if devices, _ := records.PushDevicesFor(ctx, "owner@example.com"); len(devices) != 0 {
		t.Fatalf("after logout devices = %v, want none", devices)
	}

	_ = records.RegisterPushDevice(ctx, "cc", "owner@example.com", "other-jti", "production")
	if _, err := manager.RevokeAccountSessions(ctx, "owner@example.com"); err != nil {
		t.Fatalf("revoke account: %v", err)
	}
	if devices, _ := records.PushDevicesFor(ctx, "owner@example.com"); len(devices) != 0 {
		t.Fatalf("after signing out everywhere devices = %v, want none", devices)
	}
}
