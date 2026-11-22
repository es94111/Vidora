package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// The iPhone app signs in through the system browser (ASWebAuthenticationSession)
// with PKCE: Google still talks only to the web callback, which then hands the
// app a one-time code instead of a cookie. The app proves it started the login
// by presenting the PKCE verifier when it trades the code for its session.
const (
	// MobileRedirectURI is the only app callback the server will redirect to.
	MobileRedirectURI = "vidora://auth/callback"
	// MobileStatePrefix marks an OAuth state that belongs to an app login.
	MobileStatePrefix = "mobile:"
	// MobileLoginCookieName carries the PKCE challenge across the login page
	// when Turnstile is enabled.
	MobileLoginCookieName = "vidora_mobile_login"
	// MobileLoginTTL bounds how long that cookie stays useful.
	MobileLoginTTL = 10 * time.Minute
	// MobileCodeTTL bounds how long a minted exchange code can be traded.
	MobileCodeTTL = 2 * time.Minute
	// MobileSessionTTL is the fixed lifetime of the signed-in app session.
	MobileSessionTTL = 30 * 24 * time.Hour
)

// ErrMobileCode is the single answer for every failed exchange, so a caller
// cannot tell an unknown code from an expired or mismatched one.
var ErrMobileCode = errors.New("登入碼無效或已過期，請重新登入。")

var (
	pkceChallengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	pkceVerifierPattern  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

// ValidPKCEChallenge accepts exactly an RFC 7636 S256 challenge: the unpadded
// base64url SHA-256 of the verifier.
func ValidPKCEChallenge(challenge string) bool {
	return pkceChallengePattern.MatchString(challenge)
}

// VerifyPKCE checks a verifier against its S256 challenge in constant time.
func VerifyPKCE(verifier, challenge string) bool {
	if !pkceVerifierPattern.MatchString(verifier) || !ValidPKCEChallenge(challenge) {
		return false
	}
	digest := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(encodeSegment(digest[:])), []byte(challenge)) == 1
}

type mobileGrant struct {
	Token     string `json:"token"`
	Challenge string `json:"challenge"`
}

// NewMobileCode parks a freshly minted session for the app to collect. Only the
// code's fingerprint is stored; the row lives for MobileCodeTTL and is deleted
// by the first exchange.
func (s *StateStore) NewMobileCode(token, challenge string) (string, error) {
	if token == "" || !ValidPKCEChallenge(challenge) {
		return "", ErrMobileCode
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	code := encodeSegment(raw)
	payload, err := json.Marshal(mobileGrant{Token: token, Challenge: challenge})
	if err != nil {
		return "", err
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := stateContext()
	if _, err := s.store.PruneAuthEphemeral(ctx, now); err != nil {
		return "", err
	}
	count, err := s.store.CountAuthEphemeral(ctx, store.AuthEphemeralMobileCode, now)
	if err != nil {
		return "", err
	}
	if count >= s.limit {
		return "", ErrTooManyStates
	}
	inserted, err := s.store.TryInsertAuthEphemeral(ctx,
		Fingerprint(code), store.AuthEphemeralMobileCode, string(payload), now.Add(MobileCodeTTL))
	if err != nil {
		return "", err
	}
	if !inserted {
		return "", ErrTooManyStates
	}
	return code, nil
}

// ExchangeMobileCode consumes a code and returns its session when the verifier
// matches. The code is spent before the verifier is checked, so a wrong guess
// burns it rather than leaving it open to more attempts.
func (s *StateStore) ExchangeMobileCode(code, verifier string) (string, error) {
	if code == "" || len(code) > 128 {
		return "", ErrMobileCode
	}
	payload, ok, err := s.store.ConsumeAuthEphemeral(
		stateContext(), Fingerprint(code), store.AuthEphemeralMobileCode, s.now())
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrMobileCode
	}
	var grant mobileGrant
	if err := json.Unmarshal([]byte(payload), &grant); err != nil || grant.Token == "" {
		return "", ErrMobileCode
	}
	if !VerifyPKCE(verifier, grant.Challenge) {
		return "", ErrMobileCode
	}
	return grant.Token, nil
}
